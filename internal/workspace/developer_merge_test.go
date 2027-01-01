package workspace_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/workspace"
)

func TestDeveloperPreparerControlledMergeUpToDate(t *testing.T) {
	origin, targetSHA, featureHead := createReviewOrigin(t)
	root := t.TempDir()
	manifest, err := workspace.NewDeveloperPreparer().Prepare(context.Background(), workspace.DeveloperRequest{
		WorkspaceRoot: root, TaskID: "task-up-to-date", RunID: "run-up-to-date",
		TaskType: model.TaskTypeReworkMergeRequest, Project: "group/project", RepositoryURL: origin,
		SourceBranch: "feature/review", TargetBranch: "master", DeliveryBranch: "feature/review",
		ExpectedHeadSHA: featureHead, SyncTargetBranch: true,
	})
	if err != nil {
		t.Fatalf("prepare up-to-date workspace: %v", err)
	}
	if manifest.Repository.MergeTargetSHA != targetSHA || manifest.Repository.MergeState != workspace.MergeStateUpToDate {
		t.Fatalf("unexpected merge manifest: %#v", manifest.Repository)
	}
	if len(manifest.Repository.ConflictFiles) != 0 {
		t.Fatalf("up-to-date merge must not record conflict files: %#v", manifest.Repository.ConflictFiles)
	}
	repoRoot := filepath.Join(root, "runs", "run-up-to-date", "repo")
	if got := strings.TrimSpace(runGit(t, repoRoot, "rev-parse", "HEAD")); got != featureHead {
		t.Fatalf("HEAD = %s, want %s", got, featureHead)
	}
	if _, err := os.Stat(filepath.Join(repoRoot, ".git", "MERGE_HEAD")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("up-to-date merge must not leave MERGE_HEAD, stat err=%v", err)
	}
	assertCommitCount(t, repoRoot, featureHead, 0)
}

func TestDeveloperPreparerControlledMergeUsesTrustedIdentityWithoutGlobalGitConfig(t *testing.T) {
	origin, _, featureHead := createReviewOrigin(t)
	targetHead := advanceTargetBranch(t, origin)
	home := t.TempDir()
	globalConfig := filepath.Join(home, "gitconfig")
	if err := os.WriteFile(globalConfig, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", globalConfig)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	root := t.TempDir()
	request := workspace.DeveloperRequest{
		WorkspaceRoot: root, TaskID: "task-trusted-identity", RunID: "run-trusted-identity",
		TaskType: model.TaskTypeReworkMergeRequest, Project: "group/project", RepositoryURL: origin,
		SourceBranch: "feature/review", TargetBranch: "master", DeliveryBranch: "feature/review",
		ExpectedHeadSHA: featureHead, SyncTargetBranch: true,
		GitAuthorName: "Release Bot", GitAuthorEmail: "bot@example.com",
	}
	manifest, err := workspace.NewDeveloperPreparer().Prepare(context.Background(), request)
	if err != nil {
		t.Fatalf("prepare clean merge without global git identity: %v", err)
	}
	if manifest.Repository.MergeTargetSHA != targetHead || manifest.Repository.MergeState != workspace.MergeStateClean {
		t.Fatalf("unexpected clean merge manifest: %#v", manifest.Repository)
	}
}

func TestDeveloperPreparerControlledMergeCleanKeepsMergeHeadAndCommitsDualParent(t *testing.T) {
	origin, _, featureHead := createReviewOrigin(t)
	targetHead := advanceTargetBranch(t, origin)
	root := t.TempDir()
	request := workspace.DeveloperRequest{
		WorkspaceRoot: root, TaskID: "task-clean-merge", RunID: "run-clean-merge",
		TaskType: model.TaskTypeReworkMergeRequest, Project: "group/project", RepositoryURL: origin,
		SourceBranch: "feature/review", TargetBranch: "master", DeliveryBranch: "feature/review",
		ExpectedHeadSHA: featureHead, SyncTargetBranch: true,
	}
	manifest, err := workspace.NewDeveloperPreparer().Prepare(context.Background(), request)
	if err != nil {
		t.Fatalf("prepare clean merge workspace: %v", err)
	}
	if manifest.Repository.MergeTargetSHA != targetHead || manifest.Repository.MergeState != workspace.MergeStateClean {
		t.Fatalf("unexpected clean merge manifest: %#v", manifest.Repository)
	}
	repoRoot := filepath.Join(root, "runs", request.RunID, "repo")
	mergeHead, err := os.ReadFile(filepath.Join(repoRoot, ".git", "MERGE_HEAD"))
	if err != nil {
		t.Fatalf("clean merge must keep MERGE_HEAD: %v", err)
	}
	if strings.TrimSpace(string(mergeHead)) != targetHead {
		t.Fatalf("MERGE_HEAD = %q, want %s", strings.TrimSpace(string(mergeHead)), targetHead)
	}
	if got := strings.TrimSpace(runGit(t, repoRoot, "rev-parse", "HEAD")); got != featureHead {
		t.Fatalf("clean merge must not create a commit during prepare: HEAD=%s", got)
	}

	finalizer := workspace.NewDeveloperFinalizer()
	commitRequest := commitRequestFor(request, "chore: merge master into feature/review", featureHead)
	commitRequest.MergeTargetSHA = targetHead
	commit, err := finalizer.CommitDelivery(context.Background(), commitRequest)
	if err != nil {
		t.Fatalf("commit clean merge delivery: %v", err)
	}
	assertParents(t, repoRoot, commit.CommitSHA, featureHead, targetHead)
	message := runGit(t, repoRoot, "log", "-1", "--format=%B")
	if !strings.Contains(message, "Coordinator-Run-ID: "+request.RunID) {
		t.Fatalf("clean merge commit missing run trailer: %s", message)
	}
	changed := strings.Fields(strings.TrimSpace(runGit(t, repoRoot, "diff", "--name-only", featureHead, commit.CommitSHA)))
	if len(changed) != 1 || changed[0] != "target.txt" {
		t.Fatalf("clean merge commit changed files = %#v, want target.txt", changed)
	}

	pushRequest := pushRequestFor(request, commit.CommitSHA, featureHead)
	pushRequest.MergeTargetSHA = targetHead
	delivery, err := finalizer.PushDelivery(context.Background(), pushRequest)
	if err != nil {
		t.Fatalf("push clean merge delivery: %v", err)
	}
	if delivery.CommitSHA != commit.CommitSHA {
		t.Fatalf("push delivery sha = %s, want %s", delivery.CommitSHA, commit.CommitSHA)
	}
	if got := strings.TrimSpace(runGit(t, origin, "rev-parse", "refs/heads/feature/review")); got != commit.CommitSHA {
		t.Fatalf("remote feature branch = %s, want %s", got, commit.CommitSHA)
	}
	replayed, err := finalizer.PushDelivery(context.Background(), pushRequest)
	if err != nil || replayed.CommitSHA != commit.CommitSHA {
		t.Fatalf("clean merge push replay failed: delivery=%#v err=%v", replayed, err)
	}
}

func TestDeveloperPreparerControlledMergeCleanAllowsUnchangedContent(t *testing.T) {
	origin, featureHead, targetHead := createPureHistoryMergeOrigin(t)
	root := t.TempDir()
	request := workspace.DeveloperRequest{
		WorkspaceRoot: root, TaskID: "task-clean-noop", RunID: "run-clean-noop",
		TaskType: model.TaskTypeReworkMergeRequest, Project: "group/project", RepositoryURL: origin,
		SourceBranch: "feature/review", TargetBranch: "master", DeliveryBranch: "feature/review",
		ExpectedHeadSHA: featureHead, SyncTargetBranch: true,
	}
	manifest, err := workspace.NewDeveloperPreparer().Prepare(context.Background(), request)
	if err != nil {
		t.Fatalf("prepare unchanged clean merge workspace: %v", err)
	}
	if manifest.Repository.MergeState != workspace.MergeStateClean || manifest.Repository.MergeTargetSHA != targetHead {
		t.Fatalf("unexpected manifest: %#v", manifest.Repository)
	}
	repoRoot := filepath.Join(root, "runs", request.RunID, "repo")
	if got := strings.TrimSpace(runGit(t, repoRoot, "status", "--porcelain")); got != "" {
		t.Fatalf("expected unchanged merge to leave clean worktree, got %q", got)
	}

	finalizer := workspace.NewDeveloperFinalizer()
	commitRequest := commitRequestFor(request, "chore: merge master into feature/review", featureHead)
	commitRequest.MergeTargetSHA = targetHead
	commit, err := finalizer.CommitDelivery(context.Background(), commitRequest)
	if err != nil {
		t.Fatalf("commit unchanged clean merge must succeed: %v", err)
	}
	assertParents(t, repoRoot, commit.CommitSHA, featureHead, targetHead)
	if got := strings.TrimSpace(runGit(t, repoRoot, "rev-parse", "HEAD^{tree}")); got != strings.TrimSpace(runGit(t, repoRoot, "rev-parse", featureHead+"^{tree}")) {
		t.Fatalf("unchanged merge commit tree = %s, want source tree", got)
	}
}

func TestDeveloperPreparerControlledMergeConflictedAndFinalizerResolutionChecks(t *testing.T) {
	origin, featureHead, targetHead := createControlledMergeOrigin(t)
	root := t.TempDir()
	request := workspace.DeveloperRequest{
		WorkspaceRoot: root, TaskID: "task-conflict-merge", RunID: "run-conflict-merge",
		TaskType: model.TaskTypeReworkMergeRequest, Project: "group/project", RepositoryURL: origin,
		SourceBranch: "feature/review", TargetBranch: "master", DeliveryBranch: "feature/review",
		ExpectedHeadSHA: featureHead, SyncTargetBranch: true,
	}
	manifest, err := workspace.NewDeveloperPreparer().Prepare(context.Background(), request)
	if err != nil {
		t.Fatalf("prepare conflicted merge workspace: %v", err)
	}
	if manifest.Repository.MergeState != workspace.MergeStateConflicted || manifest.Repository.MergeTargetSHA != targetHead {
		t.Fatalf("unexpected conflicted manifest: %#v", manifest.Repository)
	}
	if len(manifest.Repository.ConflictFiles) != 1 || manifest.Repository.ConflictFiles[0] != "README.md" {
		t.Fatalf("conflict files = %#v, want [README.md]", manifest.Repository.ConflictFiles)
	}
	repoRoot := filepath.Join(root, "runs", request.RunID, "repo")
	if got := strings.TrimSpace(runGit(t, repoRoot, "rev-parse", "HEAD")); got != featureHead {
		t.Fatalf("conflicted prepare changed HEAD: %s", got)
	}
	mergeHead, err := os.ReadFile(filepath.Join(repoRoot, ".git", "MERGE_HEAD"))
	if err != nil || strings.TrimSpace(string(mergeHead)) != targetHead {
		t.Fatalf("MERGE_HEAD = %q err=%v, want %s", strings.TrimSpace(string(mergeHead)), err, targetHead)
	}
	conflictedContent, err := os.ReadFile(filepath.Join(repoRoot, "README.md"))
	if err != nil || !strings.Contains(string(conflictedContent), "<<<<<<<") {
		t.Fatalf("conflicted README missing markers: %v %q", err, conflictedContent)
	}

	// 复用已冲突工作区:允许未解决状态且 HEAD 必须仍等于 InitialHeadSHA。
	reused, err := workspace.NewDeveloperPreparer().Prepare(context.Background(), request)
	if err != nil {
		t.Fatalf("reuse conflicted workspace: %v", err)
	}
	if reused.PreparedAt != manifest.PreparedAt || reused.Repository.MergeState != workspace.MergeStateConflicted {
		t.Fatalf("conflicted workspace was not reused: %#v", reused)
	}

	finalizer := workspace.NewDeveloperFinalizer()
	commitRequest := commitRequestFor(request, "fix: resolve merge conflicts", featureHead)
	commitRequest.MergeTargetSHA = targetHead
	commitRequest.ConflictFiles = append([]string(nil), manifest.Repository.ConflictFiles...)
	if _, err := finalizer.CommitDelivery(context.Background(), commitRequest); err == nil || !strings.Contains(err.Error(), "README.md") {
		t.Fatalf("unresolved conflict must be rejected with conflict files, got %v", err)
	}
	if got := strings.TrimSpace(runGit(t, repoRoot, "rev-parse", "HEAD")); got != featureHead {
		t.Fatalf("rejected conflict compose must not move HEAD: %s", got)
	}

	if err := os.WriteFile(filepath.Join(repoRoot, "README.md"), []byte("<<<<<<< HEAD\nfeature change\n=======\ntarget change\n>>>>>>> master\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repoRoot, "add", "README.md")
	if _, err := finalizer.CommitDelivery(context.Background(), commitRequest); err == nil || !strings.Contains(err.Error(), "README.md") {
		t.Fatalf("residual conflict markers must be rejected, got %v", err)
	}
	if got := strings.TrimSpace(runGit(t, repoRoot, "rev-parse", "HEAD")); got != featureHead {
		t.Fatalf("rejected conflict commits must not move HEAD: %s", got)
	}

	if err := os.WriteFile(filepath.Join(repoRoot, "README.md"), []byte("feature change\ntarget change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repoRoot, "add", "README.md")
	commit, err := finalizer.CommitDelivery(context.Background(), commitRequest)
	if err != nil {
		t.Fatalf("commit resolved conflict delivery: %v", err)
	}
	assertParents(t, repoRoot, commit.CommitSHA, featureHead, targetHead)
	message := runGit(t, repoRoot, "log", "-1", "--format=%B")
	if !strings.Contains(message, "Coordinator-Run-ID: "+request.RunID) {
		t.Fatalf("merge commit missing run trailer: %s", message)
	}

	pushRequest := pushRequestFor(request, commit.CommitSHA, featureHead)
	pushRequest.MergeTargetSHA = targetHead
	pushRequest.ConflictFiles = append([]string(nil), manifest.Repository.ConflictFiles...)
	if _, err := finalizer.PushDelivery(context.Background(), pushRequest); err != nil {
		t.Fatalf("push resolved merge delivery: %v", err)
	}
	if got := strings.TrimSpace(runGit(t, origin, "rev-parse", "refs/heads/feature/review")); got != commit.CommitSHA {
		t.Fatalf("remote feature branch = %s, want %s", got, commit.CommitSHA)
	}
}

func TestDeveloperPreparerControlledMergePushRejectsRemoteDrift(t *testing.T) {
	origin, featureHead, targetHead := createControlledMergeOrigin(t)
	root := t.TempDir()
	request := workspace.DeveloperRequest{
		WorkspaceRoot: root, TaskID: "task-merge-drift", RunID: "run-merge-drift",
		TaskType: model.TaskTypeReworkMergeRequest, Project: "group/project", RepositoryURL: origin,
		SourceBranch: "feature/review", TargetBranch: "master", DeliveryBranch: "feature/review",
		ExpectedHeadSHA: featureHead, SyncTargetBranch: true,
	}
	if _, err := workspace.NewDeveloperPreparer().Prepare(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Join(root, "runs", request.RunID, "repo")
	if err := os.WriteFile(filepath.Join(repoRoot, "README.md"), []byte("resolved\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repoRoot, "add", "README.md")
	finalizer := workspace.NewDeveloperFinalizer()
	commitRequest := commitRequestFor(request, "fix: resolve conflict", featureHead)
	commitRequest.MergeTargetSHA = targetHead
	commitRequest.ConflictFiles = []string{"README.md"}
	commit, err := finalizer.CommitDelivery(context.Background(), commitRequest)
	if err != nil {
		t.Fatal(err)
	}
	driftSHA := strings.TrimSpace(runGit(t, repoRoot, "-c", "user.name=Drift", "-c", "user.email=drift@example.com", "commit-tree", featureHead+"^{tree}", "-p", featureHead, "-m", "drift"))
	runGit(t, repoRoot, "push", origin, driftSHA+":refs/heads/feature/review")
	pushRequest := pushRequestFor(request, commit.CommitSHA, featureHead)
	pushRequest.MergeTargetSHA = targetHead
	pushRequest.ConflictFiles = []string{"README.md"}
	if _, err := finalizer.PushDelivery(context.Background(), pushRequest); !errors.Is(err, workspace.ErrDeveloperDeliveryConflict) {
		t.Fatalf("expected remote drift conflict, got %v", err)
	}
	if got := strings.TrimSpace(runGit(t, origin, "rev-parse", "refs/heads/feature/review")); got != driftSHA {
		t.Fatalf("remote branch was overwritten: %s", got)
	}
}

func TestDeveloperFinalizerRejectsMergeArtifactsOnNormalDelivery(t *testing.T) {
	origin, _, featureHead := createReviewOrigin(t)
	t.Run("forged merge head", func(t *testing.T) {
		root := t.TempDir()
		request := workspace.DeveloperRequest{
			WorkspaceRoot: root, TaskID: "task-normal-forged", RunID: "run-normal-forged",
			TaskType: model.TaskTypeReworkMergeRequest, Project: "group/project", RepositoryURL: origin,
			SourceBranch: "feature/review", TargetBranch: "master", DeliveryBranch: "feature/review",
			ExpectedHeadSHA: featureHead,
		}
		if _, err := workspace.NewDeveloperPreparer().Prepare(context.Background(), request); err != nil {
			t.Fatal(err)
		}
		repoRoot := filepath.Join(root, "runs", request.RunID, "repo")
		if err := os.WriteFile(filepath.Join(repoRoot, "fix.go"), []byte("package fix\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repoRoot, ".git", "MERGE_HEAD"), []byte(featureHead+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := workspace.NewDeveloperFinalizer().CommitDelivery(context.Background(), commitRequestFor(request, "fix: normal delivery", featureHead)); !errors.Is(err, workspace.ErrWorkspaceConflict) {
			t.Fatalf("normal delivery must reject forged MERGE_HEAD, got %v", err)
		}
	})

	t.Run("dual parent push rejected", func(t *testing.T) {
		root := t.TempDir()
		request := workspace.DeveloperRequest{
			WorkspaceRoot: root, TaskID: "task-normal-dual", RunID: "run-normal-dual",
			TaskType: model.TaskTypeReworkMergeRequest, Project: "group/project", RepositoryURL: origin,
			SourceBranch: "feature/review", TargetBranch: "master", DeliveryBranch: "feature/review",
			ExpectedHeadSHA: featureHead,
		}
		if _, err := workspace.NewDeveloperPreparer().Prepare(context.Background(), request); err != nil {
			t.Fatal(err)
		}
		repoRoot := filepath.Join(root, "runs", request.RunID, "repo")
		if err := os.WriteFile(filepath.Join(repoRoot, "fix.go"), []byte("package fix\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGit(t, repoRoot, "add", "-A")
		tree := strings.TrimSpace(runGit(t, repoRoot, "write-tree"))
		side := strings.TrimSpace(runGit(t, repoRoot, "-c", "user.name=Side", "-c", "user.email=side@example.com", "commit-tree", tree, "-m", "side"))
		merge := strings.TrimSpace(runGit(t, repoRoot, "-c", "user.name=Side", "-c", "user.email=side@example.com", "commit-tree", tree, "-p", featureHead, "-p", side, "-m", "forged merge"))
		runGit(t, repoRoot, "reset", "--hard", merge)
		pushRequest := pushRequestFor(request, merge, featureHead)
		if _, err := workspace.NewDeveloperFinalizer().PushDelivery(context.Background(), pushRequest); !errors.Is(err, workspace.ErrWorkspaceConflict) {
			t.Fatalf("normal delivery must reject dual-parent push, got %v", err)
		}
	})
}

func TestDeveloperPreparerRejectsSyncMismatchOnWorkspaceReuse(t *testing.T) {
	origin, _, featureHead := createReviewOrigin(t)
	root := t.TempDir()
	request := workspace.DeveloperRequest{
		WorkspaceRoot: root, TaskID: "task-reuse-sync", RunID: "run-reuse-sync",
		TaskType: model.TaskTypeReworkMergeRequest, Project: "group/project", RepositoryURL: origin,
		SourceBranch: "feature/review", TargetBranch: "master", DeliveryBranch: "feature/review",
		ExpectedHeadSHA: featureHead,
	}
	if _, err := workspace.NewDeveloperPreparer().Prepare(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	syncRequest := request
	syncRequest.SyncTargetBranch = true
	if _, err := workspace.NewDeveloperPreparer().Prepare(context.Background(), syncRequest); !errors.Is(err, workspace.ErrWorkspaceConflict) {
		t.Fatalf("ordinary workspace must not be reused for sync merge, got %v", err)
	}

	origin2, featureHead2, _ := createControlledMergeOrigin(t)
	syncRoot := t.TempDir()
	syncOnly := workspace.DeveloperRequest{
		WorkspaceRoot: syncRoot, TaskID: "task-reuse-sync-2", RunID: "run-reuse-sync-2",
		TaskType: model.TaskTypeReworkMergeRequest, Project: "group/project", RepositoryURL: origin2,
		SourceBranch: "feature/review", TargetBranch: "master", DeliveryBranch: "feature/review",
		ExpectedHeadSHA: featureHead2, SyncTargetBranch: true,
	}
	if _, err := workspace.NewDeveloperPreparer().Prepare(context.Background(), syncOnly); err != nil {
		t.Fatal(err)
	}
	normalRequest := syncOnly
	normalRequest.SyncTargetBranch = false
	if _, err := workspace.NewDeveloperPreparer().Prepare(context.Background(), normalRequest); !errors.Is(err, workspace.ErrWorkspaceConflict) {
		t.Fatalf("sync workspace must not be reused for ordinary rework, got %v", err)
	}
}

func TestDeveloperFinalizerControlledMergeAllowsResolvedSetextHeadings(t *testing.T) {
	origin, featureHead, targetHead := createControlledMergeOrigin(t)
	root := t.TempDir()
	request := workspace.DeveloperRequest{
		WorkspaceRoot: root, TaskID: "task-resolved-setext", RunID: "run-resolved-setext",
		TaskType: model.TaskTypeReworkMergeRequest, Project: "group/project", RepositoryURL: origin,
		SourceBranch: "feature/review", TargetBranch: "master", DeliveryBranch: "feature/review",
		ExpectedHeadSHA: featureHead, SyncTargetBranch: true,
	}
	manifest, err := workspace.NewDeveloperPreparer().Prepare(context.Background(), request)
	if err != nil {
		t.Fatalf("prepare conflicted merge workspace: %v", err)
	}
	repoRoot := filepath.Join(root, "runs", request.RunID, "repo")
	resolved := "Release Notes\n=======\n\nDetails\n========\n\nresolved change\n"
	if err := os.WriteFile(filepath.Join(repoRoot, "README.md"), []byte(resolved), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repoRoot, "add", "README.md")

	commitRequest := commitRequestFor(request, "fix: resolve merge conflicts", featureHead)
	commitRequest.MergeTargetSHA = targetHead
	commitRequest.ConflictFiles = append([]string(nil), manifest.Repository.ConflictFiles...)
	commit, err := workspace.NewDeveloperFinalizer().CommitDelivery(context.Background(), commitRequest)
	if err != nil {
		t.Fatalf("commit resolved conflict delivery: %v", err)
	}
	assertParents(t, repoRoot, commit.CommitSHA, featureHead, targetHead)
	committed, err := os.ReadFile(filepath.Join(repoRoot, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(committed) != resolved {
		t.Fatalf("committed README = %q, want %q", committed, resolved)
	}
}

func TestDeveloperFinalizerControlledMergeRejectsResidualConflictMarkers(t *testing.T) {
	cases := []struct {
		name     string
		contents string
	}{
		{name: "complete conflict block", contents: "<<<<<<< HEAD\nfeature change\n=======\ntarget change\n>>>>>>> master\n"},
		{name: "opening marker only", contents: "<<<<<<< HEAD\nfeature change\n"},
		{name: "closing marker only", contents: "resolved change\n>>>>>>> master\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			origin, featureHead, targetHead := createControlledMergeOrigin(t)
			root := t.TempDir()
			request := workspace.DeveloperRequest{
				WorkspaceRoot: root, TaskID: "task-residual-markers", RunID: "run-residual-markers",
				TaskType: model.TaskTypeReworkMergeRequest, Project: "group/project", RepositoryURL: origin,
				SourceBranch: "feature/review", TargetBranch: "master", DeliveryBranch: "feature/review",
				ExpectedHeadSHA: featureHead, SyncTargetBranch: true,
			}
			manifest, err := workspace.NewDeveloperPreparer().Prepare(context.Background(), request)
			if err != nil {
				t.Fatalf("prepare conflicted merge workspace: %v", err)
			}
			repoRoot := filepath.Join(root, "runs", request.RunID, "repo")
			if err := os.WriteFile(filepath.Join(repoRoot, "README.md"), []byte(tc.contents), 0o644); err != nil {
				t.Fatal(err)
			}
			runGit(t, repoRoot, "add", "README.md")

			commitRequest := commitRequestFor(request, "fix: resolve merge conflicts", featureHead)
			commitRequest.MergeTargetSHA = targetHead
			commitRequest.ConflictFiles = append([]string(nil), manifest.Repository.ConflictFiles...)
			if _, err := workspace.NewDeveloperFinalizer().CommitDelivery(context.Background(), commitRequest); !errors.Is(err, workspace.ErrWorkspaceConflict) {
				t.Fatalf("residual conflict markers must be rejected, got %v", err)
			}
			if got := strings.TrimSpace(runGit(t, repoRoot, "rev-parse", "HEAD")); got != featureHead {
				t.Fatalf("rejected conflict delivery must not move HEAD: %s", got)
			}
		})
	}
}

func assertParents(t *testing.T, repoRoot, commitSHA, firstParent, secondParent string) {
	t.Helper()
	raw := strings.TrimSpace(runGit(t, repoRoot, "rev-list", "--parents", "-n", "1", commitSHA))
	fields := strings.Fields(raw)
	if fields[0] != commitSHA {
		t.Fatalf("rev-list first field = %s, want %s", fields[0], commitSHA)
	}
	if firstParent == "" {
		if strings.TrimSpace(runGit(t, repoRoot, "rev-list", "--count", commitSHA+"^@")) != "0" {
			t.Fatalf("expected root commit, got parents %#v", fields[1:])
		}
		return
	}
	if len(fields) != 3 || fields[1] != firstParent || fields[2] != secondParent {
		t.Fatalf("commit parents = %#v, want [%s %s %s]", fields, commitSHA, firstParent, secondParent)
	}
}

func assertCommitCount(t *testing.T, repoRoot, baseSHA string, expected int) {
	t.Helper()
	raw := strings.TrimSpace(runGit(t, repoRoot, "rev-list", "--count", baseSHA+"..HEAD"))
	if raw != strconv.Itoa(expected) {
		t.Fatalf("commits after %s = %s, want %d", baseSHA, raw, expected)
	}
}

func createControlledMergeOrigin(t *testing.T) (origin, featureHead, targetHead string) {
	t.Helper()
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, seed, "init", "-b", "master")
	runGit(t, seed, "config", "user.name", "Workspace Test")
	runGit(t, seed, "config", "user.email", "workspace-test@example.com")
	if err := os.WriteFile(filepath.Join(seed, "README.md"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, seed, "add", "README.md")
	runGit(t, seed, "commit", "-m", "base")

	runGit(t, seed, "checkout", "-b", "feature/review")
	if err := os.WriteFile(filepath.Join(seed, "README.md"), []byte("feature change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, seed, "add", "README.md")
	runGit(t, seed, "commit", "-m", "feature change")
	featureHead = strings.TrimSpace(runGit(t, seed, "rev-parse", "HEAD"))

	runGit(t, seed, "checkout", "master")
	if err := os.WriteFile(filepath.Join(seed, "README.md"), []byte("target change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, seed, "add", "README.md")
	runGit(t, seed, "commit", "-m", "target change")
	targetHead = strings.TrimSpace(runGit(t, seed, "rev-parse", "HEAD"))

	origin = filepath.Join(root, "origin.git")
	runGit(t, root, "init", "--bare", origin)
	runGit(t, seed, "remote", "add", "origin", origin)
	runGit(t, seed, "push", "origin", "master", "feature/review")
	return origin, featureHead, targetHead
}

func createPureHistoryMergeOrigin(t *testing.T) (origin, featureHead, targetHead string) {
	t.Helper()
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, seed, "init", "-b", "master")
	runGit(t, seed, "config", "user.name", "Workspace Test")
	runGit(t, seed, "config", "user.email", "workspace-test@example.com")
	if err := os.WriteFile(filepath.Join(seed, "README.md"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, seed, "add", "README.md")
	runGit(t, seed, "commit", "-m", "base")

	runGit(t, seed, "checkout", "-b", "feature/review")
	if err := os.WriteFile(filepath.Join(seed, "feature.go"), []byte("package feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, seed, "add", "feature.go")
	runGit(t, seed, "commit", "-m", "feature")
	featureHead = strings.TrimSpace(runGit(t, seed, "rev-parse", "HEAD"))

	runGit(t, seed, "checkout", "master")
	if err := os.WriteFile(filepath.Join(seed, "temp.txt"), []byte("temporary\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, seed, "add", "temp.txt")
	runGit(t, seed, "commit", "-m", "add temporary")
	runGit(t, seed, "rm", "temp.txt")
	runGit(t, seed, "commit", "-m", "remove temporary")
	targetHead = strings.TrimSpace(runGit(t, seed, "rev-parse", "HEAD"))

	origin = filepath.Join(root, "origin.git")
	runGit(t, root, "init", "--bare", origin)
	runGit(t, seed, "remote", "add", "origin", origin)
	runGit(t, seed, "push", "origin", "master", "feature/review")
	return origin, featureHead, targetHead
}

func TestDeveloperFinalizerRejectsInvalidMergeTargetSHA(t *testing.T) {
	origin, targetSHA, _ := createReviewOrigin(t)
	root := t.TempDir()
	request := workspace.DeveloperRequest{
		WorkspaceRoot: root, TaskID: "task-invalid-merge-target", RunID: "run-invalid-merge-target",
		TaskType: "develop_from_issue", Project: "group/project", RepositoryURL: origin,
		TargetBranch: "master", DeliveryBranch: "agent/task-invalid-merge-target",
	}
	if _, err := workspace.NewDeveloperPreparer().Prepare(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Join(root, "runs", request.RunID, "repo")
	if err := os.WriteFile(filepath.Join(repoRoot, "fix.go"), []byte("package fix\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitRequest := commitRequestFor(request, "fix: normal delivery", targetSHA)
	commitRequest.MergeTargetSHA = "not-a-sha"
	if _, err := workspace.NewDeveloperFinalizer().CommitDelivery(context.Background(), commitRequest); err == nil || !strings.Contains(err.Error(), "merge target sha") {
		t.Fatalf("invalid merge target sha must be rejected, got %v", err)
	}
}

func TestDeveloperFinalizerRejectsTamperedMergeTargetBinding(t *testing.T) {
	origin, _, featureHead := createReviewOrigin(t)
	targetHead := advanceTargetBranch(t, origin)
	root := t.TempDir()
	request := workspace.DeveloperRequest{
		WorkspaceRoot: root, TaskID: "task-tamper-merge-target", RunID: "run-tamper-merge-target",
		TaskType: model.TaskTypeReworkMergeRequest, Project: "group/project", RepositoryURL: origin,
		SourceBranch: "feature/review", TargetBranch: "master", DeliveryBranch: "feature/review",
		ExpectedHeadSHA: featureHead, SyncTargetBranch: true,
	}
	if _, err := workspace.NewDeveloperPreparer().Prepare(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(root, "runs", request.RunID, workspace.ManifestFileName)
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var manifest workspace.Manifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	manifest.Repository.MergeTargetSHA = strings.Repeat("f", 40)
	raw, err = json.Marshal(&manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifestPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	commitRequest := commitRequestFor(request, "chore: merge master into feature/review", featureHead)
	commitRequest.MergeTargetSHA = targetHead
	if _, err := workspace.NewDeveloperFinalizer().CommitDelivery(context.Background(), commitRequest); !errors.Is(err, workspace.ErrWorkspaceConflict) {
		t.Fatalf("tampered manifest merge target must be rejected, got %v", err)
	}
}

func TestDeveloperFinalizerRejectsTamperedConflictFilesManifest(t *testing.T) {
	origin, featureHead, targetHead := createControlledMergeOrigin(t)
	root := t.TempDir()
	request := workspace.DeveloperRequest{
		WorkspaceRoot: root, TaskID: "task-tamper-conflicts", RunID: "run-tamper-conflicts",
		TaskType: model.TaskTypeReworkMergeRequest, Project: "group/project", RepositoryURL: origin,
		SourceBranch: "feature/review", TargetBranch: "master", DeliveryBranch: "feature/review",
		ExpectedHeadSHA: featureHead, SyncTargetBranch: true,
	}
	manifest, err := workspace.NewDeveloperPreparer().Prepare(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Join(root, "runs", request.RunID, "repo")
	if err := os.WriteFile(filepath.Join(repoRoot, "README.md"), []byte("<<<<<<< HEAD\nfeature\n=======\ntarget\n>>>>>>> master\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repoRoot, "add", "README.md")

	manifestPath := filepath.Join(root, "runs", request.RunID, workspace.ManifestFileName)
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var persisted workspace.Manifest
	if err := json.Unmarshal(raw, &persisted); err != nil {
		t.Fatal(err)
	}
	persisted.Repository.ConflictFiles = nil
	raw, err = json.Marshal(&persisted)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifestPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	commitRequest := commitRequestFor(request, "fix: resolve merge conflicts", featureHead)
	commitRequest.MergeTargetSHA = targetHead
	commitRequest.ConflictFiles = append([]string(nil), manifest.Repository.ConflictFiles...)
	if _, err := workspace.NewDeveloperFinalizer().CommitDelivery(context.Background(), commitRequest); !errors.Is(err, workspace.ErrWorkspaceConflict) {
		t.Fatalf("cleared manifest conflict files must be rejected, got %v", err)
	}
	if got := strings.TrimSpace(runGit(t, repoRoot, "rev-parse", "HEAD")); got != featureHead {
		t.Fatalf("rejected tampered conflict manifest moved HEAD: %s", got)
	}
}

func TestDeveloperFinalizerRejectsConflictFilesOutsideRepository(t *testing.T) {
	origin, featureHead, targetHead := createControlledMergeOrigin(t)
	root := t.TempDir()
	request := workspace.DeveloperRequest{
		WorkspaceRoot: root, TaskID: "task-conflict-path", RunID: "run-conflict-path",
		TaskType: model.TaskTypeReworkMergeRequest, Project: "group/project", RepositoryURL: origin,
		SourceBranch: "feature/review", TargetBranch: "master", DeliveryBranch: "feature/review",
		ExpectedHeadSHA: featureHead, SyncTargetBranch: true,
	}
	if _, err := workspace.NewDeveloperPreparer().Prepare(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	commitRequest := commitRequestFor(request, "fix: resolve merge conflicts", featureHead)
	commitRequest.MergeTargetSHA = targetHead
	commitRequest.ConflictFiles = []string{"../outside.txt"}
	if _, err := workspace.NewDeveloperFinalizer().CommitDelivery(context.Background(), commitRequest); err == nil {
		t.Fatal("conflict file escaping the repository must be rejected")
	}
}

func TestDeveloperPreparerRecoversAlreadyPushedControlledMerge(t *testing.T) {
	origin, _, featureHead := createReviewOrigin(t)
	targetHead := advanceTargetBranch(t, origin)
	root := t.TempDir()
	first := workspace.DeveloperRequest{
		WorkspaceRoot: root, TaskID: "task-merge-recover", RunID: "run-merge-recover-1",
		TaskType: model.TaskTypeReworkMergeRequest, Project: "group/project", RepositoryURL: origin,
		SourceBranch: "feature/review", TargetBranch: "master", DeliveryBranch: "feature/review",
		ExpectedHeadSHA: featureHead, SyncTargetBranch: true,
	}
	manifest, err := workspace.NewDeveloperPreparer().Prepare(context.Background(), first)
	if err != nil {
		t.Fatalf("prepare clean controlled merge: %v", err)
	}
	if manifest.Repository.MergeState != workspace.MergeStateClean || manifest.Repository.MergeTargetSHA != targetHead {
		t.Fatalf("unexpected first manifest: %#v", manifest.Repository)
	}
	finalizer := workspace.NewDeveloperFinalizer()
	commitRequest := commitRequestFor(first, "chore: merge master into feature/review", featureHead)
	commitRequest.MergeTargetSHA = targetHead
	commit, err := finalizer.CommitDelivery(context.Background(), commitRequest)
	if err != nil {
		t.Fatalf("commit clean merge: %v", err)
	}
	pushRequest := pushRequestFor(first, commit.CommitSHA, featureHead)
	pushRequest.MergeTargetSHA = targetHead
	if _, err := finalizer.PushDelivery(context.Background(), pushRequest); err != nil {
		t.Fatalf("push clean merge: %v", err)
	}

	second := first
	second.RunID = "run-merge-recover-2"
	recovered, err := workspace.NewDeveloperPreparer().Prepare(context.Background(), second)
	if err != nil {
		t.Fatalf("reprepare after pushed clean merge must recover: %v", err)
	}
	if recovered.Repository.MergeState != workspace.MergeStateUpToDate ||
		recovered.Repository.MergeTargetSHA != targetHead ||
		recovered.Repository.InitialHeadSHA != commit.CommitSHA {
		t.Fatalf("recovered manifest must report already merged target: %#v", recovered.Repository)
	}
	repoRoot := filepath.Join(root, "runs", second.RunID, "repo")
	if got := strings.TrimSpace(runGit(t, repoRoot, "rev-parse", "HEAD")); got != commit.CommitSHA {
		t.Fatalf("recovered workspace HEAD = %s, want %s", got, commit.CommitSHA)
	}
	assertCommitCount(t, repoRoot, commit.CommitSHA, 0)

	wrongParent := strings.TrimSpace(runGit(t, repoRoot, "-c", "user.name=Drift", "-c", "user.email=drift@example.com", "commit-tree", commit.CommitSHA+"^{tree}", "-p", targetHead, "-p", featureHead, "-m", "wrong order"))
	runGit(t, repoRoot, "push", "--force", origin, wrongParent+":refs/heads/feature/review")
	third := first
	third.RunID = "run-merge-recover-3"
	if _, err := workspace.NewDeveloperPreparer().Prepare(context.Background(), third); !errors.Is(err, workspace.ErrHeadUnavailable) {
		t.Fatalf("wrong-parent remote merge must not be accepted as recovery, got %v", err)
	}
}

func TestDeveloperPreparerControlledMergePreservesUnicodeAndSpaceConflictPaths(t *testing.T) {
	origin, featureHead, targetHead := createUnicodeConflictOrigin(t)
	root := t.TempDir()
	request := workspace.DeveloperRequest{
		WorkspaceRoot: root, TaskID: "task-unicode-conflict", RunID: "run-unicode-conflict",
		TaskType: model.TaskTypeReworkMergeRequest, Project: "group/project", RepositoryURL: origin,
		SourceBranch: "feature/review", TargetBranch: "master", DeliveryBranch: "feature/review",
		ExpectedHeadSHA: featureHead, SyncTargetBranch: true,
	}
	manifest, err := workspace.NewDeveloperPreparer().Prepare(context.Background(), request)
	if err != nil {
		t.Fatalf("prepare unicode conflict workspace: %v", err)
	}
	want := "中文 冲突 (最终).md"
	if manifest.Repository.MergeState != workspace.MergeStateConflicted ||
		len(manifest.Repository.ConflictFiles) != 1 || manifest.Repository.ConflictFiles[0] != want {
		t.Fatalf("conflict files = %#v, want [%s]", manifest.Repository.ConflictFiles, want)
	}
	repoRoot := filepath.Join(root, "runs", request.RunID, "repo")
	if err := os.WriteFile(filepath.Join(repoRoot, want), []byte("resolved\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repoRoot, "add", want)
	commitRequest := commitRequestFor(request, "fix: resolve unicode conflict", featureHead)
	commitRequest.MergeTargetSHA = targetHead
	commitRequest.ConflictFiles = append([]string(nil), manifest.Repository.ConflictFiles...)
	commit, err := workspace.NewDeveloperFinalizer().CommitDelivery(context.Background(), commitRequest)
	if err != nil {
		t.Fatalf("commit unicode conflict resolution: %v", err)
	}
	assertParents(t, repoRoot, commit.CommitSHA, featureHead, targetHead)
}

func createUnicodeConflictOrigin(t *testing.T) (origin, featureHead, targetHead string) {
	t.Helper()
	const conflictFile = "中文 冲突 (最终).md"
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, seed, "init", "-b", "master")
	runGit(t, seed, "config", "user.name", "Workspace Test")
	runGit(t, seed, "config", "user.email", "workspace-test@example.com")
	if err := os.WriteFile(filepath.Join(seed, conflictFile), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, seed, "add", conflictFile)
	runGit(t, seed, "commit", "-m", "base")

	runGit(t, seed, "checkout", "-b", "feature/review")
	if err := os.WriteFile(filepath.Join(seed, conflictFile), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, seed, "add", conflictFile)
	runGit(t, seed, "commit", "-m", "feature change")
	featureHead = strings.TrimSpace(runGit(t, seed, "rev-parse", "HEAD"))

	runGit(t, seed, "checkout", "master")
	if err := os.WriteFile(filepath.Join(seed, conflictFile), []byte("target\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, seed, "add", conflictFile)
	runGit(t, seed, "commit", "-m", "target change")
	targetHead = strings.TrimSpace(runGit(t, seed, "rev-parse", "HEAD"))

	origin = filepath.Join(root, "origin.git")
	runGit(t, root, "init", "--bare", origin)
	runGit(t, seed, "remote", "add", "origin", origin)
	runGit(t, seed, "push", "origin", "master", "feature/review")
	return origin, featureHead, targetHead
}
