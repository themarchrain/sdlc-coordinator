package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"sdlc-coordinator/internal/agent"
	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/results"
	"sdlc-coordinator/internal/runner"
	"sdlc-coordinator/internal/workers"
	"sdlc-coordinator/internal/workspace"
)

type DeveloperWorkspacePreparer interface {
	Prepare(context.Context, workspace.DeveloperRequest) (*workspace.Manifest, error)
}

type DeveloperGitFinalizer interface {
	CommitDelivery(context.Context, workspace.DeveloperCommitRequest) (*workspace.DeveloperCommitResult, error)
	PushDelivery(context.Context, workspace.DeveloperPushRequest) (*workspace.DeveloperDelivery, error)
}

type DeveloperRunnerCoordinator struct {
	tasks       TaskRepository
	runs        RunRepository
	preparer    DeveloperWorkspacePreparer
	finalizer   DeveloperGitFinalizer
	bundleSink  TaskBundlePublisher
	checkpoints DeveloperDeliveryCheckpoints
	submitter   ReviewerResultSubmitter
	core        *AgentRunnerCoordinator
	channel     *ResultChannelCoordinator
	settings    ReviewerRunnerSettings
	// runnerProviderLookup 是组织段执行选择（CLI 与推理强度）的动态来源
	// （派发时现取）；nil 或字段为空串 = 沿用系统默认。
	runnerProviderLookup func(context.Context) RunnerSelection
}

type DeveloperRunnerStartRequest struct {
	Task             *model.Task
	Run              *model.Run
	Workspace        workspace.DeveloperRequest
	Provider         runner.ProviderConfig
	Timeout          time.Duration
	CandidateAttempt *RunnerAttempt
}

type DeveloperRunnerReconcileResult = ReviewerRunnerReconcileResult

func NewDeveloperRunnerCoordinator(
	tasks TaskRepository,
	runs RunRepository,
	executions AgentExecutionProjectionRepository,
	preparer DeveloperWorkspacePreparer,
	finalizer DeveloperGitFinalizer,
	runnerClient ReviewerRunnerClient,
	submitter ReviewerResultSubmitter,
	settings ReviewerRunnerSettings,
	opts ...RunnerCoordinatorOption,
) *DeveloperRunnerCoordinator {
	core := NewAgentRunnerCoordinator(tasks, runs, executions, runnerClient)
	if options := newRunnerCoordinatorOptions(opts); options.router != nil || options.logger != nil {
		if options.router != nil {
			core.setTenantRunnerRouter(options.router)
		}
		if options.logger != nil {
			core.logger = options.logger
		}
	}
	return &DeveloperRunnerCoordinator{
		tasks: tasks, runs: runs, preparer: preparer, finalizer: finalizer, submitter: submitter,
		core: core, settings: settings,
		channel: NewResultChannelCoordinator(finalizer, submitter, settings, "agent_runner"),
	}
}

// SetTenantRunnerRouter 在装配期接入租户池路由（NewReady 返回前才发生派发，
// 构造后接入安全；nil 保留单端点直连）。
func (c *DeveloperRunnerCoordinator) SetTenantRunnerRouter(router TenantRunnerRouter) {
	c.core.setTenantRunnerRouter(router)
}

// SetRunnerProviderLookup 在装配期接入组织段执行选择（派发时现取，
// 保存即热生效）；lookup 为 nil 或字段返回空串时保留系统默认值。
func (c *DeveloperRunnerCoordinator) SetRunnerProviderLookup(lookup func(context.Context) RunnerSelection) {
	c.runnerProviderLookup = lookup
}

// SetDispatchRevisionGuard 在装配期接入派发 revision 复核（透传给核心
// coordinator，意图行写入前生效）；nil 保持既有行为。
func (c *DeveloperRunnerCoordinator) SetDispatchRevisionGuard(guard DispatchRevisionGuard) {
	c.core.SetDispatchRevisionGuard(guard)
}

// SetRunnerEndpointOwnershipVerifier 在装配期接入端点归属复核（透传给核心
// coordinator，钉住端点后、准备之前生效）；nil 跳过复核。
func (c *DeveloperRunnerCoordinator) SetRunnerEndpointOwnershipVerifier(verifier func(context.Context, string) (bool, error)) {
	c.core.SetRunnerEndpointOwnershipVerifier(verifier)
}

// SetRunnerProviderResolver 在装配期接入槽位选路闭包（透传给核心
// coordinator，派发时按最终 CLI 现解析连接）；nil 保持既有行为。
func (c *DeveloperRunnerCoordinator) SetRunnerProviderResolver(resolver func(string) (runner.ProviderConfig, error)) {
	c.core.SetRunnerProviderResolver(resolver)
}

// SetDeveloperDeliveryCheckpoints 在装配期接入交付检查点端口(租户库实现),
// Start 与结果通道共用同一实现;必须在首次派发前完成。
func (c *DeveloperRunnerCoordinator) SetDeveloperDeliveryCheckpoints(checkpoints DeveloperDeliveryCheckpoints) {
	c.checkpoints = checkpoints
	c.channel.SetDeveloperDeliveryCheckpoints(checkpoints)
}

func (c *DeveloperRunnerCoordinator) SetTaskBundlePublisher(publisher TaskBundlePublisher) {
	c.bundleSink = publisher
}

// SetDeliveryExecutionRight 在装配期接入交付执行权端口：文本通道的交付
// （reconcile → 通道内 commit/push）与 MCP 通道共用同一 run 级执行权。
func (c *DeveloperRunnerCoordinator) SetDeliveryExecutionRight(leases WorkItemLeasePort) {
	c.channel.SetDeliveryExecutionRight(leases)
}

func (c *DeveloperRunnerCoordinator) Start(ctx context.Context, request DeveloperRunnerStartRequest) (*model.AgentExecution, error) {
	if err := c.validateDependencies(); err != nil {
		return nil, err
	}
	if err := validateDeveloperRunnerTask(request.Task, request.Run); err != nil {
		return nil, err
	}
	workspaceRequest, err := normalizeDeveloperWorkspaceRequest(request)
	if err != nil {
		return nil, err
	}
	if c.bundleSink == nil && !workspaceRequest.SyncTargetBranch {
		return nil, errors.New("runner task bundle publisher is required")
	}
	runRoot := strings.TrimSpace(request.Run.RunnerWorkspacePath)
	// 组织段执行选择覆盖请求 Provider 的 Name/Effort 与派发超时（值拷贝，
	// 其余字段保持系统值）；全部派发路径（派发/投影重建）都经本入口汇聚。
	// run 已钉住取值时（恢复/重建路径）钉住值优先，配置热切换不改变在途
	// run 的身份（请求哈希覆盖三项）。
	providerConfig, taskTimeout, err := resolveRunnerExecution(ctx, c.runnerProviderLookup, c.core.providerResolver, request.Provider, request.Timeout, request.Run)
	if err != nil {
		return nil, err
	}
	executionRequest := runner.CreateExecutionRequest{
		ExecutionID: request.Run.RunID, TaskID: request.Task.TaskID, Role: request.Task.Role,
		WorkspacePath: runRoot, PromptFile: agent.PromptFileName, SchemaFile: agent.ResultSchemaFileName,
		TimeoutSeconds: int64(taskTimeout / time.Second), Provider: providerConfig,
	}
	existing, found, err := c.core.Existing(ctx, request.Run.RunID, executionRequest)
	if err != nil {
		return nil, err
	}
	if found && existing.Status != model.AgentExecutionStatusDispatching {
		return existing, nil
	}
	// 派发意图尚未收敛（dispatching）：工作区与任务包在上一次派发时已就绪，
	// 跳过重准备直接进 Start 按原端点对账，避免覆盖在途 Agent 的工作区。
	capacity := c.core.trackRunnerCapacity(ctx, request.Run)
	defer capacity.Close()
	if !found {
		// 准备之前先解析并钉住 run 归属端点：准备、投递、执行、commit/push、
		// 清理全链按同一端点寻址。
		if _, err := c.core.resolveAndPinEndpointWithCandidate(ctx, request.Task, request.Run, request.CandidateAttempt); err != nil {
			return nil, err
		}
		capacity.Reserve()
		manifest, err := c.preparer.Prepare(ctx, workspaceRequest)
		if err != nil {
			return nil, fmt.Errorf("prepare developer workspace: %w", capacityStageError(capacityStagePrepare, err))
		}
		if manifest == nil || manifest.Status != workspace.ManifestStatusReady || manifest.TaskID != request.Task.TaskID || manifest.RunID != request.Run.RunID || manifest.Role != "DeveloperWorker" {
			return nil, errors.New("developer workspace manifest is not ready for current task and run")
		}
		mergeState, err := controlledMergeState(workspaceRequest, manifest)
		if err != nil {
			return nil, err
		}
		mergeTargetSHA := strings.ToLower(strings.TrimSpace(manifest.Repository.MergeTargetSHA))
		if err := c.checkpoints.RecordBaseline(ctx, &model.DeveloperDeliveryCheckpoint{
			TaskID: request.Task.TaskID, RunID: request.Run.RunID, TaskType: request.Task.Type,
			RepositoryURL: workspaceRequest.RepositoryURL, DeliveryBranch: workspaceRequest.DeliveryBranch,
			BaselineSHA:    strings.ToLower(strings.TrimSpace(manifest.Repository.InitialHeadSHA)),
			MergeTargetSHA: mergeTargetSHA,
			ConflictFiles:  append([]string(nil), manifest.Repository.ConflictFiles...),
		}); err != nil {
			return nil, fmt.Errorf("record developer delivery baseline: %w", err)
		}
		switch mergeState {
		case workspace.MergeStateUpToDate:
			if err := c.completeControlledMergeRun(ctx, request.Task, request.Run, "target branch is already merged into source branch", nil); err != nil {
				return nil, err
			}
			return nil, nil
		case workspace.MergeStateClean:
			if err := c.deliverControlledCleanMerge(ctx, request.Task, request.Run, workspaceRequest, manifest); err != nil {
				return nil, err
			}
			return nil, nil
		}
		if c.bundleSink == nil {
			return nil, errors.New("runner task bundle publisher is required")
		}
		bundleTask := request.Task
		if mergeState == workspace.MergeStateConflicted {
			contextJSON, err := developerControlledMergeContextJSON(request.Task.ContextJSON, manifest.Repository)
			if err != nil {
				return nil, err
			}
			copy := *request.Task
			copy.ContextJSON = contextJSON
			bundleTask = &copy
		}
		bundle, err := workers.BuildDeveloperRunnerTaskBundle(bundleTask, request.Run)
		if err != nil {
			return nil, fmt.Errorf("build developer task bundle: %w", err)
		}
		workspacePath, err := c.deliverTaskBundle(ctx, request.Task, request.Run, bundle)
		if err != nil {
			return nil, err
		}
		// Runner 返回的工作区路径是执行请求的唯一权威来源；钉回 run 行供
		// 崩溃恢复路径按同一路径重建请求（请求哈希覆盖该字段，值不稳会
		// 让重放对不上远端既有执行）。
		executionRequest.WorkspacePath = workspacePath
		if err := c.runs.PinRunnerWorkspacePathIfEmpty(ctx, request.Run.RunID, workspacePath); err != nil {
			return nil, fmt.Errorf("pin developer runner workspace path: %w", err)
		}
		request.Run.RunnerWorkspacePath = workspacePath
	} else {
		capacity.Reserve()
	}
	pinRunnerSelectionOnRun(ctx, c.runs, request.Run, providerConfig.Name, providerConfig.Effort, taskTimeout)
	execution, err := c.core.startWithCandidate(ctx, request.Task, request.Run, executionRequest, request.CandidateAttempt)
	capacity.Settle(err)
	return execution, err
}

// ProbeRunnerAttempt 解析并探测本次派发候选端点（跳过忙/故障节点）。
func (c *DeveloperRunnerCoordinator) ProbeRunnerAttempt(ctx context.Context, task *model.Task) (RunnerAttempt, error) {
	return c.core.probeRunnerCapacity(ctx, task)
}

func controlledMergeState(request workspace.DeveloperRequest, manifest *workspace.Manifest) (string, error) {
	state := strings.ToLower(strings.TrimSpace(manifest.Repository.MergeState))
	if state == "" {
		if request.SyncTargetBranch {
			return "", errors.New("controlled merge prepare did not report a merge state")
		}
		return "", nil
	}
	if !request.SyncTargetBranch {
		return "", fmt.Errorf("workspace reported merge state %q without sync_target_branch", state)
	}
	switch state {
	case workspace.MergeStateUpToDate, workspace.MergeStateClean, workspace.MergeStateConflicted:
	default:
		return "", fmt.Errorf("unsupported controlled merge state %q", state)
	}
	if strings.TrimSpace(manifest.Repository.MergeTargetSHA) == "" {
		return "", errors.New("controlled merge prepare did not report merge target sha")
	}
	if state == workspace.MergeStateConflicted && len(manifest.Repository.ConflictFiles) == 0 {
		return "", errors.New("conflicted controlled merge prepare did not report conflict files")
	}
	return state, nil
}

func developerControlledMergeContextJSON(raw string, repository workspace.RepositoryManifest) (string, error) {
	contextValue := map[string]any{}
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &contextValue); err != nil {
			return "", fmt.Errorf("decode developer task context for controlled merge: %w", err)
		}
	}
	reworkRequest, _ := contextValue["rework_request"].(map[string]any)
	if reworkRequest == nil {
		reworkRequest = map[string]any{}
		contextValue["rework_request"] = reworkRequest
	}
	reworkRequest["sync_target_branch"] = true
	reworkRequest["merge_target_sha"] = strings.ToLower(strings.TrimSpace(repository.MergeTargetSHA))
	reworkRequest["conflict_files"] = append([]string(nil), repository.ConflictFiles...)
	encoded, err := json.Marshal(contextValue)
	if err != nil {
		return "", fmt.Errorf("encode developer task context for controlled merge: %w", err)
	}
	return string(encoded), nil
}

func (c *DeveloperRunnerCoordinator) deliverControlledCleanMerge(ctx context.Context, task *model.Task, run *model.Run, request workspace.DeveloperRequest, manifest *workspace.Manifest) error {
	finalizeCtx, cancel := context.WithTimeout(ctx, developerFinalizeTimeout)
	defer cancel()
	lease, won, err := c.channel.acquireDeliveryRight(finalizeCtx, run.RunID)
	if err != nil {
		return fmt.Errorf("acquire developer delivery right: %w", err)
	}
	if !won {
		return errors.New("developer delivery is currently owned by another coordinator instance")
	}
	defer c.channel.releaseDeliveryRight(lease)
	checkpoint, err := c.checkpoints.Load(finalizeCtx, run.RunID)
	if err != nil {
		return fmt.Errorf("load developer delivery checkpoint: %w", err)
	}
	if checkpoint == nil {
		return errors.New("developer delivery baseline is not recorded for the run; redispatch the task")
	}
	if checkpoint.TaskID != task.TaskID || checkpoint.TaskType != task.Type ||
		checkpoint.RepositoryURL != request.RepositoryURL || checkpoint.DeliveryBranch != request.DeliveryBranch {
		return errors.New("developer delivery baseline does not match the current task and run")
	}
	if !strings.EqualFold(strings.TrimSpace(checkpoint.MergeTargetSHA), strings.TrimSpace(manifest.Repository.MergeTargetSHA)) {
		return errors.New("developer delivery baseline merge target does not match the prepared workspace")
	}
	sourceBranch := strings.TrimSpace(request.SourceBranch)
	if sourceBranch == "" {
		sourceBranch = strings.TrimSpace(request.DeliveryBranch)
	}
	targetBranch := strings.TrimSpace(request.TargetBranch)
	if targetBranch == "" {
		targetBranch = strings.TrimSpace(manifest.Repository.TargetBranch)
	}
	var delivery *workspace.DeveloperDelivery
	if checkpoint.CommitSHA != "" {
		if !c.channel.verifyDeliveryRight(finalizeCtx, lease) {
			return errors.New("developer delivery right was lost before push")
		}
		delivery, err = c.channel.pushAdmitted(finalizeCtx, workspace.DeveloperPushRequest{
			TaskID: task.TaskID, RunID: run.RunID,
			TaskType: task.Type, RepositoryURL: request.RepositoryURL,
			TargetBranch: request.TargetBranch, DeliveryBranch: request.DeliveryBranch,
			CommitSHA: checkpoint.CommitSHA, BaselineSHA: checkpoint.BaselineSHA,
			MergeTargetSHA: checkpoint.MergeTargetSHA,
			ConflictFiles:  append([]string(nil), checkpoint.ConflictFiles...),
			Credential:     request.Credential,
			DeliveryOwner:  lease.Owner, DeliveryGeneration: lease.Generation,
		})
	} else {
		var commit *workspace.DeveloperCommitResult
		commit, err = c.channel.commitAdmitted(finalizeCtx, workspace.DeveloperCommitRequest{
			TaskID: task.TaskID, RunID: run.RunID,
			CommitMessage: fmt.Sprintf("chore: merge %s into %s", targetBranch, sourceBranch),
			GitAuthorName: request.GitAuthorName, GitAuthorEmail: request.GitAuthorEmail,
			TaskType: task.Type, RepositoryURL: request.RepositoryURL,
			TargetBranch: request.TargetBranch, DeliveryBranch: request.DeliveryBranch,
			BaselineSHA: checkpoint.BaselineSHA, MergeTargetSHA: checkpoint.MergeTargetSHA,
			ConflictFiles: append([]string(nil), checkpoint.ConflictFiles...),
			DeliveryOwner: lease.Owner, DeliveryGeneration: lease.Generation,
		})
		if err != nil {
			return fmt.Errorf("create developer git delivery: %w", err)
		}
		if err := c.checkpoints.RecordCommit(finalizeCtx, run.RunID, commit.CommitSHA); err != nil {
			return fmt.Errorf("record developer delivery checkpoint: %w (the created commit will not be pushed)", err)
		}
		if !c.channel.verifyDeliveryRight(finalizeCtx, lease) {
			return errors.New("developer delivery right was lost before push")
		}
		delivery, err = c.channel.pushAdmitted(finalizeCtx, workspace.DeveloperPushRequest{
			TaskID: task.TaskID, RunID: run.RunID,
			TaskType: task.Type, RepositoryURL: request.RepositoryURL,
			TargetBranch: request.TargetBranch, DeliveryBranch: request.DeliveryBranch,
			CommitSHA: commit.CommitSHA, BaselineSHA: checkpoint.BaselineSHA,
			MergeTargetSHA: checkpoint.MergeTargetSHA,
			ConflictFiles:  append([]string(nil), checkpoint.ConflictFiles...),
			Credential:     request.Credential,
			DeliveryOwner:  lease.Owner, DeliveryGeneration: lease.Generation,
		})
	}
	if err != nil {
		return fmt.Errorf("push developer git delivery: %w", err)
	}
	artifacts := map[string]any{
		"commit_sha":       delivery.CommitSHA,
		"changed_files":    delivery.ChangedFiles,
		"diff":             delivery.DiffSummary,
		"delivery_branch":  request.DeliveryBranch,
		"merge_target_sha": checkpoint.MergeTargetSHA,
	}
	return c.completeControlledMergeRun(ctx, task, run, fmt.Sprintf("merged %s into %s without conflicts", targetBranch, sourceBranch), artifacts)
}

type developerControlledRunCompleter interface {
	CompleteDeveloperControlledRun(ctx context.Context, taskID, runID, outputJSON string) (bool, error)
}

func (c *DeveloperRunnerCoordinator) completeControlledMergeRun(ctx context.Context, task *model.Task, run *model.Run, summary string, artifacts map[string]any) error {
	canonical := results.CanonicalResult{
		TaskID: task.TaskID, RunID: run.RunID, Status: results.StatusSucceeded,
		Summary: summary, Artifacts: artifacts,
	}
	raw, err := json.Marshal(canonical)
	if err != nil {
		return fmt.Errorf("encode controlled merge evidence: %w", err)
	}
	if completer, ok := c.tasks.(developerControlledRunCompleter); ok {
		completed, err := completer.CompleteDeveloperControlledRun(ctx, task.TaskID, run.RunID, string(raw))
		if err != nil {
			return fmt.Errorf("complete controlled merge run: %w", err)
		}
		if !completed {
			return fmt.Errorf("controlled merge run %s is no longer current", run.RunID)
		}
		return nil
	}
	task.Status = model.TaskStatusWaitingMerge
	task.LeaseUntil = nil
	task.LastError = ""
	if err := c.tasks.Update(ctx, task); err != nil {
		return fmt.Errorf("complete controlled merge task: %w", err)
	}
	now := time.Now().UTC()
	run.Status = model.RunStatusSucceeded
	run.OutputJSON = string(raw)
	run.ErrorMessage = ""
	run.CompletedAt = &now
	if err := c.runs.Update(ctx, run); err != nil {
		return fmt.Errorf("complete controlled merge run: %w", err)
	}
	return nil
}

func (c *DeveloperRunnerCoordinator) deliverTaskBundle(ctx context.Context, task *model.Task, run *model.Run, bundle agent.TaskBundle) (string, error) {
	files, err := agent.RenderTaskBundle(bundle)
	if err != nil {
		return "", fmt.Errorf("render developer task bundle: %w", err)
	}
	workspacePath, err := c.bundleSink.PublishTaskBundle(ctx, task.TaskID, run.RunID, files)
	if err != nil {
		return "", fmt.Errorf("publish developer task bundle: %w", capacityStageError(capacityStagePrepare, err))
	}
	if strings.TrimSpace(workspacePath) == "" {
		return "", errors.New("runner did not report the run workspace path for the task bundle")
	}
	return workspacePath, nil
}

func (c *DeveloperRunnerCoordinator) Reconcile(ctx context.Context, runID string) (*DeveloperRunnerReconcileResult, error) {
	if err := c.validateDependencies(); err != nil {
		return nil, err
	}
	observation, err := c.core.Observe(ctx, runID)
	if err != nil {
		return nil, err
	}
	result := &DeveloperRunnerReconcileResult{Execution: observation.Execution, Events: observation.Events}
	runRecord, err := c.runs.GetByRunID(ctx, runID)
	if err != nil {
		return nil, err
	}
	if runRecord.Status != model.RunStatusRunning {
		// 双通道优先级：run 已终态（MCP 首提终态化或先行文本终态）时，文本
		// 结果只记日志不采纳，执行失败也不升级。
		result.Absorbed = true
		result.AbsorbReason = "run_status_" + string(runRecord.Status)
		return result, nil
	}
	if observation.Result == nil {
		return result, nil
	}
	if err := refuseDeliveryMarker(observation.Result); err != nil {
		return result, err
	}
	task, err := c.tasks.GetByTaskID(ctx, runRecord.TaskID)
	if err != nil {
		return nil, err
	}
	outcome, err := c.channel.SubmitAgentResult(ctx, task, runRecord, results.SubmitDeveloperResultTool, observation.Result.StructuredOutput)
	if err != nil {
		return result, err
	}
	switch outcome.Decision {
	case ChannelRejected:
		switch outcome.Stage {
		case ChannelStageFinalize:
			return result, newDeliveryRunnerResultError(errors.New(outcome.Problems[0].Problem))
		default:
			return result, newInvalidRunnerResultError(errors.New(outcome.Problems[0].Problem))
		}
	case ChannelFailed:
		return result, fmt.Errorf("submit developer runner result: %w", outcome.Err)
	}
	result.Submission = outcome.Response
	return result, nil
}

func (c *DeveloperRunnerCoordinator) validateDependencies() error {
	if c == nil || c.tasks == nil || c.runs == nil || c.preparer == nil || c.finalizer == nil || c.checkpoints == nil || c.submitter == nil || c.core == nil {
		return errors.New("developer runner coordinator dependencies are required")
	}
	return nil
}

func validateDeveloperRunnerTask(task *model.Task, run *model.Run) error {
	if task == nil || run == nil {
		return errors.New("developer task and run are required")
	}
	if task.Role != "DeveloperWorker" || run.WorkerRole != "DeveloperWorker" {
		return errors.New("developer runner requires DeveloperWorker task and run")
	}
	if run.TaskID != task.TaskID || task.CurrentRunID == nil || *task.CurrentRunID != run.RunID {
		return errors.New("developer task and run identity is inconsistent")
	}
	return nil
}

func normalizeDeveloperWorkspaceRequest(request DeveloperRunnerStartRequest) (workspace.DeveloperRequest, error) {
	result := request.Workspace
	result.TaskID = request.Task.TaskID
	result.RunID = request.Run.RunID
	result.TaskType = request.Task.Type
	result.Project = request.Task.TargetRepo
	if strings.TrimSpace(result.DeliveryBranch) == "" {
		result.DeliveryBranch = model.DeliveryBranch(request.Task)
	}
	if request.Task.Type == model.TaskTypeReworkMergeRequest {
		var contextValue struct {
			MergeRequest struct {
				SourceBranch    string `json:"source_branch"`
				TargetBranch    string `json:"target_branch"`
				ExpectedHeadSHA string `json:"expected_head_sha"`
			} `json:"merge_request"`
			ReworkRequest struct {
				SyncTargetBranch bool `json:"sync_target_branch"`
			} `json:"rework_request"`
		}
		if err := json.Unmarshal([]byte(request.Task.ContextJSON), &contextValue); err != nil {
			return workspace.DeveloperRequest{}, fmt.Errorf("decode developer rework context: %w", err)
		}
		if result.SourceBranch == "" {
			result.SourceBranch = contextValue.MergeRequest.SourceBranch
		}
		if result.TargetBranch == "" {
			result.TargetBranch = contextValue.MergeRequest.TargetBranch
		}
		if result.ExpectedHeadSHA == "" {
			result.ExpectedHeadSHA = contextValue.MergeRequest.ExpectedHeadSHA
		}
		result.SyncTargetBranch = result.SyncTargetBranch || contextValue.ReworkRequest.SyncTargetBranch
	}
	return result, nil
}

// buildDeveloperWorkspaceRequest 组装 developer 工作区请求并按任务解析注册仓行;
// clone/push URL 由仓行 CloneURL 派生(事件载荷 URL 仅作展示),凭据取同一行的每仓 Token。
// 解析失败(未绑定/查询失败/仓行缺身份字段)直接返回错误,由派发失败或收尾错误路径浮出。
func buildDeveloperWorkspaceRequest(ctx context.Context, task *model.Task, run *model.Run, settings ReviewerRunnerSettings) (workspace.DeveloperRequest, error) {
	repoRow, err := settings.RegisteredRepositoryFor(ctx, task)
	if err != nil {
		return workspace.DeveloperRequest{}, err
	}
	cloneURL := repoRow.CloneURL()
	if cloneURL == "" {
		return workspace.DeveloperRequest{}, fmt.Errorf("registered repository %s cannot derive clone url: base_url or path is empty", boundRepositoryID(task))
	}
	pkg, err := workers.BuildRunnerTaskPackage(task, run)
	if err != nil {
		return workspace.DeveloperRequest{}, err
	}
	repo, err := developerRepository(pkg.Repos, task.TargetRepo)
	if err != nil {
		return workspace.DeveloperRequest{}, err
	}
	request := DeveloperRunnerStartRequest{
		Task: task, Run: run,
		Workspace: workspace.DeveloperRequest{
			RepositoryURL: cloneURL, TargetBranch: repo.Branch,
			DeliveryBranch: model.DeliveryBranch(task), Credential: gitCredentialFrom(repoRow),
			// 提交身份取注册仓行原值(可为空,prepare 侧降级内置身份),不
			// 信任 Agent 输出或事件载荷里的任何身份字段。
			GitAuthorName: repoRow.GitAuthorName, GitAuthorEmail: repoRow.GitAuthorEmail,
		},
	}
	return normalizeDeveloperWorkspaceRequest(request)
}

func boundRepositoryID(task *model.Task) string {
	if task == nil || task.RepositoryID == nil {
		return ""
	}
	return strings.TrimSpace(*task.RepositoryID)
}

func developerRepository(repos []agent.RepoSpec, targetRepo string) (agent.RepoSpec, error) {
	targetName := path.Base(strings.TrimSpace(targetRepo))
	var writable []agent.RepoSpec
	for _, repo := range repos {
		if repo.Access == "writable" {
			writable = append(writable, repo)
		}
	}
	if len(writable) != 1 {
		return agent.RepoSpec{}, fmt.Errorf("developer task requires exactly one writable repository, got %d", len(writable))
	}
	if targetName != "" && writable[0].Name != targetName {
		return agent.RepoSpec{}, errors.New("developer writable repository does not match target repository")
	}
	if strings.TrimSpace(writable[0].Branch) == "" {
		writable[0].Branch = "main"
	}
	return writable[0], nil
}
