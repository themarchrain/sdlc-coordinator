package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"sdlc-coordinator/internal/configuration"
	"sdlc-coordinator/internal/i18n"
)

func TestTenantConfigurationValidatesRoleProviderCapabilities(t *testing.T) {
	lookupCalls := 0
	lookup := func(context.Context) (map[string]configuration.ConnectionSlot, error) {
		lookupCalls++
		return map[string]configuration.ConnectionSlot{
			configuration.APIFormatOpenAIResponses:   {BaseURL: "https://responses.example", APIKey: "responses-key", Model: "responses-model"},
			configuration.APIFormatOpenAICompletions: {BaseURL: "https://completions.example", APIKey: "completions-key", Model: "completions-model"},
		}, nil
	}
	router, _ := newTenantConfigurationRouterWithCapabilityLookup(t, lookup)

	single := tenantConfigurationBody()
	single["config"].(map[string]any)["runner"] = map[string]any{
		"provider": "codex-cli", "effort": "", "task_timeout": "",
		"role_providers": map[string]any{"developer": "", "reviewer": "claude-cli", "tester": "pi-cli"},
	}
	response := performTenantConfigurationRequest(t, router, http.MethodPut, "/api/admin/tenant-configuration", single)
	if response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unsupported role provider must be rejected, got %d: %s", response.Code, response.Body.String())
	}
	var payload configurationValidationErrorPayload
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode validation response: %v", err)
	}
	wantMessage := i18n.Text(i18n.ZhCN, i18n.KeyTenantValidationProviderUnsupported, "claude-cli")
	if payload.Error.Code != "validation_failed" || len(payload.Error.Details) != 1 || payload.Error.Details["runner.role_providers.reviewer"] != wantMessage {
		t.Fatalf("role provider validation error = %#v", payload.Error)
	}
	if lookupCalls != 1 {
		t.Fatalf("capability lookup calls = %d, want 1", lookupCalls)
	}

	multiple := tenantConfigurationBody()
	multiple["config"].(map[string]any)["runner"] = map[string]any{
		"provider": "", "effort": "", "task_timeout": "",
		"role_providers": map[string]any{"developer": "claude-cli", "reviewer": "claude-cli", "tester": "claude-cli"},
	}
	lookupCalls = 0
	response = performTenantConfigurationRequest(t, router, http.MethodPut, "/api/admin/tenant-configuration", multiple)
	if response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unsupported role providers must be rejected, got %d: %s", response.Code, response.Body.String())
	}
	payload = configurationValidationErrorPayload{}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode validation response: %v", err)
	}
	for _, field := range []string{"runner.role_providers.developer", "runner.role_providers.reviewer", "runner.role_providers.tester"} {
		if payload.Error.Details[field] != wantMessage {
			t.Fatalf("missing field error %s: %#v", field, payload.Error.Details)
		}
	}
	if len(payload.Error.Details) != 3 || lookupCalls != 1 {
		t.Fatalf("role provider field errors = %#v lookup calls = %d", payload.Error.Details, lookupCalls)
	}
}

func TestTenantConfigurationAllowsEmptyRoleProviders(t *testing.T) {
	lookupCalls := 0
	lookup := func(context.Context) (map[string]configuration.ConnectionSlot, error) {
		lookupCalls++
		return map[string]configuration.ConnectionSlot{
			configuration.APIFormatOpenAICompletions: {BaseURL: "https://completions.example", APIKey: "completions-key", Model: "completions-model"},
		}, nil
	}
	router, _ := newTenantConfigurationRouterWithCapabilityLookup(t, lookup)

	body := tenantConfigurationBody()
	body["config"].(map[string]any)["runner"] = map[string]any{
		"provider": "pi-cli", "effort": "", "task_timeout": "",
		"role_providers": map[string]any{"developer": "", "reviewer": "", "tester": ""},
	}
	response := performTenantConfigurationRequest(t, router, http.MethodPut, "/api/admin/tenant-configuration", body)
	if response.Code != http.StatusOK {
		t.Fatalf("empty role providers must be allowed, got %d: %s", response.Code, response.Body.String())
	}
	if lookupCalls != 1 {
		t.Fatalf("capability lookup calls = %d, want 1", lookupCalls)
	}
}

func TestTenantConfigurationRoleProviderCapabilityLookupFailureBlocksSave(t *testing.T) {
	lookupCalls := 0
	lookup := func(context.Context) (map[string]configuration.ConnectionSlot, error) {
		lookupCalls++
		return nil, errors.New("capability lookup down")
	}
	router, _ := newTenantConfigurationRouterWithCapabilityLookup(t, lookup)

	body := tenantConfigurationBody()
	body["config"].(map[string]any)["runner"] = map[string]any{
		"provider": "", "effort": "", "task_timeout": "",
		"role_providers": map[string]any{"developer": "claude-cli", "reviewer": "", "tester": ""},
	}
	response := performTenantConfigurationRequest(t, router, http.MethodPut, "/api/admin/tenant-configuration", body)
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("role provider capability lookup failure must fail closed, got %d: %s", response.Code, response.Body.String())
	}
	if lookupCalls != 1 {
		t.Fatalf("capability lookup calls = %d, want 1", lookupCalls)
	}
	if !strings.Contains(response.Body.String(), "internal_error") {
		t.Fatalf("lookup failure must return internal_error: %s", response.Body.String())
	}
}
