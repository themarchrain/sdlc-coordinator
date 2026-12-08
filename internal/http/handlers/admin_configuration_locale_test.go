package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"sdlc-coordinator/internal/configuration"

	"github.com/gin-gonic/gin"
)

func performLocalizedConfigurationRequest(t *testing.T, router http.Handler, method, path string, body any, language string) *httptest.ResponseRecorder {
	t.Helper()
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request: %v", err)
		}
	}
	request := httptest.NewRequest(method, path, bytes.NewReader(payload))
	request.Header.Set("Content-Type", "application/json")
	if language != "" {
		request.Header.Set("Accept-Language", language)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func configurationUpdateBody(cfg configuration.RuntimeConfig) map[string]any {
	return map[string]any{
		"expected_revision": 1,
		"config":            configuration.EditableFromRuntime(cfg),
		"secrets":           map[string]any{},
	}
}

func decodeConfigurationFieldErrors(t *testing.T, recorder *httptest.ResponseRecorder) (bool, map[string]string) {
	t.Helper()
	var payload struct {
		Valid       bool              `json:"valid"`
		FieldErrors map[string]string `json:"field_errors"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode validate response %q: %v", recorder.Body.String(), err)
	}
	return payload.Valid, payload.FieldErrors
}

type configurationValidationErrorPayload struct {
	Error struct {
		Code    string            `json:"code"`
		Message string            `json:"message"`
		Details map[string]string `json:"details"`
	} `json:"error"`
}

func TestSystemConfigurationLocalizedFieldErrors(t *testing.T) {
	invalidEffort := configurationHandlerRuntimeConfig()
	invalidEffort.AgentRunner.Effort = "extreme"
	invalidProvider := configurationHandlerRuntimeConfig()
	invalidProvider.AgentRunner.Provider = "unsupported"
	cases := []struct {
		name  string
		cfg   configuration.RuntimeConfig
		field string
		zh    string
		en    string
	}{
		{name: "effort", cfg: invalidEffort, field: "agent_runner.effort", zh: "仅支持 low、medium、high、xhigh 或 max", en: "Use low, medium, high, xhigh, or max."},
		{name: "provider", cfg: invalidProvider, field: "agent_runner.provider", zh: "执行 CLI 仅支持 codex-cli、claude-cli 或 pi-cli", en: "The execution CLI must be codex-cli, claude-cli, or pi-cli."},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			handler, service, _, _ := newAdminConfigurationHandlerTest(t)
			router := gin.New()
			handler.RegisterRoutes(router.Group("/api/admin", BrowserLocale()))
			for _, variant := range []struct{ language, want, message string }{
				{"", testCase.zh, "运行配置校验失败"},
				{"en", testCase.en, "Runtime configuration validation failed."},
			} {
				validate := performLocalizedConfigurationRequest(t, router, http.MethodPost,
					"/api/admin/configuration/validate", configurationUpdateBody(testCase.cfg), variant.language)
				if validate.Code != http.StatusOK {
					t.Fatalf("%q validate status = %d body=%s", variant.language, validate.Code, validate.Body.String())
				}
				valid, fieldErrors := decodeConfigurationFieldErrors(t, validate)
				if valid {
					t.Fatalf("%q validation must fail", variant.language)
				}
				if fieldErrors[testCase.field] != variant.want {
					t.Fatalf("%q field errors = %#v, want %q", variant.language, fieldErrors, variant.want)
				}
				if service.Status().Revision != 1 {
					t.Fatalf("validate must not change the revision: %#v", service.Status())
				}

				save := performLocalizedConfigurationRequest(t, router, http.MethodPut,
					"/api/admin/configuration", configurationUpdateBody(testCase.cfg), variant.language)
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
				if service.Status().Revision != 1 {
					t.Fatalf("rejected save must not create a revision: %#v", service.Status())
				}
			}
		})
	}

	handler, _, _, _ := newAdminConfigurationHandlerTest(t)
	router := gin.New()
	handler.RegisterRoutes(router.Group("/api/admin", BrowserLocale()))
	validate := performLocalizedConfigurationRequest(t, router, http.MethodPost,
		"/api/admin/configuration/validate", configurationUpdateBody(configurationHandlerRuntimeConfig()), "en")
	if validate.Code != http.StatusOK {
		t.Fatalf("valid input status = %d body=%s", validate.Code, validate.Body.String())
	}
	valid, fieldErrors := decodeConfigurationFieldErrors(t, validate)
	if !valid || len(fieldErrors) != 0 {
		t.Fatalf("valid input field errors = %#v", fieldErrors)
	}
}

func TestConfigurationHistoryFollowsLocale(t *testing.T) {
	invalid := configurationHandlerRuntimeConfig()
	invalid.AgentRunner.Effort = "extreme"
	handler, _, repository, _ := newAdminConfigurationHandlerWithConfig(t, configurationHandlerRuntimeConfig())
	router := gin.New()
	handler.RegisterRoutes(router.Group("/api/admin", BrowserLocale()))
	if _, err := repository.Save(context.Background(), configuration.StatusReady, configuration.SourceUI, invalid); err != nil {
		t.Fatalf("seed invalid revision: %v", err)
	}

	cases := []struct {
		language string
		want     string
	}{
		{"", "按当前校验规则不合格：agent_runner.effort: 仅支持 low、medium、high、xhigh 或 max"},
		{"en", "Fails the current validation rules: agent_runner.effort: Use low, medium, high, xhigh, or max."},
	}
	for _, testCase := range cases {
		detail := performLocalizedConfigurationRequest(t, router, http.MethodGet, "/api/admin/configuration/revisions/2", nil, testCase.language)
		if detail.Code != http.StatusOK {
			t.Fatalf("%q detail status = %d body=%s", testCase.language, detail.Code, detail.Body.String())
		}
		var view struct {
			UnrestorableReason string `json:"unrestorable_reason"`
		}
		if err := json.Unmarshal(detail.Body.Bytes(), &view); err != nil {
			t.Fatalf("decode revision: %v", err)
		}
		if view.UnrestorableReason != testCase.want {
			t.Fatalf("%q unrestorable reason = %q, want %q", testCase.language, view.UnrestorableReason, testCase.want)
		}

		list := performLocalizedConfigurationRequest(t, router, http.MethodGet, "/api/admin/configuration/revisions?page=1&page_size=20", nil, testCase.language)
		if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), testCase.want) {
			t.Fatalf("%q revisions = %d %s", testCase.language, list.Code, list.Body.String())
		}
	}
}

func TestConfigurationCapabilitiesFollowLocale(t *testing.T) {
	completionsOnly := configurationHandlerRuntimeConfig()
	completionsOnly.AgentRunner.Connections = map[string]configuration.ConnectionSlot{
		configuration.APIFormatOpenAICompletions: {BaseURL: "https://completions.example", APIKey: "completions-key", Model: "completions-model"},
	}
	handler, _, _, _ := newAdminConfigurationHandlerWithConfig(t, completionsOnly)
	router := gin.New()
	handler.RegisterRoutes(router.Group("/api/admin", BrowserLocale()))

	cases := []struct {
		language string
		codex    string
		claude   string
	}{
		{"", "未配置 openai-responses 槽位", "未配置 anthropic-messages 槽位"},
		{"en", "No openai-responses connection is configured.", "No anthropic-messages connection is configured."},
	}
	for _, testCase := range cases {
		response := performLocalizedConfigurationRequest(t, router, http.MethodGet, "/api/admin/configuration/capabilities", nil, testCase.language)
		if response.Code != http.StatusOK {
			t.Fatalf("%q capabilities status = %d body=%s", testCase.language, response.Code, response.Body.String())
		}
		var payload struct {
			CLIReasons map[string]string `json:"cli_reasons"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode capabilities: %v", err)
		}
		if payload.CLIReasons["codex-cli"] != testCase.codex || payload.CLIReasons["claude-cli"] != testCase.claude {
			t.Fatalf("%q cli reasons = %#v", testCase.language, payload.CLIReasons)
		}
	}
}

func TestActiveRunsConflictLocalizedCount(t *testing.T) {
	for _, count := range []int{1, 2} {
		t.Run(fmt.Sprintf("save with %d runs", count), func(t *testing.T) {
			handler, service, _, _ := newAdminConfigurationHandlerTest(t)
			router := gin.New()
			handler.RegisterRoutes(router.Group("/api/admin", BrowserLocale()))
			service.SetActiveRunGuard(stubActiveRunGuard{runs: activeClaudeRuns(count)})
			input := service.Get().Config
			slot := input.AgentRunner.Connections[configuration.APIFormatAnthropicMessages]
			slot.BaseURL = "https://changed.example"
			input.AgentRunner.Connections[configuration.APIFormatAnthropicMessages] = slot
			body := map[string]any{"expected_revision": 1, "config": input, "secrets": map[string]any{}}
			assertActiveRunsConflict(t, router, http.MethodPut, "/api/admin/configuration", body, count)
		})

		t.Run(fmt.Sprintf("restore with %d runs", count), func(t *testing.T) {
			handler, service, _, _ := newAdminConfigurationHandlerTest(t)
			router := gin.New()
			handler.RegisterRoutes(router.Group("/api/admin", BrowserLocale()))
			updated := service.Get().Config
			slot := updated.AgentRunner.Connections[configuration.APIFormatAnthropicMessages]
			slot.BaseURL = "https://changed.example"
			updated.AgentRunner.Connections[configuration.APIFormatAnthropicMessages] = slot
			update := performLocalizedConfigurationRequest(t, router, http.MethodPut, "/api/admin/configuration",
				map[string]any{"expected_revision": 1, "config": updated, "secrets": map[string]any{}}, "")
			if update.Code != http.StatusOK {
				t.Fatalf("setup update = %d body=%s", update.Code, update.Body.String())
			}
			service.SetActiveRunGuard(stubActiveRunGuard{runs: activeClaudeRuns(count)})
			assertActiveRunsConflict(t, router, http.MethodPost, "/api/admin/configuration/restore",
				map[string]any{"revision": 1, "expected_revision": 2}, count)
		})
	}
}

func activeClaudeRuns(count int) []configuration.ActiveRun {
	runs := make([]configuration.ActiveRun, count)
	for index := range runs {
		runs[index] = configuration.ActiveRun{RunID: fmt.Sprintf("run-%d", index+1), Provider: "claude-cli"}
	}
	return runs
}

func assertActiveRunsConflict(t *testing.T, router http.Handler, method, path string, body map[string]any, count int) {
	t.Helper()
	cases := []struct {
		language string
		message  string
	}{
		{"", fmt.Sprintf("存在在途执行使用该接入槽位（%d 条）", count)},
		{"en", fmt.Sprintf("Access slot in use (active execution count: %d).", count)},
	}
	for _, testCase := range cases {
		response := performLocalizedConfigurationRequest(t, router, method, path, body, testCase.language)
		if response.Code != http.StatusConflict {
			t.Fatalf("%q status = %d body=%s", testCase.language, response.Code, response.Body.String())
		}
		var payload struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
				Details struct {
					Runs []struct {
						RunID string `json:"run_id"`
					} `json:"runs"`
				} `json:"details"`
			} `json:"error"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode conflict: %v", err)
		}
		if payload.Error.Code != "active_runs_conflict" || payload.Error.Message != testCase.message {
			t.Fatalf("%q error = %#v", testCase.language, payload.Error)
		}
		if len(payload.Error.Details.Runs) != count {
			t.Fatalf("%q details runs = %#v", testCase.language, payload.Error.Details.Runs)
		}
	}
}
