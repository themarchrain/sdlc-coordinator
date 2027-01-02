package orchestrator

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"sdlc-coordinator/internal/model"
)

func seedCapacityDeferredRun(t *testing.T, ctx context.Context, fixture artifactCleanupFixture, workspaceRoot, runID string, completed time.Time) *model.Run {
	t.Helper()
	taskID := "task-" + runID
	task := &model.Task{
		TaskID: taskID, DedupeKey: "dedupe-" + runID, Type: "review_work", Role: "ReviewerWorker",
		Status: model.TaskStatusRetryPending,
	}
	if err := fixture.tasks.Create(ctx, task); err != nil {
		t.Fatalf("create task: %v", err)
	}
	run := &model.Run{
		RunID: runID, TaskID: taskID, WorkerRole: "ReviewerWorker",
		Status: model.RunStatusInterrupted, ExternalSystem: "agent-runner", ExternalID: runID,
		ErrorMessage: "runner capacity rejected", CompletedAt: &completed,
	}
	if err := fixture.runs.Create(ctx, run); err != nil {
		t.Fatalf("create run: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(workspaceRoot, "runs", runID, "repo"), 0o755); err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	return run
}

func TestTickPurgesExpiredCapacityDeferredRuns(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	fixture := newArtifactCleanupFixture(t, root)
	old := fixture.now.Add(-8 * 24 * time.Hour)
	run := seedCapacityDeferredRun(t, ctx, fixture, root, "run-capacity-old", old)

	result, err := fixture.orch.Tick(ctx, TickRequest{})
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if len(result.CleanedArtifacts) != 1 || result.CleanedArtifacts[0].RunID != run.RunID || !result.CleanedArtifacts[0].Purged {
		t.Fatalf("expired capacity-rejected run must be purged: %#v", result.CleanedArtifacts)
	}
	if _, err := os.Stat(filepath.Join(root, "runs", run.RunID)); !os.IsNotExist(err) {
		t.Fatalf("capacity-rejected workspace still exists: %v", err)
	}
	stored, err := fixture.runs.GetByRunID(ctx, run.RunID)
	if err != nil || stored.ArtifactsPurgedAt == nil {
		t.Fatalf("capacity-rejected run not marked purged: %+v err=%v", stored, err)
	}
}

func TestTickSkipsIneligibleCapacityDeferredRuns(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	fixture := newArtifactCleanupFixture(t, root)
	old := fixture.now.Add(-8 * 24 * time.Hour)

	seedCapacityDeferredRun(t, ctx, fixture, root, "run-capacity-fresh", fixture.now.Add(-time.Hour))
	withWriteback := seedCapacityDeferredRun(t, ctx, fixture, root, "run-capacity-writeback", old)
	if err := fixture.writebacks.Create(ctx, &model.Writeback{
		TaskID: withWriteback.TaskID, RunID: withWriteback.RunID, DedupeKey: "wb-capacity", Kind: "create_merge_request",
		ProjectID: "group/project", Status: model.WritebackStatusPending,
	}); err != nil {
		t.Fatal(err)
	}
	withEffect := seedCapacityDeferredRun(t, ctx, fixture, root, "run-capacity-effect", old)
	if err := fixture.effects.Create(ctx, &model.Effect{
		TaskID: withEffect.TaskID, RunID: withEffect.RunID, DedupeKey: "effect-capacity", Kind: "send_im_message",
		Target: "team", Status: model.EffectStatusPending,
	}); err != nil {
		t.Fatal(err)
	}
	current := seedCapacityDeferredRun(t, ctx, fixture, root, "run-capacity-current", old)
	if err := fixture.db.Model(&model.Task{}).Where("task_id = ?", current.TaskID).Update("current_run_id", current.RunID).Error; err != nil {
		t.Fatal(err)
	}
	withExecution := seedCapacityDeferredRun(t, ctx, fixture, root, "run-capacity-execution", old)
	if err := fixture.executions.Create(ctx, &model.AgentExecution{
		RunID: withExecution.RunID, ExecutionID: withExecution.RunID, Provider: "codex-cli",
		Status: model.AgentExecutionStatusFailed, RequestHash: "hash",
	}); err != nil {
		t.Fatal(err)
	}
	withStop := seedCapacityDeferredRun(t, ctx, fixture, root, "run-capacity-stopped", old)
	if err := fixture.db.Create(&model.StopRequest{
		StopID: "stop-capacity", DedupeKey: "task-stop-capacity", TaskID: withStop.TaskID, RunID: withStop.RunID,
		Scope: "task", RequestedBy: "admin", DeliveryStatus: model.StopDeliveryConfirmed,
		ConfirmationKind: model.StopConfirmationExecutionExited,
	}).Error; err != nil {
		t.Fatal(err)
	}

	result, err := fixture.orch.Tick(ctx, TickRequest{})
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if len(result.CleanedArtifacts) != 0 {
		t.Fatalf("ineligible capacity-rejected runs entered cleanup: %#v", result.CleanedArtifacts)
	}
}
