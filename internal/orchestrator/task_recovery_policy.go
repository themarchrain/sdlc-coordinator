package orchestrator

import (
	"context"
	"fmt"
	"strings"
	"time"

	"sdlc-coordinator/internal/adapters/codehost"
	"sdlc-coordinator/internal/failure"
	"sdlc-coordinator/internal/i18n"
	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/registeredrepo"
	"sdlc-coordinator/internal/store/repository"
)

const (
	RecoveryReasonEligible            = "eligible"
	RecoveryReasonUnknownConfirmation = "unknown_risk_confirmation_required"
	RecoveryReasonFailurePrerequisite = "failure_prerequisite"
	RecoveryReasonFailureFatal        = "failure_fatal"
)

const (
	RecoverySafetyTaskNotFound           = "task_not_found"
	RecoverySafetyTaskNotBlocked         = "task_not_blocked"
	RecoverySafetyStopRequested          = "stop_requested"
	RecoverySafetyExecutionActive        = "execution_active"
	RecoverySafetyExecutionUnconfirmed   = "execution_unconfirmed"
	RecoverySafetySubmissionProcessing   = "submission_processing"
	RecoverySafetySubmissionUnsettled    = "submission_unsettled"
	RecoverySafetyWritebackPending       = "writeback_pending"
	RecoverySafetyWritebackUnknown       = "writeback_unknown"
	RecoverySafetyActionUnsettled        = "action_unsettled"
	RecoverySafetyCriticalEffectPending  = "critical_effect_pending"
	RecoverySafetyActiveExecutionLease   = "active_execution_lease"
	RecoverySafetyMergeAuditUnsettled    = "merge_audit_unsettled"
	RecoverySafetyRepositoryNotBound     = "repository_not_bound"
	RecoverySafetyRepositoryLookupFailed = "repository_lookup_failed"
	RecoverySafetyRepositoryDisabled     = "repository_disabled"
	RecoverySafetyTaskObjectInvalid      = "task_object_invalid"
	RecoverySafetyTaskContextInvalid     = "task_context_invalid"
	RecoverySafetyHeadCheckUnavailable   = "head_check_unavailable"
	RecoverySafetyHeadSuperseded         = "head_superseded"
	RecoverySafetyObjectStateUnavailable = "object_state_unavailable"
	RecoverySafetyObjectNotOpen          = "object_not_open"
	RecoverySafetyCheckUnavailable       = "safety_check_unavailable"
)

type SafetyBlocker struct {
	Code        string `json:"code"`
	Summary     string `json:"summary"`
	Remediation string `json:"remediation,omitempty"`
}

type RecoveryFacts struct {
	Task                  *model.Task
	Runs                  []model.Run
	Executions            []model.AgentExecution
	ResultSubmissions     []model.ResultSubmission
	Writebacks            []model.Writeback
	Effects               []model.Effect
	ActionAdmissions      []model.ActionAdmission
	WorkItemLeases        []model.WorkItemLease
	DeliveryCheckpoints   []model.DeveloperDeliveryCheckpoint
	ExitConfirmations     []model.ExecutionExitConfirmation
	MergeGateAudit        *model.MergeGateAudit
	Stop                  *model.StopRequest
	Repository            *registeredrepo.RegisteredRepository
	RepositoryLookupError string
	TaskObjectValid       *bool
	TaskObjectReason      string
	ContextValid          *bool
	ContextReason         string
	ExpectedHeadSHA       string
	CurrentHeadSHA        string
	HeadCheckRequired     bool
	HeadCheckUnavailable  bool
	HeadCheckError        string
	// ObjectStateCheckRequired 表示任务目标（PR/MR 或 issue）必须有可确认的开放状态。
	ObjectStateCheckRequired  bool
	CurrentObjectState        string
	ObjectStateUnavailable    bool
	ObjectStateError          string
	DispatchProvenNotSent     bool
	DispatchProvenNotSentRuns map[string]bool
	SafetyBlockers            []SafetyBlocker
	SnapshotVersion           string
	SafetyDigest              string
	CheckedAt                 time.Time
	FailureInfo               *failure.Info
}

type RecoveryAssessment struct {
	Classification           failure.Classification `json:"classification"`
	Eligible                 bool                   `json:"eligible"`
	RequiresRiskConfirmation bool                   `json:"requires_risk_confirmation"`
	ReasonCode               string                 `json:"reason_code"`
	ReasonSummary            string                 `json:"reason_summary"`
	Remediation              string                 `json:"remediation,omitempty"`
	SourceRunID              string                 `json:"source_run_id,omitempty"`
	CheckedAt                time.Time              `json:"checked_at"`
	BlockRevision            string                 `json:"block_revision"`
	SafetyBlockers           []SafetyBlocker        `json:"safety_blockers"`
	FailureStage             string                 `json:"failure_stage,omitempty"`
	FailureCode              string                 `json:"failure_code,omitempty"`
	FailureSummary           string                 `json:"failure_summary,omitempty"`
	UnconfirmedExecutions    []UnconfirmedExecution `json:"unconfirmed_executions,omitempty"`
	DBSnapshotVersion        string                 `json:"db_snapshot_version,omitempty"`
	TaskVersion              string                 `json:"-"`
	SafetyDigest             string                 `json:"-"`
	RecoveryGeneration       uint64                 `json:"-"`
}

// UnconfirmedExecution is one execution record that has no exit proof of its
// own. The operator confirms exit by execution id and fingerprint, so the row
// they saw is the row that gets reconciled.
type UnconfirmedExecution struct {
	RunID       string `json:"run_id"`
	ExecutionID string `json:"execution_id"`
	Fingerprint string `json:"fingerprint"`
	Status      string `json:"status"`
	StartedAt   string `json:"started_at,omitempty"`
	FinishedAt  string `json:"finished_at,omitempty"`
}

type RecoveryFactsReader interface {
	Read(ctx context.Context, taskID string) (RecoveryFacts, error)
}

func (o *Orchestrator) AssessTaskRecovery(ctx context.Context, taskID string) (RecoveryAssessment, error) {
	return assessTaskRecovery(ctx, o.recoveryReader, taskID, i18n.FromContext(ctx))
}

func AssessTaskRecovery(ctx context.Context, reader RecoveryFactsReader, taskID string) (RecoveryAssessment, error) {
	return assessTaskRecovery(ctx, reader, taskID, i18n.ZhCN)
}

func assessTaskRecovery(ctx context.Context, reader RecoveryFactsReader, taskID string, locale i18n.Locale) (RecoveryAssessment, error) {
	if reader == nil {
		return RecoveryAssessment{Classification: failure.ClassificationUnknown, ReasonCode: RecoverySafetyCheckUnavailable, ReasonSummary: i18n.Text(locale, i18n.KeyRecoveryCheckReaderUnavailable)}, fmt.Errorf("recovery facts reader is required")
	}
	assessmentCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	facts, err := reader.Read(i18n.WithLocale(assessmentCtx, locale), taskID)
	if err != nil {
		return RecoveryAssessment{
			Classification: failure.Classify(nil),
			ReasonCode:     RecoverySafetyCheckUnavailable,
			ReasonSummary:  i18n.Text(locale, i18n.KeyRecoveryCheckTemporarilyUnavailable),
			CheckedAt:      time.Now().UTC(),
		}, fmt.Errorf("assess task recovery: %w", err)
	}
	return evaluateTaskRecovery(facts, locale), nil
}

func EvaluateTaskRecovery(facts RecoveryFacts) RecoveryAssessment {
	return evaluateTaskRecovery(facts, i18n.ZhCN)
}

func evaluateTaskRecovery(facts RecoveryFacts, locale i18n.Locale) RecoveryAssessment {
	info := facts.FailureInfo
	assessment := RecoveryAssessment{
		Classification:    failure.Classify(info),
		CheckedAt:         facts.CheckedAt,
		SourceRunID:       sourceRunID(facts),
		DBSnapshotVersion: facts.SnapshotVersion,
		SafetyDigest:      facts.SafetyDigest,
	}
	if facts.Task != nil {
		assessment.TaskVersion = repository.RecoveryTaskVersion(facts.Task)
		assessment.RecoveryGeneration = facts.Task.RecoveryGeneration
	}
	if assessment.CheckedAt.IsZero() {
		assessment.CheckedAt = time.Now().UTC()
	}
	if info != nil {
		assessment.FailureStage = info.Stage
		assessment.FailureCode = info.Code
		assessment.FailureSummary = info.Summary
	}
	if facts.Task != nil {
		assessment.BlockRevision = repository.RecoveryBlockRevision(facts.Task, facts.SafetyDigest)
	}
	blockers := append([]SafetyBlocker(nil), facts.SafetyBlockers...)
	addBlocker := func(code, summary, remediation string) {
		for _, existing := range blockers {
			if existing.Code == code {
				return
			}
		}
		blockers = append(blockers, SafetyBlocker{Code: code, Summary: summary, Remediation: remediation})
	}

	if facts.Task == nil {
		addBlocker(RecoverySafetyTaskNotFound, i18n.Text(locale, i18n.KeyRecoveryReasonTaskNotFound), "")
	} else {
		if facts.Task.Status != model.TaskStatusBlocked {
			addBlocker(RecoverySafetyTaskNotBlocked, i18n.Text(locale, i18n.KeyRecoveryReasonTaskNotBlocked, facts.Task.Status), i18n.Text(locale, i18n.KeyRecoveryReasonTaskNotBlockedRemediation))
		}
		if facts.Stop != nil {
			addBlocker(RecoverySafetyStopRequested, i18n.Text(locale, i18n.KeyRecoveryReasonStopRequested), "")
		}
	}

	assessment.UnconfirmedExecutions = evaluateExecutionSafety(facts, locale, addBlocker)
	evaluateExternalActions(facts, locale, addBlocker)
	evaluateObjectAndRepository(facts, locale, addBlocker)
	evaluateConflicts(facts, locale, addBlocker)

	assessment.SafetyBlockers = blockers
	if len(blockers) > 0 {
		assessment.Eligible = false
		assessment.RequiresRiskConfirmation = false
		assessment.ReasonCode = blockers[0].Code
		assessment.ReasonSummary = blockers[0].Summary
		assessment.Remediation = blockers[0].Remediation
		return assessment
	}

	switch assessment.Classification {
	case failure.ClassificationPrerequisite:
		// 执行面没有可查询的 CLI 或配置探针，任何"已修复"的判断都是猜测；
		// 这类失败只能先在环境上修，再新建任务。
		assessment.Eligible = false
		assessment.ReasonCode = RecoveryReasonFailurePrerequisite
		assessment.ReasonSummary = firstNonEmpty(infoSummary(info), i18n.Text(locale, i18n.KeyRecoveryReasonPrerequisiteFallback))
		assessment.Remediation = i18n.Text(locale, i18n.KeyRecoveryReasonPrerequisiteRemediation)
	case failure.ClassificationFatal:
		assessment.Eligible = false
		assessment.ReasonCode = RecoveryReasonFailureFatal
		assessment.ReasonSummary = firstNonEmpty(infoSummary(info), i18n.Text(locale, i18n.KeyRecoveryReasonFatalFallback))
		assessment.Remediation = firstNonEmpty(infoSummary(info), i18n.Text(locale, i18n.KeyRecoveryReasonFatalRemediation))
	case failure.ClassificationTransient:
		assessment.Eligible = true
		assessment.ReasonCode = RecoveryReasonEligible
		assessment.ReasonSummary = i18n.Text(locale, i18n.KeyRecoveryReasonTransient)
	case failure.ClassificationUnknown:
		assessment.Eligible = true
		assessment.RequiresRiskConfirmation = true
		assessment.ReasonCode = RecoveryReasonUnknownConfirmation
		assessment.ReasonSummary = i18n.Text(locale, i18n.KeyRecoveryReasonUnknown)
	}
	return assessment
}

// evaluateExecutionSafety checks every execution of the task, because an older
// uncertain execution can still hold the workspace. It returns the executions
// that only a human exit confirmation can clear.
func evaluateExecutionSafety(facts RecoveryFacts, locale i18n.Locale, add func(string, string, string)) []UnconfirmedExecution {
	source := sourceRun(facts)
	var unconfirmed []UnconfirmedExecution
	for _, execution := range facts.Executions {
		blocker, blocked := executionExitBlocker(facts, execution, locale)
		if !blocked {
			continue
		}
		add(blocker.Code, blocker.Summary, blocker.Remediation)
		if blocker.Code == RecoverySafetyExecutionUnconfirmed {
			unconfirmed = append(unconfirmed, unconfirmedExecutionOf(execution))
		}
	}
	// 来源 Run 没有执行行时，Runner 404 或投影缺失都不能证明执行已退出，
	// 也没有可确认的对象，只能换任务。
	if source == nil {
		if !facts.DispatchProvenNotSent {
			add(RecoverySafetyExecutionUnconfirmed, i18n.Text(locale, i18n.KeyRecoveryReasonExecutionNoEvidence), i18n.Text(locale, i18n.KeyRecoveryReasonExecutionNoRecordRemediation))
		}
		return unconfirmed
	}
	execution := latestExecutionForRun(facts.Executions, source.RunID)
	if execution == nil {
		if !facts.DispatchProvenNotSent {
			add(RecoverySafetyExecutionUnconfirmed, i18n.Text(locale, i18n.KeyRecoveryReasonExecutionNoEndRecord), i18n.Text(locale, i18n.KeyRecoveryReasonExecutionNoRecordRemediation))
		}
		return unconfirmed
	}
	if model.ExecutionNeedsExitConfirmation(execution) {
		return unconfirmed
	}
	if execution.ExecutionID != "" && execution.ExecutionID != source.RunID {
		add(RecoverySafetyExecutionUnconfirmed, i18n.Text(locale, i18n.KeyRecoveryReasonExecutionIdentityMismatch), i18n.Text(locale, i18n.KeyRecoveryReasonExecutionReconcileRemediation))
		return unconfirmed
	}
	if strings.TrimSpace(execution.RequestHash) == "" {
		add(RecoverySafetyExecutionUnconfirmed, i18n.Text(locale, i18n.KeyRecoveryReasonExecutionRequestHashMissing), i18n.Text(locale, i18n.KeyRecoveryReasonExecutionReconcileRemediation))
	}
	return unconfirmed
}

func unconfirmedExecutionOf(execution model.AgentExecution) UnconfirmedExecution {
	record := UnconfirmedExecution{
		RunID:       execution.RunID,
		ExecutionID: execution.ExecutionID,
		Fingerprint: model.ExecutionExitFingerprint(&execution),
		Status:      string(execution.Status),
	}
	if execution.StartedAt != nil {
		record.StartedAt = execution.StartedAt.UTC().Format(time.RFC3339)
	}
	if execution.FinishedAt != nil {
		record.FinishedAt = execution.FinishedAt.UTC().Format(time.RFC3339)
	}
	return record
}

// executionExitBlocker reports why one execution record fails to prove that its
// process is gone. Every execution of the task is checked, not just the source
// run, because an older uncertain execution can still hold the workspace.
func executionExitBlocker(facts RecoveryFacts, execution model.AgentExecution, locale i18n.Locale) (SafetyBlocker, bool) {
	// 派发请求从未发出时不存在进程，不用人工确认。
	if facts.DispatchProvenNotSentRuns[execution.RunID] {
		return SafetyBlocker{}, false
	}
	if execution.Status == model.AgentExecutionStatusDispatching || model.ExecutionIsActive(&execution) {
		return SafetyBlocker{Code: RecoverySafetyExecutionActive, Summary: i18n.Text(locale, i18n.KeyRecoveryReasonExecutionActive), Remediation: i18n.Text(locale, i18n.KeyRecoveryReasonExecutionActiveRemediation)}, true
	}
	if !model.ExecutionNeedsExitConfirmation(&execution) {
		return SafetyBlocker{}, false
	}
	if exitConfirmationCoversExecution(facts, execution) {
		return SafetyBlocker{}, false
	}
	return SafetyBlocker{Code: RecoverySafetyExecutionUnconfirmed, Summary: i18n.Text(locale, i18n.KeyRecoveryReasonExecutionUnconfirmedHistory), Remediation: i18n.Text(locale, i18n.KeyRecoveryReasonExecutionExitConfirmRemediation)}, true
}

// exitConfirmationCoversExecution requires the confirmation to describe this
// exact execution evidence. A confirmation recorded at an earlier recovery
// generation still holds: an exited process does not start again because the
// task moved on, and the fingerprint pins the row the operator saw.
func exitConfirmationCoversExecution(facts RecoveryFacts, execution model.AgentExecution) bool {
	if facts.Task == nil {
		return false
	}
	fingerprint := model.ExecutionExitFingerprint(&execution)
	for index := len(facts.ExitConfirmations) - 1; index >= 0; index-- {
		confirmation := facts.ExitConfirmations[index]
		if confirmation.RunID != execution.RunID || confirmation.ExecutionID != execution.ExecutionID {
			continue
		}
		return confirmation.ExecutionFingerprint == fingerprint
	}
	return false
}

func evaluateExternalActions(facts RecoveryFacts, locale i18n.Locale, add func(string, string, string)) {
	now := facts.CheckedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	for _, submission := range facts.ResultSubmissions {
		switch submission.Status {
		case model.ResultSubmissionStatusProcessing:
			add(RecoverySafetySubmissionProcessing, i18n.Text(locale, i18n.KeyRecoveryReasonSubmissionProcessing), i18n.Text(locale, i18n.KeyRecoveryReasonSubmissionProcessingRemediation))
		case model.ResultSubmissionStatusUnknown, model.ResultSubmissionStatusInterrupted:
			add(RecoverySafetySubmissionUnsettled, i18n.Text(locale, i18n.KeyRecoveryReasonSubmissionUnsettled), i18n.Text(locale, i18n.KeyRecoveryReasonSubmissionUnsettledRemediation))
		}
	}
	for _, writeback := range facts.Writebacks {
		switch writeback.Status {
		case model.WritebackStatusPending, model.WritebackStatusRunning:
			add(RecoverySafetyWritebackPending, i18n.Text(locale, i18n.KeyRecoveryReasonWritebackPending), i18n.Text(locale, i18n.KeyRecoveryReasonWritebackPendingRemediation))
		case model.WritebackStatusUnknown:
			add(RecoverySafetyWritebackUnknown, i18n.Text(locale, i18n.KeyRecoveryReasonWritebackUnknown), i18n.Text(locale, i18n.KeyRecoveryReasonWritebackUnknownRemediation))
		}
	}
	for _, effect := range facts.Effects {
		if !effect.Critical {
			continue
		}
		switch effect.Status {
		case model.EffectStatusPending, model.EffectStatusRunning, model.EffectStatusDeliveryUnverified:
			add(RecoverySafetyCriticalEffectPending, i18n.Text(locale, i18n.KeyRecoveryReasonCriticalEffect), i18n.Text(locale, i18n.KeyRecoveryReasonCriticalEffectRemediation))
		}
	}
	for _, admission := range facts.ActionAdmissions {
		if admission.Kind != model.ActionGitCommit && admission.Kind != model.ActionGitPush {
			continue
		}
		if admission.CompletedAt == nil && admission.NotSentAt == nil {
			add(RecoverySafetyActionUnsettled, i18n.Text(locale, i18n.KeyRecoveryReasonActionUnsettled), i18n.Text(locale, i18n.KeyRecoveryReasonActionUnsettledRemediation))
		}
	}
	for _, lease := range facts.WorkItemLeases {
		if lease.LeaseUntil.After(now) {
			add(RecoverySafetyActiveExecutionLease, i18n.Text(locale, i18n.KeyRecoveryReasonActiveLease), i18n.Text(locale, i18n.KeyRecoveryReasonActiveLeaseRemediation))
		}
	}
	if facts.MergeGateAudit != nil && strings.TrimSpace(facts.MergeGateAudit.Decision) == "" {
		add(RecoverySafetyMergeAuditUnsettled, i18n.Text(locale, i18n.KeyRecoveryReasonMergeAudit), i18n.Text(locale, i18n.KeyRecoveryReasonMergeAuditRemediation))
	}
}

func evaluateObjectAndRepository(facts RecoveryFacts, locale i18n.Locale, add func(string, string, string)) {
	if facts.TaskObjectValid != nil && !*facts.TaskObjectValid {
		add(RecoverySafetyTaskObjectInvalid, firstNonEmpty(facts.TaskObjectReason, i18n.Text(locale, i18n.KeyRecoveryReasonObjectInvalid)), i18n.Text(locale, i18n.KeyRecoveryReasonObjectInvalidRemediation))
	}
	if facts.ContextValid != nil && !*facts.ContextValid {
		add(RecoverySafetyTaskContextInvalid, firstNonEmpty(facts.ContextReason, i18n.Text(locale, i18n.KeyRecoveryReasonContextInvalid)), i18n.Text(locale, i18n.KeyRecoveryReasonContextInvalidRemediation))
	}
	if facts.RepositoryLookupError != "" && facts.Repository == nil {
		code := RecoverySafetyRepositoryLookupFailed
		summary := i18n.Text(locale, i18n.KeyRecoveryReasonRepositoryLookupFailed)
		if facts.Task != nil && (facts.Task.RepositoryID == nil || strings.TrimSpace(*facts.Task.RepositoryID) == "") {
			code = RecoverySafetyRepositoryNotBound
			summary = i18n.Text(locale, i18n.KeyRecoveryReasonRepositoryNotBound)
		}
		add(code, summary, i18n.Text(locale, i18n.KeyRecoveryReasonRepositoryLookupRemediation))
		return
	}
	if facts.Repository == nil {
		add(RecoverySafetyRepositoryNotBound, i18n.Text(locale, i18n.KeyRecoveryReasonRepositoryNotBound), i18n.Text(locale, i18n.KeyRecoveryReasonRepositoryNotBoundRemediation))
		return
	}
	if facts.Repository.Status != registeredrepo.StatusEnabled {
		add(RecoverySafetyRepositoryDisabled, i18n.Text(locale, i18n.KeyRecoveryReasonRepositoryDisabled), i18n.Text(locale, i18n.KeyRecoveryReasonRepositoryDisabledRemediation))
	}
}

func evaluateConflicts(facts RecoveryFacts, locale i18n.Locale, add func(string, string, string)) {
	if facts.HeadCheckRequired {
		switch {
		case facts.HeadCheckUnavailable:
			add(RecoverySafetyHeadCheckUnavailable, i18n.Text(locale, i18n.KeyRecoveryReasonHeadUnavailable), i18n.Text(locale, i18n.KeyRecoveryReasonHeadRetryRemediation))
		case strings.TrimSpace(facts.CurrentHeadSHA) == "":
			add(RecoverySafetyHeadCheckUnavailable, i18n.Text(locale, i18n.KeyRecoveryReasonHeadEmpty), i18n.Text(locale, i18n.KeyRecoveryReasonHeadRetryRemediation))
		case facts.ExpectedHeadSHA != "" && !strings.EqualFold(facts.ExpectedHeadSHA, facts.CurrentHeadSHA):
			add(RecoverySafetyHeadSuperseded, i18n.Text(locale, i18n.KeyRecoveryReasonHeadSuperseded), i18n.Text(locale, i18n.KeyRecoveryReasonHeadSupersededRemediation))
		}
	}
	if facts.ObjectStateCheckRequired {
		if facts.ObjectStateUnavailable {
			add(RecoverySafetyObjectStateUnavailable, i18n.Text(locale, i18n.KeyRecoveryReasonObjectStateUnavailable), i18n.Text(locale, i18n.KeyRecoveryReasonHeadRetryRemediation))
		} else if facts.CurrentObjectState != string(codehost.MergeRequestStateOpen) {
			add(RecoverySafetyObjectNotOpen, i18n.Text(locale, i18n.KeyRecoveryReasonObjectNotOpen), i18n.Text(locale, i18n.KeyRecoveryReasonObjectNotOpenRemediation))
		}
	}
}

func sourceRunID(facts RecoveryFacts) string {
	if source := sourceRun(facts); source != nil {
		return source.RunID
	}
	return ""
}

func sourceRun(facts RecoveryFacts) *model.Run {
	if facts.Task == nil {
		return nil
	}
	if facts.Task.CurrentRunID != nil && strings.TrimSpace(*facts.Task.CurrentRunID) != "" {
		for index := range facts.Runs {
			if facts.Runs[index].RunID == *facts.Task.CurrentRunID {
				return &facts.Runs[index]
			}
		}
	}
	var latest *model.Run
	for index := range facts.Runs {
		run := &facts.Runs[index]
		if latest == nil || run.ID > latest.ID || (run.ID == latest.ID && run.CreatedAt.After(latest.CreatedAt)) {
			latest = run
		}
	}
	return latest
}

func latestExecutionForRun(executions []model.AgentExecution, runID string) *model.AgentExecution {
	var latest *model.AgentExecution
	for index := range executions {
		execution := &executions[index]
		if execution.RunID != runID {
			continue
		}
		if latest == nil || execution.ID > latest.ID {
			latest = execution
		}
	}
	return latest
}

func RecoveryBlockRevision(task *model.Task) string {
	return repository.RecoveryBlockRevision(task, "")
}

func infoSummary(info *failure.Info) string {
	if info == nil {
		return ""
	}
	return strings.TrimSpace(info.Summary)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
