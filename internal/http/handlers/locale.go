package handlers

import (
	"net/http"
	"strings"

	"sdlc-coordinator/internal/i18n"

	"github.com/gin-gonic/gin"
)

// BrowserLocale selects the response language for one browser API request and
// advertises it on the response.
func BrowserLocale() gin.HandlerFunc {
	return func(c *gin.Context) {
		locale := i18n.Resolve(strings.Join(c.Request.Header.Values("Accept-Language"), ","))
		c.Request = c.Request.WithContext(i18n.WithLocale(c.Request.Context(), locale))
		c.Header("Content-Language", string(locale))
		mergeVary(c.Writer.Header(), "Accept-Language")
		c.Next()
	}
}

func mergeVary(header http.Header, value string) {
	existing := header.Values("Vary")
	tokens := make([]string, 0, len(existing)+1)
	wildcard := false
	present := false
	for _, line := range existing {
		for _, token := range strings.Split(line, ",") {
			token = strings.TrimSpace(token)
			if token == "" {
				continue
			}
			if token == "*" {
				wildcard = true
				continue
			}
			if strings.EqualFold(token, value) {
				present = true
			}
			tokens = append(tokens, token)
		}
	}
	if wildcard {
		header.Set("Vary", "*")
		return
	}
	if !present {
		tokens = append(tokens, value)
	}
	header.Set("Vary", strings.Join(tokens, ", "))
}
