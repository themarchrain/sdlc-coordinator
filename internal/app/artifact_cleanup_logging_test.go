package app

import (
	"fmt"
	"testing"

	"sdlc-coordinator/internal/orchestrator"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func TestArtifactCleanupErrorsAreLoggedPerTenant(t *testing.T) {
	core, logs := observer.New(zapcore.WarnLevel)
	logArtifactCleanupErrors(zap.New(core), 7, []orchestrator.ArtifactCleanupResult{
		{RunID: "run-a", Error: "delete workspace: permission denied"},
		{RunID: "run-b"},
		{RunID: "run-c", Error: "read artifact retention: invalid value"},
	})

	entries := logs.All()
	if len(entries) != 1 {
		t.Fatalf("warn entries = %d, want 1", len(entries))
	}
	if entries[0].Message != "tenant artifact cleanup reported errors" {
		t.Fatalf("message = %q", entries[0].Message)
	}
	fields := entries[0].ContextMap()
	if fmt.Sprint(fields["tenant_id"]) != "7" || fmt.Sprint(fields["errors"]) != "2" {
		t.Fatalf("fields = %#v", fields)
	}
	if fields["first_error"] != "delete workspace: permission denied" {
		t.Fatalf("first_error = %#v", fields["first_error"])
	}
}

func TestArtifactCleanupErrorsStayQuietWithoutFailures(t *testing.T) {
	core, logs := observer.New(zapcore.WarnLevel)
	logArtifactCleanupErrors(zap.New(core), 7, []orchestrator.ArtifactCleanupResult{{RunID: "run-a"}})
	if logs.Len() != 0 {
		t.Fatalf("warn entries = %d, want 0", logs.Len())
	}
}
