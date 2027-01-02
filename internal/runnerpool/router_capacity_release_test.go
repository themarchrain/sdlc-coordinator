package runnerpool

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/orchestrator"
	"sdlc-coordinator/internal/runner"
	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/store/repository"
	"sdlc-coordinator/internal/workspace"
)

type routerCapacityReleaseClient struct {
	endpoint     string
	createErr    error
	mu           sync.Mutex
	releaseCalls []string
}

func (c *routerCapacityReleaseClient) Create(context.Context, runner.CreateExecutionRequest) (*runner.Execution, error) {
	if c.createErr != nil {
		return nil, c.createErr
	}
	return &runner.Execution{ExecutionID: "exec", Status: runner.StatusRunning}, nil
}

func (c *routerCapacityReleaseClient) Get(_ context.Context, executionID string) (*runner.Execution, error) {
	return &runner.Execution{ExecutionID: executionID}, nil
}

func (c *routerCapacityReleaseClient) Events(context.Context, string, int64) ([]runner.Event, error) {
	return nil, nil
}

func (c *routerCapacityReleaseClient) Result(context.Context, string) (*runner.Result, error) {
	return nil, nil
}

func (c *routerCapacityReleaseClient) Cancel(_ context.Context, executionID string) (*runner.Execution, error) {
	return &runner.Execution{ExecutionID: executionID}, nil
}

func (c *routerCapacityReleaseClient) ReleaseCapacity(_ context.Context, runID string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.releaseCalls = append(c.releaseCalls, runID)
	return true, nil
}

func (c *routerCapacityReleaseClient) releaseSnapshot() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.releaseCalls...)
}

type routerCapacityPreparer struct {
	root string
	err  error
}

func (p routerCapacityPreparer) Prepare(_ context.Context, request workspace.DeveloperRequest) (*workspace.Manifest, error) {
	if p.err != nil {
		return nil, p.err
	}
	if err := os.MkdirAll(filepath.Join(p.root, "runs", request.RunID), 0o755); err != nil {
		return nil, err
	}
	return &workspace.Manifest{
		Status: workspace.ManifestStatusReady, TaskID: request.TaskID, RunID: request.RunID, Role: "DeveloperWorker", TaskType: request.TaskType,
		Repository: workspace.RepositoryManifest{InitialHeadSHA: "baseline-sha", TargetSHA: "baseline-sha"},
	}, nil
}

type routerCapacityFinalizer struct{}

func (routerCapacityFinalizer) CommitDelivery(context.Context, workspace.DeveloperCommitRequest) (*workspace.DeveloperCommitResult, error) {
	return &workspace.DeveloperCommitResult{CommitSHA: "commit-sha"}, nil
}

func (routerCapacityFinalizer) PushDelivery(context.Context, workspace.DeveloperPushRequest) (*workspace.DeveloperDelivery, error) {
	return &workspace.DeveloperDelivery{CommitSHA: "commit-sha"}, nil
}

type routerCapacityCheckpoints struct {
	record *model.DeveloperDeliveryCheckpoint
}

func (c *routerCapacityCheckpoints) RecordBaseline(_ context.Context, record *model.DeveloperDeliveryCheckpoint) error {
	c.record = record
	return nil
}

func (c *routerCapacityCheckpoints) Load(context.Context, string) (*model.DeveloperDeliveryCheckpoint, error) {
	return c.record, nil
}

func (c *routerCapacityCheckpoints) RecordCommit(context.Context, string, string) error {
	return nil
}

type routerCapacityBundlePublisher struct{}

func (routerCapacityBundlePublisher) PublishTaskBundle(_ context.Context, _, runID string, _ map[string][]byte) (string, error) {
	return "/runner/workspaces/" + runID, nil
}

type routerCapacityReleaseWorld struct {
	root        string
	task        *model.Task
	run         *model.Run
	clients     map[string]*routerCapacityReleaseClient
	coordinator *orchestrator.DeveloperRunnerCoordinator
}

func capacityRejectedHTTPError() error {
	return &runner.HTTPError{
		Method: http.MethodPost, Path: "/internal/workspace/prepare", StatusCode: http.StatusServiceUnavailable,
		Body: `{"error":{"code":"capacity_exhausted","message":"runner workspace operation capacity is exhausted"}}`,
	}
}

func newRouterCapacityReleaseWorld(t *testing.T, prepareErr, createErr error) *routerCapacityReleaseWorld {
	t.Helper()
	db, err := store.Open("file:" + model.NewID("router_capacity_release") + "?mode=memory&cache=shared")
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
	runID := "run-router-capacity-" + model.NewID("x")
	task := &model.Task{
		TaskID: "task-router-capacity", DedupeKey: "router-capacity", Type: "develop_from_issue", Role: "DeveloperWorker",
		TargetRepo: "group/project", SourceRepo: "group/project", Objective: "implement fix", AcceptanceCriteria: "tests pass",
		Status: model.TaskStatusRunning, CurrentRunID: &runID, DeliveryBranch: "agent/task-router-capacity",
		ContextJSON: `{"project":{"path":"group/project"},"repos":[{"name":"project","url":"https://gitlab.example/group/project.git","branch":"master","access":"writable"}]}`,
	}
	run := &model.Run{RunID: runID, TaskID: task.TaskID, WorkerRole: task.Role, Status: model.RunStatusRunning}
	tasks := repository.NewTaskRepository(db)
	runs := repository.NewRunRepository(db)
	if err := tasks.Create(context.Background(), task); err != nil {
		t.Fatalf("create task: %v", err)
	}
	if err := runs.Create(context.Background(), run); err != nil {
		t.Fatalf("create run: %v", err)
	}
	clients := map[string]*routerCapacityReleaseClient{}
	var clientsMu sync.Mutex
	router := NewRouter(
		&fakeTaskTenants{tenant: 7},
		&fakePoolSource{pools: map[uint][]string{7: {"http://runner-a"}}},
		func(endpoint string) orchestrator.ReviewerRunnerClient {
			clientsMu.Lock()
			defer clientsMu.Unlock()
			if client, ok := clients[endpoint]; ok {
				return client
			}
			client := &routerCapacityReleaseClient{endpoint: endpoint, createErr: createErr}
			clients[endpoint] = client
			return client
		},
	)
	root := t.TempDir()
	checkpoints := &routerCapacityCheckpoints{}
	coordinator := orchestrator.NewDeveloperRunnerCoordinator(
		tasks, runs, repository.NewAgentExecutionRepository(db),
		routerCapacityPreparer{root: root, err: prepareErr}, routerCapacityFinalizer{}, nil,
		orchestrator.ReviewerResultSubmitterFunc(func(context.Context, orchestrator.SubmitResultRequest) (*orchestrator.SubmitResultResponse, error) {
			return &orchestrator.SubmitResultResponse{}, nil
		}),
		orchestrator.ReviewerRunnerSettings{},
		orchestrator.WithTenantRunnerRouter(router),
	)
	coordinator.SetDeveloperDeliveryCheckpoints(checkpoints)
	coordinator.SetTaskBundlePublisher(routerCapacityBundlePublisher{})
	return &routerCapacityReleaseWorld{root: root, task: task, run: run, clients: clients, coordinator: coordinator}
}

func (w *routerCapacityReleaseWorld) startRequest() orchestrator.DeveloperRunnerStartRequest {
	return orchestrator.DeveloperRunnerStartRequest{
		Task: w.task, Run: w.run,
		Workspace: workspace.DeveloperRequest{
			WorkspaceRoot: w.root, Project: w.task.TargetRepo, RepositoryURL: "https://gitlab.example/group/project.git",
			TaskType: w.task.Type, TargetBranch: "master", DeliveryBranch: w.task.DeliveryBranch,
		},
		Provider: runner.ProviderConfig{Name: "codex-cli", Revision: 8}, Timeout: 30 * time.Minute,
	}
}

func TestRouterCapacityFailureReleasesReservedCapacity(t *testing.T) {
	tests := []struct {
		name       string
		prepareErr error
		createErr  error
	}{
		{name: "prepare capacity rejection", prepareErr: capacityRejectedHTTPError()},
		{name: "create capacity rejection", createErr: capacityRejectedHTTPError()},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			world := newRouterCapacityReleaseWorld(t, test.prepareErr, test.createErr)
			_, err := world.coordinator.Start(context.Background(), world.startRequest())
			if !errors.Is(err, orchestrator.ErrRunnerCapacityExhausted) {
				t.Fatalf("start err = %v, want capacity exhausted", err)
			}
			if world.run.RunnerEndpoint != "http://runner-a" {
				t.Fatalf("run endpoint = %q, want pinned router endpoint", world.run.RunnerEndpoint)
			}
			client := world.clients["http://runner-a"]
			if client == nil {
				t.Fatal("router endpoint client was not constructed")
			}
			releases := client.releaseSnapshot()
			if len(releases) != 1 || releases[0] != world.run.RunID {
				t.Fatalf("capacity releases = %#v, want [%s]", releases, world.run.RunID)
			}
		})
	}
}
