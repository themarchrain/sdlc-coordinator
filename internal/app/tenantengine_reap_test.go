package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"sdlc-coordinator/internal/controlplane"
	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/orchestrator"
)

func TestReapDisabledTenantRunnersBacksOffAndDoesNotBlockTickAll(t *testing.T) {
	ctx := context.Background()
	var requests atomic.Int32
	done := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/internal/workspace/cleanup" {
			requests.Add(1)
			select {
			case <-r.Context().Done():
			case <-done:
			}
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	defer close(done)

	control, pool, tenant, _, resolver := newDisabledReapWorld(t, server.URL)
	if _, err := pool.engineForTenant(tenant.ID); err != nil {
		t.Fatalf("warm disabled tenant engine: %v", err)
	}
	if _, err := control.RegisterRunnerInstance(ctx, nil, "active", "http://active-runner.invalid:8081"); err != nil {
		t.Fatalf("register active runner: %v", err)
	}
	if _, _, err := control.CreateTenantWithRunner(ctx, nil, controlplane.TenantInput{Slug: "active-reap", DisplayName: "Active Reap"}); err != nil {
		t.Fatalf("create active tenant: %v", err)
	}
	completed := time.Now().UTC().Add(-8 * 24 * time.Hour)
	seedDisabledTenantRun(t, resolver, tenant.ID, &model.Run{
		RunID: "run-reap-slow", TaskID: "task-reap-slow", WorkerRole: "ReviewerWorker",
		Status: model.RunStatusFailed, ExternalSystem: "agent-runner", ExternalID: "run-reap-slow",
		RunnerEndpoint: server.URL, RunnerWorkspacePath: "/work/run-reap-slow", CompletedAt: &completed,
	})

	shortCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	pool.reapDisabledTenantRunners(shortCtx)
	cancel()
	if requests.Load() != 1 {
		t.Fatalf("first disabled reap requests = %d, want 1", requests.Load())
	}
	before := requests.Load()
	start := time.Now()
	tickCtx, tickCancel := context.WithTimeout(ctx, 2*time.Second)
	if _, err := pool.tickAll(tickCtx, orchestrator.TickRequest{}); err != nil {
		tickCancel()
		t.Fatalf("tick all: %v", err)
	}
	tickCancel()
	elapsed := time.Since(start)
	if elapsed > time.Second {
		t.Fatalf("tick all waited on backed-off disabled tenant: %v", elapsed)
	}
	if requests.Load() != before {
		t.Fatalf("backed-off disabled tenant was probed again: requests=%d want=%d", requests.Load(), before)
	}
}

func TestReapDisabledTenantRunnersBackoffDoublesAndClearsOnRestore(t *testing.T) {
	ctx := context.Background()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/internal/workspace/cleanup" {
			requests.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	control, pool, tenant, _, resolver := newDisabledReapWorld(t, server.URL)
	if _, err := pool.engineForTenant(tenant.ID); err != nil {
		t.Fatalf("warm disabled tenant engine: %v", err)
	}
	current := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	pool.now = func() time.Time { return current }
	completed := current.Add(-8 * 24 * time.Hour)
	seedDisabledTenantRun(t, resolver, tenant.ID, &model.Run{
		RunID: "run-reap-fail", TaskID: "task-reap-fail", WorkerRole: "ReviewerWorker",
		Status: model.RunStatusFailed, ExternalSystem: "agent-runner", ExternalID: "run-reap-fail",
		RunnerEndpoint: server.URL, RunnerWorkspacePath: "/work/run-reap-fail", CompletedAt: &completed,
	})

	clearPurgeClaim := func() {
		handle, err := resolver.OpenUnmanaged(tenant.ID)
		if err != nil {
			t.Fatalf("open tenant store: %v", err)
		}
		if err := handle.DB.Model(&model.Run{}).Where("run_id = ?", "run-reap-fail").
			Updates(map[string]any{"artifacts_purge_started_at": nil, "artifacts_purge_claim_id": ""}).Error; err != nil {
			_ = handle.Close()
			t.Fatalf("clear purge claim: %v", err)
		}
		_ = handle.Close()
	}
	pool.reapDisabledTenantRunners(ctx)
	if requests.Load() != 1 {
		t.Fatalf("first reachable reap requests = %d, want 1", requests.Load())
	}
	clearPurgeClaim()
	current = current.Add(30 * time.Second)
	pool.reapDisabledTenantRunners(ctx)
	if requests.Load() != 1 {
		t.Fatalf("backoff window must skip disabled tenant, requests=%d", requests.Load())
	}
	current = current.Add(45 * time.Second)
	pool.reapDisabledTenantRunners(ctx)
	if requests.Load() != 2 {
		t.Fatalf("second retry after 1m backoff requests = %d, want 2", requests.Load())
	}
	clearPurgeClaim()
	current = current.Add(90 * time.Second)
	pool.reapDisabledTenantRunners(ctx)
	if requests.Load() != 2 {
		t.Fatalf("2m backoff window must skip disabled tenant, requests=%d", requests.Load())
	}
	current = current.Add(40 * time.Second)
	pool.reapDisabledTenantRunners(ctx)
	if requests.Load() != 3 {
		t.Fatalf("third retry after 2m backoff requests = %d, want 3", requests.Load())
	}

	if _, _, err := control.RestoreTenantWithRunner(ctx, nil, tenant.ID, 0); err != nil {
		t.Fatalf("restore disabled tenant: %v", err)
	}
	pool.reapDisabledTenantRunners(ctx)
	pool.reapMu.Lock()
	_, retained := pool.reapBackoff[tenant.ID]
	pool.reapMu.Unlock()
	if retained {
		t.Fatal("restored tenant backoff entry must be cleared")
	}
}

func TestReapDisabledTenantRunnersSkipsTenantRestoredToActive(t *testing.T) {
	for _, tc := range []struct {
		name           string
		restoreOnCheck int
	}{
		{name: "before cleanup starts", restoreOnCheck: 1},
		{name: "before stopping in-flight runs", restoreOnCheck: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				t.Errorf("unexpected runner request for restored tenant: %s %s", r.Method, r.URL.Path)
				w.WriteHeader(http.StatusNotFound)
			}))
			defer server.Close()

			control, pool, tenant, runner, resolver := newDisabledReapWorld(t, server.URL)
			if _, err := pool.engineForTenant(tenant.ID); err != nil {
				t.Fatalf("warm disabled tenant engine: %v", err)
			}
			_, inFlightRunID := seedDisabledTenantInFlight(t, resolver, tenant.ID, server.URL)
			old := time.Now().UTC().Add(-8 * 24 * time.Hour)
			const expiredRunID = "run-reap-expired"
			seedDisabledTenantRun(t, resolver, tenant.ID, &model.Run{
				RunID: expiredRunID, TaskID: "task-reap-expired", WorkerRole: "ReviewerWorker",
				Status: model.RunStatusFailed, ExternalSystem: "agent-runner", ExternalID: expiredRunID,
				RunnerEndpoint: server.URL, RunnerWorkspacePath: "/work/" + expiredRunID, CompletedAt: &old,
			})

			pool.reapMu.Lock()
			pool.reapBackoff[tenant.ID] = disabledTenantReapBackoff{failures: 2, retryAfter: pool.reapNow().Add(-time.Minute)}
			pool.reapMu.Unlock()
			checks := 0
			pool.beforeDisabledTenantStatusCheck = func(tenantID uint) {
				if tenantID != tenant.ID {
					return
				}
				checks++
				if checks != tc.restoreOnCheck {
					return
				}
				if _, _, err := control.RestoreTenantWithRunner(ctx, nil, tenant.ID, 0); err != nil {
					t.Fatalf("restore tenant during reap: %v", err)
				}
			}

			pool.reapDisabledTenantRunners(ctx)

			if requests.Load() != 0 {
				t.Fatalf("restored tenant must not contact its runner, requests=%d", requests.Load())
			}
			pool.reapMu.Lock()
			_, retained := pool.reapBackoff[tenant.ID]
			pool.reapMu.Unlock()
			if retained {
				t.Fatal("restored tenant backoff entry must be cleared")
			}
			current, err := control.Repository().GetTenant(ctx, tenant.ID)
			if err != nil || current.Status != controlplane.TenantStatusActive {
				t.Fatalf("tenant status = %+v err=%v, want active", current, err)
			}
			storedRunner, err := control.Repository().GetRunnerInstance(ctx, runner.ID)
			if err != nil || storedRunner.TenantID == nil || *storedRunner.TenantID != tenant.ID {
				t.Fatalf("restored tenant runner must remain bound: %+v err=%v", storedRunner, err)
			}

			handle, err := resolver.OpenUnmanaged(tenant.ID)
			if err != nil {
				t.Fatalf("open tenant store: %v", err)
			}
			defer func() { _ = handle.Close() }()
			var inFlight model.Run
			if err := handle.DB.Where("run_id = ?", inFlightRunID).Take(&inFlight).Error; err != nil {
				t.Fatalf("reload in-flight run: %v", err)
			}
			if inFlight.Status != model.RunStatusRunning || inFlight.CompletedAt != nil {
				t.Fatalf("restored tenant in-flight run must remain running: %+v", inFlight)
			}
			var inFlightTask model.Task
			if err := handle.DB.Where("task_id = ?", "task-disabled-running").Take(&inFlightTask).Error; err != nil {
				t.Fatalf("reload in-flight task: %v", err)
			}
			if inFlightTask.Status != model.TaskStatusRunning || inFlightTask.CurrentRunID == nil || *inFlightTask.CurrentRunID != inFlightRunID {
				t.Fatalf("restored tenant in-flight task must remain running: %+v", inFlightTask)
			}
			var expired model.Run
			if err := handle.DB.Where("run_id = ?", expiredRunID).Take(&expired).Error; err != nil {
				t.Fatalf("reload expired run: %v", err)
			}
			if expired.ArtifactsPurgedAt != nil || expired.ArtifactsPurgeStartedAt != nil {
				t.Fatalf("restored tenant expired run must not be purged: %+v", expired)
			}
			var stops int64
			if err := handle.DB.Model(&model.StopRequest{}).Count(&stops).Error; err != nil {
				t.Fatalf("count stop requests: %v", err)
			}
			if stops != 0 {
				t.Fatalf("restored tenant must not receive stop requests: %d", stops)
			}
		})
	}
}

func TestReapDisabledTenantRunnersShorterThanPerTenantSweepBudget(t *testing.T) {
	if disabledTenantReapBudget != 15*time.Second {
		t.Fatalf("disabled tenant reap budget = %v, want 15s", disabledTenantReapBudget)
	}
	if disabledTenantReapBudget >= tenantEngineSweepTimeout {
		t.Fatalf("disabled tenant reap budget %v must be below per-tenant budget %v", disabledTenantReapBudget, tenantEngineSweepTimeout)
	}
}
