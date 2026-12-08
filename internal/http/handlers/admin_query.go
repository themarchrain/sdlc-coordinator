package handlers

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"sdlc-coordinator/internal/admin"
	"sdlc-coordinator/internal/i18n"
	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/registeredrepo"
	"sdlc-coordinator/internal/store/repository"

	"github.com/gin-gonic/gin"
)

type AdminQueryHandler struct {
	queries *admin.QueryService
}

func NewAdminQueryHandler(queries *admin.QueryService) *AdminQueryHandler {
	return &AdminQueryHandler{queries: queries}
}

func (handler *AdminQueryHandler) queriesFor(c *gin.Context) *admin.QueryService {
	if store, ok := TenantStoreFrom(c); ok {
		return admin.NewQueryService(store.DB)
	}
	return handler.queries
}

func (handler *AdminQueryHandler) RegisterRoutes(group *gin.RouterGroup) {
	group.GET("/overview", handler.Overview)
	group.GET("/metrics", handler.Metrics)
	group.GET("/tasks", handler.ListTasks)
	group.GET("/tasks/:task_id/timeline", handler.TaskTimeline)
	group.GET("/tasks/:task_id", handler.GetTask)
	group.GET("/runs", handler.ListRuns)
	group.GET("/runs/:run_id", handler.GetRun)
	group.GET("/artifacts", handler.ListArtifacts)
	group.GET("/artifacts/:artifact_id", handler.GetArtifact)
	group.GET("/dependencies", handler.ListDependencies)
	group.GET("/dependencies/:dependency_id", handler.GetDependency)
	group.GET("/writebacks", handler.ListWritebacks)
	group.GET("/writebacks/:writeback_id", handler.GetWriteback)
	group.GET("/effects", handler.ListEffects)
	group.GET("/effects/:effect_id", handler.GetEffect)
	group.GET("/inbound-events", handler.ListInboundEvents)
	group.GET("/inbound-events/:event_id", handler.GetInboundEvent)
	group.GET("/result-submissions", handler.ListResultSubmissions)
	group.GET("/result-submissions/:submission_id", handler.GetResultSubmission)
}

func (handler *AdminQueryHandler) Metrics(c *gin.Context) {
	window, err := admin.ParseMetricsWindow(c.Query("window"))
	if err != nil {
		writeLocalizedError(c, http.StatusBadRequest, "invalid_query", i18n.KeyCommonWindowInvalid)
		return
	}
	metrics, err := handler.queriesFor(c).Metrics(c.Request.Context(), admin.MetricsFilter{
		Window:       window,
		Type:         strings.TrimSpace(c.Query("type")),
		RepositoryID: strings.TrimSpace(c.Query("repository_id")),
		Now:          time.Now().UTC(),
	})
	if err != nil {
		writeAdminQueryServiceError(c, err, i18n.KeyEntityAutomationMetrics)
		return
	}
	c.JSON(http.StatusOK, automationMetricsResponse(metrics))
}

func (handler *AdminQueryHandler) Overview(c *gin.Context) {
	window, err := admin.ParseMetricsWindow(c.Query("window"))
	if err != nil {
		writeLocalizedError(c, http.StatusBadRequest, "invalid_query", i18n.KeyCommonWindowInvalid)
		return
	}
	repositoryID := strings.TrimSpace(c.Query("repository_id"))
	overview, err := handler.queriesFor(c).Overview(c.Request.Context(), admin.OverviewFilter{RepositoryID: repositoryID})
	if err != nil {
		writeAdminQueryServiceError(c, err, i18n.KeyEntityOverview)
		return
	}
	business, err := handler.queriesFor(c).BusinessSummary(c.Request.Context(), admin.MetricsFilter{
		Window: window, RepositoryID: repositoryID, Now: time.Now().UTC(),
	})
	if err != nil {
		writeAdminQueryServiceError(c, err, i18n.KeyEntityBusinessSummary)
		return
	}
	c.JSON(http.StatusOK, overviewResponse(overview, business))
}

func (handler *AdminQueryHandler) TaskTimeline(c *gin.Context) {
	events, err := handler.queriesFor(c).TaskTimeline(c.Request.Context(), c.Param("task_id"))
	if err != nil {
		writeAdminQueryLookupError(c, err, i18n.KeyEntityTask)
		return
	}
	items := make([]gin.H, 0, len(events))
	for _, event := range events {
		items = append(items, timelineEventResponse(event))
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (handler *AdminQueryHandler) ListTasks(c *gin.Context) {
	pageRequest, from, to, ok := parseAdminListQuery(c)
	if !ok {
		return
	}

	page, err := handler.queriesFor(c).ListTasks(c.Request.Context(), admin.TaskFilter{
		PageRequest:  pageRequest,
		Status:       c.Query("status"),
		Role:         c.Query("role"),
		Type:         c.Query("type"),
		Repository:   c.Query("repository"),
		RepositoryID: c.Query("repository_id"),
		CreatedFrom:  from,
		CreatedTo:    to,
	})
	if err != nil {
		writeAdminQueryServiceError(c, err, i18n.KeyEntityTask)
		return
	}

	items := make([]gin.H, 0, len(page.Items))
	for _, task := range page.Items {
		items = append(items, taskSummary(task))
	}
	c.JSON(http.StatusOK, gin.H{
		"items": items, "page": page.Page, "page_size": page.PageSize, "total": page.Total,
	})
}

func (handler *AdminQueryHandler) GetTask(c *gin.Context) {
	task, err := handler.queriesFor(c).GetTask(c.Request.Context(), c.Param("task_id"))
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			writeLocalizedError(c, http.StatusNotFound, "not_found", i18n.KeyCommonEntityNotFound, i18n.Text(i18n.FromContext(c.Request.Context()), i18n.KeyEntityTask))
			return
		}
		writeLocalizedError(c, http.StatusInternalServerError, "internal_error", i18n.KeyCommonQueryFailed, i18n.Text(i18n.FromContext(c.Request.Context()), i18n.KeyEntityTask))
		return
	}
	stop, err := handler.queriesFor(c).StopStatus(c.Request.Context(), repository.StopTarget{TaskID: task.TaskID})
	if err != nil {
		writeAdminQueryServiceError(c, err, i18n.KeyEntityStopStatus)
		return
	}
	response := taskDetail(*task)
	allowed, err := handler.queriesFor(c).CanStop(c.Request.Context(), repository.StopTarget{TaskID: task.TaskID})
	if err != nil {
		writeAdminQueryServiceError(c, err, i18n.KeyEntityStopPermission)
		return
	}
	response["can_stop"] = allowed
	response["stop"] = stop
	c.JSON(http.StatusOK, response)
}

func (handler *AdminQueryHandler) ListRuns(c *gin.Context) {
	pageRequest, from, to, ok := parseAdminListQuery(c)
	if !ok {
		return
	}
	page, err := handler.queriesFor(c).ListRuns(c.Request.Context(), admin.RunFilter{
		PageRequest: pageRequest, Status: c.Query("status"), WorkerRole: c.Query("worker_role"),
		TaskID: c.Query("task_id"), RepositoryID: c.Query("repository_id"), CreatedFrom: from, CreatedTo: to,
	})
	writeAdminQueryPage(c, page, err, runSummary, i18n.KeyEntityRun)
}

func (handler *AdminQueryHandler) GetRun(c *gin.Context) {
	entity, err := handler.queriesFor(c).GetRun(c.Request.Context(), c.Param("run_id"))
	if err != nil {
		writeAdminQueryLookupError(c, err, i18n.KeyEntityRun)
		return
	}
	stop, err := handler.queriesFor(c).StopStatus(c.Request.Context(), repository.StopTarget{RunID: entity.RunID})
	if err != nil {
		writeAdminQueryServiceError(c, err, i18n.KeyEntityStopStatus)
		return
	}
	response := runDetail(*entity)
	allowed, err := handler.queriesFor(c).CanStop(c.Request.Context(), repository.StopTarget{RunID: entity.RunID})
	if err != nil {
		writeAdminQueryServiceError(c, err, i18n.KeyEntityStopPermission)
		return
	}
	response["can_stop"] = allowed
	response["stop"] = stop
	c.JSON(http.StatusOK, response)
}

func (handler *AdminQueryHandler) ListArtifacts(c *gin.Context) {
	filter, ok := parseAdminEntityFilter(c)
	if !ok {
		return
	}
	page, err := handler.queriesFor(c).ListArtifacts(c.Request.Context(), filter)
	writeAdminQueryPage(c, page, err, artifactSummary, i18n.KeyEntityArtifact)
}

func (handler *AdminQueryHandler) GetArtifact(c *gin.Context) {
	entity, err := handler.queriesFor(c).GetArtifact(c.Request.Context(), c.Param("artifact_id"))
	writeAdminQueryDetail(c, entity, err, artifactDetail, i18n.KeyEntityArtifact)
}

func (handler *AdminQueryHandler) ListDependencies(c *gin.Context) {
	pageRequest, from, to, ok := parseAdminListQuery(c)
	if !ok {
		return
	}
	page, err := handler.queriesFor(c).ListDependencies(c.Request.Context(), admin.DependencyFilter{
		PageRequest: pageRequest, ParentTaskID: c.Query("parent_task_id"), ChildTaskID: c.Query("child_task_id"),
		Relation: c.Query("relation"), Status: c.Query("status"), RepositoryID: c.Query("repository_id"),
		CreatedFrom: from, CreatedTo: to,
	})
	writeAdminQueryPage(c, page, err, dependencySummary, i18n.KeyEntityDependency)
}

func (handler *AdminQueryHandler) GetDependency(c *gin.Context) {
	entity, err := handler.queriesFor(c).GetDependency(c.Request.Context(), c.Param("dependency_id"))
	writeAdminQueryDetail(c, entity, err, dependencyDetail, i18n.KeyEntityDependency)
}

func (handler *AdminQueryHandler) ListWritebacks(c *gin.Context) {
	filter, ok := parseAdminEntityFilter(c)
	if !ok {
		return
	}
	page, err := handler.queriesFor(c).ListWritebacks(c.Request.Context(), filter)
	writeAdminQueryPage(c, page, err, writebackSummary, i18n.KeyEntityWriteback)
}

func (handler *AdminQueryHandler) GetWriteback(c *gin.Context) {
	entity, err := handler.queriesFor(c).GetWriteback(c.Request.Context(), c.Param("writeback_id"))
	writeAdminQueryDetail(c, entity, err, writebackDetail, i18n.KeyEntityWriteback)
}

func (handler *AdminQueryHandler) ListEffects(c *gin.Context) {
	filter, ok := parseAdminEntityFilter(c)
	if !ok {
		return
	}
	page, err := handler.queriesFor(c).ListEffects(c.Request.Context(), filter)
	writeAdminQueryPage(c, page, err, effectSummary, i18n.KeyEntityEffect)
}

func (handler *AdminQueryHandler) GetEffect(c *gin.Context) {
	entity, err := handler.queriesFor(c).GetEffect(c.Request.Context(), c.Param("effect_id"))
	writeAdminQueryDetail(c, entity, err, effectDetail, i18n.KeyEntityEffect)
}

func (handler *AdminQueryHandler) ListInboundEvents(c *gin.Context) {
	filter, ok := parseAdminEntityFilter(c)
	if !ok {
		return
	}
	page, err := handler.queriesFor(c).ListInboundEvents(c.Request.Context(), filter)
	writeAdminQueryPage(c, page, err, inboundEventSummary, i18n.KeyEntityInboundEvent)
}

func (handler *AdminQueryHandler) GetInboundEvent(c *gin.Context) {
	entity, err := handler.queriesFor(c).GetInboundEvent(c.Request.Context(), c.Param("event_id"))
	writeAdminQueryDetail(c, entity, err, inboundEventDetail, i18n.KeyEntityInboundEvent)
}

func (handler *AdminQueryHandler) ListResultSubmissions(c *gin.Context) {
	filter, ok := parseAdminEntityFilter(c)
	if !ok {
		return
	}
	page, err := handler.queriesFor(c).ListResultSubmissions(c.Request.Context(), filter)
	writeAdminQueryPage(c, page, err, resultSubmissionSummary, i18n.KeyEntityResultSubmission)
}

func (handler *AdminQueryHandler) GetResultSubmission(c *gin.Context) {
	entity, err := handler.queriesFor(c).GetResultSubmission(c.Request.Context(), c.Param("submission_id"))
	writeAdminQueryDetail(c, entity, err, resultSubmissionDetail, i18n.KeyEntityResultSubmission)
}

func parseAdminPageRequest(c *gin.Context) (admin.PageRequest, bool) {
	page, ok := parsePositiveAdminInt(c, "page")
	if !ok {
		return admin.PageRequest{}, false
	}
	pageSize, ok := parsePositiveAdminInt(c, "page_size")
	if !ok {
		return admin.PageRequest{}, false
	}
	return admin.PageRequest{Page: page, PageSize: pageSize}, true
}

func parseAdminListQuery(c *gin.Context) (admin.PageRequest, *time.Time, *time.Time, bool) {
	pageRequest, ok := parseAdminPageRequest(c)
	if !ok {
		return admin.PageRequest{}, nil, nil, false
	}
	from, ok := parseAdminRFC3339(c, "created_from")
	if !ok {
		return admin.PageRequest{}, nil, nil, false
	}
	to, ok := parseAdminRFC3339(c, "created_to")
	if !ok {
		return admin.PageRequest{}, nil, nil, false
	}
	return pageRequest, from, to, true
}

func parseAdminEntityFilter(c *gin.Context) (admin.EntityFilter, bool) {
	pageRequest, from, to, ok := parseAdminListQuery(c)
	if !ok {
		return admin.EntityFilter{}, false
	}
	return admin.EntityFilter{
		PageRequest: pageRequest, TaskID: c.Query("task_id"), RunID: c.Query("run_id"),
		Status: c.Query("status"), Kind: c.Query("kind"), Source: c.Query("source"),
		Type: c.Query("type"), Role: c.Query("role"), RepositoryID: c.Query("repository_id"),
		CreatedFrom: from, CreatedTo: to,
	}, true
}

func parseAdminRFC3339(c *gin.Context, name string) (*time.Time, bool) {
	raw := strings.TrimSpace(c.Query(name))
	if raw == "" {
		return nil, true
	}
	value, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		writeLocalizedError(c, http.StatusBadRequest, "invalid_query", i18n.KeyCommonRFC3339Named, name)
		return nil, false
	}
	return &value, true
}

func parsePositiveAdminInt(c *gin.Context, name string) (int, bool) {
	raw := strings.TrimSpace(c.Query(name))
	if raw == "" {
		return 0, true
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 1 {
		writeLocalizedError(c, http.StatusBadRequest, "invalid_query", i18n.KeyCommonPositiveIntNamed, name)
		return 0, false
	}
	return value, true
}

func writeAdminError(c *gin.Context, status int, code, message string) {
	c.JSON(status, gin.H{"error": gin.H{
		"code": code, "message": message, "request_id": "", "details": nil,
	}})
}

func writeLocalizedError(c *gin.Context, status int, code string, key i18n.Key, args ...any) {
	writeAdminError(c, status, code, i18n.Text(i18n.FromContext(c.Request.Context()), key, args...))
}

func writeLocalizedErrorDetails(c *gin.Context, status int, code string, details any, key i18n.Key, args ...any) {
	c.JSON(status, gin.H{"error": gin.H{
		"code": code, "message": i18n.Text(i18n.FromContext(c.Request.Context()), key, args...),
		"request_id": "", "details": details,
	}})
}

func entityText(c *gin.Context, entityKey i18n.Key) string {
	return i18n.Text(i18n.FromContext(c.Request.Context()), entityKey)
}

func writeAdminQueryServiceError(c *gin.Context, err error, entityKey i18n.Key) {
	if errors.Is(err, registeredrepo.ErrNotFound) {
		writeLocalizedError(c, http.StatusNotFound, "repository_not_found", i18n.KeyRepositoryNotFound)
		return
	}
	writeLocalizedError(c, http.StatusInternalServerError, "internal_error", i18n.KeyCommonQueryFailed, entityText(c, entityKey))
}

func writeAdminQueryLookupError(c *gin.Context, err error, entityKey i18n.Key) {
	if errors.Is(err, repository.ErrNotFound) {
		writeLocalizedError(c, http.StatusNotFound, "not_found", i18n.KeyCommonEntityNotFound, entityText(c, entityKey))
		return
	}
	writeAdminQueryServiceError(c, err, entityKey)
}

func writeAdminQueryPage[T any](c *gin.Context, page admin.Page[T], err error, mapper func(T) gin.H, entityKey i18n.Key) {
	if err != nil {
		writeAdminQueryServiceError(c, err, entityKey)
		return
	}
	items := make([]gin.H, 0, len(page.Items))
	for _, entity := range page.Items {
		items = append(items, mapper(entity))
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "page": page.Page, "page_size": page.PageSize, "total": page.Total})
}

func writeAdminQueryDetail[T any](c *gin.Context, entity *T, err error, mapper func(T) gin.H, entityKey i18n.Key) {
	if err != nil {
		writeAdminQueryLookupError(c, err, entityKey)
		return
	}
	c.JSON(http.StatusOK, mapper(*entity))
}

func taskSummary(task model.Task) gin.H {
	return gin.H{
		"task_id": task.TaskID, "dedupe_key": task.DedupeKey, "type": task.Type, "role": task.Role,
		"source_repo": task.SourceRepo, "target_repo": task.TargetRepo, "repository_id": task.RepositoryID,
		"status":      task.Status,
		"lease_until": task.LeaseUntil, "attempt_count": task.AttemptCount, "current_run_id": task.CurrentRunID,
		"recovery_generation": task.RecoveryGeneration, "retry_cycle_base_count": task.RetryCycleBaseCount,
		"retry_cycle_max_attempts": task.RetryCycleMaxAttempts, "retry_cycle_attempt_count": retryCycleAttemptCount(&task),
		"delivery_branch": task.DeliveryBranch, "last_error": task.LastError,
		"created_at": task.CreatedAt, "updated_at": task.UpdatedAt,
	}
}

func taskDetail(task model.Task) gin.H {
	result := taskSummary(task)
	result["objective"] = task.Objective
	result["acceptance_criteria"] = task.AcceptanceCriteria
	result["context_json"] = task.ContextJSON
	result["callback_url"] = task.CallbackURL
	return result
}
