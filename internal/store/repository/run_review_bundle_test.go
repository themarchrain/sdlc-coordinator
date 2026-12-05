package repository

import (
	"context"
	"errors"
	"testing"
	"time"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/store"

	"gorm.io/gorm"
)

func openRunBundleTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.Task{}, &model.Run{}, &model.RunReviewSkill{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func seedReviewerRun(t *testing.T, db *gorm.DB, runID, mode string, current bool) *model.Run {
	t.Helper()
	taskID := "task-" + runID
	currentRun := runID
	if !current {
		currentRun = "run-other"
	}
	task := &model.Task{TaskID: taskID, DedupeKey: "dedupe-" + runID, Status: model.TaskStatusRunning, CurrentRunID: &currentRun}
	if err := db.Create(task).Error; err != nil {
		t.Fatalf("create task: %v", err)
	}
	run := &model.Run{
		RunID: runID, TaskID: taskID, WorkerRole: "ReviewerWorker", Status: model.RunStatusRunning,
		ReviewTemplateMode: mode,
	}
	if err := db.Create(run).Error; err != nil {
		t.Fatalf("create run: %v", err)
	}
	return run
}

func appliedDecision() model.ReviewBundleDecision {
	return model.ReviewBundleDecision{
		Mode:             model.ReviewTemplateModeApplied,
		TemplateID:       "rtpl_1",
		TemplateName:     "Go 代码审查",
		TemplateRevision: 2,
		TemplateHash:     "hash-2",
		Files: map[string]string{
			"task-context.json":                     "{}",
			"result-schema.json":                    "{}",
			"prompt.md":                             "prompt with template\n",
			"review-skills/go-code-review/SKILL.md": "# Review\n",
		},
	}
}

func TestPinReviewerBundleRequiresPendingCurrentRun(t *testing.T) {
	db := openRunBundleTestDB(t)
	runs := NewRunRepository(db)
	ctx := context.Background()
	run := seedReviewerRun(t, db, "run-pin", model.ReviewTemplateModePending, true)

	decision := appliedDecision()
	if err := runs.PinReviewerBundle(ctx, run.RunID, decision); err != nil {
		t.Fatalf("pin: %v", err)
	}
	loaded, err := runs.LoadReviewerBundle(ctx, run.RunID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.Mode != model.ReviewTemplateModeApplied || loaded.TemplateID != decision.TemplateID ||
		loaded.TemplateRevision != decision.TemplateRevision || loaded.Files["prompt.md"] != decision.Files["prompt.md"] {
		t.Fatalf("loaded decision = %+v", loaded)
	}
	if err := runs.PinReviewerBundle(ctx, run.RunID, decision); !errors.Is(err, ErrReviewBundleNotPinnable) {
		t.Fatalf("second pin err = %v, want ErrReviewBundleNotPinnable", err)
	}

	stale := seedReviewerRun(t, db, "run-stale", model.ReviewTemplateModePending, false)
	if err := runs.PinReviewerBundle(ctx, stale.RunID, decision); !errors.Is(err, ErrReviewBundleNotPinnable) {
		t.Fatalf("non-current run pin err = %v, want ErrReviewBundleNotPinnable", err)
	}

	legacy := seedReviewerRun(t, db, "run-legacy", "", true)
	if err := runs.PinReviewerBundle(ctx, legacy.RunID, decision); !errors.Is(err, ErrReviewBundleNotPinnable) {
		t.Fatalf("legacy run pin err = %v, want ErrReviewBundleNotPinnable", err)
	}
}

func TestPinReviewerBundleGenericSkipsSnapshot(t *testing.T) {
	db := openRunBundleTestDB(t)
	runs := NewRunRepository(db)
	ctx := context.Background()
	run := seedReviewerRun(t, db, "run-generic", model.ReviewTemplateModePending, true)

	if err := runs.PinReviewerBundle(ctx, run.RunID, model.ReviewBundleDecision{Mode: model.ReviewTemplateModeGeneric}); err != nil {
		t.Fatalf("pin generic: %v", err)
	}
	loaded, err := runs.LoadReviewerBundle(ctx, run.RunID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.Mode != model.ReviewTemplateModeGeneric || len(loaded.Files) != 0 {
		t.Fatalf("loaded = %+v", loaded)
	}
	var count int64
	if err := db.Model(&model.RunReviewSkill{}).Where("run_id = ?", run.RunID).Count(&count).Error; err != nil {
		t.Fatalf("count snapshot: %v", err)
	}
	if count != 0 {
		t.Fatalf("generic run stored %d snapshot rows", count)
	}
}

func TestLoadReviewerBundleRejectsMissingOrCorruptSnapshot(t *testing.T) {
	db := openRunBundleTestDB(t)
	runs := NewRunRepository(db)
	ctx := context.Background()

	missing := seedReviewerRun(t, db, "run-missing", model.ReviewTemplateModeApplied, true)
	if _, err := runs.LoadReviewerBundle(ctx, missing.RunID); !errors.Is(err, ErrReviewBundleSnapshotMissing) {
		t.Fatalf("missing snapshot err = %v, want ErrReviewBundleSnapshotMissing", err)
	}

	corrupt := seedReviewerRun(t, db, "run-corrupt", model.ReviewTemplateModeFallback, true)
	if err := db.Create(&model.RunReviewSkill{RunID: corrupt.RunID, FilesJSON: "not-json"}).Error; err != nil {
		t.Fatalf("create corrupt snapshot: %v", err)
	}
	if _, err := runs.LoadReviewerBundle(ctx, corrupt.RunID); !errors.Is(err, ErrReviewBundleSnapshotMissing) {
		t.Fatalf("corrupt snapshot err = %v, want ErrReviewBundleSnapshotMissing", err)
	}

	incomplete := seedReviewerRun(t, db, "run-incomplete", model.ReviewTemplateModeApplied, true)
	if err := db.Create(&model.RunReviewSkill{RunID: incomplete.RunID, FilesJSON: `{"prompt.md":"x"}`}).Error; err != nil {
		t.Fatalf("create incomplete snapshot: %v", err)
	}
	if _, err := runs.LoadReviewerBundle(ctx, incomplete.RunID); !errors.Is(err, ErrReviewBundleSnapshotMissing) {
		t.Fatalf("incomplete snapshot err = %v, want ErrReviewBundleSnapshotMissing", err)
	}
}

func TestCompleteArtifactsPurgingRemovesReviewerSnapshot(t *testing.T) {
	db := openRunBundleTestDB(t)
	runs := NewRunRepository(db)
	ctx := context.Background()
	now := time.Now().UTC()

	run := seedReviewerRun(t, db, "run-purge", model.ReviewTemplateModeApplied, true)
	other := seedReviewerRun(t, db, "run-keep", model.ReviewTemplateModeApplied, true)
	for _, item := range []*model.RunReviewSkill{
		{RunID: run.RunID, FilesJSON: `{"task-context.json":"{}","result-schema.json":"{}","prompt.md":"x"}`},
		{RunID: other.RunID, FilesJSON: `{"task-context.json":"{}","result-schema.json":"{}","prompt.md":"y"}`},
	} {
		if err := db.Create(item).Error; err != nil {
			t.Fatalf("create snapshot: %v", err)
		}
	}

	claimed, err := runs.MarkArtifactsPurgingIfUnclean(ctx, run.RunID, "claim-1", now, now.Add(-time.Hour))
	if err != nil || !claimed {
		t.Fatalf("mark purging: claimed=%v err=%v", claimed, err)
	}
	completed, err := runs.CompleteArtifactsPurging(ctx, run.RunID, "claim-wrong", now)
	if err != nil || completed {
		t.Fatalf("wrong claim: completed=%v err=%v", completed, err)
	}
	if count := snapshotCount(t, db, run.RunID); count != 1 {
		t.Fatalf("snapshot after wrong claim = %d, want 1", count)
	}

	completed, err = runs.CompleteArtifactsPurging(ctx, run.RunID, "claim-1", now)
	if err != nil || !completed {
		t.Fatalf("complete: completed=%v err=%v", completed, err)
	}
	if count := snapshotCount(t, db, run.RunID); count != 0 {
		t.Fatalf("snapshot after purge = %d, want 0", count)
	}
	if count := snapshotCount(t, db, other.RunID); count != 1 {
		t.Fatalf("unrelated snapshot = %d, want 1", count)
	}
	purged, err := runs.GetByRunID(ctx, run.RunID)
	if err != nil || purged.ArtifactsPurgedAt == nil {
		t.Fatalf("purged marker missing: %+v err=%v", purged, err)
	}
}

func snapshotCount(t *testing.T, db *gorm.DB, runID string) int64 {
	t.Helper()
	var count int64
	if err := db.Model(&model.RunReviewSkill{}).Where("run_id = ?", runID).Count(&count).Error; err != nil {
		t.Fatalf("count snapshot: %v", err)
	}
	return count
}
