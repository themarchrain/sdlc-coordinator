package repository

import (
	"context"
	"strings"
	"testing"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/store"
)

func TestMergeGateAuditRepositoryCountsDispatchedDecisionsByMergeRequest(t *testing.T) {
	db, err := store.Open("file:" + strings.ReplaceAll(t.Name(), "/", "_") + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.MergeGateAudit{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewMergeGateAuditRepository(db)
	ctx := context.Background()
	audits := []model.MergeGateAudit{
		{AuditID: "audit-1", TaskID: "task-1", RepositoryID: "repo-1", MergeRequestIID: 12, Decision: "conflict_resolution_dispatched"},
		{AuditID: "audit-2", TaskID: "task-2", RepositoryID: "repo-1", MergeRequestIID: 12, Decision: "conflict_resolution_dispatched"},
		{AuditID: "audit-3", TaskID: "task-3", RepositoryID: "repo-1", MergeRequestIID: 12, Decision: "merged"},
		{AuditID: "audit-4", TaskID: "task-4", RepositoryID: "repo-1", MergeRequestIID: 13, Decision: "conflict_resolution_dispatched"},
		{AuditID: "audit-5", TaskID: "task-5", RepositoryID: "repo-2", MergeRequestIID: 12, Decision: "conflict_resolution_dispatched"},
	}
	for i := range audits {
		if err := repo.Create(ctx, &audits[i]); err != nil {
			t.Fatalf("create audit %s: %v", audits[i].AuditID, err)
		}
	}
	count, err := repo.CountByMergeRequestDecision(ctx, "repo-1", 12, "conflict_resolution_dispatched")
	if err != nil {
		t.Fatalf("count dispatched audits: %v", err)
	}
	if count != 2 {
		t.Fatalf("count = %d, want 2", count)
	}
}
