package repository

import (
	"context"
	"testing"
	"time"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/store/storetest"

	"gorm.io/gorm"
)

func seedCapacityDeferredRetentionRun(t *testing.T, db *gorm.DB, runID string, repositoryID *string, completed time.Time, mutate func(task *model.Task, run *model.Run)) {
	t.Helper()
	taskID := "task-" + runID
	task := &model.Task{
		TaskID: taskID, DedupeKey: "dedupe-" + taskID, Type: "review_work", Role: "ReviewerWorker",
		Status: model.TaskStatusRetryPending, RepositoryID: repositoryID,
	}
	run := &model.Run{
		RunID: runID, TaskID: taskID, WorkerRole: "ReviewerWorker",
		Status: model.RunStatusInterrupted, ExternalSystem: "agent-runner", ExternalID: runID,
		ErrorMessage: "runner capacity rejected", CompletedAt: &completed,
	}
	if mutate != nil {
		mutate(task, run)
	}
	if err := db.Create(task).Error; err != nil {
		t.Fatalf("create task %s: %v", taskID, err)
	}
	if err := db.Create(run).Error; err != nil {
		t.Fatalf("create run %s: %v", runID, err)
	}
}

func assertCapacityDeferredRetentionCandidates(t *testing.T, db *gorm.DB) {
	t.Helper()
	migrateArtifactRetentionScopeModels(t, db)
	now := retentionScenarioTime()
	old := now.Add(-96 * time.Hour)
	repositoryID := "repo-short"
	seedCapacityDeferredRetentionRun(t, db, "run-capacity-eligible", &repositoryID, old, nil)
	seedCapacityDeferredRetentionRun(t, db, "run-capacity-fresh", &repositoryID, now.Add(-24*time.Hour), nil)
	seedCapacityDeferredRetentionRun(t, db, "run-capacity-current", &repositoryID, old, func(task *model.Task, run *model.Run) {
		task.CurrentRunID = &run.RunID
	})
	seedCapacityDeferredRetentionRun(t, db, "run-capacity-stop", &repositoryID, old, func(task *model.Task, run *model.Run) {
		stop := &model.StopRequest{
			StopID: "stop-" + run.RunID, DedupeKey: task.TaskID + ":stop", TaskID: task.TaskID, RunID: run.RunID,
			Scope: "task", RequestedBy: "admin", DeliveryStatus: model.StopDeliveryConfirmed,
			ConfirmationKind: model.StopConfirmationExecutionExited,
		}
		if err := db.Create(stop).Error; err != nil {
			t.Fatalf("create stop request: %v", err)
		}
	})
	seedCapacityDeferredRetentionRun(t, db, "run-capacity-execution", &repositoryID, old, func(task *model.Task, run *model.Run) {
		if err := db.Create(&model.AgentExecution{
			RunID: run.RunID, ExecutionID: run.RunID, Provider: "codex-cli",
			Status: model.AgentExecutionStatusFailed, RequestHash: "hash-" + run.RunID,
		}).Error; err != nil {
			t.Fatalf("create execution: %v", err)
		}
	})
	seedCapacityDeferredRetentionRun(t, db, "run-capacity-writeback", &repositoryID, old, func(task *model.Task, run *model.Run) {
		if err := db.Create(&model.Writeback{
			TaskID: task.TaskID, RunID: run.RunID, DedupeKey: "wb-" + run.RunID, Kind: "create_merge_request",
			ProjectID: "group/project", Status: model.WritebackStatusRunning,
		}).Error; err != nil {
			t.Fatalf("create writeback: %v", err)
		}
	})
	seedCapacityDeferredRetentionRun(t, db, "run-capacity-effect", &repositoryID, old, func(task *model.Task, run *model.Run) {
		if err := db.Create(&model.Effect{
			TaskID: task.TaskID, RunID: run.RunID, DedupeKey: "effect-" + run.RunID, Kind: "send_im_message",
			Target: "team", Status: model.EffectStatusRunning,
		}).Error; err != nil {
			t.Fatalf("create effect: %v", err)
		}
	})
	seedCapacityDeferredRetentionRun(t, db, "run-capacity-lease", &repositoryID, old, func(task *model.Task, run *model.Run) {
		if _, won, err := NewWorkItemLeaseRepository(db).Acquire(context.Background(), "developer-delivery:"+run.RunID, "owner", "op", time.Hour); err != nil || !won {
			t.Fatalf("acquire lease: won=%v err=%v", won, err)
		}
	})
	scope := ArtifactRetentionScope{
		GlobalBefore:    now.Add(-168 * time.Hour),
		ExcludedRepoIDs: []string{"repo-short"},
		Overrides:       []RepoRetentionCutoff{{RepositoryIDs: []string{"repo-short"}, Before: now.Add(-72 * time.Hour)}},
	}
	got, err := NewRunRepository(db).ListCapacityDeferredForArtifactCleanup(context.Background(), scope, now, now, 100)
	if err != nil {
		t.Fatalf("list capacity-rejected runs: %v", err)
	}
	if len(got) != 1 || got[0].RunID != "run-capacity-eligible" {
		ids := make([]string, 0, len(got))
		for _, run := range got {
			ids = append(ids, run.RunID)
		}
		t.Fatalf("capacity-rejected candidates = %v, want [run-capacity-eligible]", ids)
	}
}

func TestListCapacityDeferredForArtifactCleanup(t *testing.T) {
	db, err := store.Open("file:capacity_cleanup_scope?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	assertCapacityDeferredRetentionCandidates(t, db)
}

func TestListCapacityDeferredForArtifactCleanupMySQL(t *testing.T) {
	admin := storetest.RequireMySQL(t)
	db := storetest.OpenDatabase(t, admin, "capacity_cleanup_scope")
	assertCapacityDeferredRetentionCandidates(t, db)
}
