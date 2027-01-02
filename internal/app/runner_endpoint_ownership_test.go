package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"sdlc-coordinator/internal/adapters/agentrunner"
	"sdlc-coordinator/internal/config"
	"sdlc-coordinator/internal/configuration"
	"sdlc-coordinator/internal/controlplane"
	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/orchestrator"
	"sdlc-coordinator/internal/registeredrepo"
	"sdlc-coordinator/internal/runnerpool"
)

func TestTenantDispatchAbortsWhenRunnerReassignedBetweenProbeAndPin(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var control *controlplane.Service
	var tenantA, tenantB *controlplane.Tenant
	var runnerA, runnerB *controlplane.RunnerInstance
	var capacityCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /internal/capacity":
			if capacityCalls.Add(1) == 1 {
				if err := control.ReplaceTenantRunners(ctx, nil, tenantA.ID, []uint{}); err != nil {
					t.Errorf("release runner from source tenant: %v", err)
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				if err := control.ReplaceTenantRunners(ctx, nil, tenantB.ID, []uint{runnerB.ID, runnerA.ID}); err != nil {
					t.Errorf("reassign runner to target tenant: %v", err)
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"busy": false, "state": "idle"})
		default:
			t.Errorf("unexpected runner request after reassignment: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	control, pool, tenantA, runnerA, resolver := newDisabledReapWorld(t, server.URL)
	if _, _, err := control.RestoreTenantWithRunner(ctx, nil, tenantA.ID, 0); err != nil {
		t.Fatalf("restore source tenant: %v", err)
	}
	var err error
	runnerB, err = control.RegisterRunnerInstance(ctx, nil, "target runner", "http://target-runner.invalid:8081")
	if err != nil {
		t.Fatalf("register target runner: %v", err)
	}
	tenantB, _, err = control.CreateTenantWithRunner(ctx, nil, controlplane.TenantInput{Slug: "reassigned-target", DisplayName: "Reassigned Target"})
	if err != nil {
		t.Fatalf("create target tenant: %v", err)
	}

	shared := pool.shared
	shared.cfg = config.Config{
		AgentRunner: config.AgentRunnerSettings{
			Provider:               "codex-cli",
			ProviderConfigRevision: 1,
			TaskTimeout:            time.Minute,
			InternalToken:          "test-token",
			Connections: map[string]config.ConnectionSettings{
				configuration.APIFormatOpenAIResponses: {
					APIFormat: configuration.APIFormatOpenAIResponses,
					BaseURL:   "https://responses.example",
					APIKey:    "synthetic-responses-key",
					Model:     "responses-model",
				},
			},
		},
	}
	shared.poolSource = runnerpool.NewControlPlanePoolSource(control)
	shared.runnerClientFactory = func(endpoint string) orchestrator.ReviewerRunnerClient {
		return agentrunner.NewClient(endpoint, nil)
	}
	pool.shared = shared

	repoID := "reassign-repo"
	handle, err := resolver.OpenUnmanaged(tenantA.ID)
	if err != nil {
		t.Fatalf("open source tenant store: %v", err)
	}
	if err := registeredrepo.NewStore(handle.DB).Create(ctx, &registeredrepo.RegisteredRepository{
		RepositoryID: repoID, DisplayName: "Reassign", Provider: "github", BaseURL: "https://forge.example",
		PathWithNamespace: "group/project", Status: registeredrepo.StatusEnabled,
	}); err != nil {
		_ = handle.Close()
		t.Fatalf("create registered repository: %v", err)
	}
	task := &model.Task{
		TaskID: "task-reassign-endpoint", DedupeKey: "task-reassign-endpoint", Type: "develop_from_issue",
		Role: "DeveloperWorker", TargetRepo: "group/project", SourceRepo: "group/project",
		RepositoryID: &repoID, DeliveryBranch: "agent/task-reassign-endpoint", Status: model.TaskStatusPending,
		ContextJSON: `{"project":{"path":"group/project"},"repos":[{"name":"project","url":"https://forge.example/group/project.git","branch":"main","access":"writable"}]}`,
	}
	if err := handle.DB.Create(task).Error; err != nil {
		_ = handle.Close()
		t.Fatalf("create pending task: %v", err)
	}
	if err := handle.Close(); err != nil {
		t.Fatalf("close source tenant store: %v", err)
	}

	engine, err := pool.engineForTenant(tenantA.ID)
	if err != nil {
		t.Fatalf("build source tenant engine: %v", err)
	}
	result, err := engine.orch.Tick(ctx, orchestrator.TickRequest{DispatchLimit: 1})
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if capacityCalls.Load() != 1 {
		t.Fatalf("capacity probe calls = %d, want 1", capacityCalls.Load())
	}
	if len(result.DispatchedTasks) != 0 || len(result.DispatchFailures) != 0 {
		t.Fatalf("reassigned endpoint must defer quietly: dispatched=%#v failures=%#v", result.DispatchedTasks, result.DispatchFailures)
	}
	var storedTask model.Task
	if err := engine.db.Where("task_id = ?", task.TaskID).Take(&storedTask).Error; err != nil {
		t.Fatalf("reload task: %v", err)
	}
	if storedTask.Status != model.TaskStatusRetryPending || storedTask.AttemptCount != 0 || storedTask.CurrentRunID != nil || storedTask.LeaseUntil != nil {
		t.Fatalf("reassigned endpoint did not roll back task: %+v", storedTask)
	}
	var runs []model.Run
	if err := engine.db.Where("task_id = ?", task.TaskID).Find(&runs).Error; err != nil {
		t.Fatalf("list runs: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("runs = %+v, want one interrupted run", runs)
	}
	if runs[0].Status != model.RunStatusInterrupted || runs[0].CompletedAt == nil || runs[0].RunnerEndpoint != "" || !strings.Contains(runs[0].ErrorMessage, orchestrator.ErrRunnerEndpointReassigned.Error()) {
		t.Fatalf("reassigned endpoint run was not rolled back cleanly: %+v", runs[0])
	}
	var intents int64
	if err := engine.db.Model(&model.AgentExecution{}).Count(&intents).Error; err != nil || intents != 0 {
		t.Fatalf("reassigned endpoint left intents=%d err=%v", intents, err)
	}
	storedRunner, err := control.Repository().GetRunnerInstance(ctx, runnerA.ID)
	if err != nil || storedRunner.TenantID == nil || *storedRunner.TenantID != tenantB.ID {
		t.Fatalf("reassigned runner must remain bound to target tenant: %+v err=%v", storedRunner, err)
	}
}
