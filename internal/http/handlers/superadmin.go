package handlers

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"sdlc-coordinator/internal/controlplane"
	"sdlc-coordinator/internal/i18n"

	"github.com/gin-gonic/gin"
)

// SuperAdminHandler 承载超管独立路由命名空间 /api/super-admin/*：
// 组织 CRUD、管理员开通、跨组织邀请码管理、审计查看、带审计支持访问与
// Runner 实例池登记及组织绑定。超管默认看不到任何组织业务数据。
type SuperAdminHandler struct{ service *controlplane.Service }

func NewSuperAdminHandler(service *controlplane.Service) *SuperAdminHandler {
	return &SuperAdminHandler{service: service}
}

// RegisterRoutes 挂载超管端点；中间件（RequirePortalAuth + RequireSuperAdmin）
// 由路由装配层挂在外层 group 上。
func (handler *SuperAdminHandler) RegisterRoutes(group *gin.RouterGroup) {
	group.Use(AnnotateAuditSourceIP())
	group.GET("/tenants", handler.ListTenants)
	group.POST("/tenants", handler.CreateTenant)
	group.PATCH("/tenants/:id", handler.UpdateTenant)
	group.POST("/tenants/:id/disable", handler.DisableTenant)
	group.POST("/tenants/:id/restore", handler.RestoreTenant)
	group.GET("/tenants/:id/members", handler.ListTenantMembers)
	group.POST("/tenants/:id/admins", handler.ProvisionTenantAdmin)
	group.POST("/tenants/:id/admins/:user_id/reset-password", handler.ResetTenantAdminPassword)
	group.GET("/tenants/:id/invite-codes", handler.ListTenantInviteCodes)
	group.DELETE("/tenants/:id/invite-codes/:code_id", handler.RevokeTenantInviteCode)
	group.GET("/tenants/:id/runner-assignments", handler.ListRunnerAssignments)
	group.PUT("/tenants/:id/runner-assignments", handler.ReplaceRunnerAssignments)
	group.GET("/runners", handler.ListRunners)
	group.POST("/runners", handler.CreateRunner)
	group.PATCH("/runners/:id", handler.UpdateRunner)
	group.DELETE("/runners/:id", handler.DeleteRunner)
	group.POST("/tenants/:id/support-access", handler.EnterSupportAccess)
	group.DELETE("/support-access", handler.ExitSupportAccess)
	group.GET("/audit-log", handler.ListAuditLog)
}

const superAdminJSONMaxRequestBytes = 8 << 10

func decodeSuperAdminJSON(c *gin.Context, target any, invalidKey i18n.Key, allowEmpty bool) bool {
	if c.Request.Body == nil {
		if allowEmpty {
			return true
		}
		writeLocalizedError(c, http.StatusBadRequest, "invalid_request", invalidKey)
		return false
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, superAdminJSONMaxRequestBytes)
	err := c.ShouldBindJSON(target)
	if err == nil {
		return true
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeLocalizedError(c, http.StatusRequestEntityTooLarge, "request_too_large", i18n.KeyCommonRequestTooLarge8KiB)
		return false
	}
	if allowEmpty && errors.Is(err, io.EOF) {
		return true
	}
	writeLocalizedError(c, http.StatusBadRequest, "invalid_request", invalidKey)
	return false
}

type superTenantBody struct {
	Slug        string `json:"slug"`
	DisplayName string `json:"display_name"`
	RunnerID    uint   `json:"runner_id"`
}

func (handler *SuperAdminHandler) ListTenants(c *gin.Context) {
	tenants, err := handler.service.ListTenants(c.Request.Context())
	if err != nil {
		writeControlPlaneError(c, err)
		return
	}
	views := make([]gin.H, 0, len(tenants))
	for i := range tenants {
		views = append(views, tenantSummaryView(&tenants[i]))
	}
	c.JSON(http.StatusOK, gin.H{"tenants": views})
}

func (handler *SuperAdminHandler) CreateTenant(c *gin.Context) {
	var body superTenantBody
	if !decodeSuperAdminJSON(c, &body, i18n.KeySuperAdminTenantInput, false) {
		return
	}
	tenant, assigned, err := handler.service.CreateTenantWithRunner(c.Request.Context(), currentActor(c), controlplane.TenantInput{
		Slug: body.Slug, DisplayName: body.DisplayName, PreferredRunnerID: body.RunnerID,
	})
	if err != nil {
		writeControlPlaneError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"tenant": tenantView(tenant), "assigned_runner": runnerInstanceView(assigned)})
}

func (handler *SuperAdminHandler) UpdateTenant(c *gin.Context) {
	tenantID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	var body superTenantBody
	if !decodeSuperAdminJSON(c, &body, i18n.KeySuperAdminTenantName, false) {
		return
	}
	tenant, err := handler.service.UpdateTenant(c.Request.Context(), currentActor(c), tenantID, body.DisplayName)
	if err != nil {
		writeControlPlaneError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"tenant": tenantView(tenant)})
}

func (handler *SuperAdminHandler) DisableTenant(c *gin.Context) {
	tenantID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	tenant, err := handler.service.DisableTenant(c.Request.Context(), currentActor(c), tenantID)
	if err != nil {
		writeControlPlaneError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"tenant": tenantView(tenant)})
}

func (handler *SuperAdminHandler) RestoreTenant(c *gin.Context) {
	tenantID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	var body superTenantBody
	if !decodeSuperAdminJSON(c, &body, i18n.KeyCommonInvalidInput, true) {
		return
	}
	tenant, assigned, err := handler.service.RestoreTenantWithRunner(c.Request.Context(), currentActor(c), tenantID, body.RunnerID)
	if err != nil {
		writeControlPlaneError(c, err)
		return
	}
	payload := gin.H{"tenant": tenantView(tenant)}
	if assigned != nil {
		payload["assigned_runner"] = runnerInstanceView(assigned)
	}
	c.JSON(http.StatusOK, payload)
}

func (handler *SuperAdminHandler) ListTenantMembers(c *gin.Context) {
	tenantID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	members, err := handler.service.ListMembers(c.Request.Context(), tenantID)
	if err != nil {
		writeControlPlaneError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"members": members})
}

type superProvisionAdminBody struct {
	Username string `json:"username"`
}

func (handler *SuperAdminHandler) ProvisionTenantAdmin(c *gin.Context) {
	tenantID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	var body superProvisionAdminBody
	if err := c.ShouldBindJSON(&body); err != nil {
		writeLocalizedError(c, http.StatusBadRequest, "invalid_request", i18n.KeySuperAdminUsername)
		return
	}
	provisioned, err := handler.service.ProvisionTenantAdmin(c.Request.Context(), currentActor(c), tenantID, body.Username)
	if err != nil {
		writeControlPlaneError(c, err)
		return
	}
	payload := gin.H{
		"user_id":  provisioned.User.ID,
		"username": provisioned.User.Username,
	}
	if provisioned.InitialPassword != "" {
		payload["initial_password"] = provisioned.InitialPassword
	}
	c.JSON(http.StatusOK, payload)
}

func (handler *SuperAdminHandler) ResetTenantAdminPassword(c *gin.Context) {
	tenantID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	userID, ok := parseUintParam(c, "user_id")
	if !ok {
		return
	}
	initial, err := handler.service.ResetTenantAdminPassword(c.Request.Context(), currentActor(c), tenantID, userID)
	if err != nil {
		writeControlPlaneError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"initial_password": initial})
}

func (handler *SuperAdminHandler) ListTenantInviteCodes(c *gin.Context) {
	tenantID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	codes, err := handler.service.ListTenantInviteCodes(c.Request.Context(), tenantID)
	if err != nil {
		writeControlPlaneError(c, err)
		return
	}
	views := make([]gin.H, 0, len(codes))
	for i := range codes {
		views = append(views, inviteCodeView(&codes[i]))
	}
	c.JSON(http.StatusOK, gin.H{"invite_codes": views})
}

func (handler *SuperAdminHandler) RevokeTenantInviteCode(c *gin.Context) {
	tenantID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	codeID, ok := parseUintParam(c, "code_id")
	if !ok {
		return
	}
	if err := handler.service.RevokeInviteCode(c.Request.Context(), currentActor(c), tenantID, codeID); err != nil {
		writeControlPlaneError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (handler *SuperAdminHandler) ListRunnerAssignments(c *gin.Context) {
	tenantID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	assignments, err := handler.service.ListTenantRunnerInstances(c.Request.Context(), tenantID)
	if err != nil {
		writeControlPlaneError(c, err)
		return
	}
	views := make([]gin.H, 0, len(assignments))
	for i := range assignments {
		views = append(views, gin.H{
			"id":           assignments[i].ID,
			"name":         assignments[i].Name,
			"endpoint_url": assignments[i].EndpointURL,
			"created_at":   assignments[i].CreatedAt.UTC().Format(timeRFC3339),
		})
	}
	c.JSON(http.StatusOK, gin.H{"runner_assignments": views})
}

type superRunnerAssignmentsBody struct {
	RunnerIDs *[]uint `json:"runner_ids"`
}

func (handler *SuperAdminHandler) ReplaceRunnerAssignments(c *gin.Context) {
	tenantID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	var body superRunnerAssignmentsBody
	if !decodeSuperAdminJSON(c, &body, i18n.KeySuperAdminRunnerIDs, false) {
		return
	}
	if body.RunnerIDs == nil {
		writeLocalizedError(c, http.StatusBadRequest, "invalid_request", i18n.KeySuperAdminRunnerIDs)
		return
	}
	if err := handler.service.ReplaceTenantRunners(c.Request.Context(), currentActor(c), tenantID, *body.RunnerIDs); err != nil {
		writeControlPlaneError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (handler *SuperAdminHandler) ListRunners(c *gin.Context) {
	runners, summary, err := handler.service.ListRunnerInstances(c.Request.Context())
	if err != nil {
		writeControlPlaneError(c, err)
		return
	}
	views := make([]gin.H, 0, len(runners))
	for i := range runners {
		views = append(views, runnerInstanceWithTenantView(&runners[i]))
	}
	c.JSON(http.StatusOK, gin.H{
		"runners": views,
		"summary": gin.H{
			"total":           summary.Total,
			"available_count": summary.AvailableCount,
			"assigned_count":  summary.AssignedCount,
		},
	})
}

type superRunnerBody struct {
	Name        string `json:"name"`
	EndpointURL string `json:"endpoint_url"`
}

func (handler *SuperAdminHandler) CreateRunner(c *gin.Context) {
	var body superRunnerBody
	if !decodeSuperAdminJSON(c, &body, i18n.KeySuperAdminRunnerInput, false) {
		return
	}
	runner, err := handler.service.RegisterRunnerInstance(c.Request.Context(), currentActor(c), body.Name, body.EndpointURL)
	if err != nil {
		writeControlPlaneError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"runner": runnerInstanceView(runner)})
}

func (handler *SuperAdminHandler) UpdateRunner(c *gin.Context) {
	runnerID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	var body superRunnerBody
	if !decodeSuperAdminJSON(c, &body, i18n.KeySuperAdminRunnerName, false) {
		return
	}
	runner, err := handler.service.UpdateRunnerInstance(c.Request.Context(), currentActor(c), runnerID, body.Name)
	if err != nil {
		writeControlPlaneError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"runner": runnerInstanceView(runner)})
}

func (handler *SuperAdminHandler) DeleteRunner(c *gin.Context) {
	runnerID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	if err := handler.service.DeleteRunnerInstance(c.Request.Context(), currentActor(c), runnerID); err != nil {
		writeControlPlaneError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

type superSupportAccessBody struct {
	Reason string `json:"reason"`
}

func (handler *SuperAdminHandler) EnterSupportAccess(c *gin.Context) {
	tenantID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	var body superSupportAccessBody
	if err := c.ShouldBindJSON(&body); err != nil {
		writeLocalizedError(c, http.StatusBadRequest, "reason_required", i18n.KeyAuthReasonRequired)
		return
	}
	if err := handler.service.EnterSupportAccess(c.Request.Context(), portalCookieToken(c), tenantID, body.Reason); err != nil {
		writeControlPlaneError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (handler *SuperAdminHandler) ExitSupportAccess(c *gin.Context) {
	if err := handler.service.ExitSupportAccess(c.Request.Context(), portalCookieToken(c)); err != nil {
		writeControlPlaneError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (handler *SuperAdminHandler) ListAuditLog(c *gin.Context) {
	filter := controlplane.AuditFilter{Action: strings.TrimSpace(c.Query("action"))}
	if raw := strings.TrimSpace(c.Query("tenant_id")); raw != "" {
		tenantID, err := strconv.ParseUint(raw, 10, 64)
		if err != nil || tenantID == 0 {
			writeLocalizedError(c, http.StatusBadRequest, "invalid_request", i18n.KeyAuthInvalidTenantID)
			return
		}
		id := uint(tenantID)
		filter.TenantID = &id
	}
	if raw := strings.TrimSpace(c.Query("page")); raw != "" {
		if page, err := strconv.Atoi(raw); err == nil {
			filter.Page = page
		}
	}
	if raw := strings.TrimSpace(c.Query("page_size")); raw != "" {
		if pageSize, err := strconv.Atoi(raw); err == nil {
			filter.PageSize = pageSize
		}
	}
	logs, total, err := handler.service.ListAuditLogs(c.Request.Context(), filter)
	if err != nil {
		writeControlPlaneError(c, err)
		return
	}
	items := make([]gin.H, 0, len(logs))
	for i := range logs {
		items = append(items, gin.H{
			"id":             logs[i].ID,
			"actor_user_id":  logs[i].ActorUserID,
			"actor_username": logs[i].ActorUsername,
			"tenant_id":      logs[i].TenantID,
			"action":         logs[i].Action,
			"detail":         logs[i].Detail,
			"source_ip":      logs[i].SourceIP,
			"created_at":     logs[i].CreatedAt.UTC().Format(timeRFC3339),
		})
	}
	c.JSON(http.StatusOK, gin.H{
		"items":     items,
		"total":     total,
		"page":      filter.Page,
		"page_size": filter.PageSize,
	})
}

func tenantSummaryView(summary *controlplane.TenantSummary) gin.H {
	return gin.H{
		"id":           summary.ID,
		"slug":         summary.Slug,
		"display_name": summary.DisplayName,
		"status":       summary.Status,
		"member_count": summary.MemberCount,
		"runner_count": summary.RunnerCount,
		"created_at":   summary.CreatedAt.UTC().Format(timeRFC3339),
	}
}

func runnerInstanceView(runner *controlplane.RunnerInstance) gin.H {
	if runner == nil {
		return nil
	}
	return gin.H{
		"id":           runner.ID,
		"name":         runner.Name,
		"endpoint_url": runner.EndpointURL,
		"tenant_id":    runner.TenantID,
		"created_at":   runner.CreatedAt.UTC().Format(timeRFC3339),
		"updated_at":   runner.UpdatedAt.UTC().Format(timeRFC3339),
	}
}

func runnerInstanceWithTenantView(row *controlplane.RunnerInstanceView) gin.H {
	if row == nil {
		return nil
	}
	view := runnerInstanceView(&row.RunnerInstance)
	view["tenant_slug"] = row.TenantSlug
	view["tenant_display_name"] = row.TenantDisplayName
	view["tenant_status"] = row.TenantStatus
	return view
}
