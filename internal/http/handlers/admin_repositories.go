package handlers

import (
	"errors"
	"net/http"
	"strings"

	"sdlc-coordinator/internal/controlplane"
	"sdlc-coordinator/internal/i18n"
	"sdlc-coordinator/internal/registeredrepo"
	"sdlc-coordinator/internal/reviewtemplate"

	"github.com/gin-gonic/gin"
)

type AdminRepositoryHandler struct {
	service         *registeredrepo.Service
	routeSync       registeredrepo.RouteIndexSync
	reviewTemplates registeredrepo.ReviewTemplatesSwitch
	builtins        reviewtemplate.BuiltinResolver
}

func NewAdminRepositoryHandler(service *registeredrepo.Service) *AdminRepositoryHandler {
	return &AdminRepositoryHandler{service: service}
}

// SetBuiltinReviewTemplates 注入内置模板目录，供挂载校验识别 builtin ID。
func (handler *AdminRepositoryHandler) SetBuiltinReviewTemplates(resolver reviewtemplate.BuiltinResolver) {
	handler.builtins = resolver
}

// SetReviewTemplatesSwitch 注入审查模板全站开关（装配期调用）；挂载变更
// 逐次校验，关闭时明确拒绝。
func (handler *AdminRepositoryHandler) SetReviewTemplatesSwitch(gate registeredrepo.ReviewTemplatesSwitch) {
	handler.reviewTemplates = gate
}

// SetRouteIndexSync 注入控制面路由索引写穿端口；租户作用域
// 请求由 reposFor 按会话租户绑定写穿。
func (handler *AdminRepositoryHandler) SetRouteIndexSync(sync registeredrepo.RouteIndexSync) {
	handler.routeSync = sync
}

func (handler *AdminRepositoryHandler) reposFor(c *gin.Context) *registeredrepo.Service {
	if store, ok := TenantStoreFrom(c); ok {
		service := registeredrepo.NewService(registeredrepo.NewStore(store.DB), nil, registeredrepo.NewSQLActivityChecker(store.DB))
		service.SetReviewTemplatesSwitch(handler.reviewTemplates)
		options := make([]reviewtemplate.ServiceOption, 0, 1)
		if handler.builtins != nil {
			options = append(options, reviewtemplate.WithBuiltinResolver(handler.builtins))
		}
		service.SetReviewTemplateMountGuard(reviewtemplate.NewService(store.DB, options...))
		if handler.routeSync != nil {
			if info := CurrentPortalSession(c); info != nil && info.EffectiveTenant != nil {
				service.SetRouteIndexSync(handler.routeSync, info.EffectiveTenant.ID)
			}
		}
		return service
	}
	return handler.service
}

func (handler *AdminRepositoryHandler) RegisterRoutes(group *gin.RouterGroup) {
	group.GET("/repositories", handler.List)
	group.POST("/repositories", handler.Create)
	group.GET("/repositories/:repository_id", handler.Get)
	group.PATCH("/repositories/:repository_id", handler.Patch)
	group.POST("/repositories/:repository_id/disable", handler.Disable)
	group.POST("/repositories/:repository_id/enable", handler.Enable)
}

type createRepositoryBody struct {
	DisplayName            string   `json:"display_name"`
	PathWithNamespace      string   `json:"path_with_namespace"`
	Provider               string   `json:"provider"`
	BaseURL                string   `json:"base_url"`
	Token                  string   `json:"token"`
	TokenScopeAttested     bool     `json:"token_scope_attested"`
	WebhookSecret          string   `json:"webhook_secret"`
	CodeHostIssueLabels    []string `json:"codehost_issue_labels"`
	ReviewerMentions       string   `json:"reviewer_mentions"`
	VerifyCommand          string   `json:"verify_command"`
	TesterDisabled         bool     `json:"tester_disabled"`
	ArtifactRetentionHours *int     `json:"artifact_retention_hours"`
	GitAuthorName          string   `json:"git_author_name"`
	GitAuthorEmail         string   `json:"git_author_email"`
	ReviewTemplateID       string   `json:"review_template_id"`
}

type patchRepositoryBody struct {
	DisplayName            *string                    `json:"display_name"`
	PathWithNamespace      *string                    `json:"path_with_namespace"`
	Provider               *string                    `json:"provider"`
	BaseURL                *string                    `json:"base_url"`
	Token                  string                     `json:"token"`
	TokenScopeAttested     *bool                      `json:"token_scope_attested"`
	WebhookSecret          string                     `json:"webhook_secret"`
	CodeHostIssueLabels    *[]string                  `json:"codehost_issue_labels"`
	ReviewerMentions       *string                    `json:"reviewer_mentions"`
	VerifyCommand          *string                    `json:"verify_command"`
	TesterDisabled         *bool                      `json:"tester_disabled"`
	ArtifactRetentionHours registeredrepo.OptionalInt `json:"artifact_retention_hours"`
	GitAuthorName          *string                    `json:"git_author_name"`
	GitAuthorEmail         *string                    `json:"git_author_email"`
	ReviewTemplateID       *string                    `json:"review_template_id"`
}

func (handler *AdminRepositoryHandler) List(c *gin.Context) {
	items, err := handler.reposFor(c).List(c.Request.Context())
	if err != nil {
		writeAdminRepositoryError(c, err)
		return
	}
	payload := make([]gin.H, 0, len(items))
	for _, item := range items {
		payload = append(payload, repositoryResponse(c, item))
	}
	c.JSON(http.StatusOK, gin.H{"items": payload})
}

func (handler *AdminRepositoryHandler) Create(c *gin.Context) {
	var body createRepositoryBody
	if !decodeAdminConnectorBody(c, &body) {
		return
	}
	view, err := handler.reposFor(c).Create(c.Request.Context(), registeredrepo.CreateRequest{
		DisplayName:            body.DisplayName,
		PathWithNamespace:      body.PathWithNamespace,
		Provider:               body.Provider,
		BaseURL:                body.BaseURL,
		Token:                  body.Token,
		TokenScopeAttested:     body.TokenScopeAttested,
		WebhookSecret:          body.WebhookSecret,
		CodeHostIssueLabels:    body.CodeHostIssueLabels,
		ReviewerMentions:       body.ReviewerMentions,
		VerifyCommand:          body.VerifyCommand,
		TesterDisabled:         body.TesterDisabled,
		ArtifactRetentionHours: body.ArtifactRetentionHours,
		GitAuthorName:          body.GitAuthorName,
		GitAuthorEmail:         body.GitAuthorEmail,
		ReviewTemplateID:       body.ReviewTemplateID,
	})
	if err != nil && view == nil {
		writeAdminRepositoryError(c, err)
		return
	}
	c.JSON(http.StatusCreated, repositoryResponse(c, *view))
}

func (handler *AdminRepositoryHandler) Get(c *gin.Context) {
	view, err := handler.reposFor(c).Get(c.Request.Context(), c.Param("repository_id"))
	if err != nil {
		writeAdminRepositoryError(c, err)
		return
	}
	c.JSON(http.StatusOK, repositoryResponse(c, *view))
}

func (handler *AdminRepositoryHandler) Patch(c *gin.Context) {
	var body patchRepositoryBody
	if !decodeAdminConnectorBody(c, &body) {
		return
	}
	view, err := handler.reposFor(c).Patch(c.Request.Context(), c.Param("repository_id"), registeredrepo.PatchRequest{
		DisplayName:            body.DisplayName,
		PathWithNamespace:      body.PathWithNamespace,
		Provider:               body.Provider,
		BaseURL:                body.BaseURL,
		Token:                  body.Token,
		TokenScopeAttested:     body.TokenScopeAttested,
		WebhookSecret:          body.WebhookSecret,
		CodeHostIssueLabels:    body.CodeHostIssueLabels,
		ReviewerMentions:       body.ReviewerMentions,
		VerifyCommand:          body.VerifyCommand,
		TesterDisabled:         body.TesterDisabled,
		ArtifactRetentionHours: body.ArtifactRetentionHours,
		GitAuthorName:          body.GitAuthorName,
		GitAuthorEmail:         body.GitAuthorEmail,
		ReviewTemplateID:       body.ReviewTemplateID,
	})
	if err != nil && view == nil {
		writeAdminRepositoryError(c, err)
		return
	}
	if err != nil {
		writeAdminRepositoryError(c, err)
		return
	}
	c.JSON(http.StatusOK, repositoryResponse(c, *view))
}

func (handler *AdminRepositoryHandler) Disable(c *gin.Context) {
	if err := handler.reposFor(c).Disable(c.Request.Context(), c.Param("repository_id")); err != nil {
		writeAdminRepositoryError(c, err)
		return
	}
	view, err := handler.reposFor(c).Get(c.Request.Context(), c.Param("repository_id"))
	if err != nil {
		writeAdminRepositoryError(c, err)
		return
	}
	c.JSON(http.StatusOK, repositoryResponse(c, *view))
}

func (handler *AdminRepositoryHandler) Enable(c *gin.Context) {
	view, labelSync, err := handler.reposFor(c).Enable(c.Request.Context(), c.Param("repository_id"))
	if err != nil {
		writeAdminRepositoryError(c, err)
		return
	}
	payload := repositoryResponse(c, *view)
	if labelSync != nil {
		created := labelSync.Created
		if created == nil {
			created = []string{}
		}
		existing := labelSync.Existing
		if existing == nil {
			existing = []string{}
		}
		payload["label_sync"] = gin.H{"created": created, "existing": existing}
	}
	c.JSON(http.StatusOK, payload)
}

func repositoryResponse(c *gin.Context, view registeredrepo.View) gin.H {
	payload := gin.H{
		"repository_id":             view.RepositoryID,
		"display_name":              view.DisplayName,
		"provider":                  view.Provider,
		"base_url":                  view.BaseURL,
		"codehost_project_id":       view.CodeHostProjectID,
		"path_with_namespace":       view.PathWithNamespace,
		"token_configured":          view.TokenConfigured,
		"webhook_secret_configured": view.WebhookSecretConfigured,
		"codehost_issue_labels":     view.CodeHostIssueLabels,
		"default_branch":            view.DefaultBranch,
		"status":                    view.Status,
		"last_configuration_error":  view.LastConfigurationError,
		"verify_command":            view.VerifyCommand,
		"tester_disabled":           view.TesterDisabled,
		"artifact_retention_hours":  view.ArtifactRetentionHours,
		"git_author_name":           view.GitAuthorName,
		"git_author_email":          view.GitAuthorEmail,
	}
	if canManageReviewTemplates(c) {
		payload["review_template_id"] = view.ReviewTemplateID
	}
	return payload
}

// canManageReviewTemplates 用于成员只读仓库接口的字段裁剪：模板管理字段
// 只对组织管理员（或支持访问中的超管）回显。
func canManageReviewTemplates(c *gin.Context) bool {
	info := CurrentPortalSession(c)
	return info != nil && (info.SupportMode || info.EffectiveRole == controlplane.RoleTenantAdmin)
}

func writeAdminRepositoryError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, registeredrepo.ErrNotFound):
		writeLocalizedError(c, http.StatusNotFound, "repository_not_found", i18n.KeyRepositoryNotFound)
	case errors.Is(err, registeredrepo.ErrTokenNotAttested):
		writeLocalizedError(c, http.StatusBadRequest, "token_not_attested", i18n.KeyRepoTokenNotAttested)
	case errors.Is(err, registeredrepo.ErrWebhookSecretRequired):
		writeLocalizedError(c, http.StatusBadRequest, "webhook_secret_required", i18n.KeyRepoWebhookSecretRequired)
	case errors.Is(err, registeredrepo.ErrPlatformIdentityRequired):
		writeLocalizedError(c, http.StatusBadRequest, "platform_identity_required", i18n.KeyRepoPlatformIdentityRequired)
	case errors.Is(err, registeredrepo.ErrInvalidPlatformIdentity):
		writeLocalizedError(c, http.StatusBadRequest, "invalid_platform_identity", i18n.KeyRepoInvalidPlatformIdentity)
	case errors.Is(err, registeredrepo.ErrReviewTemplateMountChanged):
		writeLocalizedError(c, http.StatusConflict, "review_template_mount_changed", i18n.KeyRepoTemplateMountChanged)
	case errors.Is(err, registeredrepo.ErrRouteIdentityClaimed):
		writeLocalizedError(c, http.StatusConflict, "route_identity_claimed", i18n.KeyRepoRouteIdentityClaimed)
	case errors.Is(err, registeredrepo.ErrRepositoryBusy):
		writeLocalizedError(c, http.StatusConflict, "repository_busy", i18n.KeyRepoBusy)
	case errors.Is(err, registeredrepo.ErrLabelSyncFailed):
		writeLocalizedError(c, http.StatusBadGateway, "label_sync_failed", i18n.KeyRepoLabelSyncFailed)
	case errors.Is(err, registeredrepo.ErrMustDisableFirst):
		writeLocalizedError(c, http.StatusConflict, "repository_must_disable_first", i18n.KeyRepoDisableFirstForToken)
	case errors.Is(err, registeredrepo.ErrGitIdentityRequiresDisabled):
		writeLocalizedError(c, http.StatusConflict, "git_identity_requires_disabled", i18n.KeyRepoDisableFirstForIdentity)
	case errors.Is(err, registeredrepo.ErrInvalidGitIdentity):
		writeLocalizedError(c, http.StatusUnprocessableEntity, "invalid_git_identity", i18n.KeyRepoInvalidGitIdentity)
	case errors.Is(err, registeredrepo.ErrIdentityMismatch):
		writeLocalizedError(c, http.StatusConflict, "repository_identity_mismatch", i18n.KeyRepoIdentityMismatch)
	case errors.Is(err, registeredrepo.ErrInvalidRepository):
		writeLocalizedError(c, http.StatusBadRequest, "invalid_repository", i18n.KeyRepoInvalid)
	case errors.Is(err, registeredrepo.ErrVerifyCommandTooLong):
		writeLocalizedError(c, http.StatusUnprocessableEntity, "verify_command_too_long", i18n.KeyRepoVerifyCommandTooLong)
	case errors.Is(err, registeredrepo.ErrInvalidArtifactRetentionHours):
		writeLocalizedError(c, http.StatusUnprocessableEntity, "invalid_artifact_retention_hours", i18n.KeyRepoInvalidRetentionHours)
	case errors.Is(err, registeredrepo.ErrReviewTemplatesDisabled):
		writeLocalizedError(c, http.StatusBadRequest, "review_templates_disabled", i18n.KeyRepoTemplatesDisabledMount)
	case errors.Is(err, registeredrepo.ErrReviewTemplatesUnavailable):
		writeLocalizedError(c, http.StatusServiceUnavailable, "review_templates_unavailable", i18n.KeyRepoTemplatesSwitchUnreadable)
	case errors.Is(err, reviewtemplate.ErrTemplateArchived):
		writeLocalizedError(c, http.StatusConflict, "review_template_archived", i18n.KeyRepoReviewTemplateArchived)
	case errors.Is(err, reviewtemplate.ErrTemplateNotFound):
		writeLocalizedError(c, http.StatusNotFound, "review_template_not_found", i18n.KeyRepoReviewTemplateNotFound)
	default:
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeLocalizedError(c, http.StatusConflict, "repository_conflict", i18n.KeyRepoConflict)
			return
		}
		writeLocalizedError(c, http.StatusInternalServerError, "internal_error", i18n.KeyRepoOperationFailed)
	}
}
