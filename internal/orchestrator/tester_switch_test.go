package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/registeredrepo"
	"sdlc-coordinator/internal/results"
	"sdlc-coordinator/internal/runner"
	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/store/repository"
)

const testerSwitchVerifyDedupeKey = "verify:demo-group/lite-list:12:25b0360000000000000000000000000000000000"

// nonAtomicTaskRepository 只暴露 TaskRepository 接口方法，不提升
// FinalizeResultAtomic，用于覆盖非原子结果落账路径。
type nonAtomicTaskRepository struct {
	TaskRepository
}

type testerSwitchRepositoryLookup struct {
	repo  *registeredrepo.RegisteredRepository
	err   error
	calls int
}

func (lookup *testerSwitchRepositoryLookup) Get(context.Context, string) (*registeredrepo.RegisteredRepository, error) {
	lookup.calls++
	if lookup.err != nil {
		return nil, lookup.err
	}
	return lookup.repo, nil
}

type testerSwitchFixture struct {
	ctx            context.Context
	taskRepo       *repository.TaskRepository
	runRepo        *repository.RunRepository
	writebackRepo  *repository.WritebackRepository
	effectRepo     *repository.EffectRepository
	dependencyRepo *repository.DependencyRepository
	task           *model.Task
	run            *model.Run
}

func newTesterSwitchFixture(t *testing.T, taskID, runID string) *testerSwitchFixture {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(testDatabaseDSN(t))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.Task{}, &model.Run{}, &model.Writeback{}, &model.Effect{}, &model.Dependency{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	f := &testerSwitchFixture{
		ctx:            ctx,
		taskRepo:       repository.NewTaskRepository(db),
		runRepo:        repository.NewRunRepository(db),
		writebackRepo:  repository.NewWritebackRepository(db),
		effectRepo:     repository.NewEffectRepository(db),
		dependencyRepo: repository.NewDependencyRepository(db),
	}
	repositoryID := fixtureRepositoryID
	f.task = &model.Task{
		TaskID:       taskID,
		DedupeKey:    "gitlab:mr-review:15594:12:" + taskID,
		Type:         "review_mr",
		Role:         "ReviewerWorker",
		TargetRepo:   "demo-group/lite-list",
		RepositoryID: &repositoryID,
		Status:       model.TaskStatusRunning,
		CurrentRunID: &runID,
		ContextJSON: `{
			"project": {"id": "15594", "path": "demo-group/lite-list"},
			"merge_request": {
				"iid": 12,
				"url": "https://gitlab.example/demo-group/lite-list/-/merge_requests/12",
				"title": "Fix status normalization",
				"review_mode": "incremental",
				"head_sha": "25b0360000000000000000000000000000000000",
				"base_sha": "de51000000000000000000000000000000000000",
				"author": {"name": "Demo User", "email": "demo.user@example.com"}
			}
		}`,
	}
	if err := f.taskRepo.Create(ctx, f.task); err != nil {
		t.Fatalf("create reviewer task: %v", err)
	}
	f.run = &model.Run{RunID: runID, TaskID: taskID, WorkerRole: "ReviewerWorker", Status: model.RunStatusRunning}
	if err := f.runRepo.Create(ctx, f.run); err != nil {
		t.Fatalf("create reviewer run: %v", err)
	}
	return f
}

func reviewerSwitchResult(t *testing.T, task *model.Task, run *model.Run, extra ...results.NextTaskIntent) results.CanonicalResult {
	t.Helper()
	contract := results.NewReviewerContract()
	raw := `{
		"task_id":"` + task.TaskID + `",
		"run_id":"` + run.RunID + `",
		"verdict":"approved",
		"summary":"没有发现阻塞问题",
		"findings":[],
		"test_summary":"相关测试通过",
		"comment_body":"本次增量审查未发现阻塞问题。"
	}`
	input, err := contract.DecodeStrict(json.RawMessage(raw))
	if err != nil {
		t.Fatalf("decode reviewer result: %v", err)
	}
	if err := contract.Validate(task, run, input); err != nil {
		t.Fatalf("validate reviewer result: %v", err)
	}
	canonical, err := contract.Normalize(task, run, input)
	if err != nil {
		t.Fatalf("normalize reviewer result: %v", err)
	}
	canonical.NextTasks = append(canonical.NextTasks, extra...)
	return canonical
}

func newTesterSwitchOrchestrator(f *testerSwitchFixture, taskPort TaskRepository, lookup RepositoryLookup) *Orchestrator {
	opts := []Option{
		WithWritebackRepository(f.writebackRepo),
		WithEffectRepository(f.effectRepo),
		WithDependencyRepository(f.dependencyRepo),
		WithCodeHostBackendResolver(backendResolverFor(fixtureRepositoryID, &fakeGitLabWritebackBackend{})),
	}
	if lookup != nil {
		opts = append(opts, WithRepositoryLookup(lookup))
	}
	return New(taskPort, f.runRepo, opts...)
}

func testerSwitchTaskPort(taskRepo *repository.TaskRepository, atomic bool) TaskRepository {
	if atomic {
		return taskRepo
	}
	return &nonAtomicTaskRepository{TaskRepository: taskRepo}
}

func TestReviewerApprovalDerivesTesterTaskWhenRepositoryKeepsTesterEnabled(t *testing.T) {
	for _, atomic := range []bool{true, false} {
		name := "atomic"
		if !atomic {
			name = "non-atomic"
		}
		t.Run(name, func(t *testing.T) {
			f := newTesterSwitchFixture(t, "task-switch-enabled-"+name, "run-switch-enabled-"+name)
			lookup := &testerSwitchRepositoryLookup{repo: &registeredrepo.RegisteredRepository{
				RepositoryID: fixtureRepositoryID, Status: registeredrepo.StatusEnabled, TesterDisabled: false,
			}}
			orch := newTesterSwitchOrchestrator(f, testerSwitchTaskPort(f.taskRepo, atomic), lookup)
			payload := reviewerSwitchResult(t, f.task, f.run)

			task, run, err := orch.ApplyCanonicalResult(f.ctx, payload)
			if err != nil {
				t.Fatalf("apply reviewer result: %v", err)
			}
			if task.Status != model.TaskStatusSucceeded || run.Status != model.RunStatusSucceeded {
				t.Fatalf("approved review must succeed: task=%s run=%s", task.Status, run.Status)
			}
			child, err := f.taskRepo.GetByDedupeKey(f.ctx, testerSwitchVerifyDedupeKey)
			if err != nil {
				t.Fatalf("tester child was not derived: %v", err)
			}
			if child.Role != "TesterWorker" || child.Type != "verify_merge_request" || child.Status != model.TaskStatusPending {
				t.Fatalf("unexpected tester child: %#v", child)
			}
		})
	}
}

func TestReviewerApprovalSkipsTesterTaskWhenRepositoryDisablesTester(t *testing.T) {
	for _, atomic := range []bool{true, false} {
		name := "atomic"
		if !atomic {
			name = "non-atomic"
		}
		t.Run(name, func(t *testing.T) {
			f := newTesterSwitchFixture(t, "task-switch-disabled-"+name, "run-switch-disabled-"+name)
			lookup := &testerSwitchRepositoryLookup{repo: &registeredrepo.RegisteredRepository{
				RepositoryID: fixtureRepositoryID, Status: registeredrepo.StatusEnabled, TesterDisabled: true,
			}}
			orch := newTesterSwitchOrchestrator(f, testerSwitchTaskPort(f.taskRepo, atomic), lookup)
			payload := reviewerSwitchResult(t, f.task, f.run, results.NextTaskIntent{
				DedupeKey:     "followup:reviewer-switch:" + name,
				Role:          "DeveloperWorker",
				Type:          "followup",
				Objective:     "keep another derived task",
				FireAndForget: true,
			})

			task, run, err := orch.ApplyCanonicalResult(f.ctx, payload)
			if err != nil {
				t.Fatalf("apply reviewer result: %v", err)
			}
			if task.Status != model.TaskStatusSucceeded || run.Status != model.RunStatusSucceeded {
				t.Fatalf("approved review must succeed: task=%s run=%s", task.Status, run.Status)
			}
			if _, err := f.taskRepo.GetByDedupeKey(f.ctx, testerSwitchVerifyDedupeKey); !errors.Is(err, repository.ErrNotFound) {
				t.Fatalf("disabled repository must not derive a tester task, got %v", err)
			}
			kept, err := f.taskRepo.GetByDedupeKey(f.ctx, "followup:reviewer-switch:"+name)
			if err != nil {
				t.Fatalf("non-tester next task must be preserved: %v", err)
			}
			if kept.Role != "DeveloperWorker" {
				t.Fatalf("unexpected kept child: %#v", kept)
			}
			writebacks, err := f.writebackRepo.ListByRunID(f.ctx, f.run.RunID)
			if err != nil {
				t.Fatalf("list writebacks: %v", err)
			}
			if len(writebacks) != 1 || writebacks[0].Kind != CodeHostWritebackCreateMergeRequestNote || writebacks[0].Status != model.WritebackStatusSucceeded {
				t.Fatalf("reviewer comment writeback must still succeed: %#v", writebacks)
			}
			effect, err := f.effectRepo.GetByDedupeKey(f.ctx, "reviewer-result-im:"+f.task.TaskID+":"+f.run.RunID)
			if err != nil {
				t.Fatalf("reviewer IM effect must still be materialized: %v", err)
			}
			if effect.Kind != "send_im_message" || effect.Status != model.EffectStatusPending {
				t.Fatalf("unexpected reviewer IM effect: %#v", effect)
			}
		})
	}
}

func TestReviewerApprovalFailsWhenRepositoryLookupErrors(t *testing.T) {
	for _, atomic := range []bool{true, false} {
		name := "atomic"
		if !atomic {
			name = "non-atomic"
		}
		t.Run(name, func(t *testing.T) {
			f := newTesterSwitchFixture(t, "task-switch-lookup-error-"+name, "run-switch-lookup-error-"+name)
			lookup := &testerSwitchRepositoryLookup{err: errors.New("repository store unavailable")}
			orch := newTesterSwitchOrchestrator(f, testerSwitchTaskPort(f.taskRepo, atomic), lookup)
			payload := reviewerSwitchResult(t, f.task, f.run)

			_, _, err := orch.ApplyCanonicalResult(f.ctx, payload)
			if err == nil || !strings.Contains(err.Error(), "repository store unavailable") {
				t.Fatalf("repository lookup failure must fail result application, got %v", err)
			}
			if _, err := f.taskRepo.GetByDedupeKey(f.ctx, testerSwitchVerifyDedupeKey); !errors.Is(err, repository.ErrNotFound) {
				t.Fatalf("failed lookup must not derive a tester task, got %v", err)
			}
			task, err := f.taskRepo.GetByTaskID(f.ctx, f.task.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			if task.Status != model.TaskStatusRunning {
				t.Fatalf("lookup failure must leave the reviewer task running, got %s", task.Status)
			}
			run, err := f.runRepo.GetByRunID(f.ctx, f.run.RunID)
			if err != nil {
				t.Fatal(err)
			}
			if run.Status != model.RunStatusRunning {
				t.Fatalf("lookup failure must leave the reviewer run running, got %s", run.Status)
			}
		})
	}
}

func TestReviewerApprovalDerivesTesterTaskWithoutRepositoryBinding(t *testing.T) {
	t.Run("nil lookup", func(t *testing.T) {
		f := newTesterSwitchFixture(t, "task-switch-nil-lookup", "run-switch-nil-lookup")
		orch := New(f.taskRepo, f.runRepo)
		payload := testerSwitchNextTaskPayload(f.task, f.run)

		if _, _, err := orch.ApplyCanonicalResult(f.ctx, payload); err != nil {
			t.Fatalf("apply reviewer result without repository lookup: %v", err)
		}
		child, err := f.taskRepo.GetByDedupeKey(f.ctx, testerSwitchVerifyDedupeKey)
		if err != nil || child.Role != "TesterWorker" {
			t.Fatalf("missing lookup must keep deriving the tester task: child=%#v err=%v", child, err)
		}
	})

	t.Run("unbound task", func(t *testing.T) {
		f := newTesterSwitchFixture(t, "task-switch-unbound", "run-switch-unbound")
		f.task.RepositoryID = nil
		if err := f.taskRepo.Update(f.ctx, f.task); err != nil {
			t.Fatalf("clear repository binding: %v", err)
		}
		lookup := &testerSwitchRepositoryLookup{err: errors.New("must not be called")}
		orch := New(f.taskRepo, f.runRepo, WithRepositoryLookup(lookup))
		payload := testerSwitchNextTaskPayload(f.task, f.run)

		if _, _, err := orch.ApplyCanonicalResult(f.ctx, payload); err != nil {
			t.Fatalf("apply reviewer result for unbound task: %v", err)
		}
		if lookup.calls != 0 {
			t.Fatalf("unbound task must not query repository lookup, calls=%d", lookup.calls)
		}
		child, err := f.taskRepo.GetByDedupeKey(f.ctx, testerSwitchVerifyDedupeKey)
		if err != nil || child.Role != "TesterWorker" {
			t.Fatalf("unbound task must keep deriving the tester task: child=%#v err=%v", child, err)
		}
	})
}

func TestReviewerResultDoesNotQueryRepositoryWithoutTesterNextTask(t *testing.T) {
	f := newTesterSwitchFixture(t, "task-switch-no-tester-next", "run-switch-no-tester-next")
	lookup := &testerSwitchRepositoryLookup{err: errors.New("must not be called")}
	orch := New(f.taskRepo, f.runRepo, WithRepositoryLookup(lookup))
	payload := results.CanonicalResult{
		TaskID:  f.task.TaskID,
		RunID:   f.run.RunID,
		Status:  results.StatusSucceeded,
		Summary: "approved",
		NextTasks: []results.NextTaskIntent{{
			DedupeKey:     "followup:reviewer-switch:no-tester",
			Role:          "DeveloperWorker",
			Type:          "followup",
			Objective:     "follow up without a tester task",
			FireAndForget: true,
		}},
	}

	if _, _, err := orch.ApplyCanonicalResult(f.ctx, payload); err != nil {
		t.Fatalf("apply reviewer result without tester next task: %v", err)
	}
	if lookup.calls != 0 {
		t.Fatalf("reviewer result without tester next task must not query repository lookup, calls=%d", lookup.calls)
	}
	if _, err := f.taskRepo.GetByDedupeKey(f.ctx, "followup:reviewer-switch:no-tester"); err != nil {
		t.Fatalf("non-tester next task must still be derived: %v", err)
	}
}

func testerSwitchNextTaskPayload(task *model.Task, run *model.Run) results.CanonicalResult {
	return results.CanonicalResult{
		TaskID:  task.TaskID,
		RunID:   run.RunID,
		Status:  results.StatusSucceeded,
		Summary: "approved",
		NextTasks: []results.NextTaskIntent{{
			DedupeKey:     testerSwitchVerifyDedupeKey,
			Role:          "TesterWorker",
			Type:          "verify_merge_request",
			Objective:     "verify the merge request",
			FireAndForget: true,
		}},
	}
}

func TestTickStillDispatchesQueuedTesterTaskWhenRepositoryDisablesTester(t *testing.T) {
	ctx := context.Background()
	tasks, runs := newTickRepositories(t)
	tester := &fakeTesterRunnerCoordinator{}
	lookup := &testerSwitchRepositoryLookup{repo: &registeredrepo.RegisteredRepository{
		RepositoryID: fixtureRepositoryID, Provider: "gitlab",
		BaseURL: "https://gitlab.example", PathWithNamespace: "group/project", Token: "git-token",
		Status: registeredrepo.StatusEnabled, TesterDisabled: true,
	}}
	orch := New(tasks, runs,
		WithRepositoryLookup(lookup),
		WithTesterRunner(tester, ReviewerRunnerSettings{
			Provider:          runner.ProviderConfig{Name: "claude-cli", Revision: 4, Model: "model-a", APIKey: "secret"},
			ResolveRepository: verifyCommandRepository("go test ./..."),
		}),
	)
	task := testerVerificationTickTask("task-tick-queued-tester-disabled", model.TaskStatusPending)
	if err := tasks.Create(ctx, task); err != nil {
		t.Fatalf("create tester task: %v", err)
	}

	result, err := orch.Tick(ctx, TickRequest{DispatchLimit: 10})
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if tester.startCalls != 1 || len(result.DispatchedTasks) != 1 {
		t.Fatalf("queued tester task must still dispatch when the switch is off: starts=%d result=%#v", tester.startCalls, result)
	}
}
