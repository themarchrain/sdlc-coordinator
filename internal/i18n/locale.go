package i18n

import (
	"context"
	"strings"

	"golang.org/x/text/language"
)

// Locale is the interface language of a single request.
type Locale string

const (
	ZhCN Locale = "zh-CN"
	EN   Locale = "en"
)

type localeContextKey struct{}

// Resolve selects one registered language from an Accept-Language value.
func Resolve(acceptLanguage string) Locale {
	tags, weights, err := language.ParseAcceptLanguage(strings.TrimSpace(acceptLanguage))
	if err != nil {
		return ZhCN
	}
	for index, tag := range tags {
		if weights[index] <= 0 || weights[index] > 1 {
			continue
		}
		base, _, _ := tag.Raw()
		switch base.String() {
		case "zh":
			return ZhCN
		case "en":
			return EN
		}
	}
	return ZhCN
}

// WithLocale stores the selected language on the request context.
func WithLocale(ctx context.Context, locale Locale) context.Context {
	return context.WithValue(ctx, localeContextKey{}, locale)
}

// FromContext reads the request language and falls back to Chinese.
func FromContext(ctx context.Context) Locale {
	if value, ok := ctx.Value(localeContextKey{}).(Locale); ok && value == EN {
		return EN
	}
	return ZhCN
}
