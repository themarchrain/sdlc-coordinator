package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"sdlc-coordinator/internal/agent"
	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/results"
	"sdlc-coordinator/internal/runner"
	"sdlc-coordinator/internal/workers"
	"sdlc-coordinator/internal/workspace"
)

// TesterRunnerCoordinator 把验证任务送进 runner 池:工作区复用 reviewer 的
// 只读检出(固定到任务上下文冻结的头部 SHA),回传走 MCP 的 submit_tester_result
// 工具,红绿证据由 TesterContract 校验落库。
type TesterRunnerCoordinator struct {
	tasks      TaskRepository
	runs       RunRepository
	preparer   ReviewerWorkspacePreparer
	submitter  ReviewerResultSubmitter
	core       *AgentRunnerCoordinator
	channel    *ResultChannelCoordinator
	bundleSink TaskBundlePublisher
	// runnerProviderLookup 是组织段执行选择（CLI 与推理强度）的动态来源
	// （派发时现取）；nil 或字段为空串 = 沿用系统默认。
	runnerProviderLookup func(context.Context) RunnerSelection
}

type TesterRunnerStartRequest struct {
	Task             *model.Task
	Run              *model.Run
	Workspace        workspace.ReviewerRequest
	Provider         runner.ProviderConfig
	Timeout          time.Duration
	CandidateAttempt *RunnerAttempt
}

func NewTesterRunnerCoordinator(
	tasks TaskRepository,
	runs RunRepository,
	executions AgentExecutionProjectionRepository,
	preparer ReviewerWorkspacePreparer,
	runnerClient ReviewerRunnerClient,
	submitter ReviewerResultSubmitter,
	opts ...RunnerCoordinatorOption,
) *TesterRunnerCoordinator {
	core := NewAgentRunnerCoordinator(tasks, runs, executions, runnerClient)
	if options := newRunnerCoordinatorOptions(opts); options.router != nil || options.logger != nil {
		if options.router != nil {
			core.setTenantRunnerRouter(options.router)
		}
		if options.logger != nil {
			core.logger = options.logger
		}
	}
	return &TesterRunnerCoordinator{
		tasks: tasks, runs: runs, preparer: preparer, submitter: submitter,
		core:    core,
		channel: NewResultChannelCoordinator(nil, submitter, ReviewerRunnerSettings{}, "agent_runner"),
	}
}

// SetTenantRunnerRouter 在装配期接入租户池路由；nil 保留单端点直连。
func (c *TesterRunnerCoordinator) SetTenantRunnerRouter(router TenantRunnerRouter) {
	c.core.setTenantRunnerRouter(router)
}

func (c *TesterRunnerCoordinator) SetTaskBundlePublisher(publisher TaskBundlePublisher) {
	c.bundleSink = publisher
}

// SetRunnerProviderLookup 在装配期接入组织段执行选择（派发时现取，
// 保存即热生效）；lookup 为 nil 或字段返回空串时保留系统默认值。
func (c *TesterRunnerCoordinator) SetRunnerProviderLookup(lookup func(context.Context) RunnerSelection) {
	c.runnerProviderLookup = lookup
}

// SetDispatchRevisionGuard 在装配期接入派发 revision 复核（透传给核心
// coordinator，意图行写入前生效）；nil 保持既有行为。
func (c *TesterRunnerCoordinator) SetDispatchRevisionGuard(guard DispatchRevisionGuard) {
	c.core.SetDispatchRevisionGuard(guard)
}

// SetRunnerEndpointOwnershipVerifier 在装配期接入端点归属复核（透传给核心
// coordinator，钉住端点后、准备之前生效）；nil 跳过复核。
func (c *TesterRunnerCoordinator) SetRunnerEndpointOwnershipVerifier(verifier func(context.Context, string) (bool, error)) {
	c.core.SetRunnerEndpointOwnershipVerifier(verifier)
}

// SetRunnerProviderResolver 在装配期接入槽位选路闭包（透传给核心
// coordinator，派发时按最终 CLI 现解析连接）；nil 保持既有行为。
func (c *TesterRunnerCoordinator) SetRunnerProviderResolver(resolver func(string) (runner.ProviderConfig, error)) {
	c.core.SetRunnerProviderResolver(resolver)
}

func (c *TesterRunnerCoordinator) Start(ctx context.Context, request TesterRunnerStartRequest) (*model.AgentExecution, error) {
	if err := c.validateDependencies(); err != nil {
		return nil, err
	}
	if c.bundleSink == nil {
		return nil, errors.New("runner task bundle publisher is required")
	}
	if err := validateTesterRunnerTask(request.Task, request.Run); err != nil {
		return nil, err
	}
	workspaceRequest, err := normalizeTesterWorkspaceRequest(request)
	if err != nil {
		return nil, err
	}
	runRoot := strings.TrimSpace(request.Run.RunnerWorkspacePath)
	// 组织段执行选择覆盖请求 Provider 的 Name/Effort 与派发超时；run 已钉住
	// 取值时钉住值优先，与 reviewer/developer 同一口径。
	providerConfig, taskTimeout, err := resolveRunnerExecution(ctx, c.runnerProviderLookup, c.core.providerResolver, request.Provider, request.Timeout, request.Run)
	if err != nil {
		return nil, err
	}
	executionRequest := runner.CreateExecutionRequest{
		ExecutionID:    request.Run.RunID,
		TaskID:         request.Task.TaskID,
		Role:           request.Task.Role,
		WorkspacePath:  runRoot,
		PromptFile:     agent.PromptFileName,
		SchemaFile:     agent.ResultSchemaFileName,
		TimeoutSeconds: int64(taskTimeout / time.Second),
		Provider:       providerConfig,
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
		// 准备之前先解析并钉住 run 归属端点：准备、投递、执行、清理全链
		// 按同一端点寻址。
		if _, err := c.core.resolveAndPinEndpointWithCandidate(ctx, request.Task, request.Run, request.CandidateAttempt); err != nil {
			return nil, err
		}
		capacity.Reserve()
		manifest, err := c.preparer.Prepare(ctx, workspaceRequest)
		if err != nil {
			return nil, fmt.Errorf("prepare tester workspace: %w", capacityStageError(capacityStagePrepare, err))
		}
		if manifest == nil || manifest.Status != workspace.ManifestStatusReady || manifest.TaskID != request.Task.TaskID || manifest.RunID != request.Run.RunID || manifest.Role != "TesterWorker" {
			return nil, errors.New("tester workspace manifest is not ready for current task and run")
		}
		bundle, err := workers.BuildTesterRunnerTaskBundle(request.Task, request.Run)
		if err != nil {
			return nil, fmt.Errorf("build tester task bundle: %w", err)
		}
		workspacePath, err := c.deliverTaskBundle(ctx, request.Task, request.Run, bundle)
		if err != nil {
			return nil, err
		}
		executionRequest.WorkspacePath = workspacePath
		if err := c.runs.PinRunnerWorkspacePathIfEmpty(ctx, request.Run.RunID, workspacePath); err != nil {
			return nil, fmt.Errorf("pin tester runner workspace path: %w", err)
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
func (c *TesterRunnerCoordinator) ProbeRunnerAttempt(ctx context.Context, task *model.Task) (RunnerAttempt, error) {
	return c.core.probeRunnerCapacity(ctx, task)
}

func (c *TesterRunnerCoordinator) Reconcile(ctx context.Context, runID string) (*ReviewerRunnerReconcileResult, error) {
	if err := c.validateDependencies(); err != nil {
		return nil, err
	}
	observation, err := c.core.Observe(ctx, runID)
	if err != nil {
		return nil, err
	}
	result := &ReviewerRunnerReconcileResult{Execution: observation.Execution, Events: observation.Events}
	runRecord, err := c.runs.GetByRunID(ctx, runID)
	if err != nil {
		return nil, err
	}
	if runRecord.Status != model.RunStatusRunning {
		// 双通道优先级：run 已终态时文本结果不采纳、失败不升级。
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
	outcome, err := c.channel.SubmitAgentResult(ctx, task, runRecord, results.SubmitTesterResultTool, observation.Result.StructuredOutput)
	if err != nil {
		return result, err
	}
	switch outcome.Decision {
	case ChannelRejected:
		return result, newInvalidRunnerResultError(errors.New(outcome.Problems[0].Problem))
	case ChannelFailed:
		return result, fmt.Errorf("submit tester runner result: %w", outcome.Err)
	}
	result.Submission = outcome.Response
	return result, nil
}

func (c *TesterRunnerCoordinator) validateDependencies() error {
	if c == nil || c.tasks == nil || c.runs == nil || c.preparer == nil || c.submitter == nil || c.core == nil {
		return errors.New("tester runner coordinator dependencies are required")
	}
	return nil
}

func validateTesterRunnerTask(task *model.Task, run *model.Run) error {
	if task == nil || run == nil {
		return errors.New("tester task and run are required")
	}
	if task.Role != "TesterWorker" || run.WorkerRole != "TesterWorker" {
		return errors.New("tester runner requires TesterWorker task and run")
	}
	if strings.TrimSpace(task.TaskID) == "" || strings.TrimSpace(run.RunID) == "" || run.TaskID != task.TaskID {
		return errors.New("tester task and run identity is inconsistent")
	}
	if task.CurrentRunID == nil || *task.CurrentRunID != run.RunID {
		return errors.New("tester run is not current for task")
	}
	return nil
}

func normalizeTesterWorkspaceRequest(request TesterRunnerStartRequest) (workspace.ReviewerRequest, error) {
	result := request.Workspace
	for name, values := range map[string][2]string{
		"workspace task id": {result.TaskID, request.Task.TaskID},
		"workspace run id":  {result.RunID, request.Run.RunID},
		"workspace project": {result.Project, request.Task.TargetRepo},
	} {
		actual, expected := values[0], values[1]
		if strings.TrimSpace(actual) != "" && actual != expected {
			return workspace.ReviewerRequest{}, fmt.Errorf("%s does not match current task/run", name)
		}
	}
	result.TaskID = request.Task.TaskID
	result.RunID = request.Run.RunID
	result.Project = request.Task.TargetRepo
	result.WorkerRole = "TesterWorker"
	return result, nil
}

func (c *TesterRunnerCoordinator) deliverTaskBundle(ctx context.Context, task *model.Task, run *model.Run, bundle agent.TaskBundle) (string, error) {
	files, err := agent.RenderTaskBundle(bundle)
	if err != nil {
		return "", fmt.Errorf("render task bundle: %w", err)
	}
	workspacePath, err := c.bundleSink.PublishTaskBundle(ctx, task.TaskID, run.RunID, files)
	if err != nil {
		return "", fmt.Errorf("publish task bundle: %w", capacityStageError(capacityStagePrepare, err))
	}
	if strings.TrimSpace(workspacePath) == "" {
		return "", errors.New("runner did not report the run workspace path for the task bundle")
	}
	return workspacePath, nil
}
