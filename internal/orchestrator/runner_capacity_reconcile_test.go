package orchestrator

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/runner"
	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/store/repository"

	"gorm.io/gorm"
)

func seedReconcileCapacityRollbackWorld(t *testing.T, task *model.Task) (*gorm.DB, *repository.TaskRepository, *repository.RunRepository) {
	t.Helper()
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := store.Migrate(db, &model.Task{}, &model.Run{}, &model.AgentExecution{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	runID := "run-" + task.TaskID
	task.Status = model.TaskStatusRunning
	task.CurrentRunID = &runID
	task.AttemptCount = 1
	ctx := context.Background()
	tasks := repository.NewTaskRepository(db)
	runs := repository.NewRunRepository(db)
	if err := tasks.Create(ctx, task); err != nil {
		t.Fatalf("create task: %v", err)
	}
	if err := runs.Create(ctx, &model.Run{RunID: runID, TaskID: task.TaskID, WorkerRole: task.Role, Status: model.RunStatusRunning}); err != nil {
		t.Fatalf("create run: %v", err)
	}
	if err := repository.NewAgentExecutionRepository(db).Create(ctx, &model.AgentExecution{
		RunID: runID, ExecutionID: runID, Provider: "codex-cli", Status: model.AgentExecutionStatusDispatching, RequestHash: "intent-hash",
	}); err != nil {
		t.Fatalf("create intent: %v", err)
	}
	return db, tasks, runs
}

func assertReconcileCapacityRolledBack(t *testing.T, db *gorm.DB, tasks *repository.TaskRepository, runs *repository.RunRepository, taskID, runID string, err error) {
	t.Helper()
	if !errors.Is(err, ErrRunnerCapacityExhausted) || !isRunnerCapacityExhausted(err) {
		t.Fatalf("reconcile err = %v, want capacity exhausted", err)
	}
	if stage := runnerCapacityErrorStage(err); stage != capacityStageCreate {
		t.Fatalf("capacity error stage = %q, want %q", stage, capacityStageCreate)
	}
	storedTask, lookupErr := tasks.GetByTaskID(context.Background(), taskID)
	if lookupErr != nil {
		t.Fatal(lookupErr)
	}
	if storedTask.Status != model.TaskStatusRetryPending || storedTask.AttemptCount != 0 || storedTask.CurrentRunID != nil || storedTask.LeaseUntil != nil {
		t.Fatalf("task not rolled back: %+v", storedTask)
	}
	storedRun, lookupErr := runs.GetByRunID(context.Background(), runID)
	if lookupErr != nil {
		t.Fatal(lookupErr)
	}
	if storedRun.Status != model.RunStatusInterrupted || storedRun.CompletedAt == nil {
		t.Fatalf("run not rolled back: %+v", storedRun)
	}
	var intents int64
	if countErr := db.Model(&model.AgentExecution{}).Where("run_id = ?", runID).Count(&intents).Error; countErr != nil {
		t.Fatal(countErr)
	}
	if intents != 0 {
		t.Fatalf("dispatching intent left behind: %d", intents)
	}
}

func TestReconcileRoleRunnerRebuildCapacityRejectionRollsBack(t *testing.T) {
	ctx := context.Background()
	developerTask := &model.Task{
		TaskID: "task-reconcile-dev", DedupeKey: "reconcile-dev", Type: "develop_from_issue", Role: "DeveloperWorker",
		TargetRepo: "group/project", SourceRepo: "group/project", Objective: "implement", AcceptanceCriteria: "tests pass",
		DeliveryBranch: "agent/reconcile-dev",
		ContextJSON:    `{"project":{"path":"group/project"},"repos":[{"name":"project","url":"https://gitlab.example/group/project.git","branch":"master","access":"writable"}]}`,
	}
	reviewerTask := reviewerRunnerTickTask("task-reconcile-review", model.TaskStatusPending)
	testerTask := reviewerRunnerTickTask("task-reconcile-test", model.TaskStatusPending)
	testerTask.Role = "TesterWorker"
	testerTask.Type = "verify_merge_request"

	tests := []struct {
		name      string
		task      *model.Task
		reconcile func(db *gorm.DB, tasks *repository.TaskRepository, runs *repository.RunRepository, executions *repository.AgentExecutionRepository) func(string) error
	}{
		{
			name: "developer",
			task: developerTask,
			reconcile: func(db *gorm.DB, tasks *repository.TaskRepository, runs *repository.RunRepository, _ *repository.AgentExecutionRepository) func(string) error {
				fake := &fakeDeveloperRunnerCoordinator{
					reconcileErrors: []error{repository.ErrNotFound},
					startErrors:     []error{capacityRejectedHTTPError()},
				}
				orch := New(tasks, runs, WithDeveloperRunner(fake, ReviewerRunnerSettings{ResolveRepository: stubRunnerRepository()}))
				return func(runID string) error {
					_, err := orch.ReconcileDeveloperRunner(ctx, runID)
					return err
				}
			},
		},
		{
			name: "reviewer",
			task: reviewerTask,
			reconcile: func(db *gorm.DB, tasks *repository.TaskRepository, runs *repository.RunRepository, _ *repository.AgentExecutionRepository) func(string) error {
				fake := &fakeReviewerRunnerCoordinator{
					reconcileErrors: []error{repository.ErrNotFound},
					startErrors:     []error{capacityRejectedHTTPError()},
				}
				orch := New(tasks, runs, WithReviewerRunner(fake, ReviewerRunnerSettings{ResolveRepository: stubRunnerRepository()}))
				return func(runID string) error {
					_, err := orch.ReconcileReviewerRunner(ctx, runID)
					return err
				}
			},
		},
		{
			name: "tester",
			task: testerTask,
			reconcile: func(db *gorm.DB, tasks *repository.TaskRepository, runs *repository.RunRepository, _ *repository.AgentExecutionRepository) func(string) error {
				fake := &fakeTesterRunnerCoordinator{
					reconcileErrors: []error{repository.ErrNotFound},
					startErrors:     []error{capacityRejectedHTTPError()},
				}
				orch := New(tasks, runs, WithTesterRunner(fake, ReviewerRunnerSettings{ResolveRepository: stubRunnerRepository()}))
				return func(runID string) error {
					_, err := orch.ReconcileTesterRunner(ctx, runID)
					return err
				}
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db, tasks, runs := seedReconcileCapacityRollbackWorld(t, test.task)
			executions := repository.NewAgentExecutionRepository(db)
			reconcile := test.reconcile(db, tasks, runs, executions)
			err := reconcile("run-" + test.task.TaskID)
			assertReconcileCapacityRolledBack(t, db, tasks, runs, test.task.TaskID, "run-"+test.task.TaskID, err)
		})
	}
}

func TestReconcileReviewerRunnerDirectCapacityRejectionRollsBack(t *testing.T) {
	ctx := context.Background()
	task := reviewerRunnerTickTask("task-reconcile-direct", model.TaskStatusPending)
	db, tasks, runs := seedReconcileCapacityRollbackWorld(t, task)
	fake := &fakeReviewerRunnerCoordinator{reconcileErrors: []error{capacityRejectedHTTPError()}}
	orch := New(tasks, runs, WithReviewerRunner(fake, ReviewerRunnerSettings{ResolveRepository: stubRunnerRepository()}))
	_, err := orch.ReconcileReviewerRunner(ctx, "run-"+task.TaskID)
	assertReconcileCapacityRolledBack(t, db, tasks, runs, task.TaskID, "run-"+task.TaskID, err)
}

func TestObserveReplayCapacityRejectionUsesCreateStage(t *testing.T) {
	w := admissionIntentWorld(t)
	ctx := context.Background()
	hash, err := runner.RequestHash(w.request)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if _, err := w.coord.persistIntent(ctx, w.run, w.request, "runner-a", hash); err != nil {
		t.Fatalf("persist intent: %v", err)
	}
	w.runnerA.createErr = capacityRejectedHTTPError()
	w.coord.dispatchCredentials = func(_ context.Context, provider runner.ProviderConfig) (runner.ProviderConfig, error) {
		return provider, nil
	}
	_, err = w.coord.Observe(ctx, w.run.RunID)
	if !errors.Is(err, ErrRunnerCapacityExhausted) || !isRunnerCapacityExhausted(err) {
		t.Fatalf("observe replay err = %v, want capacity exhausted", err)
	}
	if stage := runnerCapacityErrorStage(err); stage != capacityStageCreate {
		t.Fatalf("observe replay stage = %q, want %q", stage, capacityStageCreate)
	}
	if w.runnerA.createCalls != 1 {
		t.Fatalf("observe replay create calls = %d, want 1", w.runnerA.createCalls)
	}
	stored, lookupErr := w.executions.GetByRunID(ctx, w.run.RunID)
	if lookupErr != nil || stored.Status != model.AgentExecutionStatusDispatching {
		t.Fatalf("observe replay must leave intent for orchestrator rollback: %+v err=%v", stored, lookupErr)
	}
}

type failingRunLookupRepository struct {
	RunRepository
	err error
}

func (r failingRunLookupRepository) GetByRunID(context.Context, string) (*model.Run, error) {
	return nil, r.err
}

type staticRunLookupRepository struct {
	RunRepository
	run *model.Run
}

func (r staticRunLookupRepository) GetByRunID(context.Context, string) (*model.Run, error) {
	return r.run, nil
}

type failingTaskLookupRepository struct {
	TaskRepository
	err error
}

func (r failingTaskLookupRepository) GetByTaskID(context.Context, string) (*model.Task, error) {
	return nil, r.err
}

func TestHandleRunnerReconcileCapacityErrorPreservesLookupErrorChain(t *testing.T) {
	errRunLookup := errors.New("run lookup failed")
	errTaskLookup := errors.New("task lookup failed")
	tests := []struct {
		name string
		runs RunRepository
		want error
	}{
		{name: "run lookup", runs: failingRunLookupRepository{err: errRunLookup}, want: errRunLookup},
		{
			name: "task lookup",
			runs: staticRunLookupRepository{run: &model.Run{RunID: "run-chain", TaskID: "task-chain", Status: model.RunStatusRunning}},
			want: errTaskLookup,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			tasks := failingTaskLookupRepository{err: errTaskLookup}
			orch := New(tasks, test.runs)
			cause := capacityStageError(capacityStageCreate, capacityRejectedHTTPError())
			err := orch.handleRunnerReconcileCapacityError(context.Background(), "run-chain", cause)
			if !errors.Is(err, ErrRunnerCapacityExhausted) {
				t.Fatalf("err = %v, want ErrRunnerCapacityExhausted", err)
			}
			if !isRunnerCapacityExhausted(err) {
				t.Fatalf("err = %v, want capacity error chain", err)
			}
			if !errors.Is(err, test.want) {
				t.Fatalf("err = %v, want errors.Is(%v)", err, test.want)
			}
			var httpErr *runner.HTTPError
			if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusServiceUnavailable {
				t.Fatalf("err = %v, want 503 HTTPError in chain", err)
			}
		})
	}
}
