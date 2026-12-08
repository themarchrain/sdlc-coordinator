package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"sdlc-coordinator/internal/controlplane"
	"sdlc-coordinator/internal/i18n"
	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/orchestrator"

	"github.com/gin-gonic/gin"
)

type fakeAdminRecovery struct {
	assessment orchestrator.RecoveryAssessment
	response   *orchestrator.RecoverTaskResponse
	err        error
	actorID    string
	request    orchestrator.RecoverTaskRequest
	locale     i18n.Locale
}

func (f *fakeAdminRecovery) Tick(context.Context, orchestrator.TickRequest) (*orchestrator.TickResult, error) {
	return nil, nil
}
func (f *fakeAdminRecovery) RetryEffect(context.Context, string) (*model.Effect, error) {
	return nil, nil
}
func (f *fakeAdminRecovery) RebindTask(context.Context, string, string) (*model.Task, error) {
	return nil, nil
}
func (f *fakeAdminRecovery) AssessTaskRecovery(ctx context.Context, _ string) (orchestrator.RecoveryAssessment, error) {
	f.locale = i18n.FromContext(ctx)
	return f.assessment, f.err
}
func (f *fakeAdminRecovery) RecoverBlockedTask(_ context.Context, _ string, actorID string, request orchestrator.RecoverTaskRequest) (*orchestrator.RecoverTaskResponse, error) {
	f.actorID = actorID
	f.request = request
	return f.response, f.err
}

func TestRecoveryHandlerGetAndPost(t *testing.T) {
	gin.SetMode(gin.TestMode)
	operations := &fakeAdminRecovery{
		assessment: orchestrator.RecoveryAssessment{
			Classification: "transient", Eligible: true, ReasonCode: "eligible", ReasonSummary: "可恢复",
			BlockRevision: "revision-1", SafetyBlockers: []orchestrator.SafetyBlocker{},
			CheckedAt:    time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC),
			FailureStage: "provider", SourceRunID: "run-1",
		},
		response: &orchestrator.RecoverTaskResponse{Recovery: &model.TaskRecovery{RecoveryID: "recovery-1"}, Task: &model.Task{TaskID: "task-1", Status: model.TaskStatusPending}},
	}
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set(cpActorKey, &controlplane.Actor{ID: 17}) })
	NewAdminOperationHandler(operations, nil, orchestrator.TickRequest{}).RegisterRoutes(router.Group("/api/admin"))

	get := httptest.NewRecorder()
	router.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/api/admin/tasks/task-1/recovery", nil))
	if get.Code != http.StatusOK || !strings.Contains(get.Body.String(), `"eligible":true`) || strings.Contains(get.Body.String(), "revision-1") == false {
		t.Fatalf("GET recovery = %d %s", get.Code, get.Body.String())
	}
	if !strings.Contains(get.Body.String(), `"checked_at":"2026-11-16T10:00:00Z"`) || !strings.Contains(get.Body.String(), `"failure_stage":"provider"`) || !strings.Contains(get.Body.String(), `"source_run_id":"run-1"`) {
		t.Fatalf("GET recovery omitted the assessment freshness fields: %s", get.Body.String())
	}

	post := httptest.NewRecorder()
	router.ServeHTTP(post, httptest.NewRequest(http.MethodPost, "/api/admin/tasks/task-1/recovery", strings.NewReader(`{"request_id":"req-1","block_revision":"revision-1","reason":"retry"}`)))
	if post.Code != http.StatusOK || operations.actorID != "17" || operations.request.RequestID != "req-1" {
		t.Fatalf("POST recovery = %d actor=%q request=%+v body=%s", post.Code, operations.actorID, operations.request, post.Body.String())
	}
}

func TestRecoveryHandlerValidatesBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	operations := &fakeAdminRecovery{err: errors.New("an invalid body must not reach recovery")}
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set(cpActorKey, &controlplane.Actor{ID: 17}) })
	NewAdminOperationHandler(operations, nil, orchestrator.TickRequest{}).RegisterRoutes(router.Group("/api/admin"))

	for name, body := range map[string]string{
		"too long":  `{"request_id":"req-1","block_revision":"revision-1","reason":"` + strings.Repeat("a", 1001) + `"}`,
		"oversized": `{"request_id":"req-1","block_revision":"revision-1","reason":"` + strings.Repeat("a", 9000) + `"}`,
		"unknown":   `{"request_id":"req-1","block_revision":"revision-1","force":true}`,
	} {
		t.Run(name, func(t *testing.T) {
			operations.request = orchestrator.RecoverTaskRequest{}
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/admin/tasks/task-1/recovery", strings.NewReader(body)))
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
			}
			if operations.request.RequestID != "" {
				t.Fatalf("an invalid body reached recovery: %+v", operations.request)
			}
		})
	}
}

func TestRecoveryHandlerUnavailableTenantDoesNotFallback(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	ops := &fakeAdminRecovery{}
	NewAdminOperationHandler(ops, nil, orchestrator.TickRequest{}, unavailableEngines{}).RegisterRoutes(router.Group("/api/admin"))
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/admin/tasks/task-1/recovery", nil))
	if recorder.Code != http.StatusServiceUnavailable || !strings.Contains(recorder.Body.String(), "operations_unavailable") {
		t.Fatalf("unavailable recovery = %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestRecoveryAssessmentReceivesRequestLocale(t *testing.T) {
	gin.SetMode(gin.TestMode)
	operations := &fakeAdminRecovery{assessment: orchestrator.RecoveryAssessment{
		Classification: "transient", Eligible: true, ReasonCode: "eligible", ReasonSummary: "ok",
		BlockRevision: "revision-1", SafetyBlockers: []orchestrator.SafetyBlocker{},
		CheckedAt: time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC),
	}}
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set(cpActorKey, &controlplane.Actor{ID: 17}) }, BrowserLocale())
	NewAdminOperationHandler(operations, nil, orchestrator.TickRequest{}).RegisterRoutes(router.Group("/api/admin"))

	request := httptest.NewRequest(http.MethodGet, "/api/admin/tasks/task-1/recovery", nil)
	request.Header.Set("Accept-Language", "en")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET recovery = %d %s", recorder.Code, recorder.Body.String())
	}
	if operations.locale != i18n.EN {
		t.Fatalf("recovery reader received locale %q", operations.locale)
	}
}
