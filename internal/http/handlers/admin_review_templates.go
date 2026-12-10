package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"

	"sdlc-coordinator/internal/agent"
	"sdlc-coordinator/internal/controlplane"
	"sdlc-coordinator/internal/i18n"
	"sdlc-coordinator/internal/reviewtemplate"
	"sdlc-coordinator/internal/reviewtemplate/skillfile"

	"github.com/gin-gonic/gin"
)

// reviewTemplateMaxRequestBytes 是模板写请求体的硬上限（8 MiB）。
const reviewTemplateMaxRequestBytes = 8 << 20

// ReviewTemplatesService 是审查模板管理面依赖的控制面开关端口：
// 逐请求读取全站开关，超管写入口另需 Set 能力。
type ReviewTemplatesService interface {
	ReviewTemplatesEnabled(ctx context.Context) (bool, error)
	SetReviewTemplatesEnabled(ctx context.Context, actor *controlplane.Actor, enabled bool) error
}

// AdminReviewTemplateHandler 承载租户作用域的审查模板管理路由。
// 模板资产只存在于当前会话绑定的租户库；内置模板另行注入只读目录。
type AdminReviewTemplateHandler struct {
	service  ReviewTemplatesService
	builtins reviewtemplate.BuiltinResolver
}

func NewAdminReviewTemplateHandler(service ReviewTemplatesService) *AdminReviewTemplateHandler {
	return &AdminReviewTemplateHandler{service: service}
}

// SetBuiltinResolver 注入编译进二进制的只读模板目录（装配期调用）。
func (handler *AdminReviewTemplateHandler) SetBuiltinResolver(resolver reviewtemplate.BuiltinResolver) {
	handler.builtins = resolver
}

func (handler *AdminReviewTemplateHandler) RegisterRoutes(group *gin.RouterGroup) {
	group.GET("/review-templates", handler.List)
	group.POST("/review-templates", handler.Create)
	group.GET("/review-templates/:template_id", handler.Get)
	group.PUT("/review-templates/:template_id", handler.Update)
	group.GET("/review-templates/:template_id/repositories", handler.Repositories)
	group.GET("/review-templates/:template_id/preview", handler.Preview)
	group.POST("/review-templates/:template_id/archive", handler.Archive)
	group.POST("/review-templates/:template_id/restore", handler.Restore)
	group.POST("/review-templates/:template_id/duplicate", handler.Duplicate)
	group.PUT("/configuration/review-templates", handler.SetEnabled)
}

type reviewTemplateFileBody struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

type createReviewTemplateBody struct {
	Name        string                   `json:"name"`
	Description string                   `json:"description"`
	Note        string                   `json:"note"`
	Files       []reviewTemplateFileBody `json:"files"`
}

type updateReviewTemplateBody struct {
	BaseRevision int                      `json:"base_revision"`
	Name         string                   `json:"name"`
	Description  string                   `json:"description"`
	Note         string                   `json:"note"`
	Files        []reviewTemplateFileBody `json:"files"`
}

type duplicateReviewTemplateBody struct {
	Name string `json:"name"`
}

type reviewTemplatesSwitchBody struct {
	Enabled *bool `json:"enabled"`
}

func decodeReviewTemplateBody(c *gin.Context, target any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, reviewTemplateMaxRequestBytes)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeLocalizedError(c, http.StatusRequestEntityTooLarge, "request_too_large", i18n.KeyCommonRequestTooLarge8)
			return false
		}
		writeLocalizedError(c, http.StatusBadRequest, "invalid_body", i18n.KeyCommonInvalidJSON)
		return false
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeLocalizedError(c, http.StatusRequestEntityTooLarge, "request_too_large", i18n.KeyCommonRequestTooLarge8)
			return false
		}
		writeLocalizedError(c, http.StatusBadRequest, "invalid_body", i18n.KeyCommonSingleJSONObject)
		return false
	}
	return true
}

func (handler *AdminReviewTemplateHandler) requireEnabled(c *gin.Context) bool {
	if handler.service == nil {
		writeLocalizedError(c, http.StatusServiceUnavailable, "review_templates_unavailable", i18n.KeyRepoTemplatesSwitchUnreadable)
		return false
	}
	enabled, err := handler.service.ReviewTemplatesEnabled(c.Request.Context())
	if err != nil {
		writeLocalizedError(c, http.StatusServiceUnavailable, "review_templates_unavailable", i18n.KeyRepoTemplatesSwitchUnreadable)
		return false
	}
	if !enabled {
		writeLocalizedError(c, http.StatusNotFound, "review_templates_disabled", i18n.KeyTemplatesDisabled)
		return false
	}
	return true
}

func (handler *AdminReviewTemplateHandler) serviceFor(c *gin.Context) (*reviewtemplate.Service, bool) {
	store, ok := TenantStoreFrom(c)
	if !ok {
		writeLocalizedError(c, http.StatusForbidden, "tenant_scope_required", i18n.KeyAuthEnterOrganizationFirst)
		return nil, false
	}
	options := make([]reviewtemplate.ServiceOption, 0, 1)
	if handler.builtins != nil {
		options = append(options, reviewtemplate.WithBuiltinResolver(handler.builtins))
	}
	return reviewtemplate.NewService(store.DB, options...), true
}

func (handler *AdminReviewTemplateHandler) List(c *gin.Context) {
	if !handler.requireEnabled(c) {
		return
	}
	service, ok := handler.serviceFor(c)
	if !ok {
		return
	}
	summaries, err := service.List(c.Request.Context())
	if err != nil {
		writeReviewTemplateError(c, err)
		return
	}
	items := make([]gin.H, 0, len(summaries))
	for _, summary := range summaries {
		item := gin.H{
			"template_id":              summary.TemplateID,
			"name":                     summary.Name,
			"slug":                     summary.Slug,
			"source":                   summary.Source,
			"status":                   summary.Status,
			"current_revision":         summary.CurrentRevision,
			"mounted_repository_count": summary.MountedRepositories,
		}
		if !summary.UpdatedAt.IsZero() {
			item["updated_at"] = summary.UpdatedAt
		}
		items = append(items, item)
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (handler *AdminReviewTemplateHandler) Create(c *gin.Context) {
	if !handler.requireEnabled(c) {
		return
	}
	service, ok := handler.serviceFor(c)
	if !ok {
		return
	}
	var body createReviewTemplateBody
	if !decodeReviewTemplateBody(c, &body) {
		return
	}
	template, err := service.Create(c.Request.Context(), reviewTemplateActor(c), reviewtemplate.TemplateInput{
		Name:        body.Name,
		Description: body.Description,
		Note:        body.Note,
		Files:       reviewTemplateFiles(body.Files),
	})
	if err != nil {
		writeReviewTemplateError(c, err)
		return
	}
	detail, err := service.Get(c.Request.Context(), template.TemplateID)
	if err != nil {
		writeReviewTemplateError(c, err)
		return
	}
	c.JSON(http.StatusCreated, reviewTemplateDetailJSON(detail))
}

func (handler *AdminReviewTemplateHandler) Get(c *gin.Context) {
	if !handler.requireEnabled(c) {
		return
	}
	service, ok := handler.serviceFor(c)
	if !ok {
		return
	}
	detail, err := service.Get(c.Request.Context(), c.Param("template_id"))
	if err != nil {
		writeReviewTemplateError(c, err)
		return
	}
	c.JSON(http.StatusOK, reviewTemplateDetailJSON(detail))
}

func (handler *AdminReviewTemplateHandler) Update(c *gin.Context) {
	if !handler.requireEnabled(c) {
		return
	}
	service, ok := handler.serviceFor(c)
	if !ok {
		return
	}
	var body updateReviewTemplateBody
	if !decodeReviewTemplateBody(c, &body) {
		return
	}
	template, err := service.Update(c.Request.Context(), reviewTemplateActor(c), c.Param("template_id"), body.BaseRevision, reviewtemplate.TemplateInput{
		Name:        body.Name,
		Description: body.Description,
		Note:        body.Note,
		Files:       reviewTemplateFiles(body.Files),
	})
	if err != nil {
		writeReviewTemplateError(c, err)
		return
	}
	detail, err := service.Get(c.Request.Context(), template.TemplateID)
	if err != nil {
		writeReviewTemplateError(c, err)
		return
	}
	c.JSON(http.StatusOK, reviewTemplateDetailJSON(detail))
}

func (handler *AdminReviewTemplateHandler) Repositories(c *gin.Context) {
	if !handler.requireEnabled(c) {
		return
	}
	service, ok := handler.serviceFor(c)
	if !ok {
		return
	}
	templateID := c.Param("template_id")
	if !strings.HasPrefix(templateID, "builtin:") {
		if _, err := service.Get(c.Request.Context(), templateID); err != nil {
			writeReviewTemplateError(c, err)
			return
		}
	}
	mounted, err := service.MountedRepositories(c.Request.Context(), templateID)
	if err != nil {
		writeReviewTemplateError(c, err)
		return
	}
	items := make([]gin.H, 0, len(mounted))
	for _, repo := range mounted {
		items = append(items, gin.H{
			"repository_id":       repo.RepositoryID,
			"display_name":        repo.DisplayName,
			"path_with_namespace": repo.PathWithNamespace,
		})
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (handler *AdminReviewTemplateHandler) Preview(c *gin.Context) {
	if !handler.requireEnabled(c) {
		return
	}
	service, ok := handler.serviceFor(c)
	if !ok {
		return
	}
	detail, err := service.Get(c.Request.Context(), c.Param("template_id"))
	if err != nil {
		writeReviewTemplateError(c, err)
		return
	}
	pointer, rendered, err := agent.RenderSkill(agent.SkillBundle{
		Name:        detail.Name,
		Description: detail.Description,
		Slug:        detail.Slug,
		Version:     detail.CurrentRevision,
		Files:       detail.Files,
	})
	if err != nil {
		writeReviewTemplateError(c, err)
		return
	}
	usage, err := skillfile.Validate(detail.Files)
	if err != nil {
		writeReviewTemplateError(c, err)
		return
	}
	paths := make([]string, 0, len(rendered))
	for path := range rendered {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	files := make([]gin.H, 0, len(paths))
	for _, path := range paths {
		files = append(files, gin.H{"path": path, "bytes": len(rendered[path])})
	}
	c.JSON(http.StatusOK, gin.H{
		"pointer":          pointer,
		"files":            files,
		"code_points":      usage.CodePoints,
		"code_points_warn": usage.WarnCodePoints,
	})
}

func (handler *AdminReviewTemplateHandler) Archive(c *gin.Context) {
	handler.setStatus(c, reviewtemplate.StatusArchived)
}

func (handler *AdminReviewTemplateHandler) Restore(c *gin.Context) {
	handler.setStatus(c, reviewtemplate.StatusPublished)
}

func (handler *AdminReviewTemplateHandler) setStatus(c *gin.Context, status reviewtemplate.TemplateStatus) {
	if !handler.requireEnabled(c) {
		return
	}
	service, ok := handler.serviceFor(c)
	if !ok {
		return
	}
	templateID := c.Param("template_id")
	var err error
	if status == reviewtemplate.StatusArchived {
		err = service.Archive(c.Request.Context(), reviewTemplateActor(c), templateID)
	} else {
		err = service.Restore(c.Request.Context(), reviewTemplateActor(c), templateID)
	}
	if err != nil {
		writeReviewTemplateError(c, err)
		return
	}
	detail, err := service.Get(c.Request.Context(), templateID)
	if err != nil {
		writeReviewTemplateError(c, err)
		return
	}
	c.JSON(http.StatusOK, reviewTemplateDetailJSON(detail))
}

func (handler *AdminReviewTemplateHandler) Duplicate(c *gin.Context) {
	if !handler.requireEnabled(c) {
		return
	}
	service, ok := handler.serviceFor(c)
	if !ok {
		return
	}
	var body duplicateReviewTemplateBody
	if !decodeReviewTemplateBody(c, &body) {
		return
	}
	template, err := service.Duplicate(c.Request.Context(), reviewTemplateActor(c), c.Param("template_id"), body.Name)
	if err != nil {
		writeReviewTemplateError(c, err)
		return
	}
	detail, err := service.Get(c.Request.Context(), template.TemplateID)
	if err != nil {
		writeReviewTemplateError(c, err)
		return
	}
	c.JSON(http.StatusCreated, reviewTemplateDetailJSON(detail))
}

func (handler *AdminReviewTemplateHandler) SetEnabled(c *gin.Context) {
	if handler.service == nil {
		writeLocalizedError(c, http.StatusServiceUnavailable, "review_templates_unavailable", i18n.KeyTemplatesSwitchUnwritable)
		return
	}
	var body reviewTemplatesSwitchBody
	if !decodeReviewTemplateBody(c, &body) {
		return
	}
	if body.Enabled == nil {
		writeLocalizedError(c, http.StatusBadRequest, "invalid_body", i18n.KeyTemplatesEnabledRequired)
		return
	}
	if err := handler.service.SetReviewTemplatesEnabled(c.Request.Context(), currentActor(c), *body.Enabled); err != nil {
		if errors.Is(err, controlplane.ErrForbidden) {
			writeLocalizedError(c, http.StatusForbidden, "forbidden", i18n.KeyAuthForbidden)
			return
		}
		writeLocalizedError(c, http.StatusInternalServerError, "internal_error", i18n.KeyTemplatesSwitchWriteFailed)
		return
	}
	c.JSON(http.StatusOK, gin.H{"review_templates_enabled": *body.Enabled})
}

func reviewTemplateFiles(files []reviewTemplateFileBody) []skillfile.File {
	converted := make([]skillfile.File, 0, len(files))
	for _, file := range files {
		converted = append(converted, skillfile.File{Path: file.Path, Content: file.Content})
	}
	return converted
}

func reviewTemplateActor(c *gin.Context) string {
	if actor := currentActor(c); actor != nil {
		return actor.Username
	}
	return ""
}

func reviewTemplateJSON(template reviewtemplate.ReviewTemplate) gin.H {
	payload := gin.H{
		"template_id":      template.TemplateID,
		"name":             template.Name,
		"slug":             template.Slug,
		"description":      template.Description,
		"source":           reviewtemplate.SourceTenant,
		"status":           template.Status,
		"current_revision": template.CurrentRevision,
	}
	if !template.CreatedAt.IsZero() {
		payload["created_at"] = template.CreatedAt
	}
	if !template.UpdatedAt.IsZero() {
		payload["updated_at"] = template.UpdatedAt
	}
	return payload
}

func reviewTemplateDetailJSON(detail *reviewtemplate.TemplateDetail) gin.H {
	payload := reviewTemplateJSON(detail.ReviewTemplate)
	if strings.HasPrefix(detail.TemplateID, "builtin:") {
		payload["source"] = reviewtemplate.SourceBuiltin
	}
	payload["files"] = detail.Files
	return payload
}

func writeReviewTemplateError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, reviewtemplate.ErrTemplateNotFound):
		writeLocalizedError(c, http.StatusNotFound, "review_template_not_found", i18n.KeyTemplateNotFound)
	case errors.Is(err, reviewtemplate.ErrTemplateArchived):
		writeLocalizedError(c, http.StatusConflict, "review_template_archived", i18n.KeyTemplateArchived)
	case errors.Is(err, reviewtemplate.ErrRevisionConflict):
		writeLocalizedError(c, http.StatusConflict, "revision_conflict", i18n.KeyTemplateRevisionConflict)
	case errors.Is(err, reviewtemplate.ErrNameConflict):
		writeLocalizedError(c, http.StatusConflict, "name_conflict", i18n.KeyTemplateNameConflict)
	case errors.Is(err, reviewtemplate.ErrBuiltinReadOnly):
		writeLocalizedError(c, http.StatusConflict, "builtin_read_only", i18n.KeyTemplateBuiltinReadOnly)
	case errors.Is(err, reviewtemplate.ErrInvalidName),
		errors.Is(err, reviewtemplate.ErrInvalidDescription),
		errors.Is(err, reviewtemplate.ErrTemplateInvalid),
		errors.Is(err, skillfile.ErrInvalidPath),
		errors.Is(err, skillfile.ErrInvalidContent),
		errors.Is(err, skillfile.ErrMissingEntry),
		errors.Is(err, skillfile.ErrForbiddenPath),
		errors.Is(err, skillfile.ErrTooManyFiles),
		errors.Is(err, skillfile.ErrFileTooLarge),
		errors.Is(err, skillfile.ErrBundleTooLarge),
		errors.Is(err, skillfile.ErrTooManyCodePoints),
		errors.Is(err, skillfile.ErrBrokenReference),
		errors.Is(err, skillfile.ErrDuplicatePath),
		errors.Is(err, skillfile.ErrPathConflict):
		writeAdminError(c, http.StatusUnprocessableEntity, "invalid_template", err.Error())
	default:
		writeLocalizedError(c, http.StatusInternalServerError, "internal_error", i18n.KeyTemplatesOperationFailed)
	}
}
