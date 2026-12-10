package handlers

import (
	"net/http"
	"strings"

	"sdlc-coordinator/internal/i18n"

	"github.com/gin-gonic/gin"
)

// Accept-Language is parsed before authentication; cap the total size so
// unauthenticated callers cannot force large joins and parses.
const maxAcceptLanguageBytes = 4 << 10

// BrowserLocale selects the response language for one browser API request and
// advertises it on the response.
func BrowserLocale() gin.HandlerFunc {
	return func(c *gin.Context) {
		locale := requestLocale(c.Request.Header)
		c.Request = c.Request.WithContext(i18n.WithLocale(c.Request.Context(), locale))
		c.Header("Content-Language", string(locale))
		mergeVary(c.Writer.Header(), "Accept-Language")
		c.Next()
	}
}

func requestLocale(header http.Header) i18n.Locale {
	values := header.Values("Accept-Language")
	total := 0
	for _, value := range values {
		total += len(value)
		if total > maxAcceptLanguageBytes {
			return i18n.ZhCN
		}
	}
	return i18n.Resolve(strings.Join(values, ","))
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
