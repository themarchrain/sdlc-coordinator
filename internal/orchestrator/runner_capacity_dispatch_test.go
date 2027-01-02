package orchestrator

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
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

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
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

func (c *statefulCapacityClient) ReleaseCapacity(_ context.Context, runID string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.releaseCalls = append(c.releaseCalls, runID)
	return true, nil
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

func TestTickRecordsCapacityProbeAuthRejection(t *testing.T) {
	rejected := &statefulCapacityClient{
		endpoint:    "http://runner-auth",
		capacityErr: &runner.HTTPError{Method: http.MethodGet, Path: "/internal/capacity", StatusCode: http.StatusUnauthorized, Body: "unauthorized"},
	}
	router := &fakeTenantRouter{
		attempt: RunnerAttempt{Client: rejected, Endpoint: "http://runner-auth"},
		pinned:  map[string]ReviewerRunnerClient{"http://runner-auth": rejected},
	}
	world := newCapacityDispatchWorld(t, testDatabaseDSN(t), rejected, WithTenantRunnerRouter(router))
	task := world.createPendingDeveloperTask(t, "task-probe-auth")

	tick, err := world.orchestrator().Tick(context.Background(), TickRequest{DispatchLimit: 1})
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if len(tick.DispatchedTasks) != 0 || len(tick.DispatchFailures) != 1 {
		t.Fatalf("auth rejected probe must surface a dispatch failure: dispatched=%#v failures=%#v", tick.DispatchedTasks, tick.DispatchFailures)
	}
	if !strings.Contains(tick.DispatchFailures[0].Error, "HTTP 401") {
		t.Fatalf("dispatch failure lacks HTTP status: %#v", tick.DispatchFailures[0])
	}
	if strings.Contains(tick.DispatchFailures[0].Error, "runner-auth") {
		t.Fatalf("dispatch failure leaked runner endpoint: %#v", tick.DispatchFailures[0])
	}
	stored, err := world.tasks.GetByTaskID(context.Background(), task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != model.TaskStatusPending || stored.AttemptCount != 0 || stored.CurrentRunID != nil {
		t.Fatalf("rejected probe changed task: %+v", stored)
	}
	var runs int64
	if err := world.db.Model(&model.Run{}).Count(&runs).Error; err != nil {
		t.Fatal(err)
	}
	if runs != 0 {
		t.Fatalf("auth rejected probe created %d runs", runs)
	}
}

func TestTickRecordsCapacityProbeChannelClosedRejection(t *testing.T) {
	closed := &statefulCapacityClient{
		endpoint: "http://internal-runner:8091",
		capacityErr: &runner.HTTPError{
			Method: http.MethodGet, Path: "/internal/capacity", StatusCode: http.StatusServiceUnavailable,
			Body: `{"error":{"code":"channel_closed","message":"runner internal token is not configured"}}`,
		},
	}
	router := &fakeTenantRouter{
		attempt: RunnerAttempt{Client: closed, Endpoint: "http://internal-runner:8091"},
		pinned:  map[string]ReviewerRunnerClient{"http://internal-runner:8091": closed},
	}
	world := newCapacityDispatchWorld(t, testDatabaseDSN(t), closed, WithTenantRunnerRouter(router))
	task := world.createPendingDeveloperTask(t, "task-probe-channel-closed")

	tick, err := world.orchestrator().Tick(context.Background(), TickRequest{DispatchLimit: 1})
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if len(tick.DispatchedTasks) != 0 || len(tick.DispatchFailures) != 1 {
		t.Fatalf("channel_closed probe must surface a dispatch failure: dispatched=%#v failures=%#v", tick.DispatchedTasks, tick.DispatchFailures)
	}
	message := tick.DispatchFailures[0].Error
	if !strings.Contains(message, "internal channel closed") || !strings.Contains(message, "1 candidate") {
		t.Fatalf("dispatch failure lacks sanitized channel_closed diagnostic: %#v", tick.DispatchFailures[0])
	}
	if strings.Contains(message, "internal-runner") || strings.Contains(message, "8091") {
		t.Fatalf("dispatch failure leaked runner endpoint: %#v", tick.DispatchFailures[0])
	}
	stored, err := world.tasks.GetByTaskID(context.Background(), task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != model.TaskStatusPending || stored.AttemptCount != 0 || stored.CurrentRunID != nil {
		t.Fatalf("rejected probe changed task: %+v", stored)
	}
}

func TestTickRecordsEmptyRunnerPoolAndStopsRemainingDispatch(t *testing.T) {
	client := &statefulCapacityClient{endpoint: "http://runner-a"}
	router := &fakeTenantRouter{attemptErr: ErrRunnerPoolEmpty}
	world := newCapacityDispatchWorld(t, testDatabaseDSN(t), client, WithTenantRunnerRouter(router))
	first := world.createPendingDeveloperTask(t, "task-pool-empty-1")
	second := world.createPendingDeveloperTask(t, "task-pool-empty-2")

	tick, err := world.orchestrator().Tick(context.Background(), TickRequest{DispatchLimit: 2})
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if len(tick.DispatchedTasks) != 0 || len(tick.DispatchFailures) != 1 {
		t.Fatalf("empty pool must record one failure and stop: dispatched=%#v failures=%#v", tick.DispatchedTasks, tick.DispatchFailures)
	}
	if !strings.Contains(tick.DispatchFailures[0].Error, "runner pool is empty") {
		t.Fatalf("empty pool failure error = %#v", tick.DispatchFailures[0])
	}
	if router.taskCalls != 1 {
		t.Fatalf("empty pool must skip remaining tasks: taskCalls=%d", router.taskCalls)
	}
	for _, task := range []*model.Task{first, second} {
		stored, err := world.tasks.GetByTaskID(context.Background(), task.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if stored.Status != model.TaskStatusPending || stored.AttemptCount != 0 || stored.CurrentRunID != nil || stored.LeaseUntil != nil {
			t.Fatalf("empty pool changed task: %+v", stored)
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
		t.Fatalf("empty pool created runs=%d intents=%d", runs, intents)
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
				t.Fatalf("capacity race must remain retry-pending: dispatched=%#v failures=%#v", tick.DispatchedTasks, tick.DispatchFailures)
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
				t.Fatalf("capacity race must remain retry-pending: dispatched=%#v failures=%#v", tick.DispatchedTasks, tick.DispatchFailures)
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

func TestDispatchCreateCapacityRaceCleansRolledBackWorkspace(t *testing.T) {
	client := &fakeReviewerRunnerClient{createErr: capacityRejectedHTTPError()}
	world := newCapacityDispatchWorld(t, testDatabaseDSN(t), client)
	task := world.createPendingDeveloperTask(t, "task-create-capacity-cleanup")
	cleaner := fixtureRunnerWorkspace{root: world.preparer.root}
	orch := New(world.tasks, world.runs,
		WithDeveloperRunner(world.coordinator, world.settings),
		WithRunWorkspaceCleaner(cleaner),
	)
	tick, err := orch.Tick(context.Background(), TickRequest{DispatchLimit: 1})
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if len(tick.DispatchedTasks) != 0 || len(tick.DispatchFailures) != 0 {
		t.Fatalf("capacity rejection must remain retry-pending: dispatched=%#v failures=%#v", tick.DispatchedTasks, tick.DispatchFailures)
	}
	var run model.Run
	if err := world.db.Where("task_id = ?", task.TaskID).First(&run).Error; err != nil {
		t.Fatalf("load capacity-rejected run: %v", err)
	}
	if run.Status != model.RunStatusInterrupted {
		t.Fatalf("capacity-rejected run status = %s, want interrupted", run.Status)
	}
	if _, err := os.Stat(filepath.Join(world.preparer.root, "runs", run.RunID)); !os.IsNotExist(err) {
		t.Fatalf("capacity-rejected workspace still exists: %v", err)
	}
}

func TestDispatchCreateCapacityRaceKeepsAdvancedWorkspace(t *testing.T) {
	client := &fakeReviewerRunnerClient{createErr: capacityRejectedHTTPError()}
	world := newCapacityDispatchWorld(t, testDatabaseDSN(t), client)
	task := world.createPendingDeveloperTask(t, "task-create-capacity-advanced-cleanup")
	client.beforeCreate = func(request runner.CreateExecutionRequest) {
		if err := world.db.Model(&model.AgentExecution{}).
			Where("run_id = ?", request.ExecutionID).
			Update("status", model.AgentExecutionStatusRunning).Error; err != nil {
			t.Errorf("advance intent status: %v", err)
		}
	}
	cleaner := &countingWorkspaceCleaner{}
	orch := New(world.tasks, world.runs,
		WithDeveloperRunner(world.coordinator, world.settings),
		WithRunWorkspaceCleaner(cleaner),
	)
	if _, err := orch.Tick(context.Background(), TickRequest{DispatchLimit: 1}); err != nil {
		t.Fatalf("tick: %v", err)
	}
	stored, err := world.tasks.GetByTaskID(context.Background(), task.TaskID)
	if err != nil || stored.Status != model.TaskStatusRunning || stored.CurrentRunID == nil {
		t.Fatalf("advanced intent must keep task running: %+v err=%v", stored, err)
	}
	if got := cleaner.calls.Load(); got != 0 {
		t.Fatalf("advanced intent workspace must not be cleaned: calls=%d", got)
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
				t.Fatalf("advanced intent race must stay quietly retry-pending: dispatched=%#v failures=%#v", tick.DispatchedTasks, tick.DispatchFailures)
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

type capacityReviewerErrorPreparer struct{}

func (capacityReviewerErrorPreparer) Prepare(context.Context, workspace.ReviewerRequest) (*workspace.Manifest, error) {
	return nil, capacityRejectedHTTPError()
}

type capacityRoleWorld struct {
	db                 *gorm.DB
	tasks              *repository.TaskRepository
	runs               *repository.RunRepository
	executions         *repository.AgentExecutionRepository
	root               string
	createTask         func(t *testing.T, taskID string) *model.Task
	setPreparer        func(ReviewerWorkspacePreparer)
	setBundlePublisher func(TaskBundlePublisher)
	makeOrchestrator   func(opts ...Option) *Orchestrator
}

func newCapacityRoleWorld(t *testing.T, role string, client ReviewerRunnerClient, opts ...RunnerCoordinatorOption) *capacityRoleWorld {
	t.Helper()
	dsn := testDatabaseDSN(t)
	world := newCapacityDispatchWorld(t, dsn, client, opts...)
	if err := store.Migrate(world.db, &model.RunReviewSkill{}); err != nil {
		t.Fatalf("migrate review skills: %v", err)
	}
	settings := ReviewerRunnerSettings{
		ResolveRepository: stubRunnerRepository(),
		Provider:          runner.ProviderConfig{Name: "codex-cli", Revision: 8},
		TaskTimeout:       30 * time.Minute,
	}
	root := world.preparer.root
	result := &capacityRoleWorld{
		db: world.db, tasks: world.tasks, runs: world.runs, executions: world.executions, root: root,
	}
	switch role {
	case "reviewer":
		preparer := &fakeReviewerWorkspacePreparer{root: root}
		coordinator := NewReviewerRunnerCoordinator(world.tasks, world.runs, world.executions, preparer, client, &recordingResultSubmitter{}, opts...)
		coordinator.SetTaskBundlePublisher(fixtureRunnerWorkspace{root: root})
		result.setPreparer = func(p ReviewerWorkspacePreparer) { coordinator.preparer = p }
		result.setBundlePublisher = func(p TaskBundlePublisher) { coordinator.SetTaskBundlePublisher(p) }
		result.createTask = func(t *testing.T, taskID string) *model.Task {
			t.Helper()
			task := reviewerRunnerTickTask(taskID, model.TaskStatusPending)
			if err := result.tasks.Create(context.Background(), task); err != nil {
				t.Fatalf("create reviewer task: %v", err)
			}
			return task
		}
		result.makeOrchestrator = func(extra ...Option) *Orchestrator {
			base := []Option{WithReviewerRunner(coordinator, settings)}
			return New(result.tasks, result.runs, append(base, extra...)...)
		}
	case "tester":
		preparer := &testerIngressWorkspacePreparer{root: root}
		coordinator := NewTesterRunnerCoordinator(world.tasks, world.runs, world.executions, preparer, client, &recordingResultSubmitter{}, opts...)
		coordinator.SetTaskBundlePublisher(fixtureRunnerWorkspace{root: root})
		result.setPreparer = func(p ReviewerWorkspacePreparer) { coordinator.preparer = p }
		result.setBundlePublisher = func(p TaskBundlePublisher) { coordinator.SetTaskBundlePublisher(p) }
		result.createTask = func(t *testing.T, taskID string) *model.Task {
			t.Helper()
			task := testerVerificationTickTask(taskID, model.TaskStatusPending)
			if err := result.tasks.Create(context.Background(), task); err != nil {
				t.Fatalf("create tester task: %v", err)
			}
			return task
		}
		result.makeOrchestrator = func(extra ...Option) *Orchestrator {
			base := []Option{WithTesterRunner(coordinator, settings)}
			return New(result.tasks, result.runs, append(base, extra...)...)
		}
	default:
		t.Fatalf("unsupported capacity role %q", role)
	}
	return result
}

func TestReviewerAndTesterCapacityProbeSkipsBusyRunner(t *testing.T) {
	for _, role := range []string{"reviewer", "tester"} {
		t.Run(role, func(t *testing.T) {
			busy := &statefulCapacityClient{endpoint: "http://runner-a", busy: true}
			idle := &statefulCapacityClient{endpoint: "http://runner-b"}
			attempt := chainAttempts(
				RunnerAttempt{Client: busy, Endpoint: "http://runner-a"},
				RunnerAttempt{Client: idle, Endpoint: "http://runner-b"},
			)
			router := &fakeTenantRouter{
				attempt: attempt,
				pinned:  map[string]ReviewerRunnerClient{"http://runner-a": busy, "http://runner-b": idle},
			}
			world := newCapacityRoleWorld(t, role, busy, WithTenantRunnerRouter(router))
			task := world.createTask(t, "task-"+role+"-capacity-route")

			tick, err := world.makeOrchestrator().Tick(context.Background(), TickRequest{DispatchLimit: 1})
			if err != nil {
				t.Fatalf("tick: %v", err)
			}
			if len(tick.DispatchedTasks) != 1 || len(tick.DispatchFailures) != 0 {
				t.Fatalf("capacity dispatch failed: dispatched=%#v failures=%#v", tick.DispatchedTasks, tick.DispatchFailures)
			}
			if router.taskCalls != 1 {
				t.Fatalf("probe candidate was not reused: taskCalls=%d", router.taskCalls)
			}
			checksA, createsA, _ := busy.counts()
			checksB, createsB, _ := idle.counts()
			if checksA != 1 || checksB != 1 || createsA != 0 || createsB != 1 {
				t.Fatalf("probe skip busy behavior: checks=%d/%d creates=%d/%d", checksA, checksB, createsA, createsB)
			}
			storedTask, err := world.tasks.GetByTaskID(context.Background(), task.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			if storedTask.Status != model.TaskStatusRunning || storedTask.AttemptCount != 1 || storedTask.CurrentRunID == nil {
				t.Fatalf("dispatched task state = %+v", storedTask)
			}
			storedRun, err := world.runs.GetByRunID(context.Background(), *storedTask.CurrentRunID)
			if err != nil {
				t.Fatal(err)
			}
			if storedRun.Status != model.RunStatusRunning || storedRun.RunnerEndpoint != "http://runner-b" {
				t.Fatalf("dispatched run state = %+v", storedRun)
			}
		})
	}
}

func TestReviewerAndTesterPrepareCapacityDefersAndReleases(t *testing.T) {
	for _, role := range []string{"reviewer", "tester"} {
		t.Run(role, func(t *testing.T) {
			client := &statefulCapacityClient{}
			world := newCapacityRoleWorld(t, role, client)
			world.setPreparer(capacityReviewerErrorPreparer{})
			task := world.createTask(t, "task-"+role+"-prepare-capacity")

			tick, err := world.makeOrchestrator().Tick(context.Background(), TickRequest{DispatchLimit: 1})
			if err != nil {
				t.Fatalf("tick: %v", err)
			}
			if len(tick.DispatchedTasks) != 0 || len(tick.DispatchFailures) != 0 {
				t.Fatalf("prepare capacity rejection must remain retry-pending: dispatched=%#v failures=%#v", tick.DispatchedTasks, tick.DispatchFailures)
			}
			checks, creates, releases := client.counts()
			if checks != 1 || creates != 0 {
				t.Fatalf("prepare capacity behavior: checks=%d creates=%d", checks, creates)
			}
			current, err := world.tasks.GetByTaskID(context.Background(), task.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			if current.Status != model.TaskStatusRetryPending || current.AttemptCount != 0 || current.CurrentRunID != nil || current.LeaseUntil != nil {
				t.Fatalf("prepare capacity rejection did not roll back task: %+v", current)
			}
			var runs []model.Run
			if err := world.db.Where("task_id = ?", task.TaskID).Find(&runs).Error; err != nil {
				t.Fatal(err)
			}
			if len(runs) != 1 || runs[0].Status != model.RunStatusInterrupted || runs[0].CompletedAt == nil {
				t.Fatalf("prepare capacity rejection left unexpected runs: %+v", runs)
			}
			if len(releases) != 1 || releases[0] != runs[0].RunID {
				t.Fatalf("prepare capacity rejection did not release reservation: %#v", releases)
			}
			var intents int64
			if err := world.db.Model(&model.AgentExecution{}).Where("run_id = ?", runs[0].RunID).Count(&intents).Error; err != nil || intents != 0 {
				t.Fatalf("prepare capacity rejection left intents=%d err=%v", intents, err)
			}
		})
	}
}

func TestReviewerAndTesterCreateCapacityRollsBackAtomically(t *testing.T) {
	for _, role := range []string{"reviewer", "tester"} {
		t.Run(role, func(t *testing.T) {
			client := &statefulCapacityClient{createErr: capacityRejectedHTTPError()}
			world := newCapacityRoleWorld(t, role, client)
			task := world.createTask(t, "task-"+role+"-create-capacity")

			tick, err := world.makeOrchestrator().Tick(context.Background(), TickRequest{DispatchLimit: 1})
			if err != nil {
				t.Fatalf("tick: %v", err)
			}
			if len(tick.DispatchedTasks) != 0 || len(tick.DispatchFailures) != 0 {
				t.Fatalf("create capacity rejection must remain retry-pending: dispatched=%#v failures=%#v", tick.DispatchedTasks, tick.DispatchFailures)
			}
			checks, creates, releases := client.counts()
			if checks != 1 || creates != 1 {
				t.Fatalf("create capacity behavior: checks=%d creates=%d", checks, creates)
			}
			current, err := world.tasks.GetByTaskID(context.Background(), task.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			if current.Status != model.TaskStatusRetryPending || current.AttemptCount != 0 || current.CurrentRunID != nil || current.LeaseUntil != nil {
				t.Fatalf("create capacity rejection did not roll back task: %+v", current)
			}
			var runs []model.Run
			if err := world.db.Where("task_id = ?", task.TaskID).Find(&runs).Error; err != nil {
				t.Fatal(err)
			}
			if len(runs) != 1 || runs[0].Status != model.RunStatusInterrupted || runs[0].CompletedAt == nil {
				t.Fatalf("create capacity rejection left unexpected runs: %+v", runs)
			}
			var intents int64
			if err := world.db.Model(&model.AgentExecution{}).Where("run_id = ?", runs[0].RunID).Count(&intents).Error; err != nil || intents != 0 {
				t.Fatalf("create capacity rejection left dispatching intent: count=%d err=%v", intents, err)
			}
			if len(releases) != 1 || releases[0] != runs[0].RunID {
				t.Fatalf("create capacity rejection did not release reservation: %#v", releases)
			}
		})
	}
}

type capacityFailingBundlePublisher struct{}

func (capacityFailingBundlePublisher) PublishTaskBundle(context.Context, string, string, map[string][]byte) (string, error) {
	return "", capacityRejectedHTTPError()
}

func TestCapacityBundleRejectionCleansPreparedWorkspace(t *testing.T) {
	t.Run("developer", func(t *testing.T) {
		client := &statefulCapacityClient{}
		world := newCapacityDispatchWorld(t, testDatabaseDSN(t), client)
		if err := store.Migrate(world.db, &model.RunReviewSkill{}); err != nil {
			t.Fatalf("migrate review skills: %v", err)
		}
		world.coordinator.SetTaskBundlePublisher(capacityFailingBundlePublisher{})
		task := world.createPendingDeveloperTask(t, "task-developer-bundle-capacity")
		orch := New(world.tasks, world.runs,
			WithDeveloperRunner(world.coordinator, world.settings),
			WithRunWorkspaceCleaner(fixtureRunnerWorkspace{root: world.preparer.root}),
		)
		assertCapacityBundleRollback(t, world.db, world.tasks, world.runs, orch, task.TaskID, world.preparer.root, client.releaseSnapshot)
	})
	for _, role := range []string{"reviewer", "tester"} {
		t.Run(role, func(t *testing.T) {
			client := &statefulCapacityClient{}
			world := newCapacityRoleWorld(t, role, client)
			world.setBundlePublisher(capacityFailingBundlePublisher{})
			task := world.createTask(t, "task-"+role+"-bundle-capacity")
			orch := world.makeOrchestrator(WithRunWorkspaceCleaner(fixtureRunnerWorkspace{root: world.root}))
			assertCapacityBundleRollback(t, world.db, world.tasks, world.runs, orch, task.TaskID, world.root, client.releaseSnapshot)
		})
	}
}

func assertCapacityBundleRollback(t *testing.T, db *gorm.DB, tasks *repository.TaskRepository, runs *repository.RunRepository, orch *Orchestrator, taskID, workspaceRoot string, releaseCalls func() []string) {
	t.Helper()
	tick, err := orch.Tick(context.Background(), TickRequest{DispatchLimit: 1})
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if len(tick.DispatchedTasks) != 0 || len(tick.DispatchFailures) != 0 {
		t.Fatalf("bundle capacity rejection must remain retry-pending: dispatched=%#v failures=%#v", tick.DispatchedTasks, tick.DispatchFailures)
	}
	current, err := tasks.GetByTaskID(context.Background(), taskID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Status != model.TaskStatusRetryPending || current.AttemptCount != 0 || current.CurrentRunID != nil || current.LeaseUntil != nil {
		t.Fatalf("bundle capacity rejection did not roll back task: %+v", current)
	}
	var storedRun model.Run
	if err := db.Where("task_id = ?", taskID).First(&storedRun).Error; err != nil {
		t.Fatalf("load run: %v", err)
	}
	if storedRun.Status != model.RunStatusInterrupted || storedRun.CompletedAt == nil {
		t.Fatalf("bundle capacity rejection left unexpected run: %+v", storedRun)
	}
	if _, err := os.Stat(filepath.Join(workspaceRoot, "runs", storedRun.RunID)); !os.IsNotExist(err) {
		t.Fatalf("bundle-rejected workspace still exists: %v", err)
	}
	if storedRun.ArtifactsPurgedAt == nil {
		t.Fatalf("bundle-rejected workspace cleanup did not mark artifacts purged: %+v", storedRun)
	}
	releases := releaseCalls()
	if len(releases) != 1 || releases[0] != storedRun.RunID {
		t.Fatalf("bundle capacity rejection did not release reservation: %#v", releases)
	}
}

func (c *statefulCapacityClient) releaseSnapshot() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.releaseCalls...)
}

func TestCleanupRolledBackCapacityWorkspaceMarksArtifactsPurged(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := store.Migrate(db, &model.Task{}, &model.Run{}, &model.AgentExecution{}, &model.RunReviewSkill{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	tasks := repository.NewTaskRepository(db)
	runs := repository.NewRunRepository(db)
	task := &model.Task{TaskID: "task-rollback-cleanup", DedupeKey: "rollback-cleanup", Type: "develop_from_issue", Role: "DeveloperWorker", Status: model.TaskStatusRetryPending}
	if err := tasks.Create(ctx, task); err != nil {
		t.Fatalf("create task: %v", err)
	}
	completed := time.Now().UTC()
	run := &model.Run{RunID: "run-rollback-cleanup", TaskID: task.TaskID, WorkerRole: task.Role, Status: model.RunStatusInterrupted, CompletedAt: &completed, ExternalSystem: "agent-runner", RunnerWorkspacePath: "/tmp/runner/run-rollback-cleanup"}
	if err := runs.Create(ctx, run); err != nil {
		t.Fatalf("create run: %v", err)
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "runs", run.RunID), 0o755); err != nil {
		t.Fatal(err)
	}
	orch := New(tasks, runs, WithRunWorkspaceCleaner(fixtureRunnerWorkspace{root: root}))
	orch.cleanupRolledBackCapacityWorkspace(ctx, task, run)
	if _, err := os.Stat(filepath.Join(root, "runs", run.RunID)); !os.IsNotExist(err) {
		t.Fatalf("workspace still exists: %v", err)
	}
	stored, err := runs.GetByRunID(ctx, run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.ArtifactsPurgedAt == nil || stored.ArtifactsPurgeStartedAt != nil || stored.ArtifactsPurgeClaimID != "" {
		t.Fatalf("cleanup did not mark artifacts purged: %+v", stored)
	}
}

type failingWorkspaceCleaner struct {
	err     error
	calls   int
	lastCtx context.Context
	onCall  func(context.Context)
}

func (c *failingWorkspaceCleaner) RemoveRunWorkspace(ctx context.Context, _, _ string) error {
	c.calls++
	c.lastCtx = ctx
	if c.onCall != nil {
		c.onCall(ctx)
	}
	return c.err
}

func TestCleanupRolledBackCapacityWorkspaceUsesBoundedTimeoutAndKeepsMarkerOnFailure(t *testing.T) {
	if capacityRollbackCleanupTimeout != 5*time.Second {
		t.Fatalf("capacity rollback cleanup timeout = %s, want 5s", capacityRollbackCleanupTimeout)
	}
	ctx := context.Background()
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := store.Migrate(db, &model.Task{}, &model.Run{}, &model.AgentExecution{}, &model.RunReviewSkill{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	tasks := repository.NewTaskRepository(db)
	runs := repository.NewRunRepository(db)
	task := &model.Task{TaskID: "task-rollback-failure", DedupeKey: "rollback-failure", Type: "develop_from_issue", Role: "DeveloperWorker", Status: model.TaskStatusRetryPending}
	if err := tasks.Create(ctx, task); err != nil {
		t.Fatalf("create task: %v", err)
	}
	completed := time.Now().UTC()
	run := &model.Run{RunID: "run-rollback-failure", TaskID: task.TaskID, WorkerRole: task.Role, Status: model.RunStatusInterrupted, CompletedAt: &completed, ExternalSystem: "agent-runner"}
	if err := runs.Create(ctx, run); err != nil {
		t.Fatalf("create run: %v", err)
	}
	cleaner := &failingWorkspaceCleaner{err: errors.New("cleanup failed")}
	orch := New(tasks, runs, WithRunWorkspaceCleaner(cleaner))
	start := time.Now()
	orch.cleanupRolledBackCapacityWorkspace(ctx, task, run)
	if cleaner.calls != 1 {
		t.Fatalf("cleaner calls = %d, want 1", cleaner.calls)
	}
	if deadline, ok := cleaner.lastCtx.Deadline(); !ok {
		t.Fatal("cleanup context has no deadline")
	} else if remaining := deadline.Sub(start); remaining > capacityRollbackCleanupTimeout+time.Second || remaining < capacityRollbackCleanupTimeout-time.Second {
		t.Fatalf("cleanup deadline offset = %s, want ~%s", remaining, capacityRollbackCleanupTimeout)
	}
	stored, err := runs.GetByRunID(ctx, run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.ArtifactsPurgedAt != nil {
		t.Fatalf("failed cleanup must not mark artifacts purged: %+v", stored)
	}
}

func TestReleaseRunnerCapacityLogsWarnOnSkippedBranches(t *testing.T) {
	tests := []struct {
		name   string
		router TenantRunnerRouter
		client ReviewerRunnerClient
		run    *model.Run
		field  string
	}{
		{
			name:   "empty endpoint",
			router: &fakeTenantRouter{pinned: map[string]ReviewerRunnerClient{}},
			run:    &model.Run{RunID: "run-no-endpoint"},
		},
		{
			name:   "router misses endpoint client",
			router: &fakeTenantRouter{pinned: map[string]ReviewerRunnerClient{}},
			run:    &model.Run{RunID: "run-missing-client", RunnerEndpoint: "http://runner-missing"},
			field:  "endpoint",
		},
		{
			name:   "client does not implement releaser",
			client: &scriptedRunnerClient{},
			run:    &model.Run{RunID: "run-no-releaser", RunnerEndpoint: "http://runner-a"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			core, logs := observer.New(zap.WarnLevel)
			coordinator := NewAgentRunnerCoordinator(nil, nil, nil, test.client)
			coordinator.logger = zap.New(core)
			coordinator.router = test.router
			coordinator.releaseRunnerCapacity(context.Background(), test.run)
			if logs.Len() != 1 {
				t.Fatalf("warn log count = %d, want 1: %#v", logs.Len(), logs.All())
			}
			entry := logs.All()[0]
			if entry.Level != zap.WarnLevel || !strings.Contains(entry.Message, "skip runner capacity release") {
				t.Fatalf("unexpected warning log: %+v", entry)
			}
			fields := entry.ContextMap()
			if fields["run_id"] != test.run.RunID {
				t.Fatalf("warning log run_id = %v, want %s", fields["run_id"], test.run.RunID)
			}
			if test.field != "" && fields[test.field] != test.run.RunnerEndpoint {
				t.Fatalf("warning log %s = %v, want %s", test.field, fields[test.field], test.run.RunnerEndpoint)
			}
		})
	}
}
