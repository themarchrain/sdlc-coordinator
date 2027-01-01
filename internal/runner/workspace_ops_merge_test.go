package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sdlc-coordinator/internal/workspaceproto"
)

func createDivergedOrigin(t *testing.T) (origin, featureHead, targetHead string) {
	t.Helper()
	base := t.TempDir()
	origin = filepath.Join(base, "origin.git")
	runGitIn(t, base, "init", "--bare", origin)
	runGitIn(t, origin, "symbolic-ref", "HEAD", "refs/heads/main")
	work := filepath.Join(base, "work")
	runGitIn(t, base, "clone", origin, work)
	runGitIn(t, work, "config", "user.name", "Seed")
	runGitIn(t, work, "config", "user.email", "seed@example.test")
	if err := os.WriteFile(filepath.Join(work, "README.md"), []byte("seed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitIn(t, work, "add", "-A")
	runGitIn(t, work, "commit", "-m", "seed")
	runGitIn(t, work, "branch", "-M", "main")
	runGitIn(t, work, "push", "-u", "origin", "main")

	runGitIn(t, work, "checkout", "-b", "feature/review")
	if err := os.WriteFile(filepath.Join(work, "feature.txt"), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitIn(t, work, "add", "-A")
	runGitIn(t, work, "commit", "-m", "feature")
	featureHead = strings.TrimSpace(runGitIn(t, work, "rev-parse", "HEAD"))
	runGitIn(t, work, "push", "origin", "feature/review")

	runGitIn(t, work, "checkout", "main")
	if err := os.WriteFile(filepath.Join(work, "target.txt"), []byte("target\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitIn(t, work, "add", "-A")
	runGitIn(t, work, "commit", "-m", "target")
	targetHead = strings.TrimSpace(runGitIn(t, work, "rev-parse", "HEAD"))
	runGitIn(t, work, "push", "origin", "main")
	return origin, featureHead, targetHead
}

func TestWorkspaceOpsControlledMergePrepareCommitPush(t *testing.T) {
	origin, featureHead, targetHead := createDivergedOrigin(t)
	ops, _ := newWorkspaceOpsForTest(t, 0)
	ctx := context.Background()
	runID := "run-merge-ops"
	prepareRequest := workspaceproto.PrepareRequest{
		OperationID: "op-prepare-merge", Kind: workspaceproto.KindDeveloperPrepare,
		TenantID: 1, TaskID: "task-merge-ops", RunID: runID, Role: "DeveloperWorker",
		TaskType: "rework_merge_request", Project: "group/project", RepositoryURL: origin,
		SourceBranch: "feature/review", TargetBranch: "main", DeliveryBranch: "feature/review",
		ExpectedHeadSHA: featureHead, SyncTargetBranch: true,
	}
	prepared, err := ops.PrepareWorkspace(ctx, prepareRequest)
	if err != nil {
		t.Fatalf("prepare controlled merge: %v", err)
	}
	if prepared.BaselineSHA != featureHead || prepared.MergeTargetSHA != targetHead || prepared.MergeState != "clean" {
		t.Fatalf("unexpected controlled merge prepare result: %+v", prepared)
	}
	if len(prepared.ConflictFiles) != 0 {
		t.Fatalf("clean merge must not report conflict files: %#v", prepared.ConflictFiles)
	}

	committed, err := ops.CommitWorkspace(ctx, workspaceproto.CommitRequest{
		OperationID: "op-commit-merge", TenantID: 1, TaskID: "task-merge-ops", RunID: runID,
		TaskType: "rework_merge_request", Message: "chore: merge main into feature/review",
		RepositoryURL: origin, TargetBranch: "main", DeliveryBranch: "feature/review",
		BaselineSHA: prepared.BaselineSHA, MergeTargetSHA: prepared.MergeTargetSHA,
		AuthorName: "AI Developer", AuthorEmail: "ai-developer@localhost",
	})
	if err != nil {
		t.Fatalf("commit controlled merge: %v", err)
	}
	pushed, err := ops.PushWorkspace(ctx, workspaceproto.PushRequest{
		OperationID: "op-push-merge", TenantID: 1, TaskID: "task-merge-ops", RunID: runID,
		TaskType: "rework_merge_request", RepositoryURL: origin, TargetBranch: "main",
		DeliveryBranch: "feature/review", CommitSHA: committed.CommitSHA,
		BaselineSHA: prepared.BaselineSHA, MergeTargetSHA: prepared.MergeTargetSHA,
	})
	if err != nil {
		t.Fatalf("push controlled merge: %v", err)
	}
	if pushed.CommitSHA != committed.CommitSHA {
		t.Fatalf("pushed sha = %s, want %s", pushed.CommitSHA, committed.CommitSHA)
	}
	if got := strings.TrimSpace(runGitIn(t, origin, "rev-parse", "refs/heads/feature/review")); got != committed.CommitSHA {
		t.Fatalf("remote feature branch = %s, want %s", got, committed.CommitSHA)
	}
	parents := strings.Fields(strings.TrimSpace(runGitIn(t, origin, "rev-list", "--parents", "-n", "1", committed.CommitSHA)))
	if len(parents) != 3 || parents[1] != featureHead || parents[2] != targetHead {
		t.Fatalf("controlled merge commit parents = %#v", parents)
	}
}

func createConflictingOrigin(t *testing.T) (origin, featureHead, targetHead string) {
	t.Helper()
	base := t.TempDir()
	origin = filepath.Join(base, "origin.git")
	runGitIn(t, base, "init", "--bare", origin)
	runGitIn(t, origin, "symbolic-ref", "HEAD", "refs/heads/main")
	work := filepath.Join(base, "work")
	runGitIn(t, base, "clone", origin, work)
	runGitIn(t, work, "config", "user.name", "Seed")
	runGitIn(t, work, "config", "user.email", "seed@example.test")
	if err := os.WriteFile(filepath.Join(work, "README.md"), []byte("seed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitIn(t, work, "add", "-A")
	runGitIn(t, work, "commit", "-m", "seed")
	runGitIn(t, work, "branch", "-M", "main")
	runGitIn(t, work, "push", "-u", "origin", "main")

	runGitIn(t, work, "checkout", "-b", "feature/review")
	if err := os.WriteFile(filepath.Join(work, "README.md"), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitIn(t, work, "add", "-A")
	runGitIn(t, work, "commit", "-m", "feature")
	featureHead = strings.TrimSpace(runGitIn(t, work, "rev-parse", "HEAD"))
	runGitIn(t, work, "push", "origin", "feature/review")

	runGitIn(t, work, "checkout", "main")
	if err := os.WriteFile(filepath.Join(work, "README.md"), []byte("target\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitIn(t, work, "add", "-A")
	runGitIn(t, work, "commit", "-m", "target")
	targetHead = strings.TrimSpace(runGitIn(t, work, "rev-parse", "HEAD"))
	runGitIn(t, work, "push", "origin", "main")
	return origin, featureHead, targetHead
}

func TestWorkspaceOpsConflictedMergeTransportsTrustedConflictFiles(t *testing.T) {
	origin, featureHead, targetHead := createConflictingOrigin(t)
	ops, _ := newWorkspaceOpsForTest(t, 0)
	ctx := context.Background()
	runID := "run-conflict-ops"
	prepared, err := ops.PrepareWorkspace(ctx, workspaceproto.PrepareRequest{
		OperationID: "op-prepare-conflict", Kind: workspaceproto.KindDeveloperPrepare,
		TenantID: 1, TaskID: "task-conflict-ops", RunID: runID, Role: "DeveloperWorker",
		TaskType: "rework_merge_request", Project: "group/project", RepositoryURL: origin,
		SourceBranch: "feature/review", TargetBranch: "main", DeliveryBranch: "feature/review",
		ExpectedHeadSHA: featureHead, SyncTargetBranch: true,
	})
	if err != nil {
		t.Fatalf("prepare conflicted merge: %v", err)
	}
	if prepared.MergeState != "conflicted" || prepared.MergeTargetSHA != targetHead ||
		len(prepared.ConflictFiles) != 1 || prepared.ConflictFiles[0] != "README.md" {
		t.Fatalf("unexpected conflicted prepare result: %+v", prepared)
	}
	manifestPath := filepath.Join(ops.workspaceRoot, "runs", runID, "workspace-manifest.json")
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"README.md"`) {
		t.Fatalf("manifest missing conflict file: %s", raw)
	}
	readmePath := filepath.Join(ops.workspaceRoot, "runs", runID, "repo", "README.md")
	if err := os.WriteFile(readmePath, []byte("feature\ntarget\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitIn(t, filepath.Join(ops.workspaceRoot, "runs", runID, "repo"), "add", "README.md")
	committed, err := ops.CommitWorkspace(ctx, workspaceproto.CommitRequest{
		OperationID: "op-commit-conflict", TenantID: 1, TaskID: "task-conflict-ops", RunID: runID,
		TaskType: "rework_merge_request", Message: "fix: resolve merge conflicts",
		RepositoryURL: origin, TargetBranch: "main", DeliveryBranch: "feature/review",
		BaselineSHA: prepared.BaselineSHA, MergeTargetSHA: prepared.MergeTargetSHA,
		ConflictFiles: append([]string(nil), prepared.ConflictFiles...),
		AuthorName:    "AI Developer", AuthorEmail: "ai-developer@localhost",
	})
	if err != nil {
		t.Fatalf("commit conflicted merge with trusted conflict files: %v", err)
	}
	if _, err := ops.PushWorkspace(ctx, workspaceproto.PushRequest{
		OperationID: "op-push-conflict", TenantID: 1, TaskID: "task-conflict-ops", RunID: runID,
		TaskType: "rework_merge_request", RepositoryURL: origin, TargetBranch: "main",
		DeliveryBranch: "feature/review", CommitSHA: committed.CommitSHA,
		BaselineSHA: prepared.BaselineSHA, MergeTargetSHA: prepared.MergeTargetSHA,
		ConflictFiles: append([]string(nil), prepared.ConflictFiles...),
	}); err != nil {
		t.Fatalf("push conflicted merge with trusted conflict files: %v", err)
	}
}
