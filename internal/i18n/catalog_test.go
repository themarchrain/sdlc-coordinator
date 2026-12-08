package i18n

import (
	"regexp"
	"strings"
	"testing"
)

var formatVerb = regexp.MustCompile(`%(\[[0-9]+\])?[a-zA-Z]`)

func verbs(template string) []string {
	return formatVerb.FindAllString(template, -1)
}

func TestCatalogHasRequiredKeys(t *testing.T) {
	required := []Key{
		KeyCommonMessageUnavailable,
		KeyAuthSignInRequired,
		KeyAuthPasswordChangeRequired,
		KeyAuthSessionRevoked,
		KeyAuthSuperAdminScopeRequired,
		KeyAuthTenantScopeRequired,
		KeyAuthTenantDisabled,
		KeyAuthAdminRoleRequired,
		KeyAuthSuperAdminRoleRequired,
		KeyAuthForbidden,
		KeyConfigurationGateNotReady,
	}
	for _, key := range required {
		if _, ok := catalog[key]; !ok {
			t.Fatalf("catalog is missing required key %q", key)
		}
	}
}

func TestCatalogHasBothLanguages(t *testing.T) {
	for key, entry := range catalog {
		if strings.TrimSpace(entry.zh) == "" {
			t.Fatalf("catalog entry %q has no Chinese template", key)
		}
		if strings.TrimSpace(entry.en) == "" {
			t.Fatalf("catalog entry %q has no English template", key)
		}
		if got, want := len(verbs(entry.en)), len(verbs(entry.zh)); got != want {
			t.Fatalf("catalog entry %q has %d English verbs, %d Chinese verbs", key, got, want)
		}
	}
}

func TestCatalogEnglishHasNoHanText(t *testing.T) {
	han := regexp.MustCompile(`\p{Han}`)
	for key, entry := range catalog {
		if han.MatchString(entry.en) {
			t.Fatalf("catalog entry %q leaks Chinese into English: %q", key, entry.en)
		}
	}
}

func TestTextReturnsLanguageTemplate(t *testing.T) {
	if got := Text(EN, KeyAuthSignInRequired); got != "Please sign in." {
		t.Fatalf("English sign-in text = %q", got)
	}
	if got := Text(ZhCN, KeyAuthSignInRequired); got != "请先登录" {
		t.Fatalf("Chinese sign-in text = %q", got)
	}
}

func TestTextFallsBackToChineseAndHidesUnknownKeys(t *testing.T) {
	if got := Text(EN, Key("missing.key")); got != Text(EN, KeyCommonMessageUnavailable) {
		t.Fatalf("unknown key must return the unavailable message, got %q", got)
	}
	if got := Text(ZhCN, KeyCommonMessageUnavailable); got == "" || strings.Contains(got, "common.") {
		t.Fatalf("unavailable message must not echo the key: %q", got)
	}
}
