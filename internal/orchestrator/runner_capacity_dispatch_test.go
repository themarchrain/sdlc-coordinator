package orchestrator

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/runner"
	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/store/repository"
	"sdlc-coordinator/internal/store/storetest"
	"sdlc-coordinator/internal/workspace"

	"gorm.io/gorm"
)

type statefulCapacityClient struct {
	endpoint     string
	mu           sync.Mutex
	busy         bool
	capacityErr  error
	createErr    error
	checkCalls   int
	createCalls  int
	creates      []runner.CreateExecutionRequest
	releaseCalls []string
}

func (c *statefulCapacityClient) CheckCapacity(context.Context) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.checkCalls++
	return c.busy, c.capacityErr
}

func (c *statefulCapacityClient) Create(_ context.Context, request runner.CreateExecutionRequest) (*runner.Execution, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.createCalls++
	c.creates = append(c.creates, request)
	if c.createErr != nil {
		return nil, c.createErr
	}
	hash, err := runner.RequestHash(request)
	if err != nil {
		return nil, err
	}
	c.busy = true
	return &runner.Execution{
		ExecutionID: request.ExecutionID, TaskID: request.TaskID, Role: request.Role,
		Provider: request.Provider.Name, Status: runner.StatusAccepted, RequestHash: hash,
	}, nil
}

func (c *statefulCapacityClient) Get(_ context.Context, executionID string) (*runner.Execution, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return &runner.Execution{ExecutionID: executionID, Status: runner.StatusAccepted}, nil
}

func (c *statefulCapacityClient) Events(context.Context, string, int64) ([]runner.Event, error) {
	return nil, nil
}

func (c *statefulCapacityClient) Result(context.Context, string) (*runner.Result, error) {
	return nil, nil
}

func (c *statefulCapacityClient) Cancel(context.Context, string) (*runner.Execution, error) {
	return nil, nil
}

func (c *statefulCapacityClient) ReleaseCapacity(_ context.Context, runID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.releaseCalls = append(c.releaseCalls, runID)
	return nil
}

func (c *statefulCapacityClient) counts() (checks, creates int, releases []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.checkCalls, c.createCalls, append([]string(nil), c.releaseCalls...)
}

type capacityDispatchWorld struct {
	db          *gorm.DB
	tasks       *repository.TaskRepository
	runs        *repository.RunRepository
	executions  *repository.AgentExecutionRepository
	coordinator *DeveloperRunnerCoordinator
	preparer    *fakeDeveloperWorkspacePreparer
	bundleSink  *recordingDeveloperBundlePublisher
	settings    ReviewerRunnerSettings
}

func newCapacityDispatchWorld(t *testing.T, dsn string, runnerClient ReviewerRunnerClient, options ...RunnerCoordinatorOption) *capacityDispatchWorld {
	t.Helper()
	db, err := store.Open(dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := store.Migrate(db, &model.Task{}, &model.Run{}, &model.AgentExecution{}, &model.AgentExecutionEvent{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	tasks := repository.NewTaskRepository(db)
	runs := repository.NewRunRepository(db)
	executions := repository.NewAgentExecutionRepository(db)
	root := t.TempDir()
	preparer := &fakeDeveloperWorkspacePreparer{root: root}
	finalizer := &fakeDeveloperFinalizer{delivery: &workspace.DeveloperDelivery{CommitSHA: "commit-capacity", ChangedFiles: []string{"main.go"}, DiffSummary: "1 file changed"}}
	checkpoints := &fakeDeliveryCheckpoints{}
	submitter := &recordingResultSubmitter{}
	settings := ReviewerRunnerSettings{
		ResolveRepository: stubRunnerRepository(),
		Provider:          runner.ProviderConfig{Name: "codex-cli", Revision: 8},
		TaskTimeout:       30 * time.Minute,
	}
	coordinator := NewDeveloperRunnerCoordinator(
		tasks, runs, executions, preparer, finalizer, runnerClient, submitter,
		settings, options...,
	)
	coordinator.SetDeveloperDeliveryCheckpoints(checkpoints)
	bundleSink := &recordingDeveloperBundlePublisher{root: root}
	coordinator.SetTaskBundlePublisher(bundleSink)
	return &capacityDispatchWorld{
		db: db, tasks: tasks, runs: runs, executions: executions,
		coordinator: coordinator, preparer: preparer, bundleSink: bundleSink, settings: settings,
	}
}

func (w *capacityDispatchWorld) createPendingDeveloperTask(t *testing.T, taskID string) *model.Task {
	t.Helper()
	task := prescriptionDeveloperTask(taskID, "agent/"+taskID)
	repositoryID := fixtureRepositoryID
	task.RepositoryID = &repositoryID
	task.Status = model.TaskStatusPending
	task.CurrentRunID = nil
	task.LeaseUntil = nil
	task.AttemptCount = 0
	if err := w.tasks.Create(context.Background(), task); err != nil {
		t.Fatalf("create task %s: %v", taskID, err)
	}
	return task
}

func (w *capacityDispatchWorld) orchestrator() *Orchestrator {
	return New(w.tasks, w.runs, WithDeveloperRunner(w.coordinator, w.settings))
}

func TestTickSkipsDispatchWhenRunnerPoolExhausted(t *testing.T) {
	clientA := &statefulCapacityClient{endpoint: "http://runner-a", busy: true}
	clientB := &statefulCapacityClient{endpoint: "http://runner-b", busy: true}
	attempt := chainAttempts(
		RunnerAttempt{Client: clientA, Endpoint: "http://runner-a"},
		RunnerAttempt{Client: clientB, Endpoint: "http://runner-b"},
	)
	router := &fakeTenantRouter{
		attempt: attempt,
		pinned:  map[string]ReviewerRunnerClient{"http://runner-a": clientA, "http://runner-b": clientB},
	}
	world := newCapacityDispatchWorld(t, testDatabaseDSN(t), clientA, WithTenantRunnerRouter(router))
	first := world.createPendingDeveloperTask(t, "task-pool-full-1")
	second := world.createPendingDeveloperTask(t, "task-pool-full-2")

	tick, err := world.orchestrator().Tick(context.Background(), TickRequest{DispatchLimit: 2})
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if len(tick.DispatchedTasks) != 0 || len(tick.DispatchFailures) != 0 {
		t.Fatalf("exhausted pool must be silently skipped: dispatched=%#v failures=%#v", tick.DispatchedTasks, tick.DispatchFailures)
	}
	checksA, createsA, _ := clientA.counts()
	checksB, createsB, _ := clientB.counts()
	if checksA != 1 || checksB != 1 || createsA != 0 || createsB != 0 {
		t.Fatalf("pool probe coverage: checks=%d/%d creates=%d/%d", checksA, checksB, createsA, createsB)
	}
	if router.taskCalls != 1 {
		t.Fatalf("queued tasks must not probe the exhausted pool again: taskCalls=%d", router.taskCalls)
	}
	for _, task := range []*model.Task{first, second} {
		current, err := world.tasks.GetByTaskID(context.Background(), task.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if current.Status != model.TaskStatusPending || current.AttemptCount != 0 || current.CurrentRunID != nil || current.LeaseUntil != nil {
			t.Fatalf("queued task changed while pool exhausted: %+v", current)
		}
	}
	var runs, intents int64
	if err := world.db.Model(&model.Run{}).Count(&runs).Error; err != nil {
		t.Fatal(err)
	}
	if err := world.db.Model(&model.AgentExecution{}).Count(&intents).Error; err != nil {
		t.Fatal(err)
	}
	if runs != 0 || intents != 0 {
		t.Fatalf("exhausted pool created runs=%d intents=%d", runs, intents)
	}
}

func TestTickDispatchesAcrossBusyAndIdleRunners(t *testing.T) {
	clientA := &statefulCapacityClient{endpoint: "http://runner-a"}
	clientB := &statefulCapacityClient{endpoint: "http://runner-b"}
	attempt := chainAttempts(
		RunnerAttempt{Client: clientA, Endpoint: "http://runner-a"},
		RunnerAttempt{Client: clientB, Endpoint: "http://runner-b"},
	)
	router := &fakeTenantRouter{
		attempt: attempt,
		pinned:  map[string]ReviewerRunnerClient{"http://runner-a": clientA, "http://runner-b": clientB},
	}
	world := newCapacityDispatchWorld(t, testDatabaseDSN(t), clientA, WithTenantRunnerRouter(router))
	first := world.createPendingDeveloperTask(t, "task-capacity-route-1")
	second := world.createPendingDeveloperTask(t, "task-capacity-route-2")

	tick, err := world.orchestrator().Tick(context.Background(), TickRequest{DispatchLimit: 2})
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if len(tick.DispatchedTasks) != 2 || len(tick.DispatchFailures) != 0 {
		t.Fatalf("tick did not dispatch both tasks: dispatched=%#v failures=%#v", tick.DispatchedTasks, tick.DispatchFailures)
	}
	if router.taskCalls != 2 {
		t.Fatalf("candidate attempt was not reused by dispatch: router taskCalls=%d, want 2", router.taskCalls)
	}
	_, createsA, _ := clientA.counts()
	_, createsB, _ := clientB.counts()
	if createsA != 1 || createsB != 1 {
		t.Fatalf("each runner should receive one create: a=%d b=%d", createsA, createsB)
	}
	for _, taskID := range []string{first.TaskID, second.TaskID} {
		stored, err := world.tasks.GetByTaskID(context.Background(), taskID)
		if err != nil {
			t.Fatal(err)
		}
		if stored.Status != model.TaskStatusRunning || stored.AttemptCount != 1 || stored.CurrentRunID == nil {
			t.Fatalf("dispatched task state = %+v", stored)
		}
	}
	var runs []model.Run
	if err := world.db.Where("task_id IN ?", []string{first.TaskID, second.TaskID}).Find(&runs).Error; err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 {
		t.Fatalf("runs = %d, want 2", len(runs))
	}
	endpoints := map[string]int{}
	for _, run := range runs {
		if run.Status != model.RunStatusRunning || run.RunnerEndpoint == "" {
			t.Fatalf("unexpected run: %+v", run)
		}
		endpoints[run.RunnerEndpoint]++
	}
	if endpoints["http://runner-a"] != 1 || endpoints["http://runner-b"] != 1 {
		t.Fatalf("tasks were not split across idle runners: %#v", endpoints)
	}
}

func TestDispatchSkipsBusyOrFaultyCapacityProbe(t *testing.T) {
	tests := []struct {
		name string
		a    *statefulCapacityClient
	}{
		{name: "busy first runner", a: &statefulCapacityClient{endpoint: "http://runner-a", busy: true}},
		{name: "disconnected first runner", a: &statefulCapacityClient{endpoint: "http://runner-a", capacityErr: errors.New("connection refused")}},
		{name: "timed out first runner", a: &statefulCapacityClient{endpoint: "http://runner-a", capacityErr: context.DeadlineExceeded}},
		{name: "500 first runner", a: &statefulCapacityClient{endpoint: "http://runner-a", capacityErr: &runner.HTTPError{Method: http.MethodGet, Path: "/internal/capacity", StatusCode: http.StatusInternalServerError, Body: "probe failed"}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			clientB := &statefulCapacityClient{endpoint: "http://runner-b"}
			attempt := chainAttempts(
				RunnerAttempt{Client: test.a, Endpoint: "http://runner-a"},
				RunnerAttempt{Client: clientB, Endpoint: "http://runner-b"},
			)
			router := &fakeTenantRouter{
				attempt: attempt,
				pinned:  map[string]ReviewerRunnerClient{"http://runner-a": test.a, "http://runner-b": clientB},
			}
			world := newCapacityDispatchWorld(t, testDatabaseDSN(t), test.a, WithTenantRunnerRouter(router))
			task := world.createPendingDeveloperTask(t, "task-faulty-probe")

			tick, err := world.orchestrator().Tick(context.Background(), TickRequest{DispatchLimit: 1})
			if err != nil {
				t.Fatalf("tick: %v", err)
			}
			if len(tick.DispatchedTasks) != 1 || len(tick.DispatchFailures) != 0 {
				t.Fatalf("healthy runner fallback failed: dispatched=%#v failures=%#v", tick.DispatchedTasks, tick.DispatchFailures)
			}
			_, createsA, _ := test.a.counts()
			checksB, createsB, _ := clientB.counts()
			if createsA != 0 || createsB != 1 || checksB != 1 {
				t.Fatalf("probe did not skip faulty runner: creates=%d/%d checksB=%d", createsA, createsB, checksB)
			}
			current, err := world.tasks.GetByTaskID(context.Background(), task.TaskID)
			if err != nil || current.Status != model.TaskStatusRunning || current.AttemptCount != 1 {
				t.Fatalf("task not dispatched to healthy runner: %+v err=%v", current, err)
			}
		})
	}
}

func TestTickQuietlySkipsWhenAllRunnersFailProbe(t *testing.T) {
	clientA := &statefulCapacityClient{endpoint: "http://runner-a", capacityErr: errors.New("connection refused")}
	clientB := &statefulCapacityClient{endpoint: "http://runner-b", capacityErr: context.DeadlineExceeded}
	attempt := chainAttempts(
		RunnerAttempt{Client: clientA, Endpoint: "http://runner-a"},
		RunnerAttempt{Client: clientB, Endpoint: "http://runner-b"},
	)
	router := &fakeTenantRouter{
		attempt: attempt,
		pinned:  map[string]ReviewerRunnerClient{"http://runner-a": clientA, "http://runner-b": clientB},
	}
	world := newCapacityDispatchWorld(t, testDatabaseDSN(t), clientA, WithTenantRunnerRouter(router))
	task := world.createPendingDeveloperTask(t, "task-all-probe-fault")

	tick, err := world.orchestrator().Tick(context.Background(), TickRequest{DispatchLimit: 1})
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if len(tick.DispatchedTasks) != 0 || len(tick.DispatchFailures) != 0 {
		t.Fatalf("all probe faults must be silently skipped: dispatched=%#v failures=%#v", tick.DispatchedTasks, tick.DispatchFailures)
	}
	current, err := world.tasks.GetByTaskID(context.Background(), task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Status != model.TaskStatusPending || current.AttemptCount != 0 || current.CurrentRunID != nil {
		t.Fatalf("probe fault mutated task: %+v", current)
	}
	var runs int64
	if err := world.db.Model(&model.Run{}).Count(&runs).Error; err != nil || runs != 0 {
		t.Fatalf("runs=%d err=%v, want 0", runs, err)
	}
}

func TestControlledMergeReleasesReservedCapacity(t *testing.T) {
	t.Run("up_to_date", func(t *testing.T) {
		fixture, _, _ := newControlledMergeRunnerFixture(t, workspace.MergeStateUpToDate, nil)
		fixture.coordinator.SetTaskBundlePublisher(&recordingDeveloperBundlePublisher{root: fixture.root})
		if _, err := fixture.coordinator.Start(context.Background(), fixture.startRequest()); err != nil {
			t.Fatalf("start up_to_date merge: %v", err)
		}
		if len(fixture.runner.releaseCalls) != 1 || fixture.runner.releaseCalls[0] != fixture.run.RunID {
			t.Fatalf("up_to_date did not release reserved capacity: %#v", fixture.runner.releaseCalls)
		}
	})
	t.Run("clean", func(t *testing.T) {
		fixture, _, _ := newControlledMergeRunnerFixture(t, workspace.MergeStateClean, nil)
		fixture.coordinator.SetTaskBundlePublisher(&recordingDeveloperBundlePublisher{root: fixture.root})
		fixture.finalizer.commit = &workspace.DeveloperCommitResult{CommitSHA: "merge-commit-release"}
		fixture.finalizer.delivery = &workspace.DeveloperDelivery{CommitSHA: "merge-commit-release", ChangedFiles: []string{"README.md"}, DiffSummary: "1 file changed"}
		fixture.coordinator.SetDeliveryExecutionRight(&recordingDeliveryRight{})
		if _, err := fixture.coordinator.Start(context.Background(), fixture.startRequest()); err != nil {
			t.Fatalf("start clean merge: %v", err)
		}
		if len(fixture.runner.releaseCalls) != 1 || fixture.runner.releaseCalls[0] != fixture.run.RunID {
			t.Fatalf("clean merge did not release reserved capacity: %#v", fixture.runner.releaseCalls)
		}
	})
}

type failingBundlePublisher struct{}

func (failingBundlePublisher) PublishTaskBundle(context.Context, string, string, map[string][]byte) (string, error) {
	return "", errors.New("task bundle delivery failed")
}

func TestDeveloperStartReleasesReservedCapacityBeforeServiceCreate(t *testing.T) {
	fixture := newDeveloperRunnerFixture(t, "develop_from_issue")
	fixture.coordinator.SetTaskBundlePublisher(failingBundlePublisher{})
	if _, err := fixture.coordinator.Start(context.Background(), fixture.startRequest()); err == nil {
		t.Fatal("bundle failure must fail start")
	}
	if fixture.runner.createCalls != 0 {
		t.Fatalf("Service.Create must not be called after bundle failure: calls=%d", fixture.runner.createCalls)
	}
	if len(fixture.runner.releaseCalls) != 1 || fixture.runner.releaseCalls[0] != fixture.run.RunID {
		t.Fatalf("reserved capacity was not released before Service.Create: %#v", fixture.runner.releaseCalls)
	}
}

type capacityErrorPreparer struct{}

func (capacityErrorPreparer) Prepare(context.Context, workspace.DeveloperRequest) (*workspace.Manifest, error) {
	return nil, &runner.HTTPError{
		Method: http.MethodPost, Path: "/internal/workspace/prepare", StatusCode: http.StatusServiceUnavailable,
		Body: `{"error":{"code":"capacity_exhausted","message":"runner workspace operation capacity is exhausted"}}`,
	}
}

func capacityRejectedHTTPError() error {
	return &runner.HTTPError{
		Method: http.MethodPost, Path: "/api/v1/executions", StatusCode: http.StatusServiceUnavailable,
		Body: `{"error":{"code":"capacity_exhausted","message":"runner workspace operation capacity is exhausted"}}`,
	}
}

func TestRunnerCreateDefinitelyRejectedClassifiesCapacityExhausted(t *testing.T) {
	if !runnerCreateDefinitelyRejected(capacityRejectedHTTPError()) {
		t.Fatal("503 capacity_exhausted must be classified as definite non-admission")
	}
}

func TestDispatchPrepareCapacityRaceDefersWithoutChargingAttempt(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql"} {
		t.Run(dialect, func(t *testing.T) {
			dsn := testDatabaseDSN(t)
			if dialect == "mysql" {
				dsn = storetest.NewDatabase(t, storetest.RequireMySQL(t), "capacity_prepare")
			}
			client := &fakeReviewerRunnerClient{}
			world := newCapacityDispatchWorld(t, dsn, client)
			world.coordinator.preparer = capacityErrorPreparer{}
			task := world.createPendingDeveloperTask(t, "task-prepare-capacity")

			tick, err := world.orchestrator().Tick(context.Background(), TickRequest{DispatchLimit: 1})
			if err != nil {
				t.Fatalf("tick: %v", err)
			}
			if len(tick.DispatchedTasks) != 0 || len(tick.DispatchFailures) != 0 {
				t.Fatalf("capacity race must be silently deferred: dispatched=%#v failures=%#v", tick.DispatchedTasks, tick.DispatchFailures)
			}
			current, err := world.tasks.GetByTaskID(context.Background(), task.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			if current.Status != model.TaskStatusRetryPending || current.AttemptCount != 0 || current.CurrentRunID != nil || current.LeaseUntil != nil {
				t.Fatalf("prepare capacity race did not roll back task: %+v", current)
			}
			var runs []model.Run
			if err := world.db.Where("task_id = ?", task.TaskID).Find(&runs).Error; err != nil {
				t.Fatal(err)
			}
			if len(runs) != 1 || runs[0].Status != model.RunStatusInterrupted || runs[0].CompletedAt == nil {
				t.Fatalf("prepare capacity race left unexpected runs: %+v", runs)
			}
			var intents int64
			if err := world.db.Model(&model.AgentExecution{}).Count(&intents).Error; err != nil || intents != 0 {
				t.Fatalf("prepare capacity race left intents=%d err=%v", intents, err)
			}
			if client.createCalls != 0 {
				t.Fatalf("Service.Create must not be called: calls=%d", client.createCalls)
			}
		})
	}
}

func TestDispatchCreateCapacityRaceDeletesDispatchingIntent(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql"} {
		t.Run(dialect, func(t *testing.T) {
			dsn := testDatabaseDSN(t)
			if dialect == "mysql" {
				dsn = storetest.NewDatabase(t, storetest.RequireMySQL(t), "capacity_create")
			}
			client := &fakeReviewerRunnerClient{createErr: capacityRejectedHTTPError()}
			world := newCapacityDispatchWorld(t, dsn, client)
			task := world.createPendingDeveloperTask(t, "task-create-capacity")

			tick, err := world.orchestrator().Tick(context.Background(), TickRequest{DispatchLimit: 1})
			if err != nil {
				t.Fatalf("tick: %v", err)
			}
			if len(tick.DispatchedTasks) != 0 || len(tick.DispatchFailures) != 0 {
				t.Fatalf("capacity race must be silently deferred: dispatched=%#v failures=%#v", tick.DispatchedTasks, tick.DispatchFailures)
			}
			if client.createCalls != 1 {
				t.Fatalf("Service.Create calls = %d, want 1", client.createCalls)
			}
			current, err := world.tasks.GetByTaskID(context.Background(), task.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			if current.Status != model.TaskStatusRetryPending || current.AttemptCount != 0 || current.CurrentRunID != nil || current.LeaseUntil != nil {
				t.Fatalf("create capacity race did not roll back task: %+v", current)
			}
			var runs []model.Run
			if err := world.db.Where("task_id = ?", task.TaskID).Find(&runs).Error; err != nil {
				t.Fatal(err)
			}
			if len(runs) != 1 || runs[0].Status != model.RunStatusInterrupted || runs[0].CompletedAt == nil || !strings.Contains(runs[0].ErrorMessage, "capacity") {
				t.Fatalf("create capacity race left unexpected runs: %+v", runs)
			}
			var intents int64
			if err := world.db.Model(&model.AgentExecution{}).Count(&intents).Error; err != nil || intents != 0 {
				t.Fatalf("create capacity race left dispatching intent: count=%d err=%v", intents, err)
			}
			if len(client.releaseCalls) != 1 || client.releaseCalls[0] != runs[0].RunID {
				t.Fatalf("reserved capacity was not released after create rejection: %#v", client.releaseCalls)
			}
		})
	}
}

func TestDispatchCreateCapacityRaceKeepsAdvancedIntent(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql"} {
		t.Run(dialect, func(t *testing.T) {
			dsn := testDatabaseDSN(t)
			if dialect == "mysql" {
				dsn = storetest.NewDatabase(t, storetest.RequireMySQL(t), "capacity_advanced")
			}
			client := &fakeReviewerRunnerClient{}
			world := newCapacityDispatchWorld(t, dsn, client)
			task := world.createPendingDeveloperTask(t, "task-create-advanced")
			client.createErr = capacityRejectedHTTPError()
			// 模拟并发方在容量拒绝前已把意图推进为非 dispatching：由 Create
			// 回调在 persistIntent 之后推进同一 run 的 execution 行。
			client.beforeCreate = func(request runner.CreateExecutionRequest) {
				if err := world.db.Model(&model.AgentExecution{}).
					Where("run_id = ?", request.ExecutionID).
					Update("status", model.AgentExecutionStatusRunning).Error; err != nil {
					t.Errorf("advance intent status: %v", err)
				}
			}

			tick, err := world.orchestrator().Tick(context.Background(), TickRequest{DispatchLimit: 1})
			if err != nil {
				t.Fatalf("tick: %v", err)
			}
			if len(tick.DispatchedTasks) != 0 || len(tick.DispatchFailures) != 0 {
				t.Fatalf("advanced intent race must stay quietly deferred: dispatched=%#v failures=%#v", tick.DispatchedTasks, tick.DispatchFailures)
			}
			current, err := world.tasks.GetByTaskID(context.Background(), task.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			if current.Status != model.TaskStatusRunning || current.AttemptCount != 1 || current.CurrentRunID == nil {
				t.Fatalf("advanced intent must not be rolled back: %+v", current)
			}
			stored, err := world.executions.GetByRunID(context.Background(), *current.CurrentRunID)
			if err != nil {
				t.Fatalf("advanced intent was deleted: %v", err)
			}
			if stored.Status != model.AgentExecutionStatusRunning {
				t.Fatalf("advanced intent status changed: %+v", stored)
			}
			if _, err := world.runs.GetByRunID(context.Background(), *current.CurrentRunID); err != nil {
				t.Fatalf("run missing: %v", err)
			}
		})
	}
}
