package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"sdlc-coordinator/internal/controlplane"
)

func TestArtifactRetentionSourceFollowsTheHotSetting(t *testing.T) {
	settings := &fakeHotSettings{durations: map[string]time.Duration{controlplane.ArtifactRetentionSetting: 72 * time.Hour}}

	retention, err := artifactRetention(settings)(context.Background())
	if err != nil || retention != 72*time.Hour {
		t.Fatalf("artifact retention = %v, %v; want 72h, nil", retention, err)
	}

	failing := &fakeHotSettings{err: errors.New("control plane unavailable")}
	if _, err := artifactRetention(failing)(context.Background()); err == nil {
		t.Fatal("a failing control plane read must surface as an error to the cleanup")
	}
	if artifactRetention(nil) != nil {
		t.Fatal("an assembly without a control plane must not wire a retention source")
	}
}
