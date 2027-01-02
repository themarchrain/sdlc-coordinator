package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"sdlc-coordinator/internal/controlplane"
	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/tenantdb"

	"go.uber.org/zap"
)

func seedReleaseGuardRun(t *testing.T, resolver *tenantdb.SqliteFileResolver, tenantID uint, run *model.Run) {
	t.Helper()
	handle, err := resolver.OpenUnmanaged(tenantID)
	if err != nil {
		t.Fatalf("open tenant store: %v", err)
	}
	defer func() { _ = handle.Close() }()
	if err := handle.DB.Create(run).Error; err != nil {
		t.Fatalf("seed guard run: %v", err)
	}
}

func TestRunnerReleaseGuardDetectsActiveAndUnpurgedRuns(t *testing.T) {
	ctx := context.Background()
	_, pool, tenant, runner, resolver := newDisabledReapWorld(t, "http://runner-a:8081")
	guard := tenantRunnerReleaseGuard{pool: pool}
	other := "http://runner-b:8081"
	if used, err := guard.EndpointsInUse(ctx, tenant.ID, []string{runner.EndpointURL, other}); err != nil || len(used) != 0 {
		t.Fatalf("clean tenant endpoints in use = %v err=%v", used, err)
	}

	run := &model.Run{
		RunID: "run-guard", TaskID: "task-guard", WorkerRole: "ReviewerWorker",
		Status: model.RunStatusRunning, RunnerEndpoint: runner.EndpointURL,
		RunnerWorkspacePath: "/work/run-guard", ExternalSystem: "agent-runner",
	}
	seedReleaseGuardRun(t, resolver, tenant.ID, run)
	used, err := guard.EndpointsInUse(ctx, tenant.ID, []string{runner.EndpointURL, other})
	if err != nil || len(used) != 1 || used[0] != runner.EndpointURL {
		t.Fatalf("running run endpoints in use = %v err=%v", used, err)
	}

	handle, err := resolver.OpenUnmanaged(tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := handle.DB.Model(&model.Run{}).Where("run_id = ?", run.RunID).Updates(map[string]any{
		"status": model.RunStatusFailed, "artifacts_purged_at": now,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := handle.DB.Create(&model.AgentExecution{
		RunID: run.RunID, ExecutionID: run.RunID, Provider: "codex-cli",
		Status: model.AgentExecutionStatusRunning, RequestHash: "hash-guard", RunnerEndpoint: other,
	}).Error; err != nil {
		t.Fatal(err)
	}
	_ = handle.Close()
	used, err = guard.EndpointsInUse(ctx, tenant.ID, []string{runner.EndpointURL, other})
	if err != nil || len(used) != 1 || used[0] != other {
		t.Fatalf("active execution endpoints in use = %v err=%v", used, err)
	}

	handle, err = resolver.OpenUnmanaged(tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := handle.DB.Model(&model.AgentExecution{}).Where("run_id = ?", run.RunID).
		Update("status", model.AgentExecutionStatusSucceeded).Error; err != nil {
		t.Fatal(err)
	}
	if err := handle.DB.Model(&model.Run{}).Where("run_id = ?", run.RunID).
		Update("artifacts_purged_at", nil).Error; err != nil {
		t.Fatal(err)
	}
	_ = handle.Close()
	used, err = guard.EndpointsInUse(ctx, tenant.ID, []string{runner.EndpointURL, other})
	if err != nil || len(used) != 1 || used[0] != runner.EndpointURL {
		t.Fatalf("unpurged workspace endpoints in use = %v err=%v", used, err)
	}

	handle, err = resolver.OpenUnmanaged(tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := handle.DB.Model(&model.Run{}).Where("run_id = ?", run.RunID).
		Update("artifacts_purged_at", now).Error; err != nil {
		t.Fatal(err)
	}
	_ = handle.Close()
	used, err = guard.EndpointsInUse(ctx, tenant.ID, []string{runner.EndpointURL, other})
	if err != nil || len(used) != 0 {
		t.Fatalf("cleaned tenant endpoints in use = %v err=%v", used, err)
	}
}

func TestRunnerReleaseGuardBlocksUnbindUntilCleanupThenAllowsRebind(t *testing.T) {
	ctx := context.Background()
	control, pool, tenant, runner, resolver := newDisabledReapWorld(t, "http://runner-a:8081")
	control.SetTenantRunnerReleaseGuard(tenantRunnerReleaseGuard{pool: pool})
	seedReleaseGuardRun(t, resolver, tenant.ID, &model.Run{
		RunID: "run-guard-unbind", TaskID: "task-guard-unbind", WorkerRole: "ReviewerWorker",
		Status: model.RunStatusRunning, RunnerEndpoint: runner.EndpointURL,
	})

	err := control.ReplaceTenantRunners(ctx, nil, tenant.ID, nil)
	if !errors.Is(err, controlplane.ErrRunnerInUse) {
		t.Fatalf("unbind with active run error = %v, want ErrRunnerInUse", err)
	}
	if stored, err := control.Repository().GetRunnerInstance(ctx, runner.ID); err != nil || stored.TenantID == nil || *stored.TenantID != tenant.ID {
		t.Fatalf("runner binding changed after rejected unbind: %+v err=%v", stored, err)
	}

	handle, err := resolver.OpenUnmanaged(tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := handle.DB.Model(&model.Run{}).Where("run_id = ?", "run-guard-unbind").Updates(map[string]any{
		"status": model.RunStatusFailed, "artifacts_purged_at": time.Now().UTC(),
	}).Error; err != nil {
		t.Fatal(err)
	}
	_ = handle.Close()
	if err := control.ReplaceTenantRunners(ctx, nil, tenant.ID, nil); err != nil {
		t.Fatalf("unbind after cleanup: %v", err)
	}
	other, assigned, err := control.CreateTenantWithRunner(ctx, nil, controlplane.TenantInput{Slug: "rebind-other", DisplayName: "Rebind Other"})
	if err != nil {
		t.Fatalf("rebind released runner to new tenant: %v", err)
	}
	if assigned == nil || assigned.ID != runner.ID || other.ID == tenant.ID {
		t.Fatalf("released runner not rebound: assigned=%+v tenant=%+v", assigned, other)
	}
}

type failingRunnerReleaseResolver struct {
	tenantdb.UnmanagedResolver
}

func (failingRunnerReleaseResolver) OpenUnmanaged(uint) (*tenantdb.Store, error) {
	return nil, errors.New("tenant database unavailable")
}

func TestRunnerReleaseGuardFailsClosedWhenTenantStoreCannotOpen(t *testing.T) {
	ctx := context.Background()
	control, _, tenant, runner, _ := newDisabledReapWorld(t, "http://runner-a:8081")
	pool := newEnginePool(failingRunnerReleaseResolver{}, control, engineShared{}, zap.NewNop())
	guard := tenantRunnerReleaseGuard{pool: pool}
	used, err := guard.EndpointsInUse(ctx, tenant.ID, []string{runner.EndpointURL})
	if err == nil || len(used) != 0 {
		t.Fatalf("unexpected result on open failure: used=%v err=%v", used, err)
	}
}
