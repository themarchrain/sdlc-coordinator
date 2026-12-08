package orchestrator

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestCleanupPurgesRunPastHotRetention(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	fixture := newArtifactCleanupFixture(t, root)
	seedFullySucceededRun(t, ctx, fixture, root, "run-three-days-old", fixture.now.Add(-3*24*time.Hour))
	WithArtifactRetention(func(context.Context) (time.Duration, error) { return 24 * time.Hour, nil })(fixture.orch)

	got := fixture.orch.cleanupExpiredArtifacts(ctx)

	if len(got) != 1 || got[0].RunID != "run-three-days-old" || !got[0].Purged {
		t.Fatalf("a run older than the hot retention must be purged: %+v", got)
	}
}

func TestCleanupKeepsRunInsideHotRetention(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	fixture := newArtifactCleanupFixture(t, root)
	seedFullySucceededRun(t, ctx, fixture, root, "run-eight-days-old", fixture.now.Add(-8*24*time.Hour))
	WithArtifactRetention(func(context.Context) (time.Duration, error) { return 90 * 24 * time.Hour, nil })(fixture.orch)

	got := fixture.orch.cleanupExpiredArtifacts(ctx)

	if len(got) != 0 || len(fixture.store.deleted) != 0 {
		t.Fatalf("a run inside the hot retention must be kept: %+v deleted=%v", got, fixture.store.deleted)
	}
}

func TestCleanupSkipsWhenRetentionIsUnreadable(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	fixture := newArtifactCleanupFixture(t, root)
	seedFullySucceededRun(t, ctx, fixture, root, "run-eight-days-old", fixture.now.Add(-8*24*time.Hour))
	WithArtifactRetention(func(context.Context) (time.Duration, error) {
		return 0, errors.New("control plane unavailable")
	})(fixture.orch)

	got := fixture.orch.cleanupExpiredArtifacts(ctx)

	if len(fixture.store.deleted) != 0 {
		t.Fatalf("cleanup must not guess a retention, deleted=%v", fixture.store.deleted)
	}
	if len(got) != 1 || got[0].RunID != "" || !strings.Contains(got[0].Error, "control plane unavailable") {
		t.Fatalf("skipped cleanup must report the read failure: %+v", got)
	}
}
