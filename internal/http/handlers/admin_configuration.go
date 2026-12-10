package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"sdlc-coordinator/internal/configuration"
	"sdlc-coordinator/internal/i18n"

	"github.com/gin-gonic/gin"
)

const defaultConfigurationRestartDelay = 150 * time.Millisecond

const (
	defaultRevisionPageSize = 20
	maxRevisionPageSize     = 100
)

type AdminConfigurationHandler struct {
	service      *configuration.Service
	shutdown     configuration.ShutdownRequester
	restartDelay time.Duration
}

func NewAdminConfigurationHandler(service *configuration.Service, shutdown configuration.ShutdownRequester) *AdminConfigurationHandler {
	return &AdminConfigurationHandler{service: service, shutdown: shutdown, restartDelay: defaultConfigurationRestartDelay}
}

func (handler *AdminConfigurationHandler) RegisterRoutes(group *gin.RouterGroup) {
	group.GET("/configuration/status", handler.Status)
	group.GET("/configuration", handler.Get)
	group.GET("/configuration/capabilities", handler.Capabilities)
	group.POST("/configuration/validate", handler.Validate)
	group.PUT("/configuration", handler.Update)
	group.GET("/configuration/revisions", handler.Revisions)
	group.GET("/configuration/revisions/:revision", handler.Revision)
	group.POST("/configuration/restore", handler.Restore)
	group.POST("/configuration/restart", handler.Restart)
}

// RestoreConfigurationRequest 的 expected_revision 与手工保存同义：恢复本质
// 是一次保存，CAS 基于当前最新 revision，过期即冲突。
type RestoreConfigurationRequest struct {
	Revision         uint64  `json:"revision"`
	ExpectedRevision *uint64 `json:"expected_revision"`
}

func (handler *AdminConfigurationHandler) Restore(c *gin.Context) {
	var request RestoreConfigurationRequest
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeLocalizedError(c, http.StatusBadRequest, "invalid_request", i18n.KeyConfigurationRestoreContractInvalid)
		return
	}
	if err := ensureConfigurationJSONEOF(decoder); err != nil {
		writeLocalizedError(c, http.StatusBadRequest, "invalid_request", i18n.KeyCommonSingleJSONObject)
		return
	}
	result, validationErrors, err := handler.service.Restore(c.Request.Context(), request.Revision, request.ExpectedRevision)
	if err != nil {
		var conflict *configuration.ActiveRunsConflictError
		if errors.As(err, &conflict) {
			writeActiveRunsConflict(c, conflict)
			return
		}
		switch {
		case errors.Is(err, configuration.ErrRevisionConflict):
			writeLocalizedError(c, http.StatusConflict, "revision_conflict", i18n.KeyConfigurationRevisionConflict)
		case errors.Is(err, configuration.ErrExpectedRevisionRequired):
			writeLocalizedError(c, http.StatusBadRequest, "invalid_request", i18n.KeyConfigurationExpectedRevisionRequired)
		case errors.Is(err, configuration.ErrSnapshotNotFound):
			writeLocalizedError(c, http.StatusNotFound, "revision_not_found", i18n.KeyConfigurationRevisionNotFound)
		case errors.Is(err, configuration.ErrSnapshotSchemaExpired):
			writeLocalizedError(c, http.StatusUnprocessableEntity, "revision_schema_expired", i18n.KeyConfigurationRevisionSchemaExpired)
		default:
			writeLocalizedError(c, http.StatusInternalServerError, "internal_error", i18n.KeyConfigurationRestoreFailed)
		}
		return
	}
	if len(validationErrors) > 0 {
		writeLocalizedErrorDetails(c, http.StatusUnprocessableEntity, "validation_failed", validationErrors, i18n.KeyConfigurationValidationFailed)
		return
	}
	c.JSON(http.StatusOK, result)
}

func (handler *AdminConfigurationHandler) Revisions(c *gin.Context) {
	page, pageSize, ok := parseRevisionPageParams(c)
	if !ok {
		return
	}
	revisions, total, err := handler.service.Revisions(c.Request.Context(), page, pageSize)
	if err != nil {
		writeLocalizedError(c, http.StatusInternalServerError, "internal_error", i18n.KeyConfigurationHistoryReadFailed)
		return
	}
	c.JSON(http.StatusOK, gin.H{"revisions": revisions, "total": total, "page": page, "page_size": pageSize})
}

func (handler *AdminConfigurationHandler) Revision(c *gin.Context) {
	revision, err := strconv.ParseUint(c.Param("revision"), 10, 64)
	if err != nil {
		writeLocalizedError(c, http.StatusBadRequest, "invalid_request", i18n.KeyConfigurationRevisionInvalid)
		return
	}
	view, err := handler.service.Revision(c.Request.Context(), revision)
	if err != nil {
		if errors.Is(err, configuration.ErrSnapshotNotFound) {
			writeLocalizedError(c, http.StatusNotFound, "revision_not_found", i18n.KeyConfigurationRevisionNotFound)
			return
		}
		writeLocalizedError(c, http.StatusInternalServerError, "internal_error", i18n.KeyConfigurationHistoryReadFailed)
		return
	}
	c.JSON(http.StatusOK, view)
}

// parseRevisionPageParams 规范化历史列表分页：语法非法或 page<1/page_size<1
// 拒绝为 400，page_size 上限 100 由服务端收敛（防自伤式大页）。
func parseRevisionPageParams(c *gin.Context) (int, int, bool) {
	page := 1
	if raw := c.Query("page"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			writeLocalizedError(c, http.StatusBadRequest, "invalid_request", i18n.KeyCommonPagePositive)
			return 0, 0, false
		}
		page = parsed
	}
	pageSize := defaultRevisionPageSize
	if raw := c.Query("page_size"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			writeLocalizedError(c, http.StatusBadRequest, "invalid_request", i18n.KeyCommonPageSizePositive)
			return 0, 0, false
		}
		pageSize = parsed
	}
	if pageSize > maxRevisionPageSize {
		pageSize = maxRevisionPageSize
	}
	return page, pageSize, true
}

func (handler *AdminConfigurationHandler) Status(c *gin.Context) {
	c.JSON(http.StatusOK, handler.service.StatusWithSwitch())
}

func (handler *AdminConfigurationHandler) Get(c *gin.Context) {
	c.JSON(http.StatusOK, handler.service.Get())
}

func (handler *AdminConfigurationHandler) Validate(c *gin.Context) {
	request, ok := decodeConfigurationUpdate(c)
	if !ok {
		return
	}
	validationErrors := handler.service.ValidateForLocale(request, i18n.FromContext(c.Request.Context()))
	c.JSON(http.StatusOK, gin.H{
		"valid":        len(validationErrors) == 0,
		"field_errors": validationErrors,
	})
}

func (handler *AdminConfigurationHandler) Update(c *gin.Context) {
	request, ok := decodeConfigurationUpdate(c)
	if !ok {
		return
	}
	result, validationErrors, err := handler.service.Update(c.Request.Context(), request)
	if err != nil {
		var conflict *configuration.ActiveRunsConflictError
		if errors.As(err, &conflict) {
			writeActiveRunsConflict(c, conflict)
			return
		}
		if errors.Is(err, configuration.ErrRevisionConflict) {
			writeLocalizedError(c, http.StatusConflict, "revision_conflict", i18n.KeyConfigurationRevisionConflict)
			return
		}
		if errors.Is(err, configuration.ErrExpectedRevisionRequired) {
			writeLocalizedError(c, http.StatusBadRequest, "invalid_request", i18n.KeyConfigurationExpectedRevisionRequired)
			return
		}
		writeLocalizedError(c, http.StatusInternalServerError, "internal_error", i18n.KeyConfigurationSaveFailed)
		return
	}
	if len(validationErrors) > 0 {
		writeLocalizedErrorDetails(c, http.StatusUnprocessableEntity, "validation_failed", validationErrors, i18n.KeyConfigurationValidationFailed)
		return
	}
	c.JSON(http.StatusOK, result)
}

// ConfigurationCapabilities 是执行 CLI 可用能力与 pi 派生值的只读视图：
// 不含 base_url、Key、Header 等任何接入细节，组织作用域会话可读。
type ConfigurationCapabilities struct {
	SupportedCLIs []string          `json:"supported_clis"`
	CLIReasons    map[string]string `json:"cli_reasons"`
	PiProtocol    string            `json:"pi_protocol,omitempty"`
	PiModel       string            `json:"pi_model,omitempty"`
}

// Capabilities 返回当前槽位集合派生的 CLI 可用集合、不可用原因与 pi-cli
// 生效协议/模型。协议派生按 slots.go 的固定优先级，不落库、不可编辑。
func (handler *AdminConfigurationHandler) Capabilities(c *gin.Context) {
	slots := handler.service.Runtime().AgentRunner.Connections
	locale := i18n.FromContext(c.Request.Context())
	view := ConfigurationCapabilities{
		SupportedCLIs: configuration.SupportedCLIs(slots),
		CLIReasons:    map[string]string{},
	}
	for _, cli := range []string{"codex-cli", "claude-cli", "pi-cli"} {
		if !configuration.CLISupportedBySlots(cli, slots) {
			view.CLIReasons[cli] = cliRequirementReason(cli, locale)
		}
	}
	if slot, format, err := configuration.ResolveCLIConnection("pi-cli", slots); err == nil {
		view.PiProtocol = format
		view.PiModel = slot.Model
	}
	c.JSON(http.StatusOK, view)
}

func cliRequirementReason(cli string, locale i18n.Locale) string {
	switch cli {
	case "codex-cli":
		return i18n.Text(locale, i18n.KeyConfigurationCapabilityNoResponses)
	case "claude-cli":
		return i18n.Text(locale, i18n.KeyConfigurationCapabilityNoAnthropic)
	case "pi-cli":
		return i18n.Text(locale, i18n.KeyConfigurationCapabilityNoCompleteSlot)
	default:
		return i18n.Text(locale, i18n.KeyConfigurationCapabilityUnsupportedCLI)
	}
}

func writeActiveRunsConflict(c *gin.Context, conflict *configuration.ActiveRunsConflictError) {
	writeLocalizedErrorDetails(c, http.StatusConflict, "active_runs_conflict",
		gin.H{"runs": conflict.Runs}, i18n.KeyConfigurationActiveRunsConflict, len(conflict.Runs))
}

func (handler *AdminConfigurationHandler) Restart(c *gin.Context) {
	if handler.shutdown == nil {
		writeLocalizedError(c, http.StatusServiceUnavailable, "restart_unavailable", i18n.KeyConfigurationRestartUnsupported)
		return
	}
	if handler.service.Status().Mode != configuration.ModeRestartRequired {
		newer, err := handler.service.HasNewerRevision(c.Request.Context())
		if err != nil {
			writeLocalizedError(c, http.StatusInternalServerError, "internal_error", i18n.KeyConfigurationVersionReadFailed)
			return
		}
		if !newer {
			writeLocalizedError(c, http.StatusConflict, "restart_not_required", i18n.KeyConfigurationRestartNotRequired)
			return
		}
	}
	c.JSON(http.StatusAccepted, gin.H{"status": "shutdown_scheduled"})
	delay := handler.restartDelay
	go func() {
		if delay > 0 {
			time.Sleep(delay)
		}
		handler.shutdown.RequestShutdown()
	}()
}

func decodeConfigurationUpdate(c *gin.Context) (configuration.UpdateRequest, bool) {
	var request configuration.UpdateRequest
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeLocalizedError(c, http.StatusBadRequest, "invalid_request", i18n.KeyConfigurationContractInvalid)
		return configuration.UpdateRequest{}, false
	}
	if err := ensureConfigurationJSONEOF(decoder); err != nil {
		writeLocalizedError(c, http.StatusBadRequest, "invalid_request", i18n.KeyCommonSingleJSONObject)
		return configuration.UpdateRequest{}, false
	}
	return request, true
}

func ensureConfigurationJSONEOF(decoder *json.Decoder) error {
	var extra any
	err := decoder.Decode(&extra)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err == nil {
		return errors.New("multiple JSON values")
	}
	return err
}
