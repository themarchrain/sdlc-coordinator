package repository

import (
	"context"
	"errors"
	"testing"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/store"
)

func openDeliveryCheckpointTestDB(t *testing.T) *DeveloperDeliveryCheckpointRepository {
	t.Helper()
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.DeveloperDeliveryCheckpoint{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return NewDeveloperDeliveryCheckpointRepository(db)
}

func baselineRecord(runID string) *model.DeveloperDeliveryCheckpoint {
	return &model.DeveloperDeliveryCheckpoint{
		TaskID: "task-1", RunID: runID, TaskType: "develop_from_issue",
		RepositoryURL: "https://gitlab.example.com/group/a.git", DeliveryBranch: "agent/task-1",
		BaselineSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	}
}

func TestRecordBaselineIsIdempotentForIdenticalMetadata(t *testing.T) {
	repo := openDeliveryCheckpointTestDB(t)
	ctx := context.Background()
	if err := repo.RecordBaseline(ctx, baselineRecord("run-baseline")); err != nil {
		t.Fatalf("record baseline: %v", err)
	}
	if err := repo.RecordBaseline(ctx, baselineRecord("run-baseline")); err != nil {
		t.Fatalf("re-record identical baseline must be idempotent: %v", err)
	}
}

func TestRecordBaselineRejectsDivergentMetadata(t *testing.T) {
	repo := openDeliveryCheckpointTestDB(t)
	ctx := context.Background()
	if err := repo.RecordBaseline(ctx, baselineRecord("run-diverge")); err != nil {
		t.Fatal(err)
	}
	divergent := baselineRecord("run-diverge")
	divergent.BaselineSHA = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if err := repo.RecordBaseline(ctx, divergent); !errors.Is(err, ErrDeliveryCheckpointConflict) {
		t.Fatalf("divergent baseline must conflict, got %v", err)
	}
	otherBranch := baselineRecord("run-diverge")
	otherBranch.DeliveryBranch = "agent/other"
	if err := repo.RecordBaseline(ctx, otherBranch); !errors.Is(err, ErrDeliveryCheckpointConflict) {
		t.Fatalf("different branch must conflict, got %v", err)
	}
}

func TestRecordCommitFlipsOnceAndIsIdempotentForSameSHA(t *testing.T) {
	repo := openDeliveryCheckpointTestDB(t)
	ctx := context.Background()
	if err := repo.RecordBaseline(ctx, baselineRecord("run-commit")); err != nil {
		t.Fatal(err)
	}
	if err := repo.RecordCommit(ctx, "run-commit", "CCCCccccCCCCccccCCCCccccCCCCccccCCCCcccc"); err != nil {
		t.Fatalf("record commit: %v", err)
	}
	if err := repo.RecordCommit(ctx, "run-commit", "cccccccccccccccccccccccccccccccccccccccc"); err != nil {
		t.Fatalf("re-record same commit must be idempotent: %v", err)
	}
	record, err := repo.Load(ctx, "run-commit")
	if err != nil || record == nil {
		t.Fatalf("load checkpoint: %v", err)
	}
	if record.CommitSHA != "cccccccccccccccccccccccccccccccccccccccc" {
		t.Fatalf("unexpected recorded commit: %s", record.CommitSHA)
	}
}

func TestRecordCommitRejectsSecondDifferentSHA(t *testing.T) {
	repo := openDeliveryCheckpointTestDB(t)
	ctx := context.Background()
	if err := repo.RecordBaseline(ctx, baselineRecord("run-second")); err != nil {
		t.Fatal(err)
	}
	if err := repo.RecordCommit(ctx, "run-second", "cccccccccccccccccccccccccccccccccccccccc"); err != nil {
		t.Fatal(err)
	}
	if err := repo.RecordCommit(ctx, "run-second", "dddddddddddddddddddddddddddddddddddddddd"); !errors.Is(err, ErrDeliveryCheckpointConflict) {
		t.Fatalf("second different commit must conflict, got %v", err)
	}
}

func TestRecordCommitRequiresPinnedBaseline(t *testing.T) {
	repo := openDeliveryCheckpointTestDB(t)
	if err := repo.RecordCommit(context.Background(), "run-missing", "cccccccccccccccccccccccccccccccccccccccc"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("commit without a pinned baseline must be rejected with not-found, got %v", err)
	}
}

func TestLoadReturnsNilForUnknownRun(t *testing.T) {
	repo := openDeliveryCheckpointTestDB(t)
	record, err := repo.Load(context.Background(), "run-unknown")
	if err != nil || record != nil {
		t.Fatalf("unknown run must load as nil,nil, got %v,%v", record, err)
	}
}

func TestRecordBaselinePersistsNormalizedMergeTargetSHA(t *testing.T) {
	repo := openDeliveryCheckpointTestDB(t)
	ctx := context.Background()
	record := baselineRecord("run-merge-target")
	record.MergeTargetSHA = "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"
	if err := repo.RecordBaseline(ctx, record); err != nil {
		t.Fatalf("record baseline with merge target: %v", err)
	}
	loaded, err := repo.Load(ctx, "run-merge-target")
	if err != nil || loaded == nil {
		t.Fatalf("load checkpoint: %v", err)
	}
	if loaded.MergeTargetSHA != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" {
		t.Fatalf("merge target sha was not persisted normalized: %q", loaded.MergeTargetSHA)
	}
	replay := baselineRecord("run-merge-target")
	replay.MergeTargetSHA = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if err := repo.RecordBaseline(ctx, replay); err != nil {
		t.Fatalf("identical merge target sha must stay idempotent: %v", err)
	}
}

func TestRecordBaselineKeepsMergeTargetSHAImmutable(t *testing.T) {
	repo := openDeliveryCheckpointTestDB(t)
	ctx := context.Background()
	record := baselineRecord("run-merge-immutable")
	record.MergeTargetSHA = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if err := repo.RecordBaseline(ctx, record); err != nil {
		t.Fatal(err)
	}
	changed := baselineRecord("run-merge-immutable")
	changed.MergeTargetSHA = "cccccccccccccccccccccccccccccccccccccccc"
	if err := repo.RecordBaseline(ctx, changed); !errors.Is(err, ErrDeliveryCheckpointConflict) {
		t.Fatalf("changed merge target sha must conflict, got %v", err)
	}
	cleared := baselineRecord("run-merge-immutable")
	if err := repo.RecordBaseline(ctx, cleared); !errors.Is(err, ErrDeliveryCheckpointConflict) {
		t.Fatalf("clearing merge target sha must conflict, got %v", err)
	}

	empty := baselineRecord("run-merge-empty")
	if err := repo.RecordBaseline(ctx, empty); err != nil {
		t.Fatalf("empty merge target baseline must succeed: %v", err)
	}
	if err := repo.RecordBaseline(ctx, empty); err != nil {
		t.Fatalf("identical empty merge target baseline must stay idempotent: %v", err)
	}
	late := baselineRecord("run-merge-empty")
	late.MergeTargetSHA = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if err := repo.RecordBaseline(ctx, late); !errors.Is(err, ErrDeliveryCheckpointConflict) {
		t.Fatalf("late merge target sha must conflict with empty pinned value, got %v", err)
	}
}

func TestRecordBaselineRejectsInvalidMergeTargetSHA(t *testing.T) {
	repo := openDeliveryCheckpointTestDB(t)
	ctx := context.Background()
	for name, value := range map[string]string{
		"too short":   "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		"too long":    "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		"non hex":     "zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz",
		"whitespace":  " bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb ",
	} {
		t.Run(name, func(t *testing.T) {
			record := baselineRecord("run-invalid-" + name)
			record.MergeTargetSHA = value
			if err := repo.RecordBaseline(ctx, record); err == nil {
				t.Fatalf("invalid merge target sha %q must be rejected", value)
			}
			if loaded, err := repo.Load(ctx, record.RunID); err != nil || loaded != nil {
				t.Fatalf("invalid merge target sha must not persist a checkpoint: %#v, err=%v", loaded, err)
			}
		})
	}
}
