package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"sdlc-coordinator/internal/adapters/codehost"
	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/orchestrator"
	"sdlc-coordinator/internal/registeredrepo"
	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/store/repository"
)

func TestProcessorCreatesTaskFromGitLabMergeRequestWebhook(t *testing.T) {
	processor, inboundRepo, taskRepo := newProcessorFixture(t)
	ctx := context.Background()

	result, err := processor.ProcessGitLabWebhook(ctx, []byte(gitLabMROpenPayload))
	if err != nil {
		t.Fatalf("process gitlab webhook: %v", err)
	}
	if result.Duplicate {
		t.Fatal("expected first webhook to be processed, got duplicate")
	}
	if result.Ignored {
		t.Fatalf("expected task-created result, got ignored: %s", result.IgnoreReason)
	}
	if result.Event == nil || result.Event.Status != model.InboundEventStatusTaskCreated {
		t.Fatalf("expected task_created inbound event, got %#v", result.Event)
	}
	if result.Event.PayloadJSON == "" {
		t.Fatal("expected raw payload to be stored")
	}
	if result.Event.NormalizedJSON == "" {
		t.Fatal("expected normalized payload to be stored")
	}
	if result.Task == nil {
		t.Fatal("expected created task")
	}
	if result.Task.Type != "review_mr" || result.Task.Role != "ReviewerWorker" {
		t.Fatalf("unexpected task type/role: %s/%s", result.Task.Type, result.Task.Role)
	}

	storedEvent, err := inboundRepo.GetByDedupeKey(ctx, result.Event.DedupeKey)
	if err != nil {
		t.Fatalf("get inbound event: %v", err)
	}
	if storedEvent.Status != model.InboundEventStatusTaskCreated {
		t.Fatalf("expected stored event task_created, got %s", storedEvent.Status)
	}

	storedTask, err := taskRepo.GetByDedupeKey(ctx, "gitlab:mr-review:24207:12:abc123")
	if err != nil {
		t.Fatalf("get task by dedupe key: %v", err)
	}
	if storedTask.TaskID != result.Task.TaskID {
		t.Fatalf("expected task id %s, got %s", result.Task.TaskID, storedTask.TaskID)
	}
}

func TestProcessorKeepsNewReviewerHeadAndDeduplicatesSameSHA(t *testing.T) {
	for _, test := range []struct {
		name       string
		normalizer Normalizer
		opened     string
		updated    string
		prefix     string
	}{
		{"gitlab", NewGitLabNormalizer(), gitLabMROpenPayload, gitLabMRUpdateWithOldRevPayload, "gitlab:mr-review:24207:12:"},
		{"github", GitHubNormalizer{}, githubPROpenedPayload,
			strings.Replace(strings.Replace(githubPROpenedPayload, `"action": "opened"`, `"action": "synchronize"`, 1), `"sha": "abc123def"`, `"sha": "head-b"`, 1), "github:mr-review:42:12:"},
		{"gitea", NewGiteaNormalizer(), giteaPROpenedPayload,
			strings.Replace(strings.Replace(giteaPROpenedPayload, `"action": "opened"`, `"action": "synchronized"`, 1), `"sha": "abc123def"`, `"sha": "head-b"`, 1), "gitea:mr-review:42:12:"},
	} {
		t.Run(test.name, func(t *testing.T) {
			processor, _, tasks := newProcessorFixture(t)
			ctx := context.Background()
			a, err := processor.ProcessWebhook(ctx, test.normalizer, []byte(test.opened), WebhookMetadata{DeliveryID: "delivery-a"})
			if err != nil || a.Task == nil || a.Ignored {
				t.Fatalf("create head A: result=%#v err=%v", a, err)
			}
			a.Task.Status = model.TaskStatusRunning
			if err := tasks.Update(ctx, a.Task); err != nil {
				t.Fatal(err)
			}
			b, err := processor.ProcessWebhook(ctx, test.normalizer, []byte(test.updated), WebhookMetadata{DeliveryID: "delivery-b"})
			if err != nil || b.Task == nil || b.Ignored || b.Task.Status != model.TaskStatusPending || b.Task.TaskID == a.Task.TaskID {
				t.Fatalf("create distinct pending head B while A is active: result=%#v err=%v", b, err)
			}
			for _, task := range []*model.Task{a.Task, b.Task} {
				if !strings.HasPrefix(task.DedupeKey, test.prefix) {
					t.Fatalf("normalizer and factory must retain review identity: %q", task.DedupeKey)
				}
			}
			replayed, err := processor.ProcessWebhook(ctx, test.normalizer, []byte(test.updated), WebhookMetadata{DeliveryID: "delivery-b-again"})
			if err != nil || replayed.Task == nil || replayed.Ignored || replayed.Task.TaskID != b.Task.TaskID {
				t.Fatalf("a different delivery of the same SHA must reuse B: result=%#v err=%v", replayed, err)
			}
			pending, err := tasks.ListDispatchable(ctx, 10)
			if err != nil || len(pending) != 1 || pending[0].TaskID != b.Task.TaskID {
				t.Fatalf("exactly one pending B must remain: tasks=%#v err=%v", pending, err)
			}
		})
	}
}

func TestProcessorIgnoresGitLabMergeRequestMetadataUpdate(t *testing.T) {
	processor, inboundRepo, taskRepo := newProcessorFixture(t)
	ctx := context.Background()

	result, err := processor.ProcessGitLabWebhook(ctx, []byte(gitLabMRUpdateWithoutOldRevPayload))
	if err != nil {
		t.Fatalf("process gitlab webhook: %v", err)
	}
	if !result.Ignored {
		t.Fatal("expected metadata-only update to be ignored")
	}
	if result.Task != nil {
		t.Fatalf("expected no task, got %#v", result.Task)
	}
	if result.Event == nil || result.Event.Status != model.InboundEventStatusIgnored {
		t.Fatalf("expected ignored inbound event, got %#v", result.Event)
	}
	if result.IgnoreReason == "" || result.Event.ErrorMessage == "" {
		t.Fatalf("expected ignore reason to be recorded: %#v", result)
	}

	events, err := inboundRepo.ListByStatus(ctx, model.InboundEventStatusIgnored, 10)
	if err != nil {
		t.Fatalf("list ignored events: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected one ignored event, got %d", len(events))
	}

	if _, err := taskRepo.GetByDedupeKey(ctx, "gitlab:mr-review:24207:12:def456"); err == nil {
		t.Fatal("expected no task for metadata-only update")
	}
}

func TestProcessorReturnsExistingInboundEventForDuplicateWebhook(t *testing.T) {
	processor, _, _ := newProcessorFixture(t)
	ctx := context.Background()

	first, err := processor.ProcessGitLabWebhook(ctx, []byte(gitLabMROpenPayload))
	if err != nil {
		t.Fatalf("process first webhook: %v", err)
	}
	second, err := processor.ProcessGitLabWebhook(ctx, []byte(gitLabMROpenPayload))
	if err != nil {
		t.Fatalf("process duplicate webhook: %v", err)
	}

	if !second.Duplicate {
		t.Fatal("expected second webhook to be marked duplicate")
	}
	if first.Event.EventID != second.Event.EventID {
		t.Fatalf("expected duplicate to return event %s, got %s", first.Event.EventID, second.Event.EventID)
	}
	if second.Task != nil {
		t.Fatalf("expected duplicate webhook not to rebuild task response, got %#v", second.Task)
	}
}

func TestProcessorDeduplicatesGitLabWebhookByEventUUID(t *testing.T) {
	processor, inboundRepo, _ := newProcessorFixture(t)
	ctx := context.Background()

	metadata := GitLabWebhookMetadata{
		EventName:   "Merge Request Hook",
		EventUUID:   "event-uuid-1",
		WebhookUUID: "webhook-delivery-1",
		InstanceURL: "https://gitlab.example",
	}
	first, err := processor.ProcessGitLabWebhook(ctx, []byte(gitLabMROpenPayload), WithGitLabWebhookMetadata(metadata))
	if err != nil {
		t.Fatalf("process first webhook: %v", err)
	}

	secondPayload := strings.Replace(gitLabMROpenPayload, "abc123", "def456", 1)
	second, err := processor.ProcessGitLabWebhook(ctx, []byte(secondPayload), WithGitLabWebhookMetadata(metadata))
	if err != nil {
		t.Fatalf("process duplicate webhook: %v", err)
	}

	if first.Event.DedupeKey != "gitlab:webhook:event_uuid:event-uuid-1" {
		t.Fatalf("unexpected event uuid dedupe key: %s", first.Event.DedupeKey)
	}
	if !second.Duplicate {
		t.Fatal("expected second webhook with same event uuid to be duplicate")
	}
	if second.Task != nil {
		t.Fatalf("expected duplicate webhook not to create second task, got %#v", second.Task)
	}

	stored, err := inboundRepo.GetByDedupeKey(ctx, "gitlab:webhook:event_uuid:event-uuid-1")
	if err != nil {
		t.Fatalf("get inbound event by event uuid: %v", err)
	}
	if stored.EventID != first.Event.EventID {
		t.Fatalf("expected stored event %s, got %s", first.Event.EventID, stored.EventID)
	}
}

func TestProcessorResumesReceivedGitLabReceipt(t *testing.T) {
	processor, inboundRepo, _ := newProcessorFixture(t)
	ctx := context.Background()
	metadata := GitLabWebhookMetadata{EventUUID: "event-received-resume"}
	receipt := newGitLabReceipt([]byte(gitLabMROpenPayload), metadata)
	inbound := &model.InboundEvent{
		DedupeKey:   receipt.DedupeKey,
		Source:      "gitlab",
		EventType:   receipt.EventType,
		EventAction: receipt.EventAction,
		ExternalID:  receipt.ExternalID,
		Status:      model.InboundEventStatusReceived,
		PayloadJSON: gitLabMROpenPayload,
	}
	if err := inboundRepo.Create(ctx, inbound); err != nil {
		t.Fatalf("seed received inbound event: %v", err)
	}

	result, err := processor.ProcessGitLabWebhook(ctx, []byte(gitLabMROpenPayload), WithGitLabWebhookMetadata(metadata))
	if err != nil {
		t.Fatalf("resume received webhook: %v", err)
	}
	if !result.Duplicate {
		t.Fatal("expected resumed receipt to remain marked duplicate")
	}
	if result.Task == nil {
		t.Fatal("expected resumed receipt to create a task")
	}
	if result.Event.Status != model.InboundEventStatusTaskCreated {
		t.Fatalf("expected task_created receipt, got %s", result.Event.Status)
	}
}

func TestProcessorResumesNormalizedGitLabReceiptFromStoredPayload(t *testing.T) {
	processor, inboundRepo, _ := newProcessorFixture(t)
	ctx := context.Background()
	metadata := GitLabWebhookMetadata{EventUUID: "event-normalized-resume"}
	receipt := newGitLabReceipt([]byte(gitLabMROpenPayload), metadata)
	normalization, err := NewGitLabNormalizer().Normalize([]byte(gitLabMROpenPayload))
	if err != nil {
		t.Fatalf("normalize fixture: %v", err)
	}
	normalizedJSON, err := json.Marshal(normalization.Event)
	if err != nil {
		t.Fatalf("marshal normalized fixture: %v", err)
	}
	inbound := &model.InboundEvent{
		DedupeKey:      receipt.DedupeKey,
		Source:         "gitlab",
		EventType:      receipt.EventType,
		EventAction:    receipt.EventAction,
		ExternalID:     receipt.ExternalID,
		Status:         model.InboundEventStatusNormalized,
		PayloadJSON:    gitLabMROpenPayload,
		NormalizedJSON: string(normalizedJSON),
	}
	if err := inboundRepo.Create(ctx, inbound); err != nil {
		t.Fatalf("seed normalized inbound event: %v", err)
	}

	result, err := processor.ProcessGitLabWebhook(ctx, []byte(`{"ignored":"replayed body"}`), WithGitLabWebhookMetadata(metadata))
	if err != nil {
		t.Fatalf("resume normalized webhook: %v", err)
	}
	if !result.Duplicate || result.Task == nil {
		t.Fatalf("expected duplicate receipt to resume with task, got %#v", result)
	}
	if result.Event.Status != model.InboundEventStatusTaskCreated {
		t.Fatalf("expected task_created receipt, got %s", result.Event.Status)
	}
}

func TestProcessorDifferentEventUUIDsReuseBusinessTask(t *testing.T) {
	processor, _, _ := newProcessorFixture(t)
	ctx := context.Background()

	first, err := processor.ProcessGitLabWebhook(ctx, []byte(gitLabMROpenPayload), WithGitLabWebhookMetadata(GitLabWebhookMetadata{EventUUID: "delivery-1"}))
	if err != nil {
		t.Fatalf("process first delivery: %v", err)
	}
	second, err := processor.ProcessGitLabWebhook(ctx, []byte(gitLabMROpenPayload), WithGitLabWebhookMetadata(GitLabWebhookMetadata{EventUUID: "delivery-2"}))
	if err != nil {
		t.Fatalf("process second delivery: %v", err)
	}

	if first.Event.EventID == second.Event.EventID {
		t.Fatal("expected distinct receipt audit rows")
	}
	if first.Task == nil || second.Task == nil || first.Task.TaskID != second.Task.TaskID {
		t.Fatalf("expected both receipts to reuse one business task, got %#v and %#v", first.Task, second.Task)
	}
}

// unreadableOnceObjectReader fails the first read and then reports the object
// open, so a deferred delivery can prove it was not swallowed.
type unreadableOnceObjectReader struct{ reads int }

func (r *unreadableOnceObjectReader) ReadRecoveryObject(context.Context, *model.Task) (orchestrator.RecoveryObjectState, error) {
	r.reads++
	if r.reads == 1 {
		return orchestrator.RecoveryObjectState{}, errors.New("code host timed out")
	}
	return orchestrator.RecoveryObjectState{State: codehost.MergeRequestStateOpen}, nil
}

func TestProcessorDefersAResumeWhileTheTaskObjectIsUnreadable(t *testing.T) {
	processor, _, taskRepo := newProcessorFixtureWithObjectReader(t, &unreadableOnceObjectReader{})
	ctx := context.Background()

	created, err := processor.ProcessGitLabWebhook(ctx, readGitLabFixture(t, "issue_opened_developer_agent.json"))
	if err != nil || created.Task == nil {
		t.Fatalf("create developer task: %v", err)
	}
	task := created.Task
	task.Status = model.TaskStatusHumanRequired
	task.LastError = "need API field definition"
	if err := taskRepo.Update(ctx, task); err != nil {
		t.Fatalf("mark task human_required: %v", err)
	}

	deferred, err := processor.ProcessGitLabWebhook(ctx, readGitLabFixture(t, "issue_resume_note_created.json"))
	if err != nil {
		t.Fatalf("resume with an unreadable object: %v", err)
	}
	if deferred.Ignored || deferred.Event == nil || deferred.Event.Status != model.InboundEventStatusDeferred {
		t.Fatalf("temporarily unreadable object was not deferred: %#v", deferred)
	}

	// 同一投递重放：对象恢复可读后必须继续续办，而不是永久作废。
	replayed, err := processor.ProcessGitLabWebhook(ctx, readGitLabFixture(t, "issue_resume_note_created.json"))
	if err != nil {
		t.Fatalf("replay the deferred delivery: %v", err)
	}
	if replayed.Ignored || replayed.Task == nil || replayed.Task.Status != model.TaskStatusPending {
		t.Fatalf("the deferred delivery never resumed the task: %#v", replayed)
	}
}

// unknownOnceObjectReader answers without a usable state first and reports the
// object open afterwards, so a deferred delivery can prove it re-checks.
type unknownOnceObjectReader struct{ reads int }

func (r *unknownOnceObjectReader) ReadRecoveryObject(context.Context, *model.Task) (orchestrator.RecoveryObjectState, error) {
	r.reads++
	if r.reads == 1 {
		return orchestrator.RecoveryObjectState{}, nil
	}
	return orchestrator.RecoveryObjectState{State: codehost.MergeRequestStateOpen}, nil
}

func TestProcessorDefersAResumeWhileTheTaskObjectStateIsUnknown(t *testing.T) {
	processor, _, taskRepo := newProcessorFixtureWithObjectReader(t, &unknownOnceObjectReader{})
	ctx := context.Background()

	created, err := processor.ProcessGitLabWebhook(ctx, readGitLabFixture(t, "issue_opened_developer_agent.json"))
	if err != nil || created.Task == nil {
		t.Fatalf("create developer task: %v", err)
	}
	task := created.Task
	task.Status = model.TaskStatusHumanRequired
	task.LastError = "need API field definition"
	if err := taskRepo.Update(ctx, task); err != nil {
		t.Fatalf("mark task human_required: %v", err)
	}

	// 平台没有给出可用状态：既不能续办，也不能当终态吞掉。
	deferred, err := processor.ProcessGitLabWebhook(ctx, readGitLabFixture(t, "issue_resume_note_created.json"))
	if err != nil {
		t.Fatalf("resume with an unknown object state: %v", err)
	}
	if deferred.Ignored || deferred.Event == nil || deferred.Event.Status != model.InboundEventStatusDeferred {
		t.Fatalf("unknown object state was not deferred: %#v", deferred)
	}
	current, err := taskRepo.GetByTaskID(ctx, task.TaskID)
	if err != nil {
		t.Fatalf("read task after the deferred resume: %v", err)
	}
	if current.Status != model.TaskStatusHumanRequired {
		t.Fatalf("unknown object state advanced the task: %+v", current)
	}

	// 同一投递重放：状态可读后必须继续续办，而不是要求新的投递编号。
	replayed, err := processor.ProcessGitLabWebhook(ctx, readGitLabFixture(t, "issue_resume_note_created.json"))
	if err != nil {
		t.Fatalf("replay the deferred delivery: %v", err)
	}
	if replayed.Ignored || replayed.Task == nil || replayed.Task.Status != model.TaskStatusPending {
		t.Fatalf("the deferred delivery never resumed the task: %#v", replayed)
	}
}

func TestProcessorResumesHumanRequiredDeveloperTaskFromIssueNote(t *testing.T) {
	processor, _, taskRepo := newProcessorFixture(t)
	ctx := context.Background()

	created, err := processor.ProcessGitLabWebhook(ctx, readGitLabFixture(t, "issue_opened_developer_agent.json"))
	if err != nil {
		t.Fatalf("create developer task: %v", err)
	}
	if created.Task == nil {
		t.Fatal("expected developer task")
	}

	task := created.Task
	task.Status = model.TaskStatusHumanRequired
	task.LastError = "need API field definition"
	if err := taskRepo.Update(ctx, task); err != nil {
		t.Fatalf("mark task human_required: %v", err)
	}

	resumed, err := processor.ProcessGitLabWebhook(ctx, readGitLabFixture(t, "issue_resume_note_created.json"))
	if err != nil {
		t.Fatalf("resume developer task: %v", err)
	}
	if resumed.Ignored || resumed.Task == nil {
		t.Fatalf("expected resumed task, got %#v", resumed)
	}
	if resumed.Task.TaskID != task.TaskID || resumed.Task.Status != model.TaskStatusPending {
		t.Fatalf("expected task %s pending, got %#v", task.TaskID, resumed.Task)
	}
	if !strings.Contains(resumed.Task.ContextJSON, "接口字段为 status") {
		t.Fatalf("expected resume context in task package: %s", resumed.Task.ContextJSON)
	}

	stored, err := taskRepo.GetByDedupeKey(ctx, task.DedupeKey)
	if err != nil {
		t.Fatalf("load resumed task: %v", err)
	}
	if stored.TaskID != task.TaskID {
		t.Fatalf("expected existing task id %s, got %s", task.TaskID, stored.TaskID)
	}

	secondResume, err := processor.ProcessGitLabWebhook(
		ctx,
		readGitLabFixture(t, "issue_resume_note_created.json"),
		WithGitLabWebhookMetadata(GitLabWebhookMetadata{EventUUID: "resume-after-pending"}),
	)
	if err != nil {
		t.Fatalf("process duplicate resume: %v", err)
	}
	if !secondResume.Ignored || secondResume.Task != nil {
		t.Fatalf("expected pending task resume to be ignored, got %#v", secondResume)
	}
}

func TestProcessorRoutesMergeRequestReworkRequest(t *testing.T) {
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.InboundEvent{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	handler := &capturingMergeRequestReworkHandler{}
	processor := NewProcessor(repository.NewInboundEventRepository(db), handler)

	result, err := processor.ProcessGitLabWebhook(context.Background(), readGitLabFixture(t, "merge_request_resume_note_created.json"))
	if err != nil {
		t.Fatalf("process MR rework note: %v", err)
	}
	if result.Ignored || result.Task == nil || result.Task.Type != model.TaskTypeReworkMergeRequest {
		t.Fatalf("expected routed rework task, got %#v", result)
	}
	request := handler.reworkRequest
	if request.ProjectID != "1001" || request.MergeRequestIID != 21 || request.NoteID != 20001 {
		t.Fatalf("unexpected routed identity: %#v", request)
	}
	if request.SourceBranch != "developer/issue-19-20260806" || request.ExpectedHeadSHA != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("unexpected routed branch facts: %#v", request)
	}
	if request.ResumeContext != "请修正空值处理并补充对应测试。" || request.RequesterID != 42 {
		t.Fatalf("unexpected routed request context: %#v", request)
	}
}

func TestProcessorDefersAMergeRequestReworkWhileTheObjectIsUnreadable(t *testing.T) {
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.InboundEvent{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	processor := NewProcessor(repository.NewInboundEventRepository(db), &unreadableObjectReworkHandler{})

	result, err := processor.ProcessGitLabWebhook(context.Background(), readGitLabFixture(t, "merge_request_resume_note_created.json"))
	if err != nil {
		t.Fatalf("process MR rework note: %v", err)
	}
	if result.Ignored || result.Event == nil || result.Event.Status != model.InboundEventStatusDeferred {
		t.Fatalf("unreadable merge request was not deferred: %#v", result)
	}
}

// unknownOnceReworkHandler mirrors the resume entrance contract: an
// unconfirmed object state is retryable, and the replay can proceed.
type unknownOnceReworkHandler struct {
	rejectingMergeRequestReworkHandler
	attempts int
}

func (h *unknownOnceReworkHandler) StartOrResumeMergeRequestRework(_ context.Context, request model.MergeRequestReworkRequest) (*model.Task, error) {
	h.attempts++
	if h.attempts == 1 {
		return nil, model.ErrTaskObjectUnavailable
	}
	return &model.Task{TaskID: "task-rework", DedupeKey: request.DedupeKey, Type: model.TaskTypeReworkMergeRequest, Role: "DeveloperWorker", Status: model.TaskStatusPending}, nil
}

func TestProcessorDefersAMergeRequestReworkWhileTheObjectStateIsUnknown(t *testing.T) {
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.InboundEvent{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	handler := &unknownOnceReworkHandler{}
	processor := NewProcessor(repository.NewInboundEventRepository(db), handler)

	deferred, err := processor.ProcessGitLabWebhook(context.Background(), readGitLabFixture(t, "merge_request_resume_note_created.json"))
	if err != nil {
		t.Fatalf("process MR rework note: %v", err)
	}
	if deferred.Ignored || deferred.Event == nil || deferred.Event.Status != model.InboundEventStatusDeferred {
		t.Fatalf("unknown merge request state was not deferred: %#v", deferred)
	}

	replayed, err := processor.ProcessGitLabWebhook(context.Background(), readGitLabFixture(t, "merge_request_resume_note_created.json"))
	if err != nil {
		t.Fatalf("replay the deferred delivery: %v", err)
	}
	if replayed.Ignored || replayed.Task == nil || replayed.Task.Status != model.TaskStatusPending {
		t.Fatalf("the deferred delivery never started the rework: %#v", replayed)
	}
}

func TestProcessorAppliesGitLabReworkRequesterAllowlist(t *testing.T) {
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.InboundEvent{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	handler := &capturingMergeRequestReworkHandler{}
	processor := NewProcessor(
		repository.NewInboundEventRepository(db),
		handler,
	)
	processor.SetGitLabReworkLookup(func(context.Context) []int { return []int{99} })
	raw := readGitLabFixture(t, "merge_request_resume_note_created.json")
	raw = []byte(strings.Replace(string(raw), `"id": 42`, `"id": 99`, 1))

	result, err := processor.ProcessGitLabWebhook(context.Background(), raw)
	if err != nil {
		t.Fatalf("process allowlisted rework comment: %v", err)
	}
	if result.Ignored || handler.reworkRequest.RequesterID != 99 {
		t.Fatalf("expected allowlisted requester to reach rework handler: %#v / %#v", result, handler.reworkRequest)
	}
}

func TestProcessorIgnoresUnauthorizedMergeRequestRework(t *testing.T) {
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.InboundEvent{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	handler := &rejectingMergeRequestReworkHandler{}
	processor := NewProcessor(repository.NewInboundEventRepository(db), handler)
	raw := []byte(strings.Replace(string(readGitLabFixture(t, "merge_request_resume_note_created.json")), `"id": 42`, `"id": 99`, 1))

	result, err := processor.ProcessGitLabWebhook(context.Background(), raw)
	if err != nil {
		t.Fatalf("process unauthorized rework comment: %v", err)
	}
	if !result.Ignored || result.IgnoreReason != model.ErrMergeRequestReworkRequesterUnauthorized.Error() {
		t.Fatalf("expected ignored unauthorized event, got %#v", result)
	}
}

func TestProcessorRoutesMergeRequestLifecycle(t *testing.T) {
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.InboundEvent{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	handler := &capturingMergeRequestReworkHandler{}
	processor := NewProcessor(repository.NewInboundEventRepository(db), handler)

	result, err := processor.ProcessGitLabWebhook(context.Background(), []byte(gitLabMRClosedPayload))
	if err != nil {
		t.Fatalf("process MR lifecycle: %v", err)
	}
	if result.Ignored || result.Task == nil || result.Task.Status != model.TaskStatusBlocked {
		t.Fatalf("expected routed lifecycle task, got %#v", result)
	}
	request := handler.lifecycleRequest
	if request.DedupeKey != "gitlab:mr-rework:24207:12" || request.MergeRequestIID != 12 || request.Action != "close" || request.State != "closed" {
		t.Fatalf("unexpected routed lifecycle request: %#v", request)
	}
}

func TestProcessorIgnoresLifecycleForInterruptedTask(t *testing.T) {
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.InboundEvent{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	processor := NewProcessor(repository.NewInboundEventRepository(db), &interruptedLifecycleReworkHandler{})
	raw := []byte(strings.Replace(strings.Replace(githubPROpenedPayload, `"action": "opened"`, `"action": "closed"`, 1), `"merged": false`, `"merged": true`, 1))
	metadata := WebhookMetadata{EventType: "pull_request", DeliveryID: "delivery-interrupted"}
	ctx := context.Background()

	result, err := processor.ProcessWebhook(ctx, GitHubNormalizer{}, raw, metadata)
	if err != nil {
		stored, loadErr := repository.NewInboundEventRepository(db).GetByDedupeKey(ctx, "github:webhook:delivery:delivery-interrupted")
		if loadErr == nil {
			t.Fatalf("process interrupted lifecycle: %v (stored inbound status %s)", err, stored.Status)
		}
		t.Fatalf("process interrupted lifecycle: %v", err)
	}
	if !result.Ignored || result.IgnoreReason != "finalize merge request rework: task interrupted" {
		t.Fatalf("expected ignored interrupted lifecycle, got %#v", result)
	}
	if result.Task != nil {
		t.Fatalf("expected no task for ignored lifecycle, got %#v", result.Task)
	}
	if result.Event == nil || result.Event.Status != model.InboundEventStatusIgnored {
		t.Fatalf("expected ignored inbound event, got %#v", result.Event)
	}
	stored, err := repository.NewInboundEventRepository(db).GetByDedupeKey(ctx, "github:webhook:delivery:delivery-interrupted")
	if err != nil {
		t.Fatalf("load inbound event: %v", err)
	}
	if stored.Status != model.InboundEventStatusIgnored || stored.ErrorMessage != "finalize merge request rework: task interrupted" {
		t.Fatalf("expected stored ignored event, got %#v", stored)
	}
}

type capturingMergeRequestReworkHandler struct {
	reworkRequest    model.MergeRequestReworkRequest
	lifecycleRequest model.MergeRequestLifecycleRequest
}

// unreadableObjectReworkHandler reports the transient object read failure the
// resume entrance returns when the code host cannot be reached.
type unreadableObjectReworkHandler struct {
	rejectingMergeRequestReworkHandler
}

func (h *unreadableObjectReworkHandler) StartOrResumeMergeRequestRework(_ context.Context, _ model.MergeRequestReworkRequest) (*model.Task, error) {
	return nil, model.ErrTaskObjectUnavailable
}

type rejectingMergeRequestReworkHandler struct{}

func (h *rejectingMergeRequestReworkHandler) ApplyMergeRequestLifecycle(_ context.Context, _ model.MergeRequestLifecycleRequest) (*model.Task, error) {
	return nil, nil
}

func (h *rejectingMergeRequestReworkHandler) CreateTask(_ context.Context, task *model.Task) (*model.Task, error) {
	return task, nil
}

func (h *rejectingMergeRequestReworkHandler) StartOrResumeMergeRequestRework(_ context.Context, _ model.MergeRequestReworkRequest) (*model.Task, error) {
	return nil, model.ErrMergeRequestReworkRequesterUnauthorized
}

// interruptedLifecycleReworkHandler reports the wrapped rejection the store
// returns when a lifecycle event reaches a task the user already stopped.
type interruptedLifecycleReworkHandler struct {
	rejectingMergeRequestReworkHandler
}

func (h *interruptedLifecycleReworkHandler) ApplyMergeRequestLifecycle(_ context.Context, _ model.MergeRequestLifecycleRequest) (*model.Task, error) {
	return nil, fmt.Errorf("finalize merge request rework: %w", repository.ErrTaskInterrupted)
}

func (h *capturingMergeRequestReworkHandler) ApplyMergeRequestLifecycle(_ context.Context, request model.MergeRequestLifecycleRequest) (*model.Task, error) {
	h.lifecycleRequest = request
	return &model.Task{TaskID: "task-rework", DedupeKey: request.DedupeKey, Type: model.TaskTypeReworkMergeRequest, Role: "DeveloperWorker", Status: model.TaskStatusBlocked}, nil
}

func (h *capturingMergeRequestReworkHandler) CreateTask(_ context.Context, task *model.Task) (*model.Task, error) {
	return task, nil
}

func (h *capturingMergeRequestReworkHandler) StartOrResumeMergeRequestRework(_ context.Context, request model.MergeRequestReworkRequest) (*model.Task, error) {
	h.reworkRequest = request
	return &model.Task{TaskID: "task-rework", DedupeKey: request.DedupeKey, Type: model.TaskTypeReworkMergeRequest, Role: "DeveloperWorker", Status: model.TaskStatusPending}, nil
}

type receiptCreateBarrierStore struct {
	InboundEventStore
	arrived chan struct{}
	release chan struct{}
}

func (s *receiptCreateBarrierStore) Create(ctx context.Context, event *model.InboundEvent) error {
	s.arrived <- struct{}{}
	<-s.release
	return s.InboundEventStore.Create(ctx, event)
}

type idempotentTaskCreator struct {
	mu    sync.Mutex
	task  *model.Task
	calls int
}

func (c *idempotentTaskCreator) CreateTask(_ context.Context, task *model.Task) (*model.Task, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	if c.task == nil {
		copy := *task
		c.task = &copy
	}
	copy := *c.task
	return &copy, nil
}

func TestProcessorConcurrentSameEventUUIDReusesReceipt(t *testing.T) {
	db, err := store.Open("file:" + model.NewID("receipt_fault") + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.InboundEvent{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)

	baseEvents := repository.NewInboundEventRepository(db)
	events := &receiptCreateBarrierStore{
		InboundEventStore: baseEvents,
		arrived:           make(chan struct{}, 2),
		release:           make(chan struct{}),
	}
	tasks := &idempotentTaskCreator{}
	processor := NewProcessor(events, tasks)
	metadata := WithGitLabWebhookMetadata(GitLabWebhookMetadata{EventUUID: "same-concurrent-delivery"})

	results := make(chan *ProcessResult, 2)
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			result, err := processor.ProcessGitLabWebhook(context.Background(), []byte(gitLabMROpenPayload), metadata)
			results <- result
			errs <- err
		}()
	}
	<-events.arrived
	<-events.arrived
	close(events.release)

	first, second := <-results, <-results
	for i := 0; i < 2; i++ {
		if err := <-errs; err != nil {
			t.Fatalf("concurrent webhook returned error: %v", err)
		}
	}
	if first == nil || second == nil || first.Event.EventID != second.Event.EventID {
		t.Fatalf("expected one shared receipt, got %#v and %#v", first, second)
	}
	eventsFound, err := baseEvents.ListByStatus(context.Background(), model.InboundEventStatusTaskCreated, 10)
	if err != nil {
		t.Fatalf("list task-created receipts: %v", err)
	}
	if len(eventsFound) != 1 {
		t.Fatalf("expected one completed receipt, got %d", len(eventsFound))
	}
}

func newProcessorFixture(t *testing.T) (*Processor, *repository.InboundEventRepository, *repository.TaskRepository) {
	t.Helper()
	return newProcessorFixtureWithObjectReader(t, openTaskObjectReader{})
}

func newProcessorFixtureWithObjectReader(t *testing.T, objects orchestrator.RecoveryObjectReader) (*Processor, *repository.InboundEventRepository, *repository.TaskRepository) {
	t.Helper()

	databaseName := strings.NewReplacer("/", "_", "\\", "_", " ", "_").Replace(t.Name())
	db, err := store.Open("file:" + databaseName + "_" + model.NewID("testdb") + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.Task{}, &model.Run{}, &model.InboundEvent{}); err != nil {
		t.Fatalf("migrate db: %v", err)
	}

	taskRepo := repository.NewTaskRepository(db)
	runRepo := repository.NewRunRepository(db)
	inboundRepo := repository.NewInboundEventRepository(db)
	orch := orchestrator.New(taskRepo, runRepo, orchestrator.WithRecoveryObjectReader(objects))

	return NewProcessor(inboundRepo, orch), inboundRepo, taskRepo
}

func newProcessorFixtureWithNormalizerOptions(t *testing.T, opts ...GitLabNormalizerOption) (*Processor, *repository.InboundEventRepository, *repository.TaskRepository) {
	t.Helper()

	databaseName := strings.NewReplacer("/", "_", "\\", "_", " ", "_").Replace(t.Name())
	db, err := store.Open("file:" + databaseName + "_" + model.NewID("testdb") + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.Task{}, &model.Run{}, &model.InboundEvent{}); err != nil {
		t.Fatalf("migrate db: %v", err)
	}

	taskRepo := repository.NewTaskRepository(db)
	runRepo := repository.NewRunRepository(db)
	inboundRepo := repository.NewInboundEventRepository(db)
	orch := orchestrator.New(taskRepo, runRepo, orchestrator.WithRecoveryObjectReader(openTaskObjectReader{}))

	return NewProcessor(inboundRepo, orch, opts...), inboundRepo, taskRepo
}

// openTaskObjectReader reports the live object as open: these fixtures cover the
// event plumbing, not the object-state gate.
type openTaskObjectReader struct{}

func (openTaskObjectReader) ReadRecoveryObject(context.Context, *model.Task) (orchestrator.RecoveryObjectState, error) {
	return orchestrator.RecoveryObjectState{State: codehost.MergeRequestStateOpen}, nil
}

type mutableRepositoryLookup struct {
	repositories map[string]*registeredrepo.RegisteredRepository
}

func (l *mutableRepositoryLookup) GetByProjectID(_ context.Context, provider, projectID string) (*registeredrepo.RegisteredRepository, error) {
	if repo, ok := l.repositories[projectID]; ok && strings.EqualFold(repo.Provider, provider) {
		return repo, nil
	}
	return nil, repository.ErrNotFound
}

func TestProcessorDefersUnenabledEventThenReplaysAfterEnable(t *testing.T) {
	processor, inboundRepo, taskRepo := newProcessorFixture(t)
	ctx := context.Background()

	lookup := &mutableRepositoryLookup{repositories: map[string]*registeredrepo.RegisteredRepository{
		"24207": {RepositoryID: "repo-mr", Provider: "gitlab", PathWithNamespace: "group/project", Status: registeredrepo.StatusConfiguring},
	}}
	processor.SetRepositoryLookup(lookup)

	first, err := processor.ProcessGitLabWebhook(ctx, []byte(gitLabMROpenPayload))
	if err != nil {
		t.Fatalf("process first webhook: %v", err)
	}
	if first.Ignored {
		t.Fatalf("expected deferred, not ignored: %s", first.IgnoreReason)
	}
	if first.Event == nil || first.Event.Status != model.InboundEventStatusDeferred {
		t.Fatalf("expected deferred event, got %#v", first.Event)
	}
	if first.Task != nil {
		t.Fatalf("expected no task while repository unenabled, got %#v", first.Task)
	}

	lookup.repositories["24207"] = &registeredrepo.RegisteredRepository{RepositoryID: "repo-mr", Provider: "gitlab", PathWithNamespace: "group/project", Status: registeredrepo.StatusEnabled}
	replayed, err := processor.ProcessGitLabWebhook(ctx, []byte(gitLabMROpenPayload))
	if err != nil {
		t.Fatalf("process replayed webhook: %v", err)
	}
	if replayed.Event == nil || replayed.Event.Status != model.InboundEventStatusTaskCreated {
		t.Fatalf("expected task_created after replay, got %#v", replayed.Event)
	}
	if replayed.Task == nil {
		t.Fatal("expected task after replay")
	}

	again, err := processor.ProcessGitLabWebhook(ctx, []byte(gitLabMROpenPayload))
	if err != nil {
		t.Fatalf("process third webhook: %v", err)
	}
	if !again.Duplicate {
		t.Fatal("expected duplicate on third replay")
	}
	stored, err := taskRepo.GetByDedupeKey(ctx, "gitlab:mr-review:24207:12:abc123")
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if stored.TaskID != replayed.Task.TaskID {
		t.Fatalf("expected replayed task %s to be the only one, got %s", replayed.Task.TaskID, stored.TaskID)
	}
	storedEvent, err := inboundRepo.GetByDedupeKey(ctx, first.Event.DedupeKey)
	if err != nil {
		t.Fatalf("get stored event: %v", err)
	}
	if storedEvent.Status != model.InboundEventStatusTaskCreated {
		t.Fatalf("expected stored event task_created, got %s", storedEvent.Status)
	}
}

// TestProcessorGitLabAllowlistLookupHotReloads 锁定:GitLab 白名单经查找函数
// 供给,组织段配置变更后同处理器的下一个事件即按新白名单判定。
func TestProcessorGitLabAllowlistLookupHotReloads(t *testing.T) {
	allowed := []int{77}
	processor, _, taskRepo := newProcessorFixtureWithNormalizerOptions(t)
	processor.SetGitLabReworkLookup(func(context.Context) []int { return allowed })
	ctx := context.Background()

	created, err := processor.ProcessGitLabWebhook(ctx, readGitLabFixture(t, "issue_opened_developer_agent.json"))
	if err != nil {
		t.Fatalf("create developer task: %v", err)
	}
	task := created.Task
	if task == nil {
		t.Fatal("expected developer task")
	}
	task.Status = model.TaskStatusHumanRequired
	if err := taskRepo.Update(ctx, task); err != nil {
		t.Fatalf("mark task human_required: %v", err)
	}

	stranger := []byte(strings.Replace(string(readGitLabFixture(t, "issue_resume_note_created.json")), `"id": 42`, `"id": 77`, 1))
	resumed, err := processor.ProcessGitLabWebhook(ctx, stranger, WithGitLabWebhookMetadata(GitLabWebhookMetadata{EventUUID: "hot-allow-1"}))
	if err != nil {
		t.Fatalf("resume with allowlisted stranger: %v", err)
	}
	if resumed.Ignored || resumed.Task == nil {
		t.Fatalf("allowlisted stranger must resume task, got %#v", resumed)
	}
	task.Status = model.TaskStatusHumanRequired
	if err := taskRepo.Update(ctx, task); err != nil {
		t.Fatalf("re-mark task human_required: %v", err)
	}

	allowed = []int{}
	denied, err := processor.ProcessGitLabWebhook(ctx, stranger, WithGitLabWebhookMetadata(GitLabWebhookMetadata{EventUUID: "hot-allow-2"}))
	if err != nil {
		t.Fatalf("resume after allowlist removal: %v", err)
	}
	if !denied.Ignored || denied.Task != nil {
		t.Fatalf("stranger outside allowlist must be ignored, got %#v", denied)
	}
}
