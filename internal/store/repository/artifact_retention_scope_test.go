package repository

import (
	"context"
	"sort"
	"testing"
	"time"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/store/storetest"

	"gorm.io/gorm"
)

func migrateArtifactRetentionScopeModels(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := store.Migrate(db,
		&model.Task{}, &model.Run{}, &model.AgentExecution{},
		&model.ResultSubmission{}, &model.Writeback{}, &model.Effect{},
		&model.StopRequest{}, &model.RunReviewSkill{},
		&model.DeveloperDeliveryCheckpoint{}, &model.WorkItemLease{},
		&model.ActionAdmission{}, &model.MergeGateAudit{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
}

func retentionScenarioTime() time.Time {
	return time.Date(2026, 8, 21, 12, 0, 0, 0, time.UTC)
}

type retentionScenarioRun struct {
	id           string
	repositoryID *string
	completedAt  time.Time
	withTask     bool
}

func stringPtr(value string) *string { return &value }

func retentionScenarioRuns(now time.Time) []retentionScenarioRun {
	return []retentionScenarioRun{
		{id: "run-short-4d", repositoryID: stringPtr("repo-short"), completedAt: now.Add(-96 * time.Hour), withTask: true},
		{id: "run-short-fresh", repositoryID: stringPtr("repo-short"), completedAt: now.Add(-24 * time.Hour), withTask: true},
		{id: "run-long-4d", repositoryID: stringPtr("repo-long"), completedAt: now.Add(-96 * time.Hour), withTask: true},
		{id: "run-long-8d", repositoryID: stringPtr("repo-long"), completedAt: now.Add(-192 * time.Hour), withTask: true},
		{id: "run-long-fresh", repositoryID: stringPtr("repo-long"), completedAt: now.Add(-24 * time.Hour), withTask: true},
		{id: "run-global-4d", repositoryID: stringPtr("repo-global"), completedAt: now.Add(-96 * time.Hour), withTask: true},
		{id: "run-global-8d", repositoryID: stringPtr("repo-global"), completedAt: now.Add(-192 * time.Hour), withTask: true},
		{id: "run-global-9d", repositoryID: stringPtr("repo-global"), completedAt: now.Add(-216 * time.Hour), withTask: true},
		{id: "run-null-4d", repositoryID: nil, completedAt: now.Add(-96 * time.Hour), withTask: true},
		{id: "run-null-9d", repositoryID: nil, completedAt: now.Add(-216 * time.Hour), withTask: true},
		{id: "run-ghost-4d", repositoryID: nil, completedAt: now.Add(-96 * time.Hour), withTask: false},
		{id: "run-ghost-9d", repositoryID: nil, completedAt: now.Add(-216 * time.Hour), withTask: false},
		{id: "run-excluded-10d", repositoryID: stringPtr("repo-excluded"), completedAt: now.Add(-240 * time.Hour), withTask: true},
	}
}

func retentionScopes(now time.Time) map[string]ArtifactRetentionScope {
	return map[string]ArtifactRetentionScope{
		"shorter override": {
			GlobalBefore:    now.Add(-168 * time.Hour),
			ExcludedRepoIDs: []string{"repo-short", "repo-excluded"},
			Overrides: []RepoRetentionCutoff{
				{RepositoryIDs: []string{"repo-short"}, Before: now.Add(-72 * time.Hour)},
			},
		},
		"longer override": {
			GlobalBefore:    now.Add(-48 * time.Hour),
			ExcludedRepoIDs: []string{"repo-long", "repo-excluded"},
			Overrides: []RepoRetentionCutoff{
				{RepositoryIDs: []string{"repo-long"}, Before: now.Add(-168 * time.Hour)},
			},
		},
		"multi bucket": {
			GlobalBefore:    now.Add(-48 * time.Hour),
			ExcludedRepoIDs: []string{"repo-short", "repo-long", "repo-excluded"},
			Overrides: []RepoRetentionCutoff{
				{RepositoryIDs: []string{"repo-short"}, Before: now.Add(-72 * time.Hour)},
				{RepositoryIDs: []string{"repo-long"}, Before: now.Add(-168 * time.Hour)},
			},
		},
	}
}

func retentionExpected(scopes map[string]ArtifactRetentionScope) map[string][]string {
	return map[string][]string{
		"shorter override": {
			"run-global-8d", "run-global-9d", "run-ghost-9d", "run-long-8d", "run-null-9d", "run-short-4d",
		},
		"longer override": {
			"run-ghost-4d", "run-ghost-9d", "run-global-4d", "run-global-8d", "run-global-9d",
			"run-long-8d", "run-null-4d", "run-null-9d", "run-short-4d",
		},
		"multi bucket": {
			"run-ghost-4d", "run-ghost-9d", "run-global-4d", "run-global-8d", "run-global-9d",
			"run-long-8d", "run-null-4d", "run-null-9d", "run-short-4d",
		},
	}
}

func assertRetentionCandidateSet(t *testing.T, label string, got []string, want []string) {
	t.Helper()
	gotCopy := append([]string(nil), got...)
	wantCopy := append([]string(nil), want...)
	sort.Strings(gotCopy)
	sort.Strings(wantCopy)
	if len(gotCopy) != len(wantCopy) {
		t.Fatalf("%s candidates = %v, want %v", label, gotCopy, wantCopy)
	}
	for index := range wantCopy {
		if gotCopy[index] != wantCopy[index] {
			t.Fatalf("%s candidates = %v, want %v", label, gotCopy, wantCopy)
		}
	}
}

func seedSucceededRunForRetention(t *testing.T, db *gorm.DB, run retentionScenarioRun) {
	t.Helper()
	taskID := "task-" + run.id
	if run.withTask {
		task := &model.Task{
			TaskID: taskID, DedupeKey: "dedupe-" + taskID, Type: "review_mr", Role: "ReviewerWorker",
			Status: model.TaskStatusSucceeded, RepositoryID: run.repositoryID,
		}
		if err := db.Create(task).Error; err != nil {
			t.Fatalf("create task %s: %v", taskID, err)
		}
	}
	completed := run.completedAt
	row := &model.Run{
		RunID: run.id, TaskID: taskID, WorkerRole: "ReviewerWorker",
		Status: model.RunStatusSucceeded, ExternalSystem: "agent-runner", ExternalID: run.id,
		CompletedAt: &completed,
	}
	if err := db.Create(row).Error; err != nil {
		t.Fatalf("create run %s: %v", run.id, err)
	}
	if err := db.Create(&model.AgentExecution{
		RunID: run.id, ExecutionID: run.id, Provider: "codex-cli",
		Status: model.AgentExecutionStatusSucceeded, ResultHash: "result-" + run.id,
	}).Error; err != nil {
		t.Fatalf("create execution %s: %v", run.id, err)
	}
	if err := db.Create(&model.ResultSubmission{
		TaskID: taskID, RunID: run.id, Source: "agent-runner", Role: "ReviewerWorker",
		Status: model.ResultSubmissionStatusSucceeded, PayloadHash: "payload-" + run.id,
		RawPayloadJSON: "{}", CanonicalJSON: "{}",
	}).Error; err != nil {
		t.Fatalf("create submission %s: %v", run.id, err)
	}
}

func assertArtifactRetentionScopeSucceeded(t *testing.T, db *gorm.DB) {
	t.Helper()
	migrateArtifactRetentionScopeModels(t, db)
	now := retentionScenarioTime()
	for _, run := range retentionScenarioRuns(now) {
		seedSucceededRunForRetention(t, db, run)
	}
	repo := NewRunRepository(db)
	ctx := context.Background()
	scopes := retentionScopes(now)
	expected := retentionExpected(scopes)
	for label, scope := range scopes {
		got, err := repo.ListSucceededForArtifactCleanup(ctx, scope, now, 100)
		if err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		ids := make([]string, 0, len(got))
		for _, run := range got {
			ids = append(ids, run.RunID)
		}
		assertRetentionCandidateSet(t, label, ids, expected[label])
	}
}

func TestListSucceededForArtifactCleanupArtifactRetentionScope(t *testing.T) {
	db, err := store.Open("file:retention_scope_succeeded?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	assertArtifactRetentionScopeSucceeded(t, db)
}

func TestListSucceededForArtifactCleanupArtifactRetentionScopeMySQL(t *testing.T) {
	admin := storetest.RequireMySQL(t)
	db := storetest.OpenDatabase(t, admin, "retention_scope_succeeded")
	assertArtifactRetentionScopeSucceeded(t, db)
}

func seedStoppedRunForRetention(t *testing.T, db *gorm.DB, run retentionScenarioRun) {
	t.Helper()
	taskID := "task-" + run.id
	if run.withTask {
		task := &model.Task{
			TaskID: taskID, DedupeKey: "dedupe-" + taskID, Type: "develop_from_issue", Role: "DeveloperWorker",
			Status: model.TaskStatusInterrupted, RepositoryID: run.repositoryID,
		}
		if err := db.Create(task).Error; err != nil {
			t.Fatalf("create task %s: %v", taskID, err)
		}
	}
	completed := run.completedAt
	row := &model.Run{
		RunID: run.id, TaskID: taskID, WorkerRole: "DeveloperWorker",
		Status: model.RunStatusInterrupted, CompletedAt: &completed,
	}
	if err := db.Create(row).Error; err != nil {
		t.Fatalf("create run %s: %v", run.id, err)
	}
	stop := &model.StopRequest{
		StopID: "stop-" + run.id, DedupeKey: taskID + ":stop", TaskID: taskID, RunID: run.id,
		Scope: "task", RequestedBy: "admin", RequestedAt: completed,
		DeliveryStatus: model.StopDeliveryConfirmed, ConfirmationKind: model.StopConfirmationExecutionExited,
	}
	if err := db.Create(stop).Error; err != nil {
		t.Fatalf("create stop request %s: %v", run.id, err)
	}
}

func assertArtifactRetentionScopeStopped(t *testing.T, db *gorm.DB) {
	t.Helper()
	migrateArtifactRetentionScopeModels(t, db)
	now := retentionScenarioTime()
	for _, run := range retentionScenarioRuns(now) {
		seedStoppedRunForRetention(t, db, run)
	}
	repo := NewStopRepository(db)
	ctx := context.Background()
	scopes := retentionScopes(now)
	expected := retentionExpected(scopes)
	for label, scope := range scopes {
		got, err := repo.ListCleanupReady(ctx, scope, now, 100)
		if err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		ids := make([]string, 0, len(got))
		for _, run := range got {
			ids = append(ids, run.RunID)
		}
		assertRetentionCandidateSet(t, label, ids, expected[label])
	}
}

func TestListCleanupReadyArtifactRetentionScope(t *testing.T) {
	db, err := store.Open("file:retention_scope_stopped?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	assertArtifactRetentionScopeStopped(t, db)
}

func TestListCleanupReadyArtifactRetentionScopeMySQL(t *testing.T) {
	admin := storetest.RequireMySQL(t)
	db := storetest.OpenDatabase(t, admin, "retention_scope_stopped")
	assertArtifactRetentionScopeStopped(t, db)
}

func seedFailedSnapshotRunForRetention(t *testing.T, db *gorm.DB, run retentionScenarioRun, status model.RunStatus) {
	t.Helper()
	taskID := "task-" + run.id
	if run.withTask {
		task := &model.Task{
			TaskID: taskID, DedupeKey: "dedupe-" + taskID, Type: "review_mr", Role: "ReviewerWorker",
			Status: model.TaskStatusBlocked, RepositoryID: run.repositoryID,
		}
		if err := db.Create(task).Error; err != nil {
			t.Fatalf("create task %s: %v", taskID, err)
		}
	}
	completed := run.completedAt
	row := &model.Run{
		RunID: run.id, TaskID: taskID, WorkerRole: "ReviewerWorker", Status: status,
		ExternalSystem: "agent-runner", ExternalID: run.id, CompletedAt: &completed,
		ReviewTemplateMode: model.ReviewTemplateModeApplied,
	}
	if err := db.Create(row).Error; err != nil {
		t.Fatalf("create run %s: %v", run.id, err)
	}
	if err := db.Create(&model.RunReviewSkill{RunID: run.id, FilesJSON: `{"prompt.md":"x"}`}).Error; err != nil {
		t.Fatalf("create snapshot %s: %v", run.id, err)
	}
}

func assertArtifactRetentionScopeSnapshots(t *testing.T, db *gorm.DB) {
	t.Helper()
	migrateArtifactRetentionScopeModels(t, db)
	now := retentionScenarioTime()
	for _, run := range retentionScenarioRuns(now) {
		seedFailedSnapshotRunForRetention(t, db, run, model.RunStatusFailed)
	}
	seedFailedSnapshotRunForRetention(t, db, retentionScenarioRun{id: "run-blocked-old", repositoryID: stringPtr("repo-short"), completedAt: now.Add(-96 * time.Hour), withTask: true}, model.RunStatusBlocked)
	seedFailedSnapshotRunForRetention(t, db, retentionScenarioRun{id: "run-interrupted-old", repositoryID: stringPtr("repo-short"), completedAt: now.Add(-96 * time.Hour), withTask: true}, model.RunStatusInterrupted)

	repo := NewRunRepository(db)
	ctx := context.Background()
	scopes := retentionScopes(now)
	expected := retentionExpected(scopes)
	for label, scope := range scopes {
		got, err := repo.ListReviewSkillSnapshotsForRetention(ctx, scope, 100)
		if err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		want := append([]string(nil), expected[label]...)
		want = append(want, "run-blocked-old", "run-interrupted-old")
		assertRetentionCandidateSet(t, label, got, want)
	}
}

func TestListReviewSkillSnapshotsForRetentionArtifactRetentionScope(t *testing.T) {
	db, err := store.Open("file:retention_scope_snapshots?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	assertArtifactRetentionScopeSnapshots(t, db)
}

func TestListReviewSkillSnapshotsForRetentionArtifactRetentionScopeMySQL(t *testing.T) {
	admin := storetest.RequireMySQL(t)
	db := storetest.OpenDatabase(t, admin, "retention_scope_snapshots")
	assertArtifactRetentionScopeSnapshots(t, db)
}
