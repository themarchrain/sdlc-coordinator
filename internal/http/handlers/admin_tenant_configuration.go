package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"sdlc-coordinator/internal/configuration"
	"sdlc-coordinator/internal/i18n"
	"sdlc-coordinator/internal/orgconfig"

	"github.com/gin-gonic/gin"
)

// TenantCapabilityLookup 提供系统当前接入槽位集合（只读视图）：组织保存
// 校验按它计算允许的执行 CLI 集合。app/router 装配期由 configuration.Service
// 注入；未注入时组织保存跳过能力校验（派发侧校验兜底）。
type TenantCapabilityLookup func(ctx context.Context) (map[string]configuration.ConnectionSlot, error)

// AdminTenantConfigurationHandler 服务组织段运行配置：按会话组织作用域取
// 租户库读写，保存即热生效（无 restart 端点）。
type AdminTenantConfigurationHandler struct {
	capabilityLookup TenantCapabilityLookup
}

func NewAdminTenantConfigurationHandler() *AdminTenantConfigurationHandler {
	return &AdminTenantConfigurationHandler{}
}

// WithCapabilityLookup 注入系统能力只读视图（链式装配）。
func (handler *AdminTenantConfigurationHandler) WithCapabilityLookup(lookup TenantCapabilityLookup) *AdminTenantConfigurationHandler {
	handler.capabilityLookup = lookup
	return handler
}

func (handler *AdminTenantConfigurationHandler) RegisterRoutes(group *gin.RouterGroup) {
	group.GET("/tenant-configuration", handler.Get)
	group.POST("/tenant-configuration/validate", handler.Validate)
	group.PUT("/tenant-configuration", handler.Update)
}

func (handler *AdminTenantConfigurationHandler) storeFrom(c *gin.Context) (*orgconfig.Store, bool) {
	store, ok := TenantStoreFrom(c)
	if !ok {
		writeLocalizedError(c, http.StatusForbidden, "tenant_scope_required", i18n.KeyAuthTenantScopeRequired)
		return nil, false
	}
	return orgconfig.NewStore(store.DB), true
}

func (handler *AdminTenantConfigurationHandler) Get(c *gin.Context) {
	store, ok := handler.storeFrom(c)
	if !ok {
		return
	}
	config, revision, configured, err := store.Load(c.Request.Context())
	if err != nil {
		writeLocalizedError(c, http.StatusInternalServerError, "internal_error", i18n.KeyTenantConfigurationReadFailed)
		return
	}
	view := orgconfig.Mask(config)
	view.Revision, view.Configured = revision, configured
	c.JSON(http.StatusOK, view)
}

func (handler *AdminTenantConfigurationHandler) Validate(c *gin.Context) {
	request, ok := decodeTenantConfigurationUpdate(c)
	if !ok {
		return
	}
	store, ok := handler.storeFrom(c)
	if !ok {
		return
	}
	current, _, _, err := store.Load(c.Request.Context())
	if err != nil {
		writeLocalizedError(c, http.StatusInternalServerError, "internal_error", i18n.KeyTenantConfigurationReadFailed)
		return
	}
	errs := orgconfig.ValidateForLocale(orgconfig.Merge(current, request), i18n.FromContext(c.Request.Context()))
	c.JSON(http.StatusOK, gin.H{
		"valid":        len(errs) == 0,
		"field_errors": errs,
	})
}

func (handler *AdminTenantConfigurationHandler) Update(c *gin.Context) {
	request, ok := decodeTenantConfigurationUpdate(c)
	if !ok {
		return
	}
	store, ok := handler.storeFrom(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	current, _, _, err := store.Load(ctx)
	if err != nil {
		writeLocalizedError(c, http.StatusInternalServerError, "internal_error", i18n.KeyTenantConfigurationReadFailed)
		return
	}
	candidate := orgconfig.Merge(current, request)
	if errs := orgconfig.ValidateForLocale(candidate, i18n.FromContext(ctx)); len(errs) > 0 {
		writeTenantConfigurationValidationFailed(c, errs)
		return
	}
	if errs, lookupFailed := handler.validateRunnerCapability(ctx, candidate.Runner); lookupFailed {
		writeLocalizedError(c, http.StatusInternalServerError, "internal_error", i18n.KeyTenantCapabilityReadFailed)
		return
	} else if len(errs) > 0 {
		writeTenantConfigurationValidationFailed(c, errs)
		return
	}
	if _, err := store.Save(ctx, candidate, request.ExpectedRevision); err != nil {
		if errors.Is(err, orgconfig.ErrConfigConflict) {
			writeLocalizedError(c, http.StatusConflict, "config_conflict", i18n.KeyTenantConfigurationConflict)
			return
		}
		writeLocalizedError(c, http.StatusInternalServerError, "internal_error", i18n.KeyTenantConfigurationSaveFailed)
		return
	}
	handler.Get(c)
}

// validateRunnerCapability 执行组织保存校验：非空 provider 与角色覆盖
// provider（空串继承系统默认）必须被系统当前完整槽位支持。能力视图读取
// 失败按 fail closed 处理——保存被拒（内部错误），绝不静默放行。
func (handler *AdminTenantConfigurationHandler) validateRunnerCapability(ctx context.Context, runner orgconfig.RunnerConfig) (configuration.ValidationErrors, bool) {
	fields := []struct {
		name  string
		value string
	}{
		{name: "runner.provider", value: strings.TrimSpace(runner.Provider)},
		{name: "runner.role_providers.developer", value: strings.TrimSpace(runner.RoleProviders.Developer)},
		{name: "runner.role_providers.reviewer", value: strings.TrimSpace(runner.RoleProviders.Reviewer)},
		{name: "runner.role_providers.tester", value: strings.TrimSpace(runner.RoleProviders.Tester)},
	}
	hasProvider := false
	for _, field := range fields {
		if field.value != "" {
			hasProvider = true
			break
		}
	}
	if !hasProvider || handler.capabilityLookup == nil {
		return nil, false
	}
	slots, err := handler.capabilityLookup(ctx)
	if err != nil {
		return nil, true
	}
	errs := configuration.ValidationErrors{}
	for _, field := range fields {
		if field.value == "" || configuration.CLISupportedBySlots(field.value, slots) {
			continue
		}
		errs[field.name] = i18n.Text(i18n.FromContext(ctx), i18n.KeyTenantValidationProviderUnsupported, field.value)
	}
	if len(errs) == 0 {
		return nil, false
	}
	return errs, false
}

func writeTenantConfigurationValidationFailed(c *gin.Context, errs configuration.ValidationErrors) {
	writeLocalizedErrorDetails(c, http.StatusUnprocessableEntity, "validation_failed", errs, i18n.KeyTenantConfigurationValidationFailed)
}

// tenantConfigMaxRequestBytes 限制组织配置保存/校验请求体积：合法提交
// 不超过几 KB；上限防的是超大集合载荷(mention map/白名单)自伤式占用
// 解码内存与 text 列存储。
const tenantConfigMaxRequestBytes = 1 << 20 // 1 MiB

func decodeTenantConfigurationUpdate(c *gin.Context) (orgconfig.UpdateRequest, bool) {
	var request orgconfig.UpdateRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, tenantConfigMaxRequestBytes)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeLocalizedError(c, http.StatusBadRequest, "invalid_request", i18n.KeyTenantConfigurationContractInvalid)
		return orgconfig.UpdateRequest{}, false
	}
	if err := ensureConfigurationJSONEOF(decoder); err != nil {
		writeLocalizedError(c, http.StatusBadRequest, "invalid_request", i18n.KeyCommonSingleJSONObject)
		return orgconfig.UpdateRequest{}, false
	}
	return request, true
}
