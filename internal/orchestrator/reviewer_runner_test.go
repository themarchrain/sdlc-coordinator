package orchestrator

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"sdlc-coordinator/internal/agent"
	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/results"
	"sdlc-coordinator/internal/runner"
	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/store/repository"
	"sdlc-coordinator/internal/workspace"
)

func TestReviewerRepositoryRejectsReadableRepositoryThatDoesNotMatchTarget(t *testing.T) {
	_, err := reviewerRepository([]agent.RepoSpec{{
		Name: "other-project", URL: "https://gitlab.example/group/other-project.git", Access: "readable",
	}}, "group/project")
	if err == nil {
		t.Fatal("expected reviewer repository mismatch to be rejected")
	}
}

func TestReviewerRunnerStartPersistsExecutionAndIsIdempotent(t *testing.T) {
	fixture := newReviewerRunnerFixture(t)
	started, err := fixture.coordinator.Start(context.Background(), fixture.startRequest())
	if err != nil {
		t.Fatalf("start reviewer execution: %v", err)
	}
	if started.RunID != fixture.run.RunID || started.ExecutionID != fixture.run.RunID || started.RequestHash == "" {
		t.Fatalf("unexpected execution projection: %#v", started)
	}
	if fixture.preparer.calls != 1 || fixture.runner.createCalls != 1 {
		t.Fatalf("unexpected initial calls: prepare=%d create=%d", fixture.preparer.calls, fixture.runner.createCalls)
	}
	if fixture.runner.createRequest.TimeoutSeconds != int64((45*time.Minute)/time.Second) {
		t.Fatalf("timeout was not propagated: %#v", fixture.runner.createRequest)
	}
	if _, err := os.Stat(filepath.Join(fixture.root, "runs", fixture.run.RunID, "prompt.md")); err != nil {
		t.Fatalf("task bundle was not written: %v", err)
	}

	replayed, err := fixture.coordinator.Start(context.Background(), fixture.startRequest())
	if err != nil {
		t.Fatalf("replay reviewer start: %v", err)
	}
	if replayed.ID != started.ID || fixture.preparer.calls != 1 || fixture.runner.createCalls != 1 {
		t.Fatalf("start was not idempotent: projection=%#v prepare=%d create=%d", replayed, fixture.preparer.calls, fixture.runner.createCalls)
	}
}

// 组织段「执行 CLI」选择经 lookup 注入后只覆盖派发请求 Provider 的 Name；
// 其余字段保持系统值,未注入或返回空串时沿用系统默认。
func TestReviewerRunnerStartWithoutLookupKeepsSystemProvider(t *testing.T) {
	fixture := newReviewerRunnerFixture(t)
	if _, err := fixture.coordinator.Start(context.Background(), fixture.startRequest()); err != nil {
		t.Fatalf("start without lookup: %v", err)
	}
	provider := fixture.runner.createRequest.Provider
	if provider.Name != "fake" || provider.APIKey != "secret" || provider.Revision != 7 {
		t.Fatalf("provider config must keep system values without lookup: %#v", provider)
	}
}

func TestReviewerRunnerStartWithEmptyLookupFallsBackToSystemProvider(t *testing.T) {
	fixture := newReviewerRunnerFixture(t)
	fixture.coordinator.SetRunnerProviderLookup(func(context.Context) RunnerSelection { return RunnerSelection{} })
	if _, err := fixture.coordinator.Start(context.Background(), fixture.startRequest()); err != nil {
		t.Fatalf("start with empty lookup: %v", err)
	}
	if fixture.runner.createRequest.Provider.Name != "fake" {
		t.Fatalf("empty lookup must fall back to system provider: %#v", fixture.runner.createRequest.Provider)
	}
}

func TestReviewerRunnerStartWithTenantLookupOverridesProviderNameOnly(t *testing.T) {
	fixture := newReviewerRunnerFixture(t)
	fixture.coordinator.SetRunnerProviderLookup(func(context.Context) RunnerSelection { return RunnerSelection{Provider: "claude-cli"} })
	started, err := fixture.coordinator.Start(context.Background(), fixture.startRequest())
	if err != nil {
		t.Fatalf("start with tenant lookup: %v", err)
	}
	provider := fixture.runner.createRequest.Provider
	if provider.Name != "claude-cli" {
		t.Fatalf("tenant lookup must override provider name: %#v", provider)
	}
	if provider.APIKey != "secret" || provider.Revision != 7 {
		t.Fatalf("tenant lookup must not touch other provider fields: %#v", provider)
	}
	if started.Provider != "claude-cli" {
		t.Fatalf("execution projection must record tenant provider, got %q", started.Provider)
	}
}

func TestReviewerRunnerReconcileAdvancesEventCursor(t *testing.T) {
	fixture := newReviewerRunnerFixture(t)
	if _, err := fixture.coordinator.Start(context.Background(), fixture.startRequest()); err != nil {
		t.Fatalf("start reviewer execution: %v", err)
	}
	fixture.runner.execution.Status = runner.StatusRunning
	fixture.runner.events = []runner.Event{
		{ExecutionID: fixture.run.RunID, Seq: 1, Type: "accepted"},
		{ExecutionID: fixture.run.RunID, Seq: 2, Type: "running"},
	}

	observed, err := fixture.coordinator.Reconcile(context.Background(), fixture.run.RunID)
	if err != nil {
		t.Fatalf("reconcile reviewer execution: %v", err)
	}
	if observed.Execution.Status != model.AgentExecutionStatusRunning || observed.Execution.LastEventSeq != 2 {
		t.Fatalf("unexpected reconciled projection: %#v", observed.Execution)
	}
	if len(observed.Events) != 2 || fixture.runner.eventsAfter != 0 || fixture.submitter.calls != 0 {
		t.Fatalf("unexpected reconcile activity: result=%#v after=%d submissions=%d", observed, fixture.runner.eventsAfter, fixture.submitter.calls)
	}

	fixture.runner.events = append(fixture.runner.events, runner.Event{ExecutionID: fixture.run.RunID, Seq: 3, Type: "provider_progress"})
	if _, err := fixture.coordinator.Reconcile(context.Background(), fixture.run.RunID); err != nil {
		t.Fatalf("reconcile reviewer execution again: %v", err)
	}
	if fixture.runner.eventsAfter != 2 {
		t.Fatalf("expected event polling after seq 2, got %d", fixture.runner.eventsAfter)
	}
}

func TestReviewerRunnerReconcileNormalizesAndSubmitsSuccessfulResult(t *testing.T) {
	fixture := newReviewerRunnerFixture(t)
	if _, err := fixture.coordinator.Start(context.Background(), fixture.startRequest()); err != nil {
		t.Fatalf("start reviewer execution: %v", err)
	}
	fixture.runner.execution.Status = runner.StatusSucceeded
	fixture.runner.execution.ResultHash = "result-hash"
	fixture.runner.result = &runner.Result{
		ExecutionID:      fixture.run.RunID,
		ResultHash:       "result-hash",
		StructuredOutput: json.RawMessage(`{"task_id":"task-reviewer-runner","run_id":"run-reviewer-runner","verdict":"approved","summary":"no blocking issue","findings":[],"test_summary":"not run: review only","comment_body":"AI Review 结论：建议合并。"}`),
	}

	observed, err := fixture.coordinator.Reconcile(context.Background(), fixture.run.RunID)
	if err != nil {
		t.Fatalf("reconcile successful reviewer execution: %v", err)
	}
	if observed.Submission == nil || fixture.submitter.calls != 1 {
		t.Fatalf("expected one result submission: %#v", observed)
	}
	if fixture.submitter.request.Source != "agent_runner" || string(fixture.submitter.request.RawPayload) != string(fixture.runner.result.StructuredOutput) {
		t.Fatalf("unexpected result ingress request: %#v", fixture.submitter.request)
	}
	canonical := fixture.submitter.request.Canonical
	if canonical.TaskID != fixture.task.TaskID || canonical.RunID != fixture.run.RunID || canonical.Status != results.StatusSucceeded {
		t.Fatalf("unexpected canonical result: %#v", canonical)
	}
	if len(canonical.Writebacks) != 1 || canonical.Writebacks[0].MergeRequestIID != 21 {
		t.Fatalf("reviewer writeback semantics were not preserved: %#v", canonical.Writebacks)
	}
}

func TestReviewerRunnerReconcilePersistsTerminalFailureWithoutSubmitting(t *testing.T) {
	fixture := newReviewerRunnerFixture(t)
	if _, err := fixture.coordinator.Start(context.Background(), fixture.startRequest()); err != nil {
		t.Fatalf("start reviewer execution: %v", err)
	}
	fixture.runner.execution.Status = runner.StatusFailed
	fixture.runner.execution.ErrorCode = "provider_failed"

	observed, err := fixture.coordinator.Reconcile(context.Background(), fixture.run.RunID)
	if err != nil {
		t.Fatalf("reconcile failed reviewer execution: %v", err)
	}
	if observed.Execution.Status != model.AgentExecutionStatusFailed || observed.Execution.ErrorCode != "provider_failed" {
		t.Fatalf("unexpected failed projection: %#v", observed.Execution)
	}
	if fixture.runner.resultCalls != 0 || fixture.submitter.calls != 0 {
		t.Fatalf("terminal failure fetched/submitted result: result_calls=%d submissions=%d", fixture.runner.resultCalls, fixture.submitter.calls)
	}
}

type reviewerRunnerFixture struct {
	root        string
	task        *model.Task
	run         *model.Run
	tasks       *repository.TaskRepository
	runs        *repository.RunRepository
	preparer    *fakeReviewerWorkspacePreparer
	runner      *fakeReviewerRunnerClient
	submitter   *recordingResultSubmitter
	coordinator *ReviewerRunnerCoordinator
}

func newReviewerRunnerFixture(t *testing.T) reviewerRunnerFixture {
	t.Helper()
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.Task{}, &model.Run{}, &model.AgentExecution{}, &model.AgentExecutionEvent{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	tasks := repository.NewTaskRepository(db)
	runs := repository.NewRunRepository(db)
	executions := repository.NewAgentExecutionRepository(db)
	runID := "run-reviewer-runner"
	task := &model.Task{
		TaskID: "task-reviewer-runner", DedupeKey: "reviewer-runner", Type: "review_mr", Role: "ReviewerWorker",
		TargetRepo: "group/project", SourceRepo: "group/project", Objective: "review MR", AcceptanceCriteria: "return verdict",
		Status: model.TaskStatusRunning, CurrentRunID: &runID,
		ContextJSON: `{"project":{"path":"group/project"},"merge_request":{"iid":21,"url":"https://gitlab.example/group/project/-/merge_requests/21","review_mode":"full","source_branch":"feature/review","target_branch":"master","head_sha":"abc123"},"repos":[{"name":"project","url":"https://gitlab.example/group/project.git","branch":"feature/review","access":"readable"}]}`,
	}
	run := &model.Run{RunID: runID, TaskID: task.TaskID, WorkerRole: task.Role, Status: model.RunStatusRunning}
	if err := tasks.Create(context.Background(), task); err != nil {
		t.Fatalf("create task: %v", err)
	}
	if err := runs.Create(context.Background(), run); err != nil {
		t.Fatalf("create run: %v", err)
	}
	root := t.TempDir()
	preparer := &fakeReviewerWorkspacePreparer{root: root}
	runnerClient := &fakeReviewerRunnerClient{}
	submitter := &recordingResultSubmitter{}
	coordinator := NewReviewerRunnerCoordinator(tasks, runs, executions, preparer, runnerClient, submitter)
	coordinator.SetTaskBundlePublisher(fixtureRunnerWorkspace{root: root})
	return reviewerRunnerFixture{
		root: root, task: task, run: run, tasks: tasks, runs: runs, preparer: preparer, runner: runnerClient, submitter: submitter,
		coordinator: coordinator,
	}
}

func (f reviewerRunnerFixture) startRequest() ReviewerRunnerStartRequest {
	return ReviewerRunnerStartRequest{
		Task: f.task,
		Run:  f.run,
		Workspace: workspace.ReviewerRequest{
			WorkspaceRoot: f.root, Project: f.task.TargetRepo, RepositoryURL: "https://gitlab.example/group/project.git",
			SourceBranch: "feature/review", TargetBranch: "master", HeadSHA: "abc123", RequestedReviewMode: workspace.ReviewModeFull,
		},
		Provider: runner.ProviderConfig{Name: "fake", Revision: 7, APIKey: "secret"},
		Timeout:  45 * time.Minute,
	}
}

type fakeReviewerWorkspacePreparer struct {
	calls int
	root  string
}

func (f *fakeReviewerWorkspacePreparer) Prepare(_ context.Context, request workspace.ReviewerRequest) (*workspace.Manifest, error) {
	f.calls++
	root := filepath.Join(f.root, "runs", request.RunID)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	return &workspace.Manifest{Status: workspace.ManifestStatusReady, TaskID: request.TaskID, RunID: request.RunID, Role: "ReviewerWorker"}, nil
}

type fakeReviewerRunnerClient struct {
	createCalls   int
	createRequest runner.CreateExecutionRequest
	beforeCreate  func(runner.CreateExecutionRequest)
	createErr     error
	execution     runner.Execution
	events        []runner.Event
	eventsAfter   int64
	result        *runner.Result
	resultCalls   int
	releaseCalls  []string
}

func (f *fakeReviewerRunnerClient) Create(_ context.Context, request runner.CreateExecutionRequest) (*runner.Execution, error) {
	f.createCalls++
	f.createRequest = request
	if f.beforeCreate != nil {
		f.beforeCreate(request)
	}
	if f.createErr != nil {
		return nil, f.createErr
	}
	hash, err := runner.RequestHash(request)
	if err != nil {
		return nil, err
	}
	f.execution = runner.Execution{
		ExecutionID: request.ExecutionID, TaskID: request.TaskID, Role: request.Role,
		Provider: request.Provider.Name, Status: runner.StatusAccepted, RequestHash: hash,
	}
	copy := f.execution
	return &copy, nil
}

func (f *fakeReviewerRunnerClient) ReleaseCapacity(_ context.Context, runID string) (bool, error) {
	f.releaseCalls = append(f.releaseCalls, runID)
	return true, nil
}

func (f *fakeReviewerRunnerClient) Get(_ context.Context, _ string) (*runner.Execution, error) {
	copy := f.execution
	return &copy, nil
}

func (f *fakeReviewerRunnerClient) Events(_ context.Context, _ string, after int64) ([]runner.Event, error) {
	f.eventsAfter = after
	items := make([]runner.Event, 0, len(f.events))
	for _, event := range f.events {
		if event.Seq > after {
			items = append(items, event)
		}
	}
	return items, nil
}

func (f *fakeReviewerRunnerClient) Result(_ context.Context, _ string) (*runner.Result, error) {
	f.resultCalls++
	return f.result, nil
}

func (f *fakeReviewerRunnerClient) Cancel(context.Context, string) (*runner.Execution, error) {
	return nil, nil
}

type recordingResultSubmitter struct {
	calls    int
	request  SubmitResultRequest
	err      error
	response *SubmitResultResponse
}

func (s *recordingResultSubmitter) SubmitResult(_ context.Context, request SubmitResultRequest) (*SubmitResultResponse, error) {
	s.calls++
	s.request = request
	if s.err != nil {
		return nil, s.err
	}
	if s.response != nil {
		return s.response, nil
	}
	return &SubmitResultResponse{Submission: &model.ResultSubmission{SubmissionID: "submission-runner", Status: model.ResultSubmissionStatusSucceeded}}, nil
}

// run 钉住派发时的执行 CLI：配置热切换后恢复/重建路径按钉住值重放，
// 请求哈希与远端既有执行保持一致；钉住发生在 Start 成功路径上，幂等不覆盖。
func TestReviewerRunnerStartHonorsPinnedProviderOverLiveLookup(t *testing.T) {
	fixture := newReviewerRunnerFixture(t)
	fixture.coordinator.SetRunnerProviderLookup(func(context.Context) RunnerSelection { return RunnerSelection{Provider: "claude-cli"} })
	fixture.run.Provider = "codex-cli"

	if _, err := fixture.coordinator.Start(context.Background(), fixture.startRequest()); err != nil {
		t.Fatalf("start with pinned provider: %v", err)
	}
	if provider := fixture.runner.createRequest.Provider; provider.Name != "codex-cli" {
		t.Fatalf("pinned provider must win over the live lookup, got %#v", provider)
	}
}

func TestReviewerRunnerStartPinsDispatchedProviderOnRun(t *testing.T) {
	fixture := newReviewerRunnerFixture(t)
	fixture.coordinator.SetRunnerProviderLookup(func(context.Context) RunnerSelection { return RunnerSelection{Provider: "claude-cli"} })

	if _, err := fixture.coordinator.Start(context.Background(), fixture.startRequest()); err != nil {
		t.Fatalf("start with tenant lookup: %v", err)
	}
	persisted, err := fixture.runs.GetByRunID(context.Background(), fixture.run.RunID)
	if err != nil {
		t.Fatalf("reload run: %v", err)
	}
	if persisted.Provider != "claude-cli" {
		t.Fatalf("run must be pinned to the dispatched cli, got %q", persisted.Provider)
	}
}

// 钉住回写发生在分钟级的工作区准备之后，重建路径持有的可能是终态化
// 之前的旧对象：列级条件更新必须只碰 provider/effort/超时各自的列，
// 不得把库里已终态的状态字段回滚成旧值。
func TestPinRunnerSelectionOnRunKeepsConcurrentlyFinalizedRunIntact(t *testing.T) {
	fixture := newReviewerRunnerFixture(t)
	completed := time.Now()
	fixture.run.Status = model.RunStatusSucceeded
	fixture.run.OutputJSON = `{"verdict":"approved"}`
	fixture.run.CompletedAt = &completed
	if err := fixture.runs.Update(context.Background(), fixture.run); err != nil {
		t.Fatalf("finalize run: %v", err)
	}

	stale := &model.Run{RunID: fixture.run.RunID, TaskID: fixture.run.TaskID,
		WorkerRole: fixture.run.WorkerRole, Status: model.RunStatusRunning}
	pinRunnerSelectionOnRun(context.Background(), fixture.runs, stale, " claude-cli ", " high ", 90*time.Minute)

	persisted, err := fixture.runs.GetByRunID(context.Background(), fixture.run.RunID)
	if err != nil {
		t.Fatalf("reload run: %v", err)
	}
	if persisted.Provider != "claude-cli" {
		t.Fatalf("provider was not pinned: %q", persisted.Provider)
	}
	if persisted.Effort != "high" {
		t.Fatalf("effort was not pinned: %q", persisted.Effort)
	}
	if persisted.TaskTimeoutSeconds != 90*60 {
		t.Fatalf("task timeout was not pinned: %d", persisted.TaskTimeoutSeconds)
	}
	if persisted.Status != model.RunStatusSucceeded || persisted.OutputJSON != `{"verdict":"approved"}` || persisted.CompletedAt == nil {
		t.Fatalf("concurrent finalization was rolled back: %#v", persisted)
	}
}

// 组织段推理强度经 lookup 注入后覆盖派发请求 Provider 的 Effort；组织只设
// effort 不设 provider 时 CLI 名保持系统值（两字段独立解析，互不牵连）。
func TestReviewerRunnerStartWithTenantEffortOnlyOverridesEffort(t *testing.T) {
	fixture := newReviewerRunnerFixture(t)
	request := fixture.startRequest()
	request.Provider.Effort = "medium"
	fixture.coordinator.SetRunnerProviderLookup(func(context.Context) RunnerSelection { return RunnerSelection{Effort: "high"} })

	if _, err := fixture.coordinator.Start(context.Background(), request); err != nil {
		t.Fatalf("start with tenant effort: %v", err)
	}
	provider := fixture.runner.createRequest.Provider
	if provider.Effort != "high" {
		t.Fatalf("tenant effort must override the system effort: %#v", provider)
	}
	if provider.Name != "fake" || provider.APIKey != "secret" || provider.Revision != 7 {
		t.Fatalf("effort-only lookup must not touch other provider fields: %#v", provider)
	}
}

// 组织只设 provider 不设 effort 时，系统推理强度保持不变。
func TestReviewerRunnerStartWithTenantProviderOnlyKeepsSystemEffort(t *testing.T) {
	fixture := newReviewerRunnerFixture(t)
	request := fixture.startRequest()
	request.Provider.Effort = "medium"
	fixture.coordinator.SetRunnerProviderLookup(func(context.Context) RunnerSelection { return RunnerSelection{Provider: "claude-cli"} })

	if _, err := fixture.coordinator.Start(context.Background(), request); err != nil {
		t.Fatalf("start with tenant provider: %v", err)
	}
	if provider := fixture.runner.createRequest.Provider; provider.Name != "claude-cli" || provider.Effort != "medium" {
		t.Fatalf("provider-only lookup must keep the system effort: %#v", provider)
	}
}

// 钉住优先级：run 行已钉住推理强度时，热切换后的组织值不改变在途 run 的
// 重放身份（请求哈希覆盖推理强度，重放必须与远端既有执行对上）。
func TestReviewerRunnerStartHonorsPinnedEffortOverLiveLookup(t *testing.T) {
	fixture := newReviewerRunnerFixture(t)
	request := fixture.startRequest()
	request.Provider.Effort = "medium"
	fixture.coordinator.SetRunnerProviderLookup(func(context.Context) RunnerSelection { return RunnerSelection{Effort: "max"} })
	fixture.run.Effort = "low"

	if _, err := fixture.coordinator.Start(context.Background(), request); err != nil {
		t.Fatalf("start with pinned effort: %v", err)
	}
	if effort := fixture.runner.createRequest.Provider.Effort; effort != "low" {
		t.Fatalf("pinned effort must win over the live lookup, got %q", effort)
	}
}

// 组织段单任务超时经 lookup 注入后覆盖派发请求的超时；组织只设超时时
// CLI/推理强度保持系统值（三字段独立解析）。
func TestReviewerRunnerStartWithTenantTimeoutOnlyOverridesTimeout(t *testing.T) {
	fixture := newReviewerRunnerFixture(t)
	fixture.coordinator.SetRunnerProviderLookup(func(context.Context) RunnerSelection { return RunnerSelection{TaskTimeout: 90 * time.Minute} })

	if _, err := fixture.coordinator.Start(context.Background(), fixture.startRequest()); err != nil {
		t.Fatalf("start with tenant timeout: %v", err)
	}
	if seconds := fixture.runner.createRequest.TimeoutSeconds; seconds != 90*60 {
		t.Fatalf("tenant timeout must override the system timeout: %d", seconds)
	}
	provider := fixture.runner.createRequest.Provider
	if provider.Name != "fake" || provider.Effort != "" {
		t.Fatalf("timeout-only lookup must not touch other provider fields: %#v", provider)
	}
}

// 钉住优先级：run 行已钉住超时时，热切换后的组织值不改变在途 run 的
// 重放身份（请求哈希覆盖超时秒数）。
func TestReviewerRunnerStartHonorsPinnedTimeoutOverLiveLookup(t *testing.T) {
	fixture := newReviewerRunnerFixture(t)
	fixture.coordinator.SetRunnerProviderLookup(func(context.Context) RunnerSelection { return RunnerSelection{TaskTimeout: 4 * time.Hour} })
	fixture.run.TaskTimeoutSeconds = 45 * 60

	if _, err := fixture.coordinator.Start(context.Background(), fixture.startRequest()); err != nil {
		t.Fatalf("start with pinned timeout: %v", err)
	}
	if seconds := fixture.runner.createRequest.TimeoutSeconds; seconds != 45*60 {
		t.Fatalf("pinned timeout must win over the live lookup, got %d", seconds)
	}
}

func TestReviewerRunnerStartPinsDispatchedTimeoutOnRun(t *testing.T) {
	fixture := newReviewerRunnerFixture(t)
	fixture.coordinator.SetRunnerProviderLookup(func(context.Context) RunnerSelection { return RunnerSelection{TaskTimeout: 2 * time.Hour} })

	if _, err := fixture.coordinator.Start(context.Background(), fixture.startRequest()); err != nil {
		t.Fatalf("start with tenant timeout: %v", err)
	}
	persisted, err := fixture.runs.GetByRunID(context.Background(), fixture.run.RunID)
	if err != nil {
		t.Fatalf("reload run: %v", err)
	}
	if persisted.TaskTimeoutSeconds != 2*60*60 {
		t.Fatalf("run must be pinned to the dispatched timeout, got %d", persisted.TaskTimeoutSeconds)
	}
}

func TestReviewerRunnerStartPinsDispatchedEffortOnRun(t *testing.T) {
	fixture := newReviewerRunnerFixture(t)
	request := fixture.startRequest()
	request.Provider.Effort = "medium"
	fixture.coordinator.SetRunnerProviderLookup(func(context.Context) RunnerSelection { return RunnerSelection{Effort: "xhigh"} })

	if _, err := fixture.coordinator.Start(context.Background(), request); err != nil {
		t.Fatalf("start with tenant effort: %v", err)
	}
	persisted, err := fixture.runs.GetByRunID(context.Background(), fixture.run.RunID)
	if err != nil {
		t.Fatalf("reload run: %v", err)
	}
	if persisted.Effort != "xhigh" {
		t.Fatalf("run must be pinned to the dispatched effort, got %q", persisted.Effort)
	}
}
