package app

import (
	"context"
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
		t.Errorf("unexpected runner request while workspace is running: %s %s", r.Method, r.URL.Path)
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
