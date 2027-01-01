package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"gorm.io/gorm"

	"sdlc-coordinator/internal/adapters/codehost"
	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/registeredrepo"
	"sdlc-coordinator/internal/store"
	storerepo "sdlc-coordinator/internal/store/repository"
)

type conflictGateFixture struct {
	db         *gorm.DB
	tasks      *storerepo.TaskRepository
	runs       *storerepo.RunRepository
	artifacts  *storerepo.ArtifactRepository
	audits     *storerepo.MergeGateAuditRepository
	writebacks *storerepo.WritebackRepository
	effects    *storerepo.EffectRepository
	lookup     *gateRepositoryLookup
}

func newConflictGateFixture(t *testing.T) *conflictGateFixture {
	t.Helper()
	db, err := store.Open(testDatabaseDSN(t))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.Task{}, &model.Run{}, &model.Artifact{}, &model.MergeGateAudit{}, &model.Writeback{}, &model.ActionAdmission{}, &model.WorkItemLease{}, &model.Effect{}, &model.StopRequest{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return &conflictGateFixture{
		db:         db,
		tasks:      storerepo.NewTaskRepository(db),
		runs:       storerepo.NewRunRepository(db),
		artifacts:  storerepo.NewArtifactRepository(db),
		audits:     storerepo.NewMergeGateAuditRepository(db),
		writebacks: storerepo.NewWritebackRepository(db),
		effects:    storerepo.NewEffectRepository(db),
		lookup: &gateRepositoryLookup{repo: &registeredrepo.RegisteredRepository{
			RepositoryID: fixtureRepositoryID, Provider: "github",
			BaseURL: "https://github.example", PathWithNamespace: "group/project", CodeHostProjectID: "1001",
			Token: "gate-token", Status: registeredrepo.StatusEnabled,
		}},
	}
}

func (f *conflictGateFixture) orchestrator(client *fakeGateClient) *Orchestrator {
	return New(f.tasks, f.runs,
		WithArtifactRepository(f.artifacts),
		WithVerificationArtifactReader(f.artifacts),
		WithMergeGateAuditRepository(f.audits),
		WithRepositoryLookup(f.lookup),
		WithAutoMergeEnabled(func(context.Context) bool { return true }),
		WithMergeGateClients(func(*registeredrepo.RegisteredRepository) (codehost.MergeRequestReader, codehost.MergeRequestMerger, error) {
			return client, client, nil
		}),
		WithWritebackRepository(f.writebacks),
		WithRecoveryObjectReader(fakeRecoveryObjectReader{object: RecoveryObjectState{State: codehost.MergeRequestStateOpen}}),
		WithActionAdmissions(storerepo.NewActionAdmissionRepository(f.db)),
		WithWorkItemLeases(storerepo.NewWorkItemLeaseRepository(f.db)),
		WithEffectRepository(f.effects),
	)
}

func (f *conflictGateFixture) verifiedTask(t *testing.T, ctx context.Context) *model.Task {
	t.Helper()
	verifier := gateFixture(t, ctx, f.tasks, f.artifacts)
	runID := "run-" + verifier.TaskID
	if err := f.db.Create(&model.Run{RunID: runID, TaskID: verifier.TaskID, WorkerRole: verifier.Role, Status: model.RunStatusSucceeded}).Error; err != nil {
		t.Fatalf("create verification run: %v", err)
	}
	if err := f.db.Model(verifier).Update("current_run_id", runID).Error; err != nil {
		t.Fatalf("bind verification run: %v", err)
	}
	verifier.CurrentRunID = &runID
	return verifier
}

func conflictGateError() error {
	return fmt.Errorf("%w: pull request is not mergeable", codehost.ErrMergeConflict)
}

func TestAutoMergeGateDispatchesConflictResolutionOnMergeConflict(t *testing.T) {
	ctx := context.Background()
	f := newConflictGateFixture(t)
	client := &fakeGateClient{liveHeadSHA: gateHeadSHA, mergeErr: conflictGateError()}
	orch := f.orchestrator(client)
	verifier := f.verifiedTask(t, ctx)

	decisions, err := orch.RunAutoMergeGate(ctx, 5)
	if err != nil {
		t.Fatalf("gate: %v", err)
	}
	if len(decisions) != 1 || decisions[0].Decision != MergeGateDecisionConflictResolutionDispatched {
		t.Fatalf("merge conflict must dispatch conflict resolution, got %#v", decisions)
	}
	if client.mergeCalls != 1 || client.reads != 2 {
		t.Fatalf("unexpected platform calls: merges=%d reads=%d", client.mergeCalls, client.reads)
	}
	audit, err := f.audits.GetByTaskID(ctx, verifier.TaskID)
	if err != nil {
		t.Fatalf("read audit: %v", err)
	}
	if audit.Decision != MergeGateDecisionConflictResolutionDispatched || !strings.Contains(audit.ReasonsJSON, "dispatched") {
		t.Fatalf("unexpected audit: %#v", audit)
	}

	task, err := f.tasks.GetByDedupeKey(ctx, "github:mr-rework:1001:12")
	if err != nil {
		t.Fatalf("conflict resolution task missing: %v", err)
	}
	if task.Type != model.TaskTypeReworkMergeRequest || task.Role != "DeveloperWorker" || task.Status != model.TaskStatusPending || task.DeliveryBranch != "feature/change" {
		t.Fatalf("unexpected conflict resolution task: %#v", task)
	}
	if task.RepositoryID == nil || *task.RepositoryID != fixtureRepositoryID {
		t.Fatalf("task must carry repository id: %#v", task.RepositoryID)
	}
	rework := decodeReworkRequestContext(t, task.ContextJSON)
	if rework["trigger_source"] != "merge_gate" || rework["sync_target_branch"] != true || rework["note_id"] != float64(0) {
		t.Fatalf("unexpected rework context: %#v", rework)
	}
	if text, _ := rework["context"].(string); strings.TrimSpace(text) == "" {
		t.Fatalf("conflict resolution context must be non-empty: %#v", rework)
	}

	var admission model.ActionAdmission
	if err := f.db.Where("task_id = ? AND kind = ?", verifier.TaskID, model.ActionAutoMerge).First(&admission).Error; err != nil || admission.NotSentAt == nil {
		t.Fatalf("merge admission must confirm not sent after conflict: %#v err=%v", admission, err)
	}
	if _, err := f.effects.GetByDedupeKey(ctx, "merge-gate-fallback-im:"+verifier.TaskID); !errors.Is(err, storerepo.ErrNotFound) {
		t.Fatalf("conflict dispatch must not materialize fallback IM, err=%v", err)
	}
	var notes int64
	if err := f.db.Model(&model.Writeback{}).Where("kind = ?", "create_merge_request_note").Count(&notes).Error; err != nil || notes != 0 {
		t.Fatalf("conflict dispatch must not write a merge request comment: notes=%d err=%v", notes, err)
	}
	repeat, err := orch.RunAutoMergeGate(ctx, 5)
	if err != nil || len(repeat) != 0 {
		t.Fatalf("dispatched verification must not be re-evaluated: %#v err=%v", repeat, err)
	}
}

func TestAutoMergeGateConflictResolutionStopsAtAttemptLimit(t *testing.T) {
	ctx := context.Background()
	f := newConflictGateFixture(t)
	client := &fakeGateClient{liveHeadSHA: gateHeadSHA, mergeErr: conflictGateError()}
	orch := f.orchestrator(client)
	verifier := f.verifiedTask(t, ctx)
	for i := 0; i < 2; i++ {
		if err := f.audits.Create(ctx, &model.MergeGateAudit{
			AuditID: fmt.Sprintf("prior-dispatch-%d", i), TaskID: fmt.Sprintf("prior-verify-%d", i),
			RepositoryID: fixtureRepositoryID, MergeRequestIID: 12, Decision: MergeGateDecisionConflictResolutionDispatched,
		}); err != nil {
			t.Fatalf("seed prior dispatch audit: %v", err)
		}
	}

	decisions, err := orch.RunAutoMergeGate(ctx, 5)
	if err != nil {
		t.Fatalf("gate: %v", err)
	}
	if len(decisions) != 1 || decisions[0].Decision != MergeGateDecisionFallback || !strings.Contains(decisions[0].Reasons, "limit") {
		t.Fatalf("reaching the attempt limit must fall back, got %#v", decisions)
	}
	audit, err := f.audits.GetByTaskID(ctx, verifier.TaskID)
	if err != nil {
		t.Fatalf("read audit: %v", err)
	}
	if audit.Decision != MergeGateDecisionFallback || !strings.Contains(audit.ReasonsJSON, "limit") {
		t.Fatalf("audit must record the attempt limit: %#v", audit)
	}
	if _, err := f.tasks.GetByDedupeKey(ctx, "github:mr-rework:1001:12"); !errors.Is(err, storerepo.ErrNotFound) {
		t.Fatalf("attempt limit must not dispatch another conflict task, err=%v", err)
	}
	effect, err := f.effects.GetByDedupeKey(ctx, "merge-gate-fallback-im:"+verifier.TaskID)
	if err != nil || !strings.Contains(effect.RequestJSON, "limit") {
		t.Fatalf("attempt limit fallback must notify human with reason: effect=%#v err=%v", effect, err)
	}
}

func TestAutoMergeGateConflictResolutionSkipsWhenReworkTaskIsActive(t *testing.T) {
	ctx := context.Background()
	f := newConflictGateFixture(t)
	client := &fakeGateClient{liveHeadSHA: gateHeadSHA, mergeErr: conflictGateError()}
	orch := f.orchestrator(client)
	verifier := f.verifiedTask(t, ctx)
	repositoryID := fixtureRepositoryID
	existing := &model.Task{
		TaskID: "task-existing-rework", DedupeKey: "github:mr-rework:1001:12", Type: model.TaskTypeReworkMergeRequest, Role: "DeveloperWorker",
		SourceRepo: "group/project", TargetRepo: "group/project", RepositoryID: &repositoryID,
		Status: model.TaskStatusRunning, DeliveryBranch: "feature/change", ContextJSON: `{"merge_request":{"iid":12}}`,
	}
	if err := f.tasks.Create(ctx, existing); err != nil {
		t.Fatalf("create active rework task: %v", err)
	}

	decisions, err := orch.RunAutoMergeGate(ctx, 5)
	if err != nil {
		t.Fatalf("gate: %v", err)
	}
	if len(decisions) != 1 || decisions[0].Decision != MergeGateDecisionSkipped || !strings.Contains(decisions[0].Error, "already active") {
		t.Fatalf("active rework task must defer conflict dispatch, got %#v", decisions)
	}
	if _, err := f.audits.GetByTaskID(ctx, verifier.TaskID); !errors.Is(err, storerepo.ErrNotFound) {
		t.Fatalf("busy deferral must not write terminal audit, err=%v", err)
	}
	if _, err := f.effects.GetByDedupeKey(ctx, "merge-gate-fallback-im:"+verifier.TaskID); !errors.Is(err, storerepo.ErrNotFound) {
		t.Fatalf("busy deferral must not materialize fallback IM, err=%v", err)
	}
	var taskCount int64
	if err := f.db.Model(&model.Task{}).Where("dedupe_key = ?", "github:mr-rework:1001:12").Count(&taskCount).Error; err != nil || taskCount != 1 {
		t.Fatalf("busy deferral must not create another task: count=%d err=%v", taskCount, err)
	}
	reloaded, err := f.tasks.GetByTaskID(ctx, existing.TaskID)
	if err != nil || reloaded.Status != model.TaskStatusRunning {
		t.Fatalf("busy deferral must leave active task unchanged: %#v err=%v", reloaded, err)
	}
	var admission model.ActionAdmission
	if err := f.db.Where("task_id = ? AND kind = ?", verifier.TaskID, model.ActionAutoMerge).First(&admission).Error; err != nil || admission.NotSentAt == nil {
		t.Fatalf("merge admission must confirm not sent after conflict: %#v err=%v", admission, err)
	}

	if err := f.db.Model(&model.Task{}).Where("task_id = ?", existing.TaskID).Update("status", model.TaskStatusBlocked).Error; err != nil {
		t.Fatalf("park active rework task: %v", err)
	}
	second, err := orch.RunAutoMergeGate(ctx, 5)
	if err != nil || len(second) != 1 || second[0].Decision != MergeGateDecisionConflictResolutionDispatched {
		t.Fatalf("deferred verification must be re-evaluated after active task ends: %#v err=%v", second, err)
	}
	audit, err := f.audits.GetByTaskID(ctx, verifier.TaskID)
	if err != nil || audit.Decision != MergeGateDecisionConflictResolutionDispatched {
		t.Fatalf("busy deferral must allow later dispatch audit: %#v err=%v", audit, err)
	}
	resumed, err := f.tasks.GetByTaskID(ctx, existing.TaskID)
	if err != nil || resumed.Status != model.TaskStatusPending {
		t.Fatalf("re-evaluation must resume the parked rework task: %#v err=%v", resumed, err)
	}
}

func TestAutoMergeGateConflictResolutionFallsBackWhenReworkTaskIsTerminal(t *testing.T) {
	ctx := context.Background()
	f := newConflictGateFixture(t)
	client := &fakeGateClient{liveHeadSHA: gateHeadSHA, mergeErr: conflictGateError()}
	orch := f.orchestrator(client)
	verifier := f.verifiedTask(t, ctx)
	repositoryID := fixtureRepositoryID
	existing := &model.Task{
		TaskID: "task-terminal-rework", DedupeKey: "github:mr-rework:1001:12", Type: model.TaskTypeReworkMergeRequest, Role: "DeveloperWorker",
		SourceRepo: "group/project", TargetRepo: "group/project", RepositoryID: &repositoryID,
		Status: model.TaskStatusSucceeded, DeliveryBranch: "feature/change", ContextJSON: `{"merge_request":{"iid":12}}`,
	}
	if err := f.tasks.Create(ctx, existing); err != nil {
		t.Fatalf("create terminal rework task: %v", err)
	}

	decisions, err := orch.RunAutoMergeGate(ctx, 5)
	if err != nil {
		t.Fatalf("gate: %v", err)
	}
	if len(decisions) != 1 || decisions[0].Decision != MergeGateDecisionFallback {
		t.Fatalf("terminal non-claimable rework task must fall back, got %#v", decisions)
	}
	audit, err := f.audits.GetByTaskID(ctx, verifier.TaskID)
	if err != nil || audit.Decision != MergeGateDecisionFallback {
		t.Fatalf("terminal rework conflict must write fallback audit: %#v err=%v", audit, err)
	}
	if _, err := f.effects.GetByDedupeKey(ctx, "merge-gate-fallback-im:"+verifier.TaskID); err != nil {
		t.Fatalf("terminal rework conflict must notify human: %v", err)
	}
}

func TestAutoMergeGateConflictResolutionRecheckMergedRecordsMerged(t *testing.T) {
	ctx := context.Background()
	f := newConflictGateFixture(t)
	client := &fakeGateClient{liveHeadSHA: gateHeadSHA, mergeErr: conflictGateError(), mergedAfterRead: 2, mergeCommitSHA: "conflict888"}
	orch := f.orchestrator(client)
	verifier := f.verifiedTask(t, ctx)

	decisions, err := orch.RunAutoMergeGate(ctx, 5)
	if err != nil {
		t.Fatalf("gate: %v", err)
	}
	if len(decisions) != 1 || decisions[0].Decision != MergeGateDecisionMerged {
		t.Fatalf("merged recheck truth must record merged, got %#v", decisions)
	}
	audit, err := f.audits.GetByTaskID(ctx, verifier.TaskID)
	if err != nil || audit.MergedCommitSHA != "conflict888" {
		t.Fatalf("unexpected audit: %#v err=%v", audit, err)
	}
	if _, err := f.tasks.GetByDedupeKey(ctx, "github:mr-rework:1001:12"); !errors.Is(err, storerepo.ErrNotFound) {
		t.Fatalf("already merged truth must not dispatch conflict task, err=%v", err)
	}
}

func TestAutoMergeGateConflictResolutionFallsBackWhenMergeRequestClosed(t *testing.T) {
	ctx := context.Background()
	f := newConflictGateFixture(t)
	client := &fakeGateClient{liveHeadSHA: gateHeadSHA, mergeErr: conflictGateError(), state: codehost.MergeRequestStateClosed}
	orch := f.orchestrator(client)
	verifier := f.verifiedTask(t, ctx)

	decisions, err := orch.RunAutoMergeGate(ctx, 5)
	if err != nil {
		t.Fatalf("gate: %v", err)
	}
	if len(decisions) != 1 || decisions[0].Decision != MergeGateDecisionFallback || !strings.Contains(decisions[0].Reasons, "not open") {
		t.Fatalf("closed merge request must fall back without dispatching, got %#v", decisions)
	}
	audit, err := f.audits.GetByTaskID(ctx, verifier.TaskID)
	if err != nil || audit.Decision != MergeGateDecisionFallback {
		t.Fatalf("closed merge request must write fallback audit: %#v err=%v", audit, err)
	}
	if _, err := f.tasks.GetByDedupeKey(ctx, "github:mr-rework:1001:12"); !errors.Is(err, storerepo.ErrNotFound) {
		t.Fatalf("closed merge request must not dispatch conflict task, err=%v", err)
	}
	if _, err := f.effects.GetByDedupeKey(ctx, "merge-gate-fallback-im:"+verifier.TaskID); err != nil {
		t.Fatalf("closed merge request fallback must notify human: %v", err)
	}
}

func TestAutoMergeGateConflictResolutionFallsBackWhenReworkContextInvalid(t *testing.T) {
	ctx := context.Background()
	f := newConflictGateFixture(t)
	client := &fakeGateClient{liveHeadSHA: gateHeadSHA, mergeErr: conflictGateError()}
	orch := f.orchestrator(client)
	verifier := f.verifiedTask(t, ctx)
	origin := &model.Task{
		TaskID: "task-origin-develop", DedupeKey: "origin-develop", Type: "develop_from_issue", Role: "DeveloperWorker",
		TargetRepo: "group/project", Status: model.TaskStatusSucceeded, ContextJSON: `{"project":{"path":"group/project"}}`,
	}
	if err := f.tasks.Create(ctx, origin); err != nil {
		t.Fatalf("create origin task: %v", err)
	}
	if err := f.writebacks.Create(ctx, &model.Writeback{
		TaskID: origin.TaskID, DedupeKey: "wb-create-mr", Kind: "create_merge_request",
		ProjectID: "group/project", ExternalID: "12", Status: model.WritebackStatusSucceeded,
	}); err != nil {
		t.Fatalf("create merge request writeback: %v", err)
	}

	decisions, err := orch.RunAutoMergeGate(ctx, 5)
	if err != nil {
		t.Fatalf("gate: %v", err)
	}
	if len(decisions) != 1 || decisions[0].Decision != MergeGateDecisionFallback {
		t.Fatalf("invalid rework context must fall back instead of looping, got %#v", decisions)
	}
	audit, err := f.audits.GetByTaskID(ctx, verifier.TaskID)
	if err != nil || audit.Decision != MergeGateDecisionFallback {
		t.Fatalf("invalid rework context must write fallback audit: %#v err=%v", audit, err)
	}
	if _, err := f.effects.GetByDedupeKey(ctx, "merge-gate-fallback-im:"+verifier.TaskID); err != nil {
		t.Fatalf("invalid rework context fallback must notify human: %v", err)
	}
}

func TestAutoMergeGateConflictResolutionRecheckFailureDefers(t *testing.T) {
	ctx := context.Background()
	f := newConflictGateFixture(t)
	client := &fakeGateClient{liveHeadSHA: gateHeadSHA, mergeErr: conflictGateError(), readErr: errors.New("network unreachable"), failReadAt: 2}
	orch := f.orchestrator(client)
	verifier := f.verifiedTask(t, ctx)

	first, err := orch.RunAutoMergeGate(ctx, 5)
	if err != nil || len(first) != 1 || first[0].Decision != MergeGateDecisionSkipped {
		t.Fatalf("failed recheck must skip, got %#v err=%v", first, err)
	}
	if _, err := f.audits.GetByTaskID(ctx, verifier.TaskID); !errors.Is(err, storerepo.ErrNotFound) {
		t.Fatalf("failed recheck must not write audit, err=%v", err)
	}
	if _, err := f.tasks.GetByDedupeKey(ctx, "github:mr-rework:1001:12"); !errors.Is(err, storerepo.ErrNotFound) {
		t.Fatalf("failed recheck must not dispatch conflict task, err=%v", err)
	}
	var admission model.ActionAdmission
	if err := f.db.Where("task_id = ? AND kind = ?", verifier.TaskID, model.ActionAutoMerge).First(&admission).Error; err != nil || admission.NotSentAt == nil {
		t.Fatalf("merge admission must confirm not sent before recheck: %#v err=%v", admission, err)
	}

	client.readErr = nil
	client.mergeErr = nil
	second, err := orch.RunAutoMergeGate(ctx, 5)
	if err != nil || len(second) != 1 || second[0].Decision != MergeGateDecisionMerged {
		t.Fatalf("next tick must retry and merge, got %#v err=%v", second, err)
	}
	if client.mergeCalls != 2 {
		t.Fatalf("expected retry merge call, got %d", client.mergeCalls)
	}
}

func TestAutoMergeGateConflictResolutionConcurrentRunsDispatchOnce(t *testing.T) {
	ctx := context.Background()
	f := newConflictGateFixture(t)
	verifier := f.verifiedTask(t, ctx)
	clients := []*fakeGateClient{
		{liveHeadSHA: gateHeadSHA, mergeErr: conflictGateError()},
		{liveHeadSHA: gateHeadSHA, mergeErr: conflictGateError()},
	}
	orchs := []*Orchestrator{f.orchestrator(clients[0]), f.orchestrator(clients[1])}
	results := make([][]MergeGateTickResult, len(orchs))
	errs := make([]error, len(orchs))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range orchs {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			results[index], errs[index] = orchs[index].RunAutoMergeGate(ctx, 5)
		}(i)
	}
	close(start)
	wg.Wait()

	dispatched := 0
	for i := range orchs {
		if errs[i] != nil {
			t.Fatalf("concurrent gate %d error: %v", i, errs[i])
		}
		for _, decision := range results[i] {
			if decision.Decision == MergeGateDecisionConflictResolutionDispatched {
				dispatched++
			}
			if decision.Decision == MergeGateDecisionFallback {
				t.Fatalf("concurrent conflict dispatch must not fall back: %#v", results[i])
			}
		}
	}
	if dispatched != 1 {
		t.Fatalf("concurrent runs dispatched %d times, want 1: %#v", dispatched, results)
	}
	var tasks int64
	if err := f.db.Model(&model.Task{}).Where("dedupe_key = ?", "github:mr-rework:1001:12").Count(&tasks).Error; err != nil || tasks != 1 {
		t.Fatalf("concurrent dispatch task count=%d err=%v", tasks, err)
	}
	var audits int64
	if err := f.db.Model(&model.MergeGateAudit{}).Where("task_id = ?", verifier.TaskID).Count(&audits).Error; err != nil || audits != 1 {
		t.Fatalf("concurrent dispatch audit count=%d err=%v", audits, err)
	}
}

func TestManualConflictResolutionIsNotLimitedByAutoAttempts(t *testing.T) {
	ctx := context.Background()
	f := newConflictGateFixture(t)
	for i := 0; i < 2; i++ {
		if err := f.audits.Create(ctx, &model.MergeGateAudit{
			AuditID: fmt.Sprintf("manual-limit-%d", i), TaskID: fmt.Sprintf("manual-prior-%d", i),
			RepositoryID: fixtureRepositoryID, MergeRequestIID: 12, Decision: MergeGateDecisionConflictResolutionDispatched,
		}); err != nil {
			t.Fatalf("seed prior dispatch audit: %v", err)
		}
	}
	orch := f.orchestrator(&fakeGateClient{liveHeadSHA: gateHeadSHA})
	repositoryID := fixtureRepositoryID
	task, err := orch.StartOrResumeMergeRequestRework(ctx, model.MergeRequestReworkRequest{
		DedupeKey: "github:mr-rework:1001:12", Source: "github", ProjectID: "1001", ProjectPath: "group/project",
		RepositoryURL: "https://github.example/group/project.git", RepositoryID: &repositoryID,
		MergeRequestIID: 12, MergeRequestURL: "https://github.example/group/project/pull/12",
		SourceBranch: "feature/change", TargetBranch: "main", ExpectedHeadSHA: gateHeadSHA,
		NoteID: 20001, ResumeContext: "Resolve merge conflicts manually", RequesterPreAuthorized: true,
		SyncTargetBranch: true, TriggerSource: "comment",
	})
	if err != nil {
		t.Fatalf("manual conflict resolution must not be limited: %v", err)
	}
	if task == nil || task.Status != model.TaskStatusPending {
		t.Fatalf("unexpected manual conflict task: %#v", task)
	}
}
