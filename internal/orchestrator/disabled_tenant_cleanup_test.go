package orchestrator

import (
	"context"
	"errors"
	"testing"
	"time"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/store/repository"
)

func hasCleanupResult(results []ArtifactCleanupResult, runID string, purged bool) bool {
	for _, result := range results {
		if result.RunID == runID && result.Purged == purged {
			return true
		}
	}
	return false
}

func TestCleanupDisabledTenantArtifactsPurgesExpiredTerminalRuns(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	fixture := newArtifactCleanupFixture(t, root)
	if err := store.Migrate(fixture.db, &model.WorkItemLease{}); err != nil {
		t.Fatal(err)
	}
	old := fixture.now.Add(-8 * 24 * time.Hour)
	seedFailedSnapshotRun(t, ctx, fixture, "run-failed-old", model.RunStatusFailed, old)
	seedFailedSnapshotRun(t, ctx, fixture, "run-blocked-old", model.RunStatusBlocked, old)

	results, residual, err := fixture.orch.CleanupDisabledTenantArtifacts(ctx)
	if err != nil || residual {
		t.Fatalf("cleanup disabled tenant artifacts: residual=%v err=%v results=%+v", residual, err, results)
	}
	if !hasCleanupResult(results, "run-failed-old", true) || !hasCleanupResult(results, "run-blocked-old", true) {
		t.Fatalf("expired terminal runs must be purged: %+v", results)
	}
	for _, runID := range []string{"run-failed-old", "run-blocked-old"} {
		run, err := fixture.runs.GetByRunID(ctx, runID)
		if err != nil || run.ArtifactsPurgedAt == nil {
			t.Fatalf("run %s not marked purged: %+v err=%v", runID, run, err)
		}
	}
}

func TestCleanupDisabledTenantArtifactsKeepsFreshTerminalRunResidual(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	fixture := newArtifactCleanupFixture(t, root)
	if err := store.Migrate(fixture.db, &model.WorkItemLease{}); err != nil {
		t.Fatal(err)
	}
	seedFailedSnapshotRun(t, ctx, fixture, "run-failed-fresh", model.RunStatusFailed, fixture.now.Add(-time.Hour))

	results, residual, err := fixture.orch.CleanupDisabledTenantArtifacts(ctx)
	if err != nil || !residual {
		t.Fatalf("fresh terminal run must remain residual: residual=%v err=%v results=%+v", residual, err, results)
	}
	if hasCleanupResult(results, "run-failed-fresh", true) {
		t.Fatalf("fresh run must not be purged: %+v", results)
	}
}

func TestCleanupDisabledTenantArtifactsSkipsRunWithActiveDeliveryLease(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	fixture := newArtifactCleanupFixture(t, root)
	if err := store.Migrate(fixture.db, &model.WorkItemLease{}); err != nil {
		t.Fatal(err)
	}
	runID := "run-leased"
	seedFailedSnapshotRun(t, ctx, fixture, runID, model.RunStatusFailed, fixture.now.Add(-8*24*time.Hour))
	leases := repository.NewWorkItemLeaseRepository(fixture.db)
	if _, won, err := leases.Acquire(ctx, "developer-delivery:"+runID, "owner", "delivery", time.Hour); err != nil || !won {
		t.Fatalf("acquire delivery lease: won=%v err=%v", won, err)
	}

	results, residual, err := fixture.orch.CleanupDisabledTenantArtifacts(ctx)
	if err != nil || !residual {
		t.Fatalf("leased run must remain residual: residual=%v err=%v results=%+v", residual, err, results)
	}
	if hasCleanupResult(results, runID, true) {
		t.Fatalf("run with active delivery lease must not be purged: %+v", results)
	}
}

func TestCleanupDisabledTenantArtifactsTreatsCleanupErrorsAsResidual(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	fixture := newArtifactCleanupFixture(t, root)
	if err := store.Migrate(fixture.db, &model.WorkItemLease{}); err != nil {
		t.Fatal(err)
	}
	seedFailedSnapshotRun(t, ctx, fixture, "run-delete-error", model.RunStatusFailed, fixture.now.Add(-8*24*time.Hour))
	fixture.store.err = errors.New("runner delete failed")

	results, residual, err := fixture.orch.CleanupDisabledTenantArtifacts(ctx)
	if err != nil || !residual {
		t.Fatalf("cleanup error must be reported as residual: residual=%v err=%v results=%+v", residual, err, results)
	}
	reported := false
	for _, result := range results {
		if result.Error != "" {
			reported = true
		}
	}
	if !reported {
		t.Fatalf("cleanup error missing from results: %+v", results)
	}
}

func TestHasResidualWorkspacesDetectsRunningAndActiveExecution(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	fixture := newArtifactCleanupFixture(t, root)

	running := &model.Run{RunID: "run-still-running", TaskID: "task-running", WorkerRole: "DeveloperWorker", Status: model.RunStatusRunning}
	if err := fixture.runs.Create(ctx, running); err != nil {
		t.Fatal(err)
	}
	if residual, err := fixture.orch.HasResidualWorkspaces(ctx); err != nil || !residual {
		t.Fatalf("running run must be residual: residual=%v err=%v", residual, err)
	}
	if err := fixture.db.Model(&model.Run{}).Where("run_id = ?", running.RunID).Update("status", model.RunStatusFailed).Error; err != nil {
		t.Fatal(err)
	}
	if residual, err := fixture.orch.HasResidualWorkspaces(ctx); err != nil || residual {
		t.Fatalf("terminal run without workspace must not be residual: residual=%v err=%v", residual, err)
	}

	if err := fixture.executions.Create(ctx, &model.AgentExecution{
		RunID: running.RunID, ExecutionID: running.RunID, Provider: "codex-cli",
		Status: model.AgentExecutionStatusRunning, RequestHash: "hash",
	}); err != nil {
		t.Fatal(err)
	}
	if residual, err := fixture.orch.HasResidualWorkspaces(ctx); err != nil || !residual {
		t.Fatalf("active execution must be residual: residual=%v err=%v", residual, err)
	}
}
