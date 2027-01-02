package orchestrator

import (
	"context"
	"errors"
	"testing"
	"time"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/runner"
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

func TestCleanupDisabledTenantArtifactsReconcilesPendingStopWithoutInFlightRuns(t *testing.T) {
	ctx := context.Background()
	fixture := newArtifactCleanupFixture(t, t.TempDir())
	if err := store.Migrate(fixture.db, &model.ActionAdmission{}, &model.MergeGateAudit{}); err != nil {
		t.Fatalf("migrate cleanup tables: %v", err)
	}
	executionRepo := repository.NewAgentExecutionRepository(fixture.db)
	fixture.orch.stops = repository.NewStopRepository(fixture.db)
	fixture.orch.workItemLeases = repository.NewWorkItemLeaseRepository(fixture.db)
	fixture.orch.dispatchIntentSettler = executionRepo

	taskID, runID := "task-pending-stop", "run-pending-stop"
	runnerEndpoint := "http://runner-a"
	completedAt := fixture.now.Add(-time.Hour)
	if err := fixture.tasks.Create(ctx, &model.Task{
		TaskID: taskID, DedupeKey: taskID, Type: "review_mr", Role: "ReviewerWorker",
		Status: model.TaskStatusRunning, CurrentRunID: &runID,
	}); err != nil {
		t.Fatalf("create task: %v", err)
	}
	if err := fixture.runs.Create(ctx, &model.Run{
		RunID: runID, TaskID: taskID, WorkerRole: "ReviewerWorker", Status: model.RunStatusRunning,
		ExternalSystem: "agent-runner", ExternalID: runID, RunnerEndpoint: runnerEndpoint,
		RunnerWorkspacePath: "/runner/workspaces/" + runID,
	}); err != nil {
		t.Fatalf("create run: %v", err)
	}
	requestHash := "hash-" + runID
	if err := fixture.executions.Create(ctx, &model.AgentExecution{
		RunID: runID, ExecutionID: runID, Provider: "codex-cli", Status: model.AgentExecutionStatusInterrupted,
		RequestHash: requestHash, RunnerEndpoint: runnerEndpoint, FinishedAt: &completedAt,
	}); err != nil {
		t.Fatalf("create execution: %v", err)
	}
	if _, err := fixture.orch.StopRun(ctx, runID, StopActor{UserID: "system:tenant-disabled"}, "tenant disabled"); err != nil {
		t.Fatalf("stop run: %v", err)
	}
	var pending model.StopRequest
	if err := fixture.db.Where("task_id = ?", taskID).First(&pending).Error; err != nil {
		t.Fatalf("load stop request: %v", err)
	}
	if pending.DeliveryStatus != model.StopDeliveryPending {
		t.Fatalf("seeded stop delivery status = %q, want pending", pending.DeliveryStatus)
	}
	if err := fixture.db.Model(&model.StopRequest{}).Where("stop_id = ?", pending.StopID).Update("next_attempt_at", nil).Error; err != nil {
		t.Fatalf("make pending stop due: %v", err)
	}

	calls := 0
	fixture.orch.stopRunnerResolver = func(endpoint string) (StopRunnerClient, error) {
		if endpoint != runnerEndpoint {
			t.Fatalf("stop runner endpoint = %q, want %q", endpoint, runnerEndpoint)
		}
		return stopRunnerFunc(func(_ context.Context, executionID string, request runner.CancellationRequest) (*runner.CancellationAck, error) {
			calls++
			finished := fixture.now
			return &runner.CancellationAck{
				StopID: request.StopID, TaskID: request.TaskID, ExecutionID: executionID,
				CancelIntentPersisted: true, FutureCreateBlocked: true, ExecutionPresent: true, ExitConfirmed: true,
				Execution: &runner.Execution{
					ExecutionID: executionID, TaskID: request.TaskID, Status: runner.StatusInterrupted,
					RequestHash: requestHash, FinishedAt: &finished,
				},
			}, nil
		}), nil
	}

	results, _, err := fixture.orch.CleanupDisabledTenantArtifacts(ctx)
	if err != nil {
		t.Fatalf("cleanup disabled tenant artifacts: %v", err)
	}
	for _, result := range results {
		if result.Error != "" {
			t.Fatalf("cleanup returned error result: %+v", results)
		}
	}
	if calls != 1 {
		t.Fatalf("runner cancel calls = %d, want 1", calls)
	}
	var confirmed model.StopRequest
	if err := fixture.db.Where("stop_id = ?", pending.StopID).First(&confirmed).Error; err != nil {
		t.Fatalf("reload stop request: %v", err)
	}
	if confirmed.DeliveryStatus != model.StopDeliveryConfirmed || confirmed.ConfirmationKind != model.StopConfirmationExecutionExited || confirmed.LastError != "" {
		t.Fatalf("pending stop not confirmed: %+v", confirmed)
	}
}

func TestCleanupDisabledTenantArtifactsReportsResidualWhenTenantRestored(t *testing.T) {
	for _, tc := range []struct {
		name            string
		restoredOnCheck int
	}{
		{name: "before cleanup starts", restoredOnCheck: 1},
		{name: "before stopping in-flight runs", restoredOnCheck: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			fixture := newArtifactCleanupFixture(t, t.TempDir())
			if err := store.Migrate(fixture.db, &model.ActionAdmission{}, &model.MergeGateAudit{}); err != nil {
				t.Fatalf("migrate cleanup tables: %v", err)
			}
			executionRepo := repository.NewAgentExecutionRepository(fixture.db)
			fixture.orch.stops = repository.NewStopRepository(fixture.db)
			fixture.orch.workItemLeases = repository.NewWorkItemLeaseRepository(fixture.db)
			fixture.orch.dispatchIntentSettler = executionRepo

			const taskID, runID = "task-restored", "run-restored"
			currentRunID := runID
			if err := fixture.tasks.Create(ctx, &model.Task{
				TaskID: taskID, DedupeKey: taskID, Type: "review_mr", Role: "ReviewerWorker",
				Status: model.TaskStatusRunning, CurrentRunID: &currentRunID,
			}); err != nil {
				t.Fatalf("create task: %v", err)
			}
			inFlight := &model.Run{
				RunID: runID, TaskID: taskID, WorkerRole: "ReviewerWorker", Status: model.RunStatusRunning,
				RunnerEndpoint: "http://runner-a", ExternalID: runID,
			}
			if err := fixture.runs.Create(ctx, inFlight); err != nil {
				t.Fatalf("create run: %v", err)
			}
			if err := executionRepo.Create(ctx, &model.AgentExecution{
				RunID: runID, ExecutionID: runID, Provider: "codex-cli", Status: model.AgentExecutionStatusRunning,
				RequestHash: "hash-" + runID, RunnerEndpoint: "http://runner-a",
			}); err != nil {
				t.Fatalf("create execution: %v", err)
			}
			const expiredRunID = "run-restored-expired"
			seedFailedSnapshotRun(t, ctx, fixture, expiredRunID, model.RunStatusFailed, fixture.now.Add(-8*24*time.Hour))

			checks := 0
			results, residual, err := fixture.orch.CleanupDisabledTenantArtifacts(ctx, func(context.Context) (bool, error) {
				checks++
				return checks < tc.restoredOnCheck, nil
			})
			if err != nil || !residual {
				t.Fatalf("restored tenant cleanup must report residual without error: residual=%v err=%v results=%+v", residual, err, results)
			}
			stored, err := fixture.runs.GetByRunID(ctx, runID)
			if err != nil || stored.Status != model.RunStatusRunning || stored.CompletedAt != nil {
				t.Fatalf("restored tenant in-flight run must remain running: %+v err=%v", stored, err)
			}
			expired, err := fixture.runs.GetByRunID(ctx, expiredRunID)
			if err != nil || expired.ArtifactsPurgedAt != nil {
				t.Fatalf("restored tenant expired run must not be purged: %+v err=%v", expired, err)
			}
			var stops int64
			if err := fixture.db.Model(&model.StopRequest{}).Count(&stops).Error; err != nil {
				t.Fatalf("count stop requests: %v", err)
			}
			if stops != 0 {
				t.Fatalf("restored tenant must not receive stop requests: %d", stops)
			}
			if len(fixture.store.deleted) != 0 {
				t.Fatalf("restored tenant must not delete artifacts: %v", fixture.store.deleted)
			}
		})
	}
}

func TestCleanupDisabledTenantArtifactsStopsInFlightRuns(t *testing.T) {
	ctx := context.Background()
	fixture := newArtifactCleanupFixture(t, t.TempDir())
	if err := store.Migrate(fixture.db, &model.ActionAdmission{}, &model.MergeGateAudit{}); err != nil {
		t.Fatalf("migrate cleanup tables: %v", err)
	}
	executionRepo := repository.NewAgentExecutionRepository(fixture.db)
	fixture.orch.stops = repository.NewStopRepository(fixture.db)
	fixture.orch.workItemLeases = repository.NewWorkItemLeaseRepository(fixture.db)
	fixture.orch.dispatchIntentSettler = executionRepo

	seedInFlight := func(suffix string, executionStatus model.AgentExecutionStatus) (*model.Task, *model.Run) {
		taskID, runID := "task-"+suffix, "run-"+suffix
		if err := fixture.tasks.Create(ctx, &model.Task{
			TaskID: taskID, DedupeKey: taskID, Type: "review_mr", Role: "ReviewerWorker",
			Status: model.TaskStatusRunning, CurrentRunID: &runID,
		}); err != nil {
			t.Fatalf("create task %s: %v", suffix, err)
		}
		run := &model.Run{
			RunID: runID, TaskID: taskID, WorkerRole: "ReviewerWorker", Status: model.RunStatusRunning,
			RunnerEndpoint: "http://runner-a", ExternalID: runID,
		}
		if err := fixture.runs.Create(ctx, run); err != nil {
			t.Fatalf("create run %s: %v", suffix, err)
		}
		if err := executionRepo.Create(ctx, &model.AgentExecution{
			RunID: runID, ExecutionID: runID, Provider: "codex-cli", Status: executionStatus,
			RequestHash: "hash-" + suffix, RunnerEndpoint: "http://runner-a",
		}); err != nil {
			t.Fatalf("create execution %s: %v", suffix, err)
		}
		return &model.Task{TaskID: taskID}, run
	}
	_, dispatchRun := seedInFlight("dispatch", model.AgentExecutionStatusDispatching)
	_, runningRun := seedInFlight("running", model.AgentExecutionStatusRunning)

	now := fixture.now
	fixture.orch.stopRunnerResolver = func(string) (StopRunnerClient, error) {
		return stopRunnerFunc(func(_ context.Context, executionID string, request runner.CancellationRequest) (*runner.CancellationAck, error) {
			if executionID == "run-dispatch" {
				return nil, errors.New("runner offline")
			}
			finished := now
			return &runner.CancellationAck{
				StopID: request.StopID, TaskID: request.TaskID, ExecutionID: executionID,
				CancelIntentPersisted: true, FutureCreateBlocked: true, ExecutionPresent: true, ExitConfirmed: true,
				Execution: &runner.Execution{
					ExecutionID: executionID, TaskID: request.TaskID, Status: runner.StatusInterrupted,
					RequestHash: "hash-running", FinishedAt: &finished,
				},
			}, nil
		}), nil
	}

	results, residual, err := fixture.orch.CleanupDisabledTenantArtifacts(ctx)
	if err != nil {
		t.Fatalf("cleanup disabled tenant artifacts: %v", err)
	}
	if residual {
		t.Fatalf("stopped in-flight runs must not remain residual: results=%+v", results)
	}
	for _, run := range []*model.Run{dispatchRun, runningRun} {
		stored, err := fixture.runs.GetByRunID(ctx, run.RunID)
		if err != nil {
			t.Fatalf("reload run %s: %v", run.RunID, err)
		}
		if stored.Status != model.RunStatusInterrupted || stored.CompletedAt == nil {
			t.Fatalf("run %s not converged to interrupted: %+v", run.RunID, stored)
		}
	}
	var stops []model.StopRequest
	if err := fixture.db.Where("requested_by = ?", "system:tenant-disabled").Order("task_id ASC").Find(&stops).Error; err != nil {
		t.Fatalf("list stop requests: %v", err)
	}
	if len(stops) != 2 {
		t.Fatalf("stop requests = %+v, want 2", stops)
	}
	for _, stop := range stops {
		if stop.Reason != "tenant disabled" {
			t.Fatalf("stop reason = %q, want tenant disabled", stop.Reason)
		}
	}
	dispatchExecution, err := executionRepo.GetByRunID(ctx, dispatchRun.RunID)
	if err != nil || dispatchExecution.Status != model.AgentExecutionStatusInterrupted || dispatchExecution.ErrorCode != "dispatch_intent_orphaned" {
		t.Fatalf("orphaned dispatch intent not settled: %+v err=%v", dispatchExecution, err)
	}
	runningExecution, err := executionRepo.GetByRunID(ctx, runningRun.RunID)
	if err != nil || runningExecution.Status != model.AgentExecutionStatusInterrupted || runningExecution.FinishedAt == nil {
		t.Fatalf("running execution not converged: %+v err=%v", runningExecution, err)
	}
}
