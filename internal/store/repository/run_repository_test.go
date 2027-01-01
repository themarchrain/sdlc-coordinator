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

func TestRunRepositoryCreateAndLookup(t *testing.T) {
	db, err := store.Open("file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	if err := store.Migrate(db, &model.Run{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewRunRepository(db)
	ctx := context.Background()

	run := &model.Run{
		TaskID:     "task-001",
		WorkerRole: "DeveloperWorker",
		Status:     model.RunStatusRunning,
		InputJSON:  `{"objective":"repair upstream failure"}`,
	}

	if err := repo.Create(ctx, run); err != nil {
		t.Fatalf("create run: %v", err)
	}
	if run.RunID == "" {
		t.Fatal("expected run id to be generated")
	}

	loaded, err := repo.GetByRunID(ctx, run.RunID)
	if err != nil {
		t.Fatalf("get by run id: %v", err)
	}
	if loaded.RunID != run.RunID {
		t.Fatalf("expected run id %s, got %s", run.RunID, loaded.RunID)
	}
	if loaded.WorkerRole != "DeveloperWorker" {
		t.Fatalf("expected worker role DeveloperWorker, got %s", loaded.WorkerRole)
	}
}

func TestRunRepositoryPersistsExternalExecutionIdentity(t *testing.T) {
	db, err := store.Open("file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	if err := store.Migrate(db, &model.Run{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewRunRepository(db)
	ctx := context.Background()

	run := &model.Run{
		RunID:          "run-external-1",
		TaskID:         "task-external-1",
		WorkerRole:     "DeveloperWorker",
		Status:         model.RunStatusRunning,
		ExternalSystem: "agent-runner",
		ExternalID:     "conversation-123",
		ExternalURL:    "http://agent-runner.example/executions/conversation-123",
	}

	if err := repo.Create(ctx, run); err != nil {
		t.Fatalf("create run: %v", err)
	}

	got, err := repo.GetByRunID(ctx, "run-external-1")
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if got.ExternalSystem != "agent-runner" {
		t.Fatalf("expected external system, got %q", got.ExternalSystem)
	}
	if got.ExternalID != "conversation-123" {
		t.Fatalf("expected external id, got %q", got.ExternalID)
	}
	if got.ExternalURL != "http://agent-runner.example/executions/conversation-123" {
		t.Fatalf("expected external url, got %q", got.ExternalURL)
	}
}

func TestRunRepositoryListRunning(t *testing.T) {
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	if err := store.Migrate(db, &model.Run{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewRunRepository(db)
	ctx := context.Background()
	now := time.Date(2026, 7, 14, 10, 0, 0, 0, time.UTC)
	older := now.Add(-2 * time.Minute)
	newer := now.Add(-time.Minute)

	runs := []*model.Run{
		{
			RunID:      "run-succeeded",
			TaskID:     "task-succeeded",
			WorkerRole: "DeveloperWorker",
			Status:     model.RunStatusSucceeded,
			UpdatedAt:  older,
		},
		{
			RunID:      "run-running-newer",
			TaskID:     "task-running-newer",
			WorkerRole: "DeveloperWorker",
			Status:     model.RunStatusRunning,
			UpdatedAt:  newer,
		},
		{
			RunID:      "run-running-older",
			TaskID:     "task-running-older",
			WorkerRole: "TesterWorker",
			Status:     model.RunStatusRunning,
			UpdatedAt:  older,
		},
		{
			RunID:      "run-failed",
			TaskID:     "task-failed",
			WorkerRole: "DeveloperWorker",
			Status:     model.RunStatusFailed,
			UpdatedAt:  older,
		},
	}
	for _, run := range runs {
		if err := repo.Create(ctx, run); err != nil {
			t.Fatalf("create run %s: %v", run.RunID, err)
		}
	}

	running, err := repo.ListRunning(ctx, 10)
	if err != nil {
		t.Fatalf("list running: %v", err)
	}

	if len(running) != 2 {
		t.Fatalf("expected two running runs, got %d", len(running))
	}
	if running[0].RunID != "run-running-older" {
		t.Fatalf("expected older running run first, got %s", running[0].RunID)
	}
	if running[1].RunID != "run-running-newer" {
		t.Fatalf("expected newer running run second, got %s", running[1].RunID)
	}

	limited, err := repo.ListRunning(ctx, 1)
	if err != nil {
		t.Fatalf("list limited running: %v", err)
	}
	if len(limited) != 1 {
		t.Fatalf("expected one limited running run, got %d", len(limited))
	}
	if limited[0].RunID != "run-running-older" {
		t.Fatalf("expected limited result to keep ordering, got %s", limited[0].RunID)
	}
}

func TestRunRepositoryRotatesTerminalExecutionObservation(t *testing.T) {
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	assertTerminalExecutionObservationRotation(t, db)
}

func TestRunRepositoryRotatesTerminalExecutionObservationMySQL(t *testing.T) {
	admin := storetest.RequireMySQL(t)
	assertTerminalExecutionObservationRotation(t, storetest.OpenDatabase(t, admin, "terminal_observation"))
}

func assertTerminalExecutionObservationRotation(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := store.Migrate(db, &model.Run{}, &model.AgentExecution{}); err != nil {
		t.Fatal(err)
	}
	runs := NewRunRepository(db)
	executions := NewAgentExecutionRepository(db)
	ctx := context.Background()
	older := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	newer := older.Add(time.Minute)
	for _, item := range []struct {
		id string
		at time.Time
	}{{"old", older}, {"new", newer}} {
		if err := runs.Create(ctx, &model.Run{RunID: item.id, TaskID: "task-" + item.id, WorkerRole: "ReviewerWorker", Status: model.RunStatusSucceeded, ExternalSystem: "agent-runner", UpdatedAt: item.at}); err != nil {
			t.Fatal(err)
		}
		if err := executions.Create(ctx, &model.AgentExecution{RunID: item.id, ExecutionID: item.id, Provider: "codex-cli", Status: model.AgentExecutionStatusDispatching, RequestHash: "hash-" + item.id, LastObservedAt: &item.at}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := runs.ListTerminalWithActiveExecution(ctx, 1)
	if err != nil || len(first) != 1 || first[0].RunID != "old" {
		t.Fatalf("first observation candidate = %+v, err=%v", first, err)
	}
	if err := executions.TouchLastObservedAt(ctx, "old", newer.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	second, err := runs.ListTerminalWithActiveExecution(ctx, 1)
	if err != nil || len(second) != 1 || second[0].RunID != "new" {
		t.Fatalf("next observation candidate = %+v, err=%v", second, err)
	}
}

func TestRunRepositoryListsSucceededRunsForArtifactCleanup(t *testing.T) {
	db, err := store.Open("file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	assertRunRepositoryListsSucceededRunsForArtifactCleanup(t, db)
}

func TestRunRepositoryListsSucceededRunsForArtifactCleanupMySQL(t *testing.T) {
	admin := storetest.RequireMySQL(t)
	assertRunRepositoryListsSucceededRunsForArtifactCleanup(t, storetest.OpenDatabase(t, admin, "artifact_cleanup_order"))
}

func assertRunRepositoryListsSucceededRunsForArtifactCleanup(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := store.Migrate(db, &model.Task{}, &model.Run{}, &model.AgentExecution{}, &model.ResultSubmission{}, &model.Writeback{}, &model.Effect{}, &model.StopRequest{}, &model.DeveloperDeliveryCheckpoint{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewRunRepository(db)
	ctx := context.Background()
	now := time.Now().UTC()
	old := now.Add(-8 * 24 * time.Hour)
	recent := now.Add(-time.Hour)
	freshStarted := now.Add(-time.Minute)
	eligible := &model.Run{
		RunID: "run-old-success", TaskID: "task-1", WorkerRole: "ReviewerWorker",
		Status: model.RunStatusSucceeded, ExternalSystem: "agent-runner", CompletedAt: &old,
	}
	tooNew := &model.Run{
		RunID: "run-new-success", TaskID: "task-2", WorkerRole: "ReviewerWorker",
		Status: model.RunStatusSucceeded, ExternalSystem: "agent-runner", CompletedAt: &recent,
	}
	failed := &model.Run{
		RunID: "run-old-failed", TaskID: "task-3", WorkerRole: "ReviewerWorker",
		Status: model.RunStatusFailed, ExternalSystem: "agent-runner", CompletedAt: &old, ErrorMessage: "boom",
	}
	purged := &model.Run{
		RunID: "run-already-purged", TaskID: "task-4", WorkerRole: "ReviewerWorker",
		Status: model.RunStatusSucceeded, ExternalSystem: "agent-runner", CompletedAt: &old, ArtifactsPurgedAt: &old,
	}
	freshClaimed := &model.Run{
		RunID: "run-fresh-claim", TaskID: "task-5", WorkerRole: "ReviewerWorker",
		Status: model.RunStatusSucceeded, ExternalSystem: "agent-runner", CompletedAt: &old,
		ArtifactsPurgeStartedAt: &freshStarted, ArtifactsPurgeClaimID: "fresh",
	}
	staleStarted := now.Add(-time.Hour)
	staleCompleted := old.Add(-time.Minute)
	staleClaimed := &model.Run{
		RunID: "run-stale-claim", TaskID: "task-6", WorkerRole: "ReviewerWorker",
		Status: model.RunStatusSucceeded, ExternalSystem: "agent-runner", CompletedAt: &staleCompleted,
		ArtifactsPurgeStartedAt: &staleStarted, ArtifactsPurgeClaimID: "stale",
	}
	for _, run := range []*model.Run{eligible, tooNew, failed, purged, freshClaimed, staleClaimed} {
		if err := repo.Create(ctx, run); err != nil {
			t.Fatalf("create %s: %v", run.RunID, err)
		}
	}
	for _, run := range []*model.Run{eligible, staleClaimed} {
		id := run.RunID
		if err := db.Create(&model.AgentExecution{RunID: id, ExecutionID: id, Provider: "codex-cli", Status: model.AgentExecutionStatusSucceeded, ResultHash: "result-" + id}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&model.ResultSubmission{RunID: id, TaskID: run.TaskID, Source: "agent-runner", Role: "ReviewerWorker", Status: model.ResultSubmissionStatusSucceeded, PayloadHash: "payload-" + id, RawPayloadJSON: "{}", CanonicalJSON: "{}"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	got, err := repo.ListSucceededForArtifactCleanup(ctx, NewGlobalRetentionScope(now.Add(-7*24*time.Hour)), now.Add(-30*time.Minute), 10)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got) != 2 || got[0].RunID != "run-old-success" || got[1].RunID != "run-stale-claim" {
		t.Fatalf("expected unclaimed and stale-claimed successes, got %#v", got)
	}
}

func TestRunRepositoryArtifactCleanupRequiresControlledMergeCheckpoint(t *testing.T) {
	db, err := store.Open("file:artifact_cleanup_controlled_merge?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	assertRunRepositoryArtifactCleanupRequiresControlledMergeCheckpoint(t, db)
}

func TestRunRepositoryArtifactCleanupRequiresControlledMergeCheckpointMySQL(t *testing.T) {
	admin := storetest.RequireMySQL(t)
	assertRunRepositoryArtifactCleanupRequiresControlledMergeCheckpoint(t, storetest.OpenDatabase(t, admin, "artifact_cleanup_controlled_merge"))
}

func assertRunRepositoryArtifactCleanupRequiresControlledMergeCheckpoint(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := store.Migrate(db, &model.Task{}, &model.Run{}, &model.AgentExecution{}, &model.ResultSubmission{}, &model.Writeback{}, &model.Effect{}, &model.StopRequest{}, &model.DeveloperDeliveryCheckpoint{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewRunRepository(db)
	ctx := context.Background()
	now := time.Now().UTC()
	old := now.Add(-8 * 24 * time.Hour)
	eligibleIDs := []string{"run-controlled-up-to-date", "run-controlled-clean"}
	for _, runID := range eligibleIDs {
		run := &model.Run{
			RunID: runID, TaskID: "task-" + runID, WorkerRole: "DeveloperWorker",
			Status: model.RunStatusSucceeded, CompletedAt: &old,
		}
		if err := repo.Create(ctx, run); err != nil {
			t.Fatalf("create %s: %v", runID, err)
		}
		if err := db.Create(&model.DeveloperDeliveryCheckpoint{
			TaskID: run.TaskID, RunID: runID, TaskType: model.TaskTypeReworkMergeRequest,
			RepositoryURL: "https://gitlab.example/group/project.git", DeliveryBranch: "feature/existing",
			BaselineSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", MergeTargetSHA: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		}).Error; err != nil {
			t.Fatalf("create checkpoint %s: %v", runID, err)
		}
	}
	ineligible := []*model.Run{
		{RunID: "run-other-external", TaskID: "task-other-external", WorkerRole: "DeveloperWorker", Status: model.RunStatusSucceeded, ExternalSystem: "legacy-agent-server", CompletedAt: &old},
		{RunID: "run-missing-projection", TaskID: "task-missing-projection", WorkerRole: "DeveloperWorker", Status: model.RunStatusSucceeded, CompletedAt: &old},
		{RunID: "run-agent-without-projection", TaskID: "task-agent-without-projection", WorkerRole: "DeveloperWorker", Status: model.RunStatusSucceeded, ExternalSystem: "agent-runner", CompletedAt: &old},
		{RunID: "run-checkpoint-without-merge-target", TaskID: "task-checkpoint-without-merge-target", WorkerRole: "DeveloperWorker", Status: model.RunStatusSucceeded, CompletedAt: &old},
		{RunID: "run-checkpoint-wrong-role", TaskID: "task-checkpoint-wrong-role", WorkerRole: "ReviewerWorker", Status: model.RunStatusSucceeded, CompletedAt: &old},
		{RunID: "run-checkpoint-with-execution", TaskID: "task-checkpoint-with-execution", WorkerRole: "DeveloperWorker", Status: model.RunStatusSucceeded, CompletedAt: &old},
	}
	for _, run := range ineligible {
		if err := repo.Create(ctx, run); err != nil {
			t.Fatalf("create %s: %v", run.RunID, err)
		}
	}
	for _, checkpoint := range []*model.DeveloperDeliveryCheckpoint{
		{
			TaskID: "task-checkpoint-without-merge-target", RunID: "run-checkpoint-without-merge-target", TaskType: model.TaskTypeReworkMergeRequest,
			RepositoryURL: "https://gitlab.example/group/project.git", DeliveryBranch: "feature/existing",
			BaselineSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		},
		{
			TaskID: "task-checkpoint-wrong-role", RunID: "run-checkpoint-wrong-role", TaskType: model.TaskTypeReworkMergeRequest,
			RepositoryURL: "https://gitlab.example/group/project.git", DeliveryBranch: "feature/existing",
			BaselineSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", MergeTargetSHA: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		},
		{
			TaskID: "task-checkpoint-with-execution", RunID: "run-checkpoint-with-execution", TaskType: model.TaskTypeReworkMergeRequest,
			RepositoryURL: "https://gitlab.example/group/project.git", DeliveryBranch: "feature/existing",
			BaselineSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", MergeTargetSHA: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		},
	} {
		if err := db.Create(checkpoint).Error; err != nil {
			t.Fatalf("create checkpoint %s: %v", checkpoint.RunID, err)
		}
	}
	if err := db.Create(&model.AgentExecution{
		RunID: "run-checkpoint-with-execution", ExecutionID: "run-checkpoint-with-execution",
		Provider: "codex-cli", Status: model.AgentExecutionStatusSucceeded, ResultHash: "result",
	}).Error; err != nil {
		t.Fatal(err)
	}

	got, err := repo.ListSucceededForArtifactCleanup(ctx, NewGlobalRetentionScope(now.Add(-7*24*time.Hour)), now.Add(-30*time.Minute), 20)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	gotIDs := make(map[string]bool, len(got))
	for _, run := range got {
		gotIDs[run.RunID] = true
	}
	if len(got) != len(eligibleIDs) {
		t.Fatalf("expected only controlled merge runs, got %#v", got)
	}
	for _, runID := range eligibleIDs {
		if !gotIDs[runID] {
			t.Fatalf("controlled merge run %s missing from cleanup candidates: %#v", runID, got)
		}
	}
}
