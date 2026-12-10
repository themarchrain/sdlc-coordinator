package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"sdlc-coordinator/internal/configuration"
	"sdlc-coordinator/internal/tenantdb"

	"github.com/gin-gonic/gin"
)

func newLocalizedTenantConfigurationRouter(t *testing.T, lookup TenantCapabilityLookup) *gin.Engine {
	t.Helper()
	db := newTenantConfigurationTestDB(t)
	router := gin.New()
	group := router.Group("/api/admin", BrowserLocale(), func(c *gin.Context) {
		setTenantStore(c, &tenantdb.Store{DB: db})
		c.Next()
	})
	handler := NewAdminTenantConfigurationHandler()
	if lookup != nil {
		handler = handler.WithCapabilityLookup(lookup)
	}
	handler.RegisterRoutes(group)
	return router
}

func TestTenantConfigurationLocalizedFieldErrors(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(config map[string]any)
		field  string
		zh     string
		en     string
	}{
		{
			name:   "provider",
			mutate: func(config map[string]any) { config["codehost"].(map[string]any)["provider"] = "bitbucket" },
			field:  "codehost.provider",
			zh:     "仅支持 gitlab、gitea 或 github",
			en:     "Use gitlab, gitea, or github.",
		},
		{
			name:   "effort",
			mutate: func(config map[string]any) { config["runner"] = map[string]any{"provider": "", "effort": "extreme"} },
			field:  "runner.effort",
			zh:     "推理强度仅支持 low、medium、high、xhigh 或 max",
			en:     "Reasoning effort must be low, medium, high, xhigh, or max.",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			router := newLocalizedTenantConfigurationRouter(t, nil)
			body := tenantConfigurationBody()
			testCase.mutate(body["config"].(map[string]any))

			for _, variant := range []struct{ language, want, message string }{
				{"", testCase.zh, "组织配置校验失败"},
				{"en", testCase.en, "Organization configuration validation failed."},
			} {
				validate := performLocalizedConfigurationRequest(t, router, http.MethodPost,
					"/api/admin/tenant-configuration/validate", body, variant.language)
				if validate.Code != http.StatusOK {
					t.Fatalf("%q validate status = %d body=%s", variant.language, validate.Code, validate.Body.String())
				}
				valid, fieldErrors := decodeConfigurationFieldErrors(t, validate)
				if valid || fieldErrors[testCase.field] != variant.want {
					t.Fatalf("%q field errors = %#v, want %q", variant.language, fieldErrors, variant.want)
				}

				save := performLocalizedConfigurationRequest(t, router, http.MethodPut,
					"/api/admin/tenant-configuration", body, variant.language)
				if save.Code != http.StatusUnprocessableEntity {
					t.Fatalf("%q save status = %d body=%s", variant.language, save.Code, save.Body.String())
				}
				var payload configurationValidationErrorPayload
				if err := json.Unmarshal(save.Body.Bytes(), &payload); err != nil {
					t.Fatalf("decode save response %q: %v", save.Body.String(), err)
				}
				if payload.Error.Code != "validation_failed" || payload.Error.Message != variant.message {
					t.Fatalf("%q save error = %#v", variant.language, payload.Error)
				}
				if payload.Error.Details[testCase.field] != variant.want {
					t.Fatalf("%q save details = %#v", variant.language, payload.Error.Details)
				}
			}
		})
	}

	router := newLocalizedTenantConfigurationRouter(t, nil)
	validate := performLocalizedConfigurationRequest(t, router, http.MethodPost,
		"/api/admin/tenant-configuration/validate", tenantConfigurationBody(), "en")
	if validate.Code != http.StatusOK {
		t.Fatalf("valid input status = %d body=%s", validate.Code, validate.Body.String())
	}
	valid, fieldErrors := decodeConfigurationFieldErrors(t, validate)
	if !valid || len(fieldErrors) != 0 {
		t.Fatalf("valid input field errors = %#v", fieldErrors)
	}
}

func TestTenantCapabilityFailureFollowsLocale(t *testing.T) {
	lookup := func(context.Context) (map[string]configuration.ConnectionSlot, error) {
		return map[string]configuration.ConnectionSlot{
			configuration.APIFormatAnthropicMessages: {BaseURL: "https://gateway.example", APIKey: "runner-key", Model: "model-a"},
		}, nil
	}
	router := newLocalizedTenantConfigurationRouter(t, lookup)
	body := tenantConfigurationBody()
	body["config"].(map[string]any)["runner"] = map[string]any{"provider": "codex-cli", "effort": "high", "task_timeout": "30m"}

	cases := []struct {
		language string
		want     string
	}{
		{"", "系统未配置支持 codex-cli 的接入槽位，请先由超管在系统配置中启用对应协议"},
		{"en", "No connection supports codex-cli. Ask a super administrator to enable the matching protocol in system settings."},
	}
	for _, testCase := range cases {
		response := performLocalizedConfigurationRequest(t, router, http.MethodPut, "/api/admin/tenant-configuration", body, testCase.language)
		if response.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%q status = %d body=%s", testCase.language, response.Code, response.Body.String())
		}
		var payload configurationValidationErrorPayload
		if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode capability failure: %v", err)
		}
		if payload.Error.Code != "validation_failed" || payload.Error.Details["runner.provider"] != testCase.want {
			t.Fatalf("%q error = %#v", testCase.language, payload.Error)
		}
	}
}
