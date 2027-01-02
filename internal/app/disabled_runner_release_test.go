package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"sdlc-coordinator/internal/config"
	"sdlc-coordinator/internal/controlplane"
	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/orchestrator"
	"sdlc-coordinator/internal/runner"
	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/tenantdb"

	"go.uber.org/zap"
)

func newDisabledReapWorld(t *testing.T, runnerEndpoint string) (*controlplane.Service, *enginePool, *controlplane.Tenant, *controlplane.RunnerInstance, *tenantdb.SqliteFileResolver) {
	t.Helper()
	ctx := context.Background()
	controlDB, err := store.Open("file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "control.db")) + "?_busy_timeout=5000")
	if err != nil {
		t.Fatalf("open control db: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := controlDB.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	repository := controlplane.NewRepository(controlDB)
	if err := repository.Migrate(); err != nil {
		t.Fatalf("migrate control plane: %v", err)
	}
	control := controlplane.NewService(repository)
	resolver := tenantdb.NewSqliteFileResolver(&tenantdb.Store{DB: controlDB}, t.TempDir(), 0)
	t.Cleanup(resolver.Close)
	control.SetTenantProvisioner(&tenantStoreProvisioner{resolver: resolver})
	runner, err := control.RegisterRunnerInstance(ctx, nil, "reap runner", runnerEndpoint)
	if err != nil {
		t.Fatalf("register runner: %v", err)
	}
	tenant, _, err := control.CreateTenantWithRunner(ctx, nil, controlplane.TenantInput{Slug: "disabled-reap", DisplayName: "Disabled Reap"})
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	if _, err := control.DisableTenant(ctx, nil, tenant.ID); err != nil {
		t.Fatalf("disable tenant: %v", err)
	}
	shared := engineShared{
		cfg:               config.Config{AgentRunner: config.AgentRunnerSettings{InternalToken: "test-token"}},
		logger:            zap.NewNop(),
		resultTokenSecret: make([]byte, 32),
	}
	pool := newEnginePool(resolver, control, shared, zap.NewNop())
	t.Cleanup(pool.CloseTenantEngines)
	return control, pool, tenant, runner, resolver
}

func seedDisabledTenantRun(t *testing.T, resolver *tenantdb.SqliteFileResolver, tenantID uint, run *model.Run) {
	t.Helper()
	handle, err := resolver.OpenUnmanaged(tenantID)
	if err != nil {
		t.Fatalf("open tenant store: %v", err)
	}
	defer func() {
		if err := handle.Close(); err != nil {
			t.Fatalf("close tenant store: %v", err)
		}
	}()
	if err := handle.DB.Create(&model.Task{
		TaskID: run.TaskID, DedupeKey: run.TaskID, Type: "review_mr", Role: "ReviewerWorker", Status: model.TaskStatusBlocked,
	}).Error; err != nil {
		t.Fatalf("seed tenant task: %v", err)
	}
	if err := handle.DB.Create(run).Error; err != nil {
		t.Fatalf("seed tenant run: %v", err)
	}
}

func TestTickAllReleasesRunnerAfterDisabledTenantCleanup(t *testing.T) {
	ctx := context.Background()
	var cleanups, deletes atomic.Int32
	runnerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/internal/workspace/cleanup":
			cleanups.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/executions/"):
			deletes.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected runner request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer runnerServer.Close()

	control, pool, tenant, runner, resolver := newDisabledReapWorld(t, runnerServer.URL)
	completed := time.Now().UTC().Add(-8 * 24 * time.Hour)
	seedDisabledTenantRun(t, resolver, tenant.ID, &model.Run{
		RunID: "run-disabled-old", TaskID: "task-disabled-old", WorkerRole: "ReviewerWorker",
		Status: model.RunStatusFailed, ExternalSystem: "agent-runner", ExternalID: "run-disabled-old",
		RunnerEndpoint: runnerServer.URL, RunnerWorkspacePath: "/work/run-disabled-old",
		CompletedAt: &completed,
	})

	if _, err := pool.tickAll(ctx, orchestrator.TickRequest{}); err != nil {
		t.Fatalf("tick all: %v", err)
	}
	if cleanups.Load() != 1 || deletes.Load() != 1 {
		t.Fatalf("remote workspace cleanup calls = %d deletes = %d, want 1/1", cleanups.Load(), deletes.Load())
	}
	stored, err := control.Repository().GetRunnerInstance(ctx, runner.ID)
	if err != nil || stored.TenantID != nil {
		t.Fatalf("disabled tenant runner must be released: %+v err=%v", stored, err)
	}
	logs, total, err := control.ListAuditLogs(ctx, controlplane.AuditFilter{Action: "runner_instance.auto_released"})
	if err != nil || total != 1 || len(logs) != 1 || logs[0].ActorUserID != nil {
		t.Fatalf("auto release audit = %+v total=%d err=%v", logs, total, err)
	}
	pool.mu.Lock()
	_, cached := pool.engines[tenant.ID]
	pool.mu.Unlock()
	if cached {
		t.Fatal("released disabled tenant engine must be evicted from the pool")
	}
}

func TestTickAllKeepsRunnerWhenDisabledTenantHasResidualWorkspace(t *testing.T) {
	ctx := context.Background()
	runnerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/cancel") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		t.Errorf("unexpected runner request while workspace is residual: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer runnerServer.Close()

	control, pool, tenant, runner, resolver := newDisabledReapWorld(t, runnerServer.URL)
	seedDisabledTenantRun(t, resolver, tenant.ID, &model.Run{
		RunID: "run-disabled-running", TaskID: "task-disabled-running", WorkerRole: "ReviewerWorker",
		Status: model.RunStatusRunning, ExternalSystem: "agent-runner", ExternalID: "run-disabled-running",
		RunnerEndpoint: runnerServer.URL,
	})

	if _, err := pool.tickAll(ctx, orchestrator.TickRequest{}); err != nil {
		t.Fatalf("tick all: %v", err)
	}
	stored, err := control.Repository().GetRunnerInstance(ctx, runner.ID)
	if err != nil || stored.TenantID == nil || *stored.TenantID != tenant.ID {
		t.Fatalf("disabled tenant runner must remain bound while residual exists: %+v err=%v", stored, err)
	}
	disabled, err := control.ListDisabledTenantsWithRunners(ctx)
	if err != nil || len(disabled) != 1 || disabled[0] != tenant.ID {
		t.Fatalf("disabled tenants with runners = %v err=%v", disabled, err)
	}
}

func seedDisabledTenantInFlight(t *testing.T, resolver *tenantdb.SqliteFileResolver, tenantID uint, runnerEndpoint string) (string, string) {
	t.Helper()
	taskID, runID := "task-disabled-running", "run-disabled-running"
	handle, err := resolver.OpenUnmanaged(tenantID)
	if err != nil {
		t.Fatalf("open tenant store: %v", err)
	}
	defer func() {
		if err := handle.Close(); err != nil {
			t.Fatalf("close tenant store: %v", err)
		}
	}()
	if err := handle.DB.Create(&model.Task{
		TaskID: taskID, DedupeKey: taskID, Type: "review_mr", Role: "ReviewerWorker",
		Status: model.TaskStatusRunning, CurrentRunID: &runID,
	}).Error; err != nil {
		t.Fatalf("seed in-flight task: %v", err)
	}
	if err := handle.DB.Create(&model.Run{
		RunID: runID, TaskID: taskID, WorkerRole: "ReviewerWorker", Status: model.RunStatusRunning,
		ExternalSystem: "agent-runner", ExternalID: runID, RunnerEndpoint: runnerEndpoint,
		RunnerWorkspacePath: "/work/run-disabled-running",
	}).Error; err != nil {
		t.Fatalf("seed in-flight run: %v", err)
	}
	if err := handle.DB.Create(&model.AgentExecution{
		RunID: runID, ExecutionID: runID, Provider: "codex-cli", Status: model.AgentExecutionStatusRunning,
		RequestHash: "hash-disabled-running", RunnerEndpoint: runnerEndpoint,
	}).Error; err != nil {
		t.Fatalf("seed in-flight execution: %v", err)
	}
	return taskID, runID
}

func TestTickAllConvergesDisabledTenantInFlightAndReleasesRunner(t *testing.T) {
	ctx := context.Background()
	var cancels, cleanups, deletes atomic.Int32
	runnerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/internal/executions/") && strings.HasSuffix(r.URL.Path, "/cancel"):
			cancels.Add(1)
			var request runner.CancellationRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode cancellation request: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			executionID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/internal/executions/"), "/cancel")
			finished := time.Now().UTC()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"stop_id": request.StopID, "task_id": request.TaskID, "execution_id": executionID,
				"cancel_intent_persisted": true, "future_create_blocked": true,
				"execution_present": true, "exit_confirmed": true,
				"execution": map[string]any{
					"execution_id": executionID, "task_id": request.TaskID,
					"status": "interrupted", "request_hash": "hash-disabled-running",
					"finished_at": finished.Format(time.RFC3339Nano),
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/internal/workspace/cleanup":
			cleanups.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/executions/"):
			deletes.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected runner request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer runnerServer.Close()

	control, pool, tenant, runnerInstance, resolver := newDisabledReapWorld(t, runnerServer.URL)
	pool.shared.hotSettings = &fakeHotSettings{durations: map[string]time.Duration{controlplane.ArtifactRetentionSetting: 0}}
	taskID, runID := seedDisabledTenantInFlight(t, resolver, tenant.ID, runnerServer.URL)

	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := pool.tickAll(ctx, orchestrator.TickRequest{}); err != nil {
			t.Fatalf("tick all: %v", err)
		}
		stored, err := control.Repository().GetRunnerInstance(ctx, runnerInstance.ID)
		if err != nil {
			t.Fatalf("reload runner: %v", err)
		}
		if stored.TenantID == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("disabled tenant runner was not released: %+v cancels=%d cleanups=%d deletes=%d",
				stored, cancels.Load(), cleanups.Load(), deletes.Load())
		}
		time.Sleep(25 * time.Millisecond)
	}
	if cancels.Load() == 0 || cleanups.Load() == 0 || deletes.Load() == 0 {
		t.Fatalf("runner requests cancels=%d cleanups=%d deletes=%d", cancels.Load(), cleanups.Load(), deletes.Load())
	}
	handle, err := resolver.OpenUnmanaged(tenant.ID)
	if err != nil {
		t.Fatalf("open tenant store after release: %v", err)
	}
	defer func() { _ = handle.Close() }()
	var run model.Run
	if err := handle.DB.Where("run_id = ?", runID).First(&run).Error; err != nil || run.Status != model.RunStatusInterrupted || run.ArtifactsPurgedAt == nil {
		t.Fatalf("in-flight run not converged and purged: %+v err=%v", run, err)
	}
	var task model.Task
	if err := handle.DB.Where("task_id = ?", taskID).First(&task).Error; err != nil || task.Status != model.TaskStatusInterrupted {
		t.Fatalf("in-flight task not interrupted: %+v err=%v", task, err)
	}
	var execution model.AgentExecution
	if err := handle.DB.Where("run_id = ?", runID).First(&execution).Error; err != nil || execution.Status != model.AgentExecutionStatusInterrupted || execution.FinishedAt == nil {
		t.Fatalf("in-flight execution not converged: %+v err=%v", execution, err)
	}
	var stop model.StopRequest
	if err := handle.DB.Where("run_id = ?", runID).First(&stop).Error; err != nil || stop.RequestedBy != "system:tenant-disabled" || stop.DeliveryStatus != model.StopDeliveryConfirmed {
		t.Fatalf("stop request not confirmed: %+v err=%v", stop, err)
	}
}
