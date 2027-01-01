package orchestrator

import (
	"context"
	"errors"
	"strings"
	"testing"

	"sdlc-coordinator/internal/model"
)

func TestStartMergeRequestReworkMergeGateTriggerSkipsCommentChecks(t *testing.T) {
	orch, tasks, writebacks := newDeveloperReworkFixture(t)
	ctx := context.Background()
	seedManagedMergeRequest(t, ctx, tasks, writebacks)

	request := sampleMergeRequestReworkRequest()
	request.TriggerSource = "merge_gate"
	request.SyncTargetBranch = true
	request.NoteID = 0
	request.NoteURL = ""
	request.NoteType = ""
	request.DiscussionID = ""
	request.RequesterID = 0
	request.RequesterName = ""
	request.RequesterUsername = ""
	request.RequesterEmail = ""
	request.RequesterPreAuthorized = false
	request.ResumeContext = "Resolve merge conflicts with the target branch and verify relevant tests."

	created, err := orch.StartOrResumeMergeRequestRework(ctx, request)
	if err != nil {
		t.Fatalf("merge gate trigger must skip comment checks: %v", err)
	}
	rework := decodeReworkRequestContext(t, created.ContextJSON)
	if rework["trigger_source"] != "merge_gate" || rework["sync_target_branch"] != true || rework["note_id"] != float64(0) {
		t.Fatalf("unexpected merge gate rework context: %#v", rework)
	}
}

func TestStartMergeRequestReworkOnlyTrustsExactMergeGateTrigger(t *testing.T) {
	for _, source := range []string{"", "comment", "merge-gate", "MERGE_GATE"} {
		t.Run("source="+source, func(t *testing.T) {
			orch, tasks, writebacks := newDeveloperReworkFixture(t)
			ctx := context.Background()
			seedManagedMergeRequest(t, ctx, tasks, writebacks)

			request := sampleMergeRequestReworkRequest()
			request.TriggerSource = source
			request.NoteID = 0
			if _, err := orch.StartOrResumeMergeRequestRework(ctx, request); err == nil || !strings.Contains(err.Error(), "note id is required") {
				t.Fatalf("non merge_gate trigger must require note id, got %v", err)
			}

			request = sampleMergeRequestReworkRequest()
			request.TriggerSource = source
			request.RequesterID = 99
			request.RequesterPreAuthorized = false
			if _, err := orch.StartOrResumeMergeRequestRework(ctx, request); !errors.Is(err, model.ErrMergeRequestReworkRequesterUnauthorized) {
				t.Fatalf("non merge_gate trigger must keep requester authorization, got %v", err)
			}
		})
	}
}
