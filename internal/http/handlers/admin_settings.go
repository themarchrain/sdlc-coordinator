package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"sdlc-coordinator/internal/controlplane"

	"github.com/gin-gonic/gin"
)

// SettingsService 是热设置管理面依赖的控制面端口：列出、写入与恢复默认，
// 保存即生效，不需要重启。
type SettingsService interface {
	ListSettings(ctx context.Context) ([]controlplane.SettingView, error)
	SetSetting(ctx context.Context, actor *controlplane.Actor, key, value string) error
	ResetSetting(ctx context.Context, actor *controlplane.Actor, key string) error
}

type AdminSettingsHandler struct {
	service SettingsService
}

func NewAdminSettingsHandler(service SettingsService) *AdminSettingsHandler {
	return &AdminSettingsHandler{service: service}
}

func (handler *AdminSettingsHandler) RegisterRoutes(group *gin.RouterGroup) {
	group.GET("/settings", handler.List)
	group.PUT("/settings/:key", handler.Update)
	group.DELETE("/settings/:key", handler.Reset)
}

func (handler *AdminSettingsHandler) List(c *gin.Context) {
	items, err := handler.service.ListSettings(c.Request.Context())
	if err != nil {
		writeAdminError(c, http.StatusServiceUnavailable, "settings_unavailable", "热设置暂不可读，请稍后重试")
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (handler *AdminSettingsHandler) Update(c *gin.Context) {
	var body struct {
		Value string `json:"value"`
	}
	if !decodeAdminSettingsBody(c, &body) {
		return
	}
	key := c.Param("key")
	if err := handler.service.SetSetting(c.Request.Context(), currentActor(c), key, body.Value); err != nil {
		writeSettingError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"key": key, "value": strings.TrimSpace(body.Value)})
}

func (handler *AdminSettingsHandler) Reset(c *gin.Context) {
	key := c.Param("key")
	if err := handler.service.ResetSetting(c.Request.Context(), currentActor(c), key); err != nil {
		writeSettingError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"key": key, "reset": true})
}

const adminSettingsMaxRequestBytes = 4 << 10

func decodeAdminSettingsBody(c *gin.Context, target any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, adminSettingsMaxRequestBytes)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeAdminSettingsBodyError(c, err, "请求 JSON 非法")
		return false
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		writeAdminSettingsBodyError(c, err, "请求只能包含一个 JSON 对象")
		return false
	}
	return true
}

func writeAdminSettingsBodyError(c *gin.Context, err error, message string) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeAdminError(c, http.StatusRequestEntityTooLarge, "request_too_large", "请求体超过 4 KiB")
		return
	}
	writeAdminError(c, http.StatusBadRequest, "invalid_body", message)
}

func writeSettingError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, controlplane.ErrForbidden):
		writeAdminError(c, http.StatusForbidden, "forbidden", "没有执行该操作的权限")
	case errors.Is(err, controlplane.ErrUnknownSetting):
		writeAdminError(c, http.StatusNotFound, "unknown_setting", "未登记的设置项")
	case errors.Is(err, controlplane.ErrInvalidSettingValue):
		writeAdminError(c, http.StatusBadRequest, "invalid_setting_value", "设置值不合法："+err.Error())
	default:
		writeAdminError(c, http.StatusInternalServerError, "internal_error", "热设置写入失败")
	}
}
