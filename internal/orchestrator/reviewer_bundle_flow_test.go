package orchestrator

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"sdlc-coordinator/internal/agent"
	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/reviewtemplate/skillfile"
	"sdlc-coordinator/internal/runner"
	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/store/repository"
	"sdlc-coordinator/internal/workers"
	"sdlc-coordinator/internal/workspace"

	"gorm.io/gorm"
)

type recordingBundleSink struct {
	calls int
	files []map[string][]byte
	err   error
}

func (s *recordingBundleSink) PublishTaskBundle(_ context.Context, _, runID string, files map[string][]byte) (string, error) {
	s.calls++
	copied := make(map[string][]byte, len(files))
	for name, content := range files {
		copied[name] = append([]byte(nil), content...)
	}
	s.files = append(s.files, copied)
	if s.err != nil {
		return "", s.err
	}
	return "/workspace/" + runID, nil
}

type fakeReviewBundlePlanner struct {
	calls  int
	mutate func(agent.TaskBundle) (agent.TaskBundle, model.ReviewBundleDecision, error)
}

func (f *fakeReviewBundlePlanner) PlanReviewBundle(_ context.Context, _ *model.Task, _ *model.Run, base agent.TaskBundle) (agent.TaskBundle, model.ReviewBundleDecision, error) {
	f.calls++
	if f.mutate == nil {
		return base, model.ReviewBundleDecision{Mode: model.ReviewTemplateModeGeneric}, nil
	}
	return f.mutate(base)
}

func (f *fakeReviewBundlePlanner) PreflightReviewBundle(context.Context, *model.Task) error {
	return nil
}

type reviewBundleFixture struct {
	db          *gorm.DB
	task        *model.Task
	run         *model.Run
	runs        *repository.RunRepository
	preparer    *fakeReviewerWorkspacePreparer
	runner      *fakeReviewerRunnerClient
	sink        *recordingBundleSink
	planner     *fakeReviewBundlePlanner
	coordinator *ReviewerRunnerCoordinator
}

func newReviewBundleFixture(t *testing.T, mode string) *reviewBundleFixture {
	t.Helper()
	db, err := store.Open("file:" + strings.NewReplacer("/", "_", " ", "_").Replace(t.Name()) + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.Task{}, &model.Run{}, &model.AgentExecution{}, &model.AgentExecutionEvent{}, &model.RunReviewSkill{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	tasks := repository.NewTaskRepository(db)
	runs := repository.NewRunRepository(db)
	executions := repository.NewAgentExecutionRepository(db)
	runID := "run-bundle-flow"
	task := &model.Task{
		TaskID: "task-bundle-flow", DedupeKey: "github:mr-review:group/project:21:headsha",
		Type: "review_mr", Role: "ReviewerWorker", TargetRepo: "group/project", SourceRepo: "group/project",
		Objective: "review MR", AcceptanceCriteria: "return verdict",
		Status: model.TaskStatusRunning, CurrentRunID: &runID,
		ContextJSON: `{"merge_request":{"iid":21,"review_mode":"full","source_branch":"feature/review","target_branch":"main","head_sha":"headsha"},"repos":[{"name":"project","url":"https://github.example/group/project.git","branch":"feature/review","access":"readable"}]}`,
	}
	run := &model.Run{RunID: runID, TaskID: task.TaskID, WorkerRole: task.Role, Status: model.RunStatusRunning, ReviewTemplateMode: mode}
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
	sink := &recordingBundleSink{}
	coordinator.SetTaskBundlePublisher(sink)
	planner := &fakeReviewBundlePlanner{}
	coordinator.SetReviewBundlePlanner(planner)
	return &reviewBundleFixture{
		db: db, task: task, run: run, runs: runs, preparer: preparer, runner: runnerClient,
		sink: sink, planner: planner, coordinator: coordinator,
	}
}

func (f *reviewBundleFixture) startRequest() ReviewerRunnerStartRequest {
	return ReviewerRunnerStartRequest{
		Task: f.task,
		Run:  f.run,
		Workspace: workspace.ReviewerRequest{
			Project: f.task.TargetRepo, RepositoryURL: "https://github.example/group/project.git",
			SourceBranch: "feature/review", TargetBranch: "main", HeadSHA: "headsha", RequestedReviewMode: workspace.ReviewModeFull,
		},
		Provider: runner.ProviderConfig{Name: "fake", Revision: 7},
		Timeout:  45 * time.Minute,
	}
}

func appliedMutation(marker string) func(agent.TaskBundle) (agent.TaskBundle, model.ReviewBundleDecision, error) {
	return func(base agent.TaskBundle) (agent.TaskBundle, model.ReviewBundleDecision, error) {
		pointer, files, err := agent.RenderSkill(agent.SkillBundle{
			Name: "Go 代码审查", Slug: "go-code-review", Version: 1,
			Files: []skillfile.File{{Path: "SKILL.md", Content: "# Review " + marker + "\n"}},
		})
		if err != nil {
			return base, model.ReviewBundleDecision{}, err
		}
		base.Prompt = strings.Replace(base.Prompt, "\n结果提交方式", pointer+"\n结果提交方式", 1)
		base.ExtraFiles = files
		return base, model.ReviewBundleDecision{
			Mode: model.ReviewTemplateModeApplied, TemplateID: "rtpl_1", TemplateName: "Go 代码审查",
			TemplateRevision: 1, TemplateHash: "hash-" + marker,
		}, nil
	}
}

func TestRunSnapshotSurvivesRenameAndBuiltinUpgrade(t *testing.T) {
	fixture := newReviewBundleFixture(t, model.ReviewTemplateModePending)
	ctx := context.Background()
	fixture.planner.mutate = appliedMutation("v1")
	if _, err := fixture.coordinator.Start(ctx, fixture.startRequest()); err != nil {
		t.Fatalf("start: %v", err)
	}
	if fixture.planner.calls != 1 || fixture.sink.calls != 1 {
		t.Fatalf("initial calls: planner=%d sink=%d", fixture.planner.calls, fixture.sink.calls)
	}
	run, err := fixture.runs.GetByRunID(ctx, fixture.run.RunID)
	if err != nil {
		t.Fatalf("load run: %v", err)
	}
	if run.ReviewTemplateMode != model.ReviewTemplateModeApplied || run.ReviewTemplateName != "Go 代码审查" || run.ReviewTemplateRevision != 1 {
		t.Fatalf("run projection = %+v", run)
	}
	first := fixture.sink.files[0]
	if !strings.Contains(string(first["prompt.md"]), "审查方法模板") {
		t.Fatalf("first prompt misses the template pointer: %s", first["prompt.md"])
	}
	if !strings.Contains(string(first["review-skills/go-code-review/SKILL.md"]), "v1") {
		t.Fatalf("first skill = %s", first["review-skills/go-code-review/SKILL.md"])
	}

	if err := fixture.db.Exec("DELETE FROM agent_executions").Error; err != nil {
		t.Fatalf("drop execution projection: %v", err)
	}
	fixture.planner.mutate = appliedMutation("v2")
	if _, err := fixture.coordinator.Start(ctx, fixture.startRequest()); err != nil {
		t.Fatalf("replay: %v", err)
	}
	if fixture.planner.calls != 1 {
		t.Fatalf("replay re-planned the template: calls=%d", fixture.planner.calls)
	}
	if fixture.sink.calls != 2 {
		t.Fatalf("replay published %d times, want 2", fixture.sink.calls)
	}
	if !reflect.DeepEqual(first, fixture.sink.files[1]) {
		t.Fatalf("replay changed the delivered bytes:\nfirst=%v\nsecond=%v", first, fixture.sink.files[1])
	}
}

func TestRunPinsReviewTemplateFallback(t *testing.T) {
	fixture := newReviewBundleFixture(t, model.ReviewTemplateModePending)
	ctx := context.Background()
	fixture.planner.mutate = func(base agent.TaskBundle) (agent.TaskBundle, model.ReviewBundleDecision, error) {
		return base, model.ReviewBundleDecision{
			Mode: model.ReviewTemplateModeFallback, TemplateID: "rtpl_1", TemplateName: "Go 代码审查",
			TemplateRevision: 2, FallbackReason: "模板已归档",
		}, nil
	}
	if _, err := fixture.coordinator.Start(ctx, fixture.startRequest()); err != nil {
		t.Fatalf("start: %v", err)
	}
	run, err := fixture.runs.GetByRunID(ctx, fixture.run.RunID)
	if err != nil {
		t.Fatalf("load run: %v", err)
	}
	if run.ReviewTemplateMode != model.ReviewTemplateModeFallback || run.ReviewTemplateFallbackReason != "模板已归档" ||
		run.ReviewTemplateID != "rtpl_1" || run.ReviewTemplateName != "Go 代码审查" || run.ReviewTemplateRevision != 2 {
		t.Fatalf("fallback projection = %+v", run)
	}
	loaded, err := fixture.runs.LoadReviewerBundle(ctx, fixture.run.RunID)
	if err != nil {
		t.Fatalf("load snapshot: %v", err)
	}
	if loaded.Files["prompt.md"] == "" {
		t.Fatal("fallback snapshot is empty")
	}

	base, err := workers.BuildReviewerRunnerTaskBundle(fixture.task, fixture.run)
	if err != nil {
		t.Fatalf("build base bundle: %v", err)
	}
	generic, err := agent.RenderTaskBundle(base)
	if err != nil {
		t.Fatalf("render base bundle: %v", err)
	}
	if !bytes.Equal(fixture.sink.files[0]["prompt.md"], generic[agent.PromptFileName]) {
		t.Fatal("fallback prompt differs from the generic reviewer prompt")
	}
	if bytes.Contains(fixture.sink.files[0]["prompt.md"], []byte("审查方法模板")) {
		t.Fatal("fallback prompt carries a template pointer")
	}
}

func TestReviewerBundlePlanningFailureBlocksDelivery(t *testing.T) {
	fixture := newReviewBundleFixture(t, model.ReviewTemplateModePending)
	ctx := context.Background()
	fixture.planner.mutate = func(base agent.TaskBundle) (agent.TaskBundle, model.ReviewBundleDecision, error) {
		return base, model.ReviewBundleDecision{}, errors.New("tenant db down")
	}
	if _, err := fixture.coordinator.Start(ctx, fixture.startRequest()); err == nil {
		t.Fatal("expected planning failure to block dispatch")
	}
	if fixture.sink.calls != 0 {
		t.Fatalf("delivered %d bundles after a planning failure", fixture.sink.calls)
	}
	run, err := fixture.runs.GetByRunID(ctx, fixture.run.RunID)
	if err != nil {
		t.Fatalf("load run: %v", err)
	}
	if run.ReviewTemplateMode != model.ReviewTemplateModePending {
		t.Fatalf("mode = %q, want pending", run.ReviewTemplateMode)
	}
	var executions int64
	if err := fixture.db.Model(&model.AgentExecution{}).Count(&executions).Error; err != nil {
		t.Fatalf("count executions: %v", err)
	}
	if executions != 0 {
		t.Fatalf("created %d executions after a planning failure", executions)
	}
}

func TestReviewerBundlePinFailureBlocksDelivery(t *testing.T) {
	fixture := newReviewBundleFixture(t, model.ReviewTemplateModePending)
	ctx := context.Background()
	fixture.planner.mutate = appliedMutation("v1")
	if err := fixture.db.Model(&model.Run{}).Where("run_id = ?", fixture.run.RunID).Update("status", model.RunStatusSucceeded).Error; err != nil {
		t.Fatalf("mark run terminal: %v", err)
	}
	if _, err := fixture.coordinator.Start(ctx, fixture.startRequest()); err == nil {
		t.Fatal("expected pin failure to block dispatch")
	}
	if fixture.sink.calls != 0 {
		t.Fatalf("delivered %d bundles after a pin failure", fixture.sink.calls)
	}
}

func TestLegacyReviewerRunDoesNotBindTemplate(t *testing.T) {
	fixture := newReviewBundleFixture(t, "")
	ctx := context.Background()
	fixture.planner.mutate = appliedMutation("v1")
	if _, err := fixture.coordinator.Start(ctx, fixture.startRequest()); err != nil {
		t.Fatalf("start legacy run: %v", err)
	}
	if fixture.planner.calls != 0 {
		t.Fatalf("legacy run consulted the planner %d times", fixture.planner.calls)
	}
	run, err := fixture.runs.GetByRunID(ctx, fixture.run.RunID)
	if err != nil {
		t.Fatalf("load run: %v", err)
	}
	if run.ReviewTemplateMode != "" {
		t.Fatalf("legacy mode = %q, want empty", run.ReviewTemplateMode)
	}
	if bytes.Contains(fixture.sink.files[0]["prompt.md"], []byte("审查方法模板")) {
		t.Fatal("legacy prompt carries a template pointer")
	}
	var snapshots int64
	if err := fixture.db.Model(&model.RunReviewSkill{}).Where("run_id = ?", fixture.run.RunID).Count(&snapshots).Error; err != nil {
		t.Fatalf("count snapshots: %v", err)
	}
	if snapshots != 0 {
		t.Fatalf("legacy run stored %d snapshots", snapshots)
	}
}

func TestReviewerBundleGenericPinSkipsSnapshot(t *testing.T) {
	fixture := newReviewBundleFixture(t, model.ReviewTemplateModePending)
	ctx := context.Background()
	if _, err := fixture.coordinator.Start(ctx, fixture.startRequest()); err != nil {
		t.Fatalf("start: %v", err)
	}
	run, err := fixture.runs.GetByRunID(ctx, fixture.run.RunID)
	if err != nil {
		t.Fatalf("load run: %v", err)
	}
	if run.ReviewTemplateMode != model.ReviewTemplateModeGeneric {
		t.Fatalf("mode = %q, want generic", run.ReviewTemplateMode)
	}
	var snapshots int64
	if err := fixture.db.Model(&model.RunReviewSkill{}).Where("run_id = ?", fixture.run.RunID).Count(&snapshots).Error; err != nil {
		t.Fatalf("count snapshots: %v", err)
	}
	if snapshots != 0 {
		t.Fatalf("generic run stored %d snapshots", snapshots)
	}
}

func TestRunStartMarksReviewerRunPending(t *testing.T) {
	db, err := store.Open("file:" + strings.NewReplacer("/", "_", " ", "_").Replace(t.Name()) + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.Task{}, &model.Run{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	tasks := repository.NewTaskRepository(db)
	runs := repository.NewRunRepository(db)
	orchestrator := New(tasks, runs)
	ctx := context.Background()

	reviewerTask := &model.Task{TaskID: "task-reviewer", DedupeKey: "reviewer", Type: "review_mr", Role: "ReviewerWorker", Status: model.TaskStatusPending}
	if err := tasks.Create(ctx, reviewerTask); err != nil {
		t.Fatalf("create reviewer task: %v", err)
	}
	started, _, err := orchestrator.StartRun(ctx, reviewerTask.TaskID, &model.Run{WorkerRole: "ReviewerWorker"})
	if err != nil {
		t.Fatalf("start reviewer run: %v", err)
	}
	stored, err := runs.GetByRunID(ctx, started.RunID)
	if err != nil {
		t.Fatalf("load reviewer run: %v", err)
	}
	if stored.ReviewTemplateMode != model.ReviewTemplateModePending {
		t.Fatalf("reviewer mode = %q, want pending", stored.ReviewTemplateMode)
	}

	developerTask := &model.Task{TaskID: "task-developer", DedupeKey: "developer", Type: "develop_from_issue", Role: "DeveloperWorker", Status: model.TaskStatusPending}
	if err := tasks.Create(ctx, developerTask); err != nil {
		t.Fatalf("create developer task: %v", err)
	}
	developerRun, _, err := orchestrator.StartRun(ctx, developerTask.TaskID, &model.Run{WorkerRole: "DeveloperWorker"})
	if err != nil {
		t.Fatalf("start developer run: %v", err)
	}
	storedDeveloper, err := runs.GetByRunID(ctx, developerRun.RunID)
	if err != nil {
		t.Fatalf("load developer run: %v", err)
	}
	if storedDeveloper.ReviewTemplateMode != "" {
		t.Fatalf("developer mode = %q, want empty", storedDeveloper.ReviewTemplateMode)
	}
}

func TestLostReviewBundlePinUsesWinnerSnapshot(t *testing.T) {
	fixture := newReviewBundleFixture(t, model.ReviewTemplateModePending)
	ctx := context.Background()
	fixture.planner.mutate = func(base agent.TaskBundle) (agent.TaskBundle, model.ReviewBundleDecision, error) {
		winnerBundle, winnerDecision, err := appliedMutation("winner")(base)
		if err != nil {
			return base, winnerDecision, err
		}
		winnerFiles, err := agent.RenderTaskBundle(winnerBundle)
		if err != nil {
			return base, winnerDecision, err
		}
		winnerDecision.Files = renderedFilesToStrings(winnerFiles)
		if err := fixture.runs.PinReviewerBundle(ctx, fixture.run.RunID, winnerDecision); err != nil {
			return base, winnerDecision, err
		}
		return appliedMutation("loser")(base)
	}

	if _, err := fixture.coordinator.Start(ctx, fixture.startRequest()); err != nil {
		t.Fatalf("lost pin must not fail dispatch: %v", err)
	}
	if fixture.sink.calls != 1 {
		t.Fatalf("bundle sink calls = %d, want 1", fixture.sink.calls)
	}
	skill := string(fixture.sink.files[0]["review-skills/go-code-review/SKILL.md"])
	if !strings.Contains(skill, "winner") || strings.Contains(skill, "loser") {
		t.Fatalf("delivered snapshot = %q, want winner", skill)
	}
}

func TestLargeReviewSnapshotReplaysExactly(t *testing.T) {
	fixture := newReviewBundleFixture(t, model.ReviewTemplateModePending)
	ctx := context.Background()
	largeContent := "# Review\n\n" + strings.Repeat("大模板内容\n", 12000)
	mutation := func(base agent.TaskBundle) (agent.TaskBundle, model.ReviewBundleDecision, error) {
		pointer, files, err := agent.RenderSkill(agent.SkillBundle{
			Name: "大模板", Slug: "large-template", Version: 1,
			Files: []skillfile.File{{Path: "SKILL.md", Content: largeContent}},
		})
		if err != nil {
			return base, model.ReviewBundleDecision{}, err
		}
		base.Prompt = strings.Replace(base.Prompt, "\n结果提交方式", pointer+"\n结果提交方式", 1)
		base.ExtraFiles = files
		return base, model.ReviewBundleDecision{
			Mode: model.ReviewTemplateModeApplied, TemplateID: "rtpl_large", TemplateName: "大模板",
			TemplateRevision: 1, TemplateHash: "hash-large",
		}, nil
	}
	fixture.planner.mutate = mutation
	if _, err := fixture.coordinator.Start(ctx, fixture.startRequest()); err != nil {
		t.Fatalf("start: %v", err)
	}
	first := fixture.sink.files[0]

	if err := fixture.db.Exec("DELETE FROM agent_executions").Error; err != nil {
		t.Fatalf("drop execution projection: %v", err)
	}
	fixture.planner.mutate = appliedMutation("small")
	if _, err := fixture.coordinator.Start(ctx, fixture.startRequest()); err != nil {
		t.Fatalf("replay: %v", err)
	}
	if fixture.planner.calls != 1 {
		t.Fatalf("replay re-planned the template: calls=%d", fixture.planner.calls)
	}
	if !reflect.DeepEqual(first, fixture.sink.files[1]) {
		t.Fatalf("large snapshot replay changed bytes")
	}
}

func TestLostReviewBundlePinToGenericDeliversBaseBundle(t *testing.T) {
	fixture := newReviewBundleFixture(t, model.ReviewTemplateModePending)
	ctx := context.Background()
	fixture.planner.mutate = func(base agent.TaskBundle) (agent.TaskBundle, model.ReviewBundleDecision, error) {
		if err := fixture.runs.PinReviewerBundle(ctx, fixture.run.RunID, model.ReviewBundleDecision{Mode: model.ReviewTemplateModeGeneric}); err != nil {
			return base, model.ReviewBundleDecision{}, err
		}
		return appliedMutation("loser")(base)
	}

	if _, err := fixture.coordinator.Start(ctx, fixture.startRequest()); err != nil {
		t.Fatalf("lost pin must not fail dispatch: %v", err)
	}
	delivered := fixture.sink.files[0]
	if bytes.Contains(delivered["prompt.md"], []byte("审查方法模板")) {
		t.Fatalf("generic winner must not deliver a template pointer: %s", delivered["prompt.md"])
	}
	if _, exists := delivered["review-skills/go-code-review/SKILL.md"]; exists {
		t.Fatal("generic winner must not deliver template files")
	}
}
