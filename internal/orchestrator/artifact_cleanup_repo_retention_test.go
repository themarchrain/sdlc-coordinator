package orchestrator

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/registeredrepo"
)

func staticRepoRetentions(items ...registeredrepo.RepoArtifactRetention) func(context.Context) ([]registeredrepo.RepoArtifactRetention, error) {
	return func(context.Context) ([]registeredrepo.RepoArtifactRetention, error) {
		return items, nil
	}
}

func stringPtr(value string) *string { return &value }

func TestCleanupUsesShorterRepositoryRetentionOverride(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	fixture := newArtifactCleanupFixture(t, root, WithRepoArtifactRetentions(staticRepoRetentions(
		registeredrepo.RepoArtifactRetention{RepositoryID: "repo-short", Hours: 72},
	)))
	run := "run-repo-short"
	seedFullySucceededRunInRepo(t, ctx, fixture, root, run, fixture.now.Add(-4*24*time.Hour), stringPtr("repo-short"))

	result, err := fixture.orch.Tick(ctx, TickRequest{})
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if len(result.CleanedArtifacts) != 1 || !result.CleanedArtifacts[0].Purged || result.CleanedArtifacts[0].RunID != run {
		t.Fatalf("cleanup result = %+v", result.CleanedArtifacts)
	}
	if _, err := os.Stat(filepath.Join(root, "runs", run)); !os.IsNotExist(err) {
		t.Fatalf("workspace must be purged under shorter override: %v", err)
	}
	if len(fixture.store.deleted) != 1 || fixture.store.deleted[0] != run {
		t.Fatalf("runner artifacts deleted = %v", fixture.store.deleted)
	}
	stored, err := fixture.runs.GetByRunID(ctx, run)
	if err != nil || stored.ArtifactsPurgedAt == nil {
		t.Fatalf("purged marker missing: %+v err=%v", stored, err)
	}
}

func TestCleanupUsesLongerRepositoryRetentionOverride(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	fixture := newArtifactCleanupFixture(t, root,
		WithArtifactRetention(func(context.Context) (time.Duration, error) { return 48 * time.Hour, nil }),
		WithRepoArtifactRetentions(staticRepoRetentions(
			registeredrepo.RepoArtifactRetention{RepositoryID: "repo-long", Hours: 168},
		)),
	)
	run := "run-repo-long"
	seedFullySucceededRunInRepo(t, ctx, fixture, root, run, fixture.now.Add(-4*24*time.Hour), stringPtr("repo-long"))

	result, err := fixture.orch.Tick(ctx, TickRequest{})
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if len(result.CleanedArtifacts) != 0 || len(fixture.store.deleted) != 0 {
		t.Fatalf("longer override must retain run: result=%+v deleted=%v", result.CleanedArtifacts, fixture.store.deleted)
	}
	if _, err := os.Stat(filepath.Join(root, "runs", run)); err != nil {
		t.Fatalf("workspace must survive longer override: %v", err)
	}
	stored, err := fixture.runs.GetByRunID(ctx, run)
	if err != nil || stored.ArtifactsPurgedAt != nil {
		t.Fatalf("purged marker must stay empty: %+v err=%v", stored, err)
	}
}

func TestCleanupAppliesChangedRepositoryRetentionRetroactively(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	hours := 240
	lookup := func(context.Context) ([]registeredrepo.RepoArtifactRetention, error) {
		return []registeredrepo.RepoArtifactRetention{{RepositoryID: "repo-change", Hours: hours}}, nil
	}
	fixture := newArtifactCleanupFixture(t, root, WithRepoArtifactRetentions(lookup))
	run := "run-repo-change"
	seedFullySucceededRunInRepo(t, ctx, fixture, root, run, fixture.now.Add(-8*24*time.Hour), stringPtr("repo-change"))

	first, err := fixture.orch.Tick(ctx, TickRequest{})
	if err != nil {
		t.Fatalf("first tick: %v", err)
	}
	if len(first.CleanedArtifacts) != 0 || len(fixture.store.deleted) != 0 {
		t.Fatalf("run must be retained under 240h override: %+v", first.CleanedArtifacts)
	}
	if _, err := os.Stat(filepath.Join(root, "runs", run)); err != nil {
		t.Fatalf("workspace must survive first tick: %v", err)
	}

	hours = 72
	second, err := fixture.orch.Tick(ctx, TickRequest{})
	if err != nil {
		t.Fatalf("second tick: %v", err)
	}
	if len(second.CleanedArtifacts) != 1 || !second.CleanedArtifacts[0].Purged || second.CleanedArtifacts[0].RunID != run {
		t.Fatalf("historical run must be purged after shortening retention: %+v", second.CleanedArtifacts)
	}
	if _, err := os.Stat(filepath.Join(root, "runs", run)); !os.IsNotExist(err) {
		t.Fatalf("workspace must be purged after shortening retention: %v", err)
	}
}

func TestCleanupAbortsWhenRepositoryRetentionsUnreadable(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	fixture := newArtifactCleanupFixture(t, root, WithRepoArtifactRetentions(
		func(context.Context) ([]registeredrepo.RepoArtifactRetention, error) {
			return nil, errors.New("repository retention unavailable")
		},
	))
	run := "run-repo-lookup-fail"
	seedFullySucceededRun(t, ctx, fixture, root, run, fixture.now.Add(-8*24*time.Hour))

	result, err := fixture.orch.Tick(ctx, TickRequest{})
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if len(result.CleanedArtifacts) != 1 || !strings.Contains(result.CleanedArtifacts[0].Error, "repository retention unavailable") {
		t.Fatalf("cleanup result = %+v", result.CleanedArtifacts)
	}
	if len(fixture.store.deleted) != 0 {
		t.Fatalf("cleanup must not delete artifacts on lookup failure: %v", fixture.store.deleted)
	}
	if _, err := os.Stat(filepath.Join(root, "runs", run)); err != nil {
		t.Fatalf("workspace must survive lookup failure: %v", err)
	}
	stored, err := fixture.runs.GetByRunID(ctx, run)
	if err != nil || stored.ArtifactsPurgedAt != nil {
		t.Fatalf("purged marker must stay empty: %+v err=%v", stored, err)
	}
}

func TestCleanupSkipsInvalidStoredRepositoryRetention(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	fixture := newArtifactCleanupFixture(t, root, WithRepoArtifactRetentions(staticRepoRetentions(
		registeredrepo.RepoArtifactRetention{RepositoryID: "repo-bad-low", Hours: 12},
		registeredrepo.RepoArtifactRetention{RepositoryID: "repo-bad-high", Hours: 2161},
		registeredrepo.RepoArtifactRetention{RepositoryID: "repo-good", Hours: 72},
	)))
	seedFullySucceededRunInRepo(t, ctx, fixture, root, "run-bad-low", fixture.now.Add(-10*24*time.Hour), stringPtr("repo-bad-low"))
	seedFullySucceededRunInRepo(t, ctx, fixture, root, "run-bad-high", fixture.now.Add(-10*24*time.Hour), stringPtr("repo-bad-high"))
	seedFullySucceededRunInRepo(t, ctx, fixture, root, "run-good", fixture.now.Add(-4*24*time.Hour), stringPtr("repo-good"))
	seedFullySucceededRun(t, ctx, fixture, root, "run-default", fixture.now.Add(-10*24*time.Hour))

	result, err := fixture.orch.Tick(ctx, TickRequest{})
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	errorsSeen := []string{}
	purged := map[string]bool{}
	for _, item := range result.CleanedArtifacts {
		if item.Error != "" {
			errorsSeen = append(errorsSeen, item.Error)
			continue
		}
		if item.Purged {
			purged[item.RunID] = true
		}
	}
	if len(errorsSeen) != 2 {
		t.Fatalf("invalid repository warnings = %v, results=%+v", errorsSeen, result.CleanedArtifacts)
	}
	joinedErrors := strings.Join(errorsSeen, "\n")
	if !strings.Contains(joinedErrors, "repo-bad-low") || !strings.Contains(joinedErrors, "repo-bad-high") {
		t.Fatalf("invalid repository warnings missing repository ids: %v", errorsSeen)
	}
	if !purged["run-good"] || !purged["run-default"] || len(purged) != 2 {
		t.Fatalf("purged runs = %v, results=%+v", purged, result.CleanedArtifacts)
	}
	if _, statErr := os.Stat(filepath.Join(root, "runs", "run-bad-low")); statErr != nil {
		t.Fatalf("invalid repository run workspace must survive: %v", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(root, "runs", "run-bad-high")); statErr != nil {
		t.Fatalf("invalid repository run workspace must survive: %v", statErr)
	}
	for _, deleted := range fixture.store.deleted {
		if deleted == "run-bad-low" || deleted == "run-bad-high" {
			t.Fatalf("invalid repository run artifacts deleted: %v", fixture.store.deleted)
		}
	}
	if len(fixture.store.deleted) != 2 {
		t.Fatalf("runner artifacts deleted = %v", fixture.store.deleted)
	}
}

func seedRepoStatusRunWithSnapshot(t *testing.T, ctx context.Context, fixture artifactCleanupFixture, root, runID string, status model.RunStatus, completed time.Time, repositoryID *string) {
	t.Helper()
	taskID := "task-" + runID
	task := &model.Task{
		TaskID: taskID, DedupeKey: "dedupe-" + runID, Type: "review_mr", Role: "ReviewerWorker",
		Status: model.TaskStatusBlocked, CurrentRunID: &runID, RepositoryID: repositoryID,
	}
	if err := fixture.tasks.Create(ctx, task); err != nil {
		t.Fatalf("create task: %v", err)
	}
	run := &model.Run{
		RunID: runID, TaskID: taskID, WorkerRole: "ReviewerWorker", Status: status,
		ExternalSystem: "agent-runner", ExternalID: runID, CompletedAt: &completed,
		ReviewTemplateMode: model.ReviewTemplateModeApplied,
	}
	if err := fixture.runs.Create(ctx, run); err != nil {
		t.Fatalf("create run: %v", err)
	}
	if err := fixture.db.Create(&model.RunReviewSkill{RunID: runID, FilesJSON: `{"prompt.md":"x"}`}).Error; err != nil {
		t.Fatalf("create snapshot: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "runs", runID, "repo"), 0o755); err != nil {
		t.Fatalf("create workspace: %v", err)
	}
}

func TestCleanupFailedBlockedInterruptedRunsOnlyPruneSnapshotsWithRepositoryRetention(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	fixture := newArtifactCleanupFixture(t, root, WithRepoArtifactRetentions(staticRepoRetentions(
		registeredrepo.RepoArtifactRetention{RepositoryID: "repo-short", Hours: 72},
	)))
	old := fixture.now.Add(-4 * 24 * time.Hour)
	seedRepoStatusRunWithSnapshot(t, ctx, fixture, root, "run-failed-old", model.RunStatusFailed, old, stringPtr("repo-short"))
	seedRepoStatusRunWithSnapshot(t, ctx, fixture, root, "run-blocked-old", model.RunStatusBlocked, old, stringPtr("repo-short"))
	seedRepoStatusRunWithSnapshot(t, ctx, fixture, root, "run-interrupted-old", model.RunStatusInterrupted, old, stringPtr("repo-short"))
	seedRepoStatusRunWithSnapshot(t, ctx, fixture, root, "run-failed-fresh", model.RunStatusFailed, fixture.now.Add(-time.Hour), stringPtr("repo-short"))
	seedRepoStatusRunWithSnapshot(t, ctx, fixture, root, "run-failed-default-old", model.RunStatusFailed, fixture.now.Add(-8*24*time.Hour), nil)

	if _, err := fixture.orch.Tick(ctx, TickRequest{}); err != nil {
		t.Fatalf("tick: %v", err)
	}

	var snapshots []model.RunReviewSkill
	if err := fixture.db.Find(&snapshots).Error; err != nil {
		t.Fatalf("reload snapshots: %v", err)
	}
	remaining := map[string]bool{}
	for _, snapshot := range snapshots {
		remaining[snapshot.RunID] = true
	}
	for _, pruned := range []string{"run-failed-old", "run-blocked-old", "run-interrupted-old", "run-failed-default-old"} {
		if remaining[pruned] {
			t.Fatalf("expired snapshot of %s must be pruned, remaining=%v", pruned, remaining)
		}
	}
	if !remaining["run-failed-fresh"] {
		t.Fatalf("fresh snapshot must survive, remaining=%v", remaining)
	}
	for _, runID := range []string{"run-failed-old", "run-blocked-old", "run-interrupted-old", "run-failed-default-old"} {
		if _, err := os.Stat(filepath.Join(root, "runs", runID)); err != nil {
			t.Fatalf("workspace of %s must be retained: %v", runID, err)
		}
		stored, err := fixture.runs.GetByRunID(ctx, runID)
		if err != nil || stored.ArtifactsPurgedAt != nil {
			t.Fatalf("run %s purged marker must stay empty: %+v err=%v", runID, stored, err)
		}
	}
	if len(fixture.store.deleted) != 0 {
		t.Fatalf("runner artifacts must not be deleted for unconfirmed runs: %v", fixture.store.deleted)
	}
}
