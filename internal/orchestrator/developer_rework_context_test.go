package orchestrator

import (
	"context"
	"encoding/json"
	"testing"
)

func TestMergeRequestReworkContextRecordsSyncAndTriggerFields(t *testing.T) {
	orch, tasks, writebacks := newDeveloperReworkFixture(t)
	ctx := context.Background()
	seedManagedMergeRequest(t, ctx, tasks, writebacks)

	request := sampleMergeRequestReworkRequest()
	request.SyncTargetBranch = true
	request.SlashCommand = "/fix-conflict"
	created, err := orch.StartOrResumeMergeRequestRework(ctx, request)
	if err != nil {
		t.Fatalf("start rework: %v", err)
	}
	rework := decodeReworkRequestContext(t, created.ContextJSON)
	if rework["sync_target_branch"] != true || rework["trigger_source"] != "comment" || rework["slash_command"] != "/fix-conflict" {
		t.Fatalf("unexpected rework trigger context: %#v", rework)
	}
}

func TestMergeRequestReworkContextDefaultsSyncFalseAndPreservesTriggerSource(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		orch, tasks, writebacks := newDeveloperReworkFixture(t)
		ctx := context.Background()
		seedManagedMergeRequest(t, ctx, tasks, writebacks)
		created, err := orch.StartOrResumeMergeRequestRework(ctx, sampleMergeRequestReworkRequest())
		if err != nil {
			t.Fatalf("start rework: %v", err)
		}
		rework := decodeReworkRequestContext(t, created.ContextJSON)
		if rework["sync_target_branch"] != false || rework["trigger_source"] != "comment" || rework["slash_command"] != "" {
			t.Fatalf("unexpected default rework trigger context: %#v", rework)
		}
	})
	t.Run("explicit trigger source", func(t *testing.T) {
		orch, tasks, writebacks := newDeveloperReworkFixture(t)
		ctx := context.Background()
		seedManagedMergeRequest(t, ctx, tasks, writebacks)
		request := sampleMergeRequestReworkRequest()
		request.TriggerSource = "merge_gate"
		created, err := orch.StartOrResumeMergeRequestRework(ctx, request)
		if err != nil {
			t.Fatalf("start rework: %v", err)
		}
		rework := decodeReworkRequestContext(t, created.ContextJSON)
		if rework["trigger_source"] != "merge_gate" {
			t.Fatalf("explicit trigger source must be preserved: %#v", rework)
		}
	})
}

func decodeReworkRequestContext(t *testing.T, contextJSON string) map[string]any {
	t.Helper()
	var contextValue map[string]any
	if err := json.Unmarshal([]byte(contextJSON), &contextValue); err != nil {
		t.Fatalf("decode rework context: %v", err)
	}
	rework, ok := contextValue["rework_request"].(map[string]any)
	if !ok {
		t.Fatalf("rework_request missing from context: %#v", contextValue)
	}
	return rework
}
