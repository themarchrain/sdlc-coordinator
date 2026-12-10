package handlers

import (
	"net/http"

	"sdlc-coordinator/internal/configuration"
	"sdlc-coordinator/internal/i18n"

	"github.com/gin-gonic/gin"
)

func ConfigurationGate(startupMode configuration.Mode) gin.HandlerFunc {
	return func(c *gin.Context) {
		if startupMode == configuration.ModeReady {
			c.Next()
			return
		}
		writeLocalizedErrorDetails(c, http.StatusServiceUnavailable, "configuration_required",
			gin.H{"mode": startupMode}, i18n.KeyConfigurationGateNotReady)
		c.Abort()
	}
}
