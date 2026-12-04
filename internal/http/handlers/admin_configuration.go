package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"sdlc-coordinator/internal/configuration"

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
		writeAdminError(c, http.StatusBadRequest, "invalid_request", "请求 JSON 不符合恢复契约")
		return
	}
	if err := ensureConfigurationJSONEOF(decoder); err != nil {
		writeAdminError(c, http.StatusBadRequest, "invalid_request", "请求只能包含一个 JSON 对象")
		return
	}
	result, validationErrors, err := handler.service.Restore(c.Request.Context(), request.Revision, request.ExpectedRevision)
	if err != nil {
		var conflict *configuration.ActiveRunsConflictError
		if errors.As(err, &conflict) {
			c.JSON(http.StatusConflict, gin.H{"error": gin.H{
				"code": "active_runs_conflict", "message": conflict.Error(), "request_id": "",
				"details": gin.H{"runs": conflict.Runs},
			}})
			return
		}
		switch {
		case errors.Is(err, configuration.ErrRevisionConflict):
			writeAdminError(c, http.StatusConflict, "revision_conflict", "运行配置已被其他管理员更新，请刷新页面后重新提交")
		case errors.Is(err, configuration.ErrExpectedRevisionRequired):
			writeAdminError(c, http.StatusBadRequest, "invalid_request", "请求缺少 expected_revision")
		case errors.Is(err, configuration.ErrSnapshotNotFound):
			writeAdminError(c, http.StatusNotFound, "revision_not_found", "指定的历史版本不存在")
		case errors.Is(err, configuration.ErrSnapshotSchemaExpired):
			writeAdminError(c, http.StatusUnprocessableEntity, "revision_schema_expired", "历史版本 schema 过期，无法恢复")
		default:
			writeAdminError(c, http.StatusInternalServerError, "internal_error", "恢复运行配置失败")
		}
		return
	}
	if len(validationErrors) > 0 {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": gin.H{
			"code": "validation_failed", "message": "运行配置校验失败", "request_id": "", "details": validationErrors,
		}})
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
		writeAdminError(c, http.StatusInternalServerError, "internal_error", "读取运行配置历史失败")
		return
	}
	c.JSON(http.StatusOK, gin.H{"revisions": revisions, "total": total, "page": page, "page_size": pageSize})
}

func (handler *AdminConfigurationHandler) Revision(c *gin.Context) {
	revision, err := strconv.ParseUint(c.Param("revision"), 10, 64)
	if err != nil {
		writeAdminError(c, http.StatusBadRequest, "invalid_request", "revision 必须是非负整数")
		return
	}
	view, err := handler.service.Revision(c.Request.Context(), revision)
	if err != nil {
		if errors.Is(err, configuration.ErrSnapshotNotFound) {
			writeAdminError(c, http.StatusNotFound, "revision_not_found", "指定的历史版本不存在")
			return
		}
		writeAdminError(c, http.StatusInternalServerError, "internal_error", "读取运行配置历史失败")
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
			writeAdminError(c, http.StatusBadRequest, "invalid_request", "page 必须是不小于 1 的整数")
			return 0, 0, false
		}
		page = parsed
	}
	pageSize := defaultRevisionPageSize
	if raw := c.Query("page_size"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			writeAdminError(c, http.StatusBadRequest, "invalid_request", "page_size 必须是不小于 1 的整数")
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
	validationErrors := handler.service.Validate(request)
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
			c.JSON(http.StatusConflict, gin.H{"error": gin.H{
				"code": "active_runs_conflict", "message": conflict.Error(), "request_id": "",
				"details": gin.H{"runs": conflict.Runs},
			}})
			return
		}
		if errors.Is(err, configuration.ErrRevisionConflict) {
			writeAdminError(c, http.StatusConflict, "revision_conflict", "运行配置已被其他管理员更新，请刷新页面后重新提交")
			return
		}
		if errors.Is(err, configuration.ErrExpectedRevisionRequired) {
			writeAdminError(c, http.StatusBadRequest, "invalid_request", "请求缺少 expected_revision")
			return
		}
		writeAdminError(c, http.StatusInternalServerError, "internal_error", "保存运行配置失败")
		return
	}
	if len(validationErrors) > 0 {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": gin.H{
			"code": "validation_failed", "message": "运行配置校验失败", "request_id": "", "details": validationErrors,
		}})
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
	view := ConfigurationCapabilities{
		SupportedCLIs: configuration.SupportedCLIs(slots),
		CLIReasons:    map[string]string{},
	}
	for _, cli := range []string{"codex-cli", "claude-cli", "pi-cli"} {
		if !configuration.CLISupportedBySlots(cli, slots) {
			view.CLIReasons[cli] = cliRequirementReason(cli)
		}
	}
	if slot, format, err := configuration.ResolveCLIConnection("pi-cli", slots); err == nil {
		view.PiProtocol = format
		view.PiModel = slot.Model
	}
	c.JSON(http.StatusOK, view)
}

func cliRequirementReason(cli string) string {
	switch cli {
	case "codex-cli":
		return "未配置 openai-responses 槽位"
	case "claude-cli":
		return "未配置 anthropic-messages 槽位"
	case "pi-cli":
		return "未配置任何完整的接入槽位"
	default:
		return "不支持的执行 CLI"
	}
}

func (handler *AdminConfigurationHandler) Restart(c *gin.Context) {
	if handler.shutdown == nil {
		writeAdminError(c, http.StatusServiceUnavailable, "restart_unavailable", "当前运行方式不支持应用内重启")
		return
	}
	if handler.service.Status().Mode != configuration.ModeRestartRequired {
		newer, err := handler.service.HasNewerRevision(c.Request.Context())
		if err != nil {
			writeAdminError(c, http.StatusInternalServerError, "internal_error", "读取运行配置版本失败")
			return
		}
		if !newer {
			writeAdminError(c, http.StatusConflict, "restart_not_required", "当前没有等待生效的配置")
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
		writeAdminError(c, http.StatusBadRequest, "invalid_request", "请求 JSON 不符合配置契约")
		return configuration.UpdateRequest{}, false
	}
	if err := ensureConfigurationJSONEOF(decoder); err != nil {
		writeAdminError(c, http.StatusBadRequest, "invalid_request", "请求只能包含一个 JSON 对象")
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
