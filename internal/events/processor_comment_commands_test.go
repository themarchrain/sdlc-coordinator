package events

import (
	"context"
	"testing"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/store/repository"
)

func TestProcessorTransportsConflictSlashCommandFields(t *testing.T) {
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.InboundEvent{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	handler := &capturingMergeRequestReworkHandler{}
	processor := NewProcessor(repository.NewInboundEventRepository(db), handler)
	raw := mutatedGitLabFixture(t, "merge_request_resume_note_created.json", func(payload map[string]any) {
		payload["object_attributes"].(map[string]any)["note"] = "/resolve-conflicts\nplease preserve both branches"
	})

	result, err := processor.ProcessGitLabWebhook(context.Background(), raw)
	if err != nil {
		t.Fatalf("process conflict command: %v", err)
	}
	if result.Ignored || result.Task == nil {
		t.Fatalf("expected routed rework task, got %#v", result)
	}
	request := handler.reworkRequest
	if !request.SyncTargetBranch || request.TriggerSource != "comment" || request.SlashCommand != "/resolve-conflicts" {
		t.Fatalf("conflict command metadata was not transported: %#v", request)
	}
	if request.ResumeContext != "please preserve both branches" {
		t.Fatalf("unexpected conflict context: %#v", request)
	}
}

func TestProcessorDefaultsReworkTriggerSourceAndSyncFlag(t *testing.T) {
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.InboundEvent{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	handler := &capturingMergeRequestReworkHandler{}
	processor := NewProcessor(repository.NewInboundEventRepository(db), handler)

	if _, err := processor.ProcessGitLabWebhook(context.Background(), readGitLabFixture(t, "merge_request_resume_note_created.json")); err != nil {
		t.Fatalf("process ordinary rework comment: %v", err)
	}
	request := handler.reworkRequest
	if request.SyncTargetBranch || request.SlashCommand != "" || request.TriggerSource != "comment" {
		t.Fatalf("ordinary rework request should default to comment trigger without sync: %#v", request)
	}
}
