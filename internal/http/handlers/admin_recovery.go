package handlers

import (
	"context"
	"errors"
	"net/http"
	"sdlc-coordinator/internal/i18n"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/orchestrator"
	"sdlc-coordinator/internal/store/repository"

	"github.com/gin-gonic/gin"
)

type adminTaskRecovery interface {
	AssessTaskRecovery(context.Context, string) (orchestrator.RecoveryAssessment, error)
	RecoverBlockedTask(context.Context, string, string, orchestrator.RecoverTaskRequest) (*orchestrator.RecoverTaskResponse, error)
}

type adminExecutionExitConfirmation interface {
	ConfirmExecutionExit(context.Context, string, string, orchestrator.ConfirmExecutionExitRequest) (*model.ExecutionExitConfirmation, error)
}

type confirmExecutionExitBody struct {
	RequestID           string `json:"request_id"`
	Reason              string `json:"reason"`
	ExecutionID         string `json:"execution_id"`
	ExpectedFingerprint string `json:"expected_fingerprint"`
}

type recoverTaskBody struct {
	RequestID              string `json:"request_id"`
	BlockRevision          string `json:"block_revision"`
	Reason                 string `json:"reason"`
	AcknowledgeUnknownRisk bool   `json:"acknowledge_unknown_risk"`
}

type recoveryAssessmentResponse struct {
	TaskID                   string                              `json:"task_id"`
	Classification           string                              `json:"classification"`
	Eligible                 bool                                `json:"eligible"`
	RequiresRiskConfirmation bool                                `json:"requires_risk_confirmation"`
	ReasonCode               string                              `json:"reason_code"`
	ReasonSummary            string                              `json:"reason_summary"`
	Remediation              string                              `json:"remediation,omitempty"`
	SourceRunID              string                              `json:"source_run_id,omitempty"`
	CheckedAt                string                              `json:"checked_at"`
	BlockRevision            string                              `json:"block_revision"`
	FailureStage             string                              `json:"failure_stage,omitempty"`
	FailureCode              string                              `json:"failure_code,omitempty"`
	FailureSummary           string                              `json:"failure_summary,omitempty"`
	UnconfirmedExecutions    []orchestrator.UnconfirmedExecution `json:"unconfirmed_executions,omitempty"`
	SafetyBlockers           []orchestrator.SafetyBlocker        `json:"safety_blockers"`
}

func (handler *AdminOperationHandler) recoveryFor(c *gin.Context) adminTaskRecovery {
	operations := handler.operationsFor(c)
	recovery, _ := operations.(adminTaskRecovery)
	return recovery
}

// ConfirmExecutionExit records a tenant admin reconciliation of one execution
// the operator selected. It never starts, stops or rewrites an execution.
func (handler *AdminOperationHandler) ConfirmExecutionExit(c *gin.Context) {
	actor := currentActor(c)
	if actor == nil || actor.ID == 0 {
		writeLocalizedError(c, http.StatusUnauthorized, "unauthenticated", i18n.KeyAuthSignInRequired)
		return
	}
	confirmation, _ := handler.operationsFor(c).(adminExecutionExitConfirmation)
	if confirmation == nil {
		writeLocalizedError(c, http.StatusServiceUnavailable, "operations_unavailable", i18n.KeyRecoveryUnavailable)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
	var body confirmExecutionExitBody
	if !decodeAdminConnectorBody(c, &body) {
		return
	}
	if strings.TrimSpace(body.RequestID) == "" || strings.TrimSpace(body.Reason) == "" || strings.TrimSpace(body.ExecutionID) == "" ||
		strings.TrimSpace(body.ExpectedFingerprint) == "" || utf8.RuneCountInString(body.Reason) > 1000 {
		writeLocalizedError(c, http.StatusBadRequest, "invalid_body", i18n.KeyRecoveryExitInvalidBody)
		return
	}
	stored, err := confirmation.ConfirmExecutionExit(c.Request.Context(), c.Param("task_id"), strconv.FormatUint(uint64(actor.ID), 10), orchestrator.ConfirmExecutionExitRequest{
		ExecutionID: body.ExecutionID, ExpectedFingerprint: body.ExpectedFingerprint,
		RequestID: body.RequestID, Reason: body.Reason,
	})
	if err != nil {
		writeExecutionExitError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"confirmation_id":   stored.ConfirmationID,
		"task_id":           stored.TaskID,
		"run_id":            stored.RunID,
		"execution_id":      stored.ExecutionID,
		"remote_state":      stored.RemoteState,
		"remote_message":    stored.RemoteMessage,
		"source_generation": stored.SourceGeneration,
		"confirmed_at":      stored.ConfirmedAt.UTC().Format(time.RFC3339),
	})
}

func writeExecutionExitError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, orchestrator.ErrExecutionExitStillRunning):
		writeLocalizedError(c, http.StatusConflict, "execution_still_running", i18n.KeyRecoveryExecutionStillRunning)
	case errors.Is(err, orchestrator.ErrExecutionExitStatusUnknown):
		writeLocalizedError(c, http.StatusConflict, "execution_status_unknown", i18n.KeyRecoveryExecutionStatusUnknown)
	case errors.Is(err, repository.ErrExecutionExitNotRequired):
		writeLocalizedError(c, http.StatusConflict, "execution_exit_not_required", i18n.KeyRecoveryExecutionExitNotRequired)
	case errors.Is(err, repository.ErrExecutionExitNotFound):
		writeLocalizedError(c, http.StatusNotFound, "execution_not_found", i18n.KeyRecoveryExecutionNotFound)
	case errors.Is(err, repository.ErrExecutionFingerprintChanged):
		writeLocalizedError(c, http.StatusConflict, "execution_evidence_changed", i18n.KeyRecoveryEvidenceChanged)
	case errors.Is(err, repository.ErrRecoveryGenerationMismatch), errors.Is(err, repository.ErrRecoveryRevisionChanged), errors.Is(err, repository.ErrRecoveryStateChanged):
		writeLocalizedError(c, http.StatusConflict, "task_recovery_stale", i18n.KeyRecoveryTaskStale)
	case errors.Is(err, repository.ErrRecoveryRequestConflict):
		writeLocalizedError(c, http.StatusConflict, "recovery_request_conflict", i18n.KeyRecoveryRequestConflict)
	case errors.Is(err, orchestrator.ErrRecoveryInvalid), errors.Is(err, repository.ErrInvalidExecutionConfirmation):
		writeLocalizedError(c, http.StatusBadRequest, "invalid_body", i18n.KeyRecoveryConfirmInvalidBody)
	case errors.Is(err, orchestrator.ErrExecutionExitUnavailable):
		writeLocalizedError(c, http.StatusServiceUnavailable, "operations_unavailable", i18n.KeyRecoveryExitUnavailable)
	case errors.Is(err, repository.ErrNotFound):
		writeLocalizedError(c, http.StatusNotFound, "not_found", i18n.KeyRecoveryTaskNotFound)
	default:
		writeLocalizedError(c, http.StatusInternalServerError, "internal_error", i18n.KeyRecoveryExitFailed)
	}
}

func (handler *AdminOperationHandler) GetTaskRecovery(c *gin.Context) {
	recovery := handler.recoveryFor(c)
	if recovery == nil {
		writeLocalizedError(c, http.StatusServiceUnavailable, "operations_unavailable", i18n.KeyRecoveryUnavailable)
		return
	}
	assessment, err := recovery.AssessTaskRecovery(c.Request.Context(), c.Param("task_id"))
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			writeLocalizedError(c, http.StatusNotFound, "not_found", i18n.KeyRecoveryTaskNotFound)
			return
		}
		if errors.Is(err, context.DeadlineExceeded) {
			writeLocalizedError(c, http.StatusServiceUnavailable, "recovery_check_unavailable", i18n.KeyRecoveryCheckUnavailable)
			return
		}
		writeLocalizedError(c, http.StatusServiceUnavailable, "recovery_check_unavailable", i18n.KeyRecoveryCheckUnavailable)
		return
	}
	blockers := assessment.SafetyBlockers
	if blockers == nil {
		blockers = []orchestrator.SafetyBlocker{}
	}
	c.JSON(http.StatusOK, recoveryAssessmentResponse{
		TaskID: c.Param("task_id"), Classification: string(assessment.Classification),
		Eligible: assessment.Eligible, RequiresRiskConfirmation: assessment.RequiresRiskConfirmation,
		ReasonCode: assessment.ReasonCode, ReasonSummary: assessment.ReasonSummary, Remediation: assessment.Remediation,
		SourceRunID: assessment.SourceRunID, BlockRevision: assessment.BlockRevision,
		CheckedAt:    assessment.CheckedAt.UTC().Format(time.RFC3339),
		FailureStage: assessment.FailureStage, FailureCode: assessment.FailureCode, FailureSummary: assessment.FailureSummary,
		UnconfirmedExecutions: assessment.UnconfirmedExecutions,
		SafetyBlockers:        blockers,
	})
}

func (handler *AdminOperationHandler) RecoverTask(c *gin.Context) {
	actor := currentActor(c)
	if actor == nil || actor.ID == 0 {
		writeLocalizedError(c, http.StatusUnauthorized, "unauthenticated", i18n.KeyAuthSignInRequired)
		return
	}
	recovery := handler.recoveryFor(c)
	if recovery == nil {
		writeLocalizedError(c, http.StatusServiceUnavailable, "operations_unavailable", i18n.KeyRecoveryUnavailable)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
	var body recoverTaskBody
	if !decodeAdminConnectorBody(c, &body) {
		return
	}
	if strings.TrimSpace(body.RequestID) == "" || strings.TrimSpace(body.BlockRevision) == "" {
		writeLocalizedError(c, http.StatusBadRequest, "invalid_body", i18n.KeyRecoveryRequestInvalidBody)
		return
	}
	if utf8.RuneCountInString(body.Reason) > 1000 {
		writeLocalizedError(c, http.StatusBadRequest, "invalid_body", i18n.KeyRecoveryNoteTooLong)
		return
	}
	response, err := recovery.RecoverBlockedTask(c.Request.Context(), c.Param("task_id"), strconv.FormatUint(uint64(actor.ID), 10), orchestrator.RecoverTaskRequest{
		RequestID: body.RequestID, BlockRevision: body.BlockRevision, Reason: body.Reason,
		AcknowledgeUnknownRisk: body.AcknowledgeUnknownRisk,
	})
	if err != nil {
		writeRecoveryError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"replayed": response.Replayed,
		"recovery": response.Recovery,
		"task":     taskResponse(response.Task),
	})
}

func writeRecoveryError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, repository.ErrRecoveryRequestConflict):
		writeLocalizedError(c, http.StatusConflict, "recovery_request_conflict", i18n.KeyRecoveryRequestConflictParams)
	case errors.Is(err, repository.ErrRecoveryRevisionChanged), errors.Is(err, repository.ErrRecoveryStateChanged):
		writeLocalizedError(c, http.StatusConflict, "task_recovery_stale", i18n.KeyRecoveryTaskStale)
	case errors.Is(err, repository.ErrRecoveryNotEligible):
		writeLocalizedError(c, http.StatusConflict, "task_recovery_not_eligible", i18n.KeyRecoveryNotEligible)
	case errors.Is(err, orchestrator.ErrRecoverySafetyBlocked):
		writeLocalizedError(c, http.StatusConflict, "task_recovery_safety_blocked", i18n.KeyRecoverySafetyBlocked)
	case errors.Is(err, repository.ErrRecoveryRiskRequired):
		writeLocalizedError(c, http.StatusBadRequest, "recovery_risk_confirmation_required", i18n.KeyRecoveryRiskConfirmationRequired)
	case errors.Is(err, orchestrator.ErrRecoveryInvalid), errors.Is(err, repository.ErrInvalidRecoveryCommand):
		writeLocalizedError(c, http.StatusBadRequest, "invalid_body", i18n.KeyRecoveryInvalidBody)
	case errors.Is(err, orchestrator.ErrRecoveryUnavailable):
		writeLocalizedError(c, http.StatusServiceUnavailable, "operations_unavailable", i18n.KeyRecoveryUnavailable)
	case errors.Is(err, context.DeadlineExceeded):
		writeLocalizedError(c, http.StatusServiceUnavailable, "recovery_check_unavailable", i18n.KeyRecoveryCheckUnavailable)
	case errors.Is(err, repository.ErrNotFound):
		writeLocalizedError(c, http.StatusNotFound, "not_found", i18n.KeyRecoveryTaskNotFound)
	default:
		writeLocalizedError(c, http.StatusInternalServerError, "internal_error", i18n.KeyRecoveryFailed)
	}
}
