package orchestrator

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sdlc-coordinator/internal/agent"
	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/results"
	"sdlc-coordinator/internal/workspace"
)

type controlledMergePreparer struct {
	manifest *workspace.Manifest
	request  workspace.DeveloperRequest
	calls    int
}

func (p *controlledMergePreparer) Prepare(_ context.Context, request workspace.DeveloperRequest) (*workspace.Manifest, error) {
	p.calls++
	p.request = request
	copy := *p.manifest
	copy.Status = workspace.ManifestStatusReady
	copy.TaskID = request.TaskID
	copy.RunID = request.RunID
	copy.Role = "DeveloperWorker"
	copy.TaskType = request.TaskType
	copy.Repository.InitialHeadSHA = "baseline-sha"
	copy.Repository.TargetSHA = "baseline-sha"
	return &copy, nil
}

type recordingDeveloperBundlePublisher struct {
	root  string
	calls int
	files map[string][]byte
}

func (p *recordingDeveloperBundlePublisher) PublishTaskBundle(_ context.Context, _, runID string, files map[string][]byte) (string, error) {
	p.calls++
	p.files = make(map[string][]byte, len(files))
	for name, content := range files {
		p.files[name] = append([]byte(nil), content...)
	}
	root := filepath.Join(p.root, "runs", runID)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	return root, nil
}

type recordingDeliveryRight struct {
	acquired []string
	released []string
	deny     bool
}

func (r *recordingDeliveryRight) Acquire(_ context.Context, scope, owner, operationID string, _ time.Duration) (model.WorkItemLease, bool, error) {
	r.acquired = append(r.acquired, scope)
	if r.deny {
		return model.WorkItemLease{}, false, nil
	}
	return model.WorkItemLease{Scope: scope, Owner: owner, OperationID: operationID, Generation: 1}, true, nil
}

func (r *recordingDeliveryRight) Verify(context.Context, string, string, uint64) (bool, error) {
	return true, nil
}

func (r *recordingDeliveryRight) Release(_ context.Context, scope, _ string, _ uint64) (bool, error) {
	r.released = append(r.released, scope)
	return true, nil
}

func newControlledMergeRunnerFixture(t *testing.T, mergeState string, conflictFiles []string) (developerRunnerFixture, *controlledMergePreparer, string) {
	t.Helper()
	fixture := newDeveloperRunnerFixture(t, model.TaskTypeReworkMergeRequest)
	fixture.task.DeliveryBranch = "feature/existing"
	fixture.task.ContextJSON = `{"project":{"path":"group/project"},"merge_request":{"iid":9,"url":"https://gitlab.example/group/project/-/merge_requests/9","source_branch":"feature/existing","target_branch":"master","expected_head_sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"rework_request":{"context":"resolve conflicts","sync_target_branch":true},"repos":[{"name":"project","url":"https://gitlab.example/group/project.git","branch":"master","access":"writable"}]}`
	if err := fixture.tasks.Update(context.Background(), fixture.task); err != nil {
		t.Fatal(err)
	}
	target := strings.Repeat("b", 40)
	preparer := &controlledMergePreparer{manifest: &workspace.Manifest{
		Repository: workspace.RepositoryManifest{
			SourceBranch:   "feature/existing",
			TargetBranch:   "master",
			MergeTargetSHA: target,
			MergeState:     mergeState,
			ConflictFiles:  append([]string(nil), conflictFiles...),
		},
	}}
	fixture.coordinator.preparer = preparer
	return fixture, preparer, target
}

func TestDeveloperRunnerStartUpToDateCompletesWithoutAgentOrDelivery(t *testing.T) {
	fixture, preparer, target := newControlledMergeRunnerFixture(t, workspace.MergeStateUpToDate, nil)
	bundleSink := &recordingDeveloperBundlePublisher{root: fixture.root}
	fixture.coordinator.SetTaskBundlePublisher(bundleSink)

	if _, err := fixture.coordinator.Start(context.Background(), fixture.startRequest()); err != nil {
		t.Fatalf("start up_to_date merge: %v", err)
	}
	if preparer.calls != 1 || !preparer.request.SyncTargetBranch {
		t.Fatalf("prepare must receive sync_target_branch=true: calls=%d request=%#v", preparer.calls, preparer.request)
	}
	if fixture.finalizer.commits != 0 || fixture.finalizer.pushes != 0 {
		t.Fatalf("up_to_date must not commit or push: commits=%d pushes=%d", fixture.finalizer.commits, fixture.finalizer.pushes)
	}
	if fixture.runner.createCalls != 0 || bundleSink.calls != 0 {
		t.Fatalf("up_to_date must not start AI or publish a task bundle: create=%d bundle=%d", fixture.runner.createCalls, bundleSink.calls)
	}
	if fixture.checkpoints.record == nil || fixture.checkpoints.record.MergeTargetSHA != target {
		t.Fatalf("checkpoint must pin merge target sha: %#v", fixture.checkpoints.record)
	}
	storedTask, err := fixture.tasks.GetByTaskID(context.Background(), fixture.task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if storedTask.Status != model.TaskStatusWaitingMerge {
		t.Fatalf("up_to_date must move task to waiting_merge, got %s", storedTask.Status)
	}
	storedRun, err := fixture.runs.GetByRunID(context.Background(), fixture.run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if storedRun.Status != model.RunStatusSucceeded {
		t.Fatalf("up_to_date must mark run succeeded, got %s", storedRun.Status)
	}
	if !strings.Contains(storedRun.OutputJSON, "target branch is already merged into source branch") {
		t.Fatalf("up_to_date run evidence must record the reason: %s", storedRun.OutputJSON)
	}
	if fixture.submitter.calls != 0 {
		t.Fatalf("up_to_date must not submit an AI result, calls=%d", fixture.submitter.calls)
	}
}

func TestDeveloperRunnerStartCleanMergeCommitsAndPushesWithoutAgent(t *testing.T) {
	fixture, preparer, target := newControlledMergeRunnerFixture(t, workspace.MergeStateClean, nil)
	bundleSink := &recordingDeveloperBundlePublisher{root: fixture.root}
	fixture.coordinator.SetTaskBundlePublisher(bundleSink)
	fixture.finalizer.commit = &workspace.DeveloperCommitResult{CommitSHA: "merge-commit-1"}
	fixture.finalizer.delivery = &workspace.DeveloperDelivery{CommitSHA: "merge-commit-1", ChangedFiles: []string{"README.md"}, DiffSummary: "1 file changed"}
	leases := &recordingDeliveryRight{}
	fixture.coordinator.SetDeliveryExecutionRight(leases)
	startRequest := fixture.startRequest()
	startRequest.Workspace.GitAuthorName = "Repo Author"
	startRequest.Workspace.GitAuthorEmail = "repo-author@example.com"

	if _, err := fixture.coordinator.Start(context.Background(), startRequest); err != nil {
		t.Fatalf("start clean merge: %v", err)
	}
	if preparer.calls != 1 || !preparer.request.SyncTargetBranch {
		t.Fatalf("prepare must receive sync_target_branch=true: calls=%d request=%#v", preparer.calls, preparer.request)
	}
	if len(leases.acquired) != 1 || leases.acquired[0] != "developer-delivery:"+fixture.run.RunID {
		t.Fatalf("clean merge must acquire the run delivery right: %#v", leases.acquired)
	}
	if len(leases.released) != 1 {
		t.Fatalf("clean merge must release the delivery right: %#v", leases.released)
	}
	if fixture.runner.createCalls != 0 || bundleSink.calls != 0 {
		t.Fatalf("clean merge must not start AI or publish a task bundle: create=%d bundle=%d", fixture.runner.createCalls, bundleSink.calls)
	}
	if fixture.finalizer.commits != 1 || fixture.finalizer.pushes != 1 {
		t.Fatalf("clean merge must commit and push once: commits=%d pushes=%d", fixture.finalizer.commits, fixture.finalizer.pushes)
	}
	commitRequest := fixture.finalizer.commitRequest
	if commitRequest.CommitMessage != "chore: merge master into feature/existing" ||
		commitRequest.MergeTargetSHA != target ||
		commitRequest.BaselineSHA != "baseline-sha" ||
		commitRequest.GitAuthorName != "Repo Author" ||
		commitRequest.GitAuthorEmail != "repo-author@example.com" {
		t.Fatalf("unexpected clean merge commit request: %#v", commitRequest)
	}
	pushRequest := fixture.finalizer.pushRequest
	if pushRequest.CommitSHA != "merge-commit-1" || pushRequest.MergeTargetSHA != target || pushRequest.BaselineSHA != "baseline-sha" {
		t.Fatalf("unexpected clean merge push request: %#v", pushRequest)
	}
	if fixture.checkpoints.record == nil || fixture.checkpoints.record.MergeTargetSHA != target || fixture.checkpoints.record.CommitSHA != "merge-commit-1" {
		t.Fatalf("checkpoint must record merge target and committed sha: %#v", fixture.checkpoints.record)
	}
	if len(fixture.checkpoints.commits) != 1 || fixture.checkpoints.commits[0] != "merge-commit-1" {
		t.Fatalf("checkpoint RecordCommit must run after commitAdmitted: %#v", fixture.checkpoints.commits)
	}
	storedTask, err := fixture.tasks.GetByTaskID(context.Background(), fixture.task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if storedTask.Status != model.TaskStatusWaitingMerge || storedTask.LastError != "" {
		t.Fatalf("clean merge must move task to waiting_merge cleanly: %#v", storedTask)
	}
	storedRun, err := fixture.runs.GetByRunID(context.Background(), fixture.run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if storedRun.Status != model.RunStatusSucceeded || storedRun.ErrorMessage != "" {
		t.Fatalf("clean merge must mark run succeeded: %#v", storedRun)
	}
	var evidence results.CanonicalResult
	if err := json.Unmarshal([]byte(storedRun.OutputJSON), &evidence); err != nil {
		t.Fatalf("decode clean merge run evidence: %v (raw=%q)", err, storedRun.OutputJSON)
	}
	if evidence.Artifacts["commit_sha"] != "merge-commit-1" || evidence.Artifacts["diff"] != "1 file changed" {
		t.Fatalf("clean merge evidence missing delivery artifacts: %#v", evidence.Artifacts)
	}
	if fixture.submitter.calls != 0 {
		t.Fatalf("clean merge must not submit an AI result, calls=%d", fixture.submitter.calls)
	}
}

func TestDeveloperRunnerStartCleanMergeFailsWhenDeliveryRightIsBusy(t *testing.T) {
	fixture, _, _ := newControlledMergeRunnerFixture(t, workspace.MergeStateClean, nil)
	fixture.coordinator.SetDeliveryExecutionRight(&recordingDeliveryRight{deny: true})

	if _, err := fixture.coordinator.Start(context.Background(), fixture.startRequest()); err == nil || !strings.Contains(err.Error(), "another coordinator instance") {
		t.Fatalf("clean merge must fail when another instance owns the delivery right, got %v", err)
	}
	if fixture.finalizer.commits != 0 || fixture.finalizer.pushes != 0 {
		t.Fatalf("losing the delivery right must not touch git: commits=%d pushes=%d", fixture.finalizer.commits, fixture.finalizer.pushes)
	}
	storedTask, err := fixture.tasks.GetByTaskID(context.Background(), fixture.task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if storedTask.Status != model.TaskStatusRunning {
		t.Fatalf("failed clean merge must leave the task running, got %s", storedTask.Status)
	}
}

func TestDeveloperRunnerStartConflictedMergeStartsAgentWithMergeContext(t *testing.T) {
	fixture, preparer, target := newControlledMergeRunnerFixture(t, workspace.MergeStateConflicted, []string{"README.md", "cmd/main.go"})
	bundleSink := &recordingDeveloperBundlePublisher{root: fixture.root}
	fixture.coordinator.SetTaskBundlePublisher(bundleSink)

	if _, err := fixture.coordinator.Start(context.Background(), fixture.startRequest()); err != nil {
		t.Fatalf("start conflicted merge: %v", err)
	}
	if preparer.calls != 1 || !preparer.request.SyncTargetBranch {
		t.Fatalf("prepare must receive sync_target_branch=true: calls=%d request=%#v", preparer.calls, preparer.request)
	}
	if fixture.runner.createCalls != 1 {
		t.Fatalf("conflicted merge must start the developer agent: create=%d", fixture.runner.createCalls)
	}
	if fixture.finalizer.commits != 0 || fixture.finalizer.pushes != 0 {
		t.Fatalf("conflicted merge must leave commit/push to the agent result path: commits=%d pushes=%d", fixture.finalizer.commits, fixture.finalizer.pushes)
	}
	if fixture.checkpoints.record == nil || fixture.checkpoints.record.MergeTargetSHA != target ||
		len(fixture.checkpoints.record.ConflictFiles) != 2 ||
		fixture.checkpoints.record.ConflictFiles[0] != "README.md" ||
		fixture.checkpoints.record.ConflictFiles[1] != "cmd/main.go" {
		t.Fatalf("checkpoint must pin merge target sha and conflict files: %#v", fixture.checkpoints.record)
	}
	if bundleSink.calls != 1 || len(bundleSink.files) == 0 {
		t.Fatalf("conflicted merge must publish a task bundle: calls=%d files=%d", bundleSink.calls, len(bundleSink.files))
	}
	var taskPackage agent.TaskPackage
	if err := json.Unmarshal(bundleSink.files[agent.TaskContextFileName], &taskPackage); err != nil {
		t.Fatalf("decode delivered task context: %v", err)
	}
	reworkRequest, _ := taskPackage.Context["rework_request"].(map[string]any)
	if reworkRequest == nil {
		t.Fatalf("delivered task context is missing rework_request: %#v", taskPackage.Context)
	}
	if syncValue, _ := reworkRequest["sync_target_branch"].(bool); !syncValue {
		t.Fatalf("delivered task context must carry sync_target_branch=true: %#v", reworkRequest)
	}
	if reworkRequest["merge_target_sha"] != target {
		t.Fatalf("delivered task context must carry merge_target_sha=%s: %#v", target, reworkRequest)
	}
	if files, ok := reworkRequest["conflict_files"].([]any); !ok || len(files) != 2 || files[0] != "README.md" || files[1] != "cmd/main.go" {
		t.Fatalf("delivered task context must carry conflict_files: %#v", reworkRequest["conflict_files"])
	}
	prompt := string(bundleSink.files[agent.PromptFileName])
	for _, required := range []string{
		"git merge --no-commit --no-ff origin/master",
		"git pull",
		"git rebase",
		"README.md",
		"cmd/main.go",
		"merge_target_sha",
		target,
		"<<<<<<<",
		"rework_ready",
		"insufficient_context",
		"fix_failed",
		"blocker_reason",
	} {
		if !strings.Contains(prompt, required) {
			t.Fatalf("conflicted merge prompt missing %q:\n%s", required, prompt)
		}
	}
	if fixture.submitter.calls != 0 {
		t.Fatalf("conflicted merge start must not submit a result, calls=%d", fixture.submitter.calls)
	}
}

func TestDispatchDeveloperControlledMergeReturnsCompletedSnapshotWithoutAgentProjection(t *testing.T) {
	ctx := context.Background()
	fixture, _, _ := newControlledMergeRunnerFixture(t, workspace.MergeStateUpToDate, nil)
	fixture.task.Status = model.TaskStatusPending
	fixture.task.CurrentRunID = nil
	fixture.task.LeaseUntil = nil
	if err := fixture.tasks.Update(ctx, fixture.task); err != nil {
		t.Fatalf("reset task for dispatch: %v", err)
	}
	orch := New(fixture.tasks, fixture.runs, WithDeveloperRunner(fixture.coordinator, ReviewerRunnerSettings{ResolveRepository: stubRunnerRepository()}))

	result, err := orch.DispatchDeveloperTask(ctx, fixture.task.TaskID)
	if err != nil {
		t.Fatalf("dispatch controlled merge: %v", err)
	}
	if result.Task.Status != model.TaskStatusWaitingMerge {
		t.Fatalf("dispatch must return completed task snapshot, got %s", result.Task.Status)
	}
	if result.Run.Status != model.RunStatusSucceeded {
		t.Fatalf("dispatch must return completed run snapshot, got %s", result.Run.Status)
	}
	storedRun, err := fixture.runs.GetByRunID(ctx, result.Run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if storedRun.ExternalSystem != "" {
		t.Fatalf("controlled merge run must not carry agent runner projection: %#v", storedRun)
	}
}

func TestNormalizeDeveloperWorkspaceRequestReadsSyncTargetBranch(t *testing.T) {
	task := &model.Task{
		TaskID: "task-sync-flag", Type: model.TaskTypeReworkMergeRequest,
		ContextJSON: `{"merge_request":{"source_branch":"feature/x","target_branch":"master","expected_head_sha":"abc"},"rework_request":{"sync_target_branch":true}}`,
	}
	run := &model.Run{RunID: "run-sync-flag", TaskID: task.TaskID}
	request, err := normalizeDeveloperWorkspaceRequest(DeveloperRunnerStartRequest{Task: task, Run: run})
	if err != nil {
		t.Fatalf("normalize developer workspace request: %v", err)
	}
	if !request.SyncTargetBranch {
		t.Fatalf("normalize must read rework_request.sync_target_branch: %#v", request)
	}
	if request.SourceBranch != "feature/x" || request.TargetBranch != "master" || request.ExpectedHeadSHA != "abc" {
		t.Fatalf("normalize must keep merge request branch fields: %#v", request)
	}
}

func TestResultChannelPassesCheckpointMergeTargetSHAToCommitAndPush(t *testing.T) {
	f := newResultChannelFixture("DeveloperWorker")
	f.task.Type = model.TaskTypeReworkMergeRequest
	f.task.ContextJSON = `{"project":{"path":"group/project"},"merge_request":{"iid":42,"source_branch":"feature/existing","target_branch":"master","expected_head_sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"repos":[{"name":"project","url":"https://gitlab.example/group/project.git","branch":"master","access":"writable"}]}`
	f.checkpoints.record.TaskType = f.task.Type
	f.checkpoints.record.MergeTargetSHA = strings.Repeat("c", 40)
	f.checkpoints.record.ConflictFiles = []string{"README.md"}
	payload := []byte(`{"task_id":"task-channel","run_id":"run-channel","outcome":"rework_ready","summary":"resolved conflicts","tests":[{"command":"go test ./...","passed":true,"summary":"green"}],"commit_message":"fix: resolve merge conflicts"}`)

	outcome, err := f.core.SubmitAgentResult(context.Background(), f.task, f.run, results.SubmitDeveloperResultTool, payload)
	if err != nil {
		t.Fatalf("submit sync rework result: %v", err)
	}
	if outcome.Decision != ChannelAccepted {
		t.Fatalf("unexpected outcome: %#v", outcome)
	}
	if f.finalizer.commitRequest.MergeTargetSHA != f.checkpoints.record.MergeTargetSHA {
		t.Fatalf("commit must carry checkpoint merge target sha: %#v", f.finalizer.commitRequest)
	}
	if len(f.finalizer.commitRequest.ConflictFiles) != 1 || f.finalizer.commitRequest.ConflictFiles[0] != "README.md" {
		t.Fatalf("commit must carry checkpoint conflict files: %#v", f.finalizer.commitRequest)
	}
	if f.finalizer.pushRequest.MergeTargetSHA != f.checkpoints.record.MergeTargetSHA {
		t.Fatalf("push must carry checkpoint merge target sha: %#v", f.finalizer.pushRequest)
	}
	if len(f.finalizer.pushRequest.ConflictFiles) != 1 || f.finalizer.pushRequest.ConflictFiles[0] != "README.md" {
		t.Fatalf("push must carry checkpoint conflict files: %#v", f.finalizer.pushRequest)
	}

	// 检查点已有提交时走恢复路径：推送仍须携带 merge target sha。
	f = newResultChannelFixture("DeveloperWorker")
	f.task.Type = model.TaskTypeReworkMergeRequest
	f.task.ContextJSON = `{"project":{"path":"group/project"},"merge_request":{"iid":42,"source_branch":"feature/existing","target_branch":"master","expected_head_sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"repos":[{"name":"project","url":"https://gitlab.example/group/project.git","branch":"master","access":"writable"}]}`
	f.checkpoints.record.TaskType = f.task.Type
	f.checkpoints.record.CommitSHA = "recorded-merge-commit"
	f.checkpoints.record.MergeTargetSHA = strings.Repeat("d", 40)
	outcome, err = f.core.SubmitAgentResult(context.Background(), f.task, f.run, results.SubmitDeveloperResultTool, payload)
	if err != nil {
		t.Fatalf("submit sync rework recovery: %v", err)
	}
	if outcome.Decision != ChannelAccepted {
		t.Fatalf("unexpected recovery outcome: %#v", outcome)
	}
	if f.finalizer.commits != 0 || f.finalizer.pushes != 1 {
		t.Fatalf("recovery must push only: commits=%d pushes=%d", f.finalizer.commits, f.finalizer.pushes)
	}
	if f.finalizer.pushRequest.MergeTargetSHA != f.checkpoints.record.MergeTargetSHA {
		t.Fatalf("recovery push must carry checkpoint merge target sha: %#v", f.finalizer.pushRequest)
	}
}
