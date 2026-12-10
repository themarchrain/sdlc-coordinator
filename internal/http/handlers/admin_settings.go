package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"sdlc-coordinator/internal/controlplane"
	"sdlc-coordinator/internal/i18n"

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
		writeLocalizedError(c, http.StatusServiceUnavailable, "settings_unavailable", i18n.KeySettingsUnavailable)
		return
	}
	locale := i18n.FromContext(c.Request.Context())
	for index := range items {
		items[index].Description = localizedSettingDescription(locale, items[index].Key, items[index].Description)
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func localizedSettingDescription(locale i18n.Locale, key, fallback string) string {
	var catalogKey i18n.Key
	switch key {
	case controlplane.SchedulerPausedSetting:
		catalogKey = i18n.KeySettingsDescriptionSchedulerPaused
	case controlplane.ArtifactRetentionSetting:
		catalogKey = i18n.KeySettingsDescriptionArtifactRetention
	default:
		return fallback
	}
	return i18n.Text(locale, catalogKey)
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
		writeAdminSettingsBodyError(c, err, i18n.KeyCommonInvalidJSON)
		return false
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		writeAdminSettingsBodyError(c, err, i18n.KeyCommonSingleJSONObject)
		return false
	}
	return true
}

func writeAdminSettingsBodyError(c *gin.Context, err error, key i18n.Key) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeLocalizedError(c, http.StatusRequestEntityTooLarge, "request_too_large", i18n.KeyCommonRequestTooLarge4)
		return
	}
	writeLocalizedError(c, http.StatusBadRequest, "invalid_body", key)
}

func writeSettingError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, controlplane.ErrForbidden):
		writeLocalizedError(c, http.StatusForbidden, "forbidden", i18n.KeyAuthForbidden)
	case errors.Is(err, controlplane.ErrUnknownSetting):
		writeLocalizedError(c, http.StatusNotFound, "unknown_setting", i18n.KeySettingsUnknownKey)
	case errors.Is(err, controlplane.ErrInvalidSettingValue):
		writeLocalizedError(c, http.StatusBadRequest, "invalid_setting_value", i18n.KeySettingsInvalidValue, err.Error())
	default:
		writeLocalizedError(c, http.StatusInternalServerError, "internal_error", i18n.KeySettingsWriteFailed)
	}
}
