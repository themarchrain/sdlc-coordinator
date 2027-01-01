package repository

import (
	"context"
	"testing"
	"time"

	"sdlc-coordinator/internal/model"

	"gorm.io/gorm"
)

// seedSnapshotRun 造一个指定终态的 run；withSnapshot 决定是否创建快照行。
func seedSnapshotRun(t *testing.T, db *gorm.DB, runID string, status model.RunStatus, completedAt *time.Time, withSnapshot bool) {
	t.Helper()
	run := &model.Run{
		RunID: runID, TaskID: "task-" + runID, WorkerRole: "ReviewerWorker",
		Status: status, CompletedAt: completedAt, ExternalSystem: "agent-runner",
		ReviewTemplateMode: model.ReviewTemplateModeApplied,
	}
	if err := db.Create(run).Error; err != nil {
		t.Fatalf("create run %s: %v", runID, err)
	}
	if !withSnapshot {
		return
	}
	if err := db.Create(&model.RunReviewSkill{RunID: runID, FilesJSON: `{"prompt.md":"x"}`}).Error; err != nil {
		t.Fatalf("create snapshot %s: %v", runID, err)
	}
}

// TestListReviewSkillSnapshotsForRetention 锁定剪枝候选口径：只选失败终态
// （failed/blocked/interrupted）且完成超过保留期、仍持有快照的 run；成功 run
// 由 artifact 清理链路负责，在途 run 的快照还在被重放消费。
func TestListReviewSkillSnapshotsForRetention(t *testing.T) {
	db := openRunBundleTestDB(t)
	ctx := context.Background()
	repo := NewRunRepository(db)
	expired := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	fresh := time.Date(2026, 1, 9, 0, 0, 0, 0, time.UTC)
	before := time.Date(2026, 1, 8, 0, 0, 0, 0, time.UTC)

	seedSnapshotRun(t, db, "run-failed-old", model.RunStatusFailed, &expired, true)
	seedSnapshotRun(t, db, "run-blocked-old", model.RunStatusBlocked, &expired, true)
	seedSnapshotRun(t, db, "run-interrupted-old", model.RunStatusInterrupted, &expired, true)
	seedSnapshotRun(t, db, "run-failed-fresh", model.RunStatusFailed, &fresh, true)
	seedSnapshotRun(t, db, "run-succeeded-old", model.RunStatusSucceeded, &expired, true)
	seedSnapshotRun(t, db, "run-running", model.RunStatusRunning, nil, true)
	seedSnapshotRun(t, db, "run-failed-old-no-snapshot", model.RunStatusFailed, &expired, false)

	candidates, err := repo.ListReviewSkillSnapshotsForRetention(ctx, NewGlobalRetentionScope(before), 10)
	if err != nil {
		t.Fatalf("list retention candidates: %v", err)
	}
	got := map[string]bool{}
	for _, runID := range candidates {
		got[runID] = true
	}
	for _, want := range []string{"run-failed-old", "run-blocked-old", "run-interrupted-old"} {
		if !got[want] {
			t.Fatalf("candidate %s missing from %v", want, candidates)
		}
	}
	for _, unwanted := range []string{"run-failed-fresh", "run-succeeded-old", "run-running", "run-failed-old-no-snapshot"} {
		if got[unwanted] {
			t.Fatalf("%s must not be a retention candidate: %v", unwanted, candidates)
		}
	}
}

// TestDeleteReviewSkillSnapshotsKeepsRunDecision 锁定删除口径：只删快照行，
// run 行与其模板决定列保留审计；重复删除幂等。
func TestDeleteReviewSkillSnapshotsKeepsRunDecision(t *testing.T) {
	db := openRunBundleTestDB(t)
	ctx := context.Background()
	repo := NewRunRepository(db)
	completed := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seedSnapshotRun(t, db, "run-drop-a", model.RunStatusFailed, &completed, true)
	seedSnapshotRun(t, db, "run-drop-b", model.RunStatusBlocked, &completed, true)
	seedSnapshotRun(t, db, "run-keep", model.RunStatusFailed, &completed, true)

	deleted, err := repo.DeleteReviewSkillSnapshots(ctx, []string{"run-drop-a", "run-drop-b"})
	if err != nil {
		t.Fatalf("delete snapshots: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("deleted = %d, want 2", deleted)
	}
	var snapshots []model.RunReviewSkill
	if err := db.Find(&snapshots).Error; err != nil {
		t.Fatalf("reload snapshots: %v", err)
	}
	if len(snapshots) != 1 || snapshots[0].RunID != "run-keep" {
		t.Fatalf("remaining snapshots = %#v", snapshots)
	}
	run, err := repo.GetByRunID(ctx, "run-drop-a")
	if err != nil {
		t.Fatalf("run row must survive pruning: %v", err)
	}
	if run.Status != model.RunStatusFailed || run.ReviewTemplateMode != model.ReviewTemplateModeApplied {
		t.Fatalf("run decision columns lost: status=%q mode=%q", run.Status, run.ReviewTemplateMode)
	}
	again, err := repo.DeleteReviewSkillSnapshots(ctx, []string{"run-drop-a"})
	if err != nil {
		t.Fatalf("repeat delete: %v", err)
	}
	if again != 0 {
		t.Fatalf("repeat delete removed %d rows, want 0", again)
	}
}
