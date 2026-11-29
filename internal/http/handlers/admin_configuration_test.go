package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"sdlc-coordinator/internal/configuration"
	"sdlc-coordinator/internal/store"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type stubActiveRunGuard struct {
	runs []configuration.ActiveRun
	err  error
}

func (guard stubActiveRunGuard) ActiveRuns(context.Context) ([]configuration.ActiveRun, error) {
	return guard.runs, guard.err
}

func TestUpdateConflictMappedTo409(t *testing.T) {
	handler, service, _, _ := newAdminConfigurationHandlerTest(t)
	router := gin.New()
	handler.RegisterRoutes(router.Group("/api/admin"))
	service.SetActiveRunGuard(stubActiveRunGuard{runs: []configuration.ActiveRun{{
		RunID: "run-1", Provider: "claude-cli",
	}}})
	input := service.Get().Config
	slot := input.AgentRunner.Connections[configuration.APIFormatAnthropicMessages]
	slot.BaseURL = "https://anthropic-changed.example"
	input.AgentRunner.Connections[configuration.APIFormatAnthropicMessages] = slot

	response := performAdminConfigurationRequest(t, router, http.MethodPut, "/api/admin/configuration", map[string]any{
		"expected_revision": 1,
		"config":            input,
		"secrets":           map[string]any{},
	})

	if response.Code != http.StatusConflict {
		t.Fatalf("unexpected conflict status %d: %s", response.Code, response.Body.String())
	}
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Details struct {
				Runs []struct {
					RunID    string `json:"run_id"`
					Provider string `json:"provider"`
					API      string `json:"api"`
				} `json:"runs"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode conflict response: %v", err)
	}
	if body.Error.Code != "active_runs_conflict" || body.Error.Message == "" {
		t.Fatalf("unexpected conflict body: %s", response.Body.String())
	}
	if len(body.Error.Details.Runs) != 1 || body.Error.Details.Runs[0].RunID != "run-1" || body.Error.Details.Runs[0].Provider != "claude-cli" || body.Error.Details.Runs[0].API != configuration.APIFormatAnthropicMessages {
		t.Fatalf("conflict details missing: %#v", body.Error.Details.Runs)
	}
	if service.Status().Revision != 1 {
		t.Fatalf("conflict must not create a revision: %#v", service.Status())
	}
}

func TestCapabilitiesEndpoint(t *testing.T) {
	completionsOnly := configuration.RuntimeConfig{
		AgentRunner: configuration.AgentRunnerConfig{
			ServiceURL: "http://agent-runner:8081", Provider: "pi-cli",
			Connections: map[string]configuration.ConnectionSlot{
				configuration.APIFormatOpenAICompletions: {BaseURL: "https://completions.example", APIKey: "completions-key", Model: "completions-model"},
			},
			Effort: "high", TaskTimeout: "45m",
		},
	}
	handler, _, _, _ := newAdminConfigurationHandlerWithConfig(t, completionsOnly)
	router := gin.New()
	handler.RegisterRoutes(router.Group("/api/admin"))

	response := performAdminConfigurationRequest(t, router, http.MethodGet, "/api/admin/configuration/capabilities", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("unexpected capabilities status %d: %s", response.Code, response.Body.String())
	}
	var capabilities struct {
		SupportedCLIs []string          `json:"supported_clis"`
		CLIReasons    map[string]string `json:"cli_reasons"`
		PiProtocol    string            `json:"pi_protocol"`
		PiModel       string            `json:"pi_model"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &capabilities); err != nil {
		t.Fatalf("decode capabilities: %v", err)
	}
	if len(capabilities.SupportedCLIs) != 1 || capabilities.SupportedCLIs[0] != "pi-cli" {
		t.Fatalf("only completions must support pi-cli only: %#v", capabilities.SupportedCLIs)
	}
	if capabilities.CLIReasons["codex-cli"] == "" || capabilities.CLIReasons["claude-cli"] == "" {
		t.Fatalf("unsupported clis must carry reasons: %#v", capabilities.CLIReasons)
	}
	if capabilities.PiProtocol != configuration.APIFormatOpenAICompletions || capabilities.PiModel != "completions-model" {
		t.Fatalf("pi derivation missing: %#v", capabilities)
	}

	allSlots := configurationHandlerRuntimeConfig()
	allSlots.AgentRunner.Connections = map[string]configuration.ConnectionSlot{
		configuration.APIFormatAnthropicMessages: {BaseURL: "https://anthropic.example", APIKey: "anthropic-key", Model: "anthropic-model"},
		configuration.APIFormatOpenAICompletions: {BaseURL: "https://completions.example", APIKey: "completions-key", Model: "completions-model"},
		configuration.APIFormatOpenAIResponses:   {BaseURL: "https://responses.example", APIKey: "responses-key", Model: "responses-model"},
	}
	handler, _, _, _ = newAdminConfigurationHandlerWithConfig(t, allSlots)
	router = gin.New()
	handler.RegisterRoutes(router.Group("/api/admin"))
	response = performAdminConfigurationRequest(t, router, http.MethodGet, "/api/admin/configuration/capabilities", nil)
	if err := json.Unmarshal(response.Body.Bytes(), &capabilities); err != nil {
		t.Fatalf("decode capabilities: %v", err)
	}
	if len(capabilities.SupportedCLIs) != 3 || capabilities.SupportedCLIs[0] != "codex-cli" || capabilities.SupportedCLIs[1] != "claude-cli" || capabilities.SupportedCLIs[2] != "pi-cli" {
		t.Fatalf("all slots must support all three clis in fixed order: %#v", capabilities.SupportedCLIs)
	}
	if capabilities.PiProtocol != configuration.APIFormatOpenAICompletions {
		t.Fatalf("pi must derive completions first: %#v", capabilities)
	}
}

func TestAdminConfigurationGetMasksAllSecrets(t *testing.T) {
	handler, _, _, _ := newAdminConfigurationHandlerTest(t)
	router := gin.New()
	handler.RegisterRoutes(router.Group("/api/admin"))

	response := performAdminConfigurationRequest(t, router, http.MethodGet, "/api/admin/configuration", nil)

	if response.Code != http.StatusOK {
		t.Fatalf("unexpected status %d: %s", response.Code, response.Body.String())
	}
	body := response.Body.String()
	for _, secret := range []string{"runner-key"} {
		if strings.Contains(body, secret) {
			t.Fatalf("configuration API leaked secret %q: %s", secret, body)
		}
	}
	for _, flag := range []string{
		`"api_key_configured":true`,
		`"revision":1`,
	} {
		if !strings.Contains(body, flag) {
			t.Fatalf("missing configured flag %s: %s", flag, body)
		}
	}
}

func TestAdminConfigurationPutRejectsUnknownFields(t *testing.T) {
	handler, _, _, _ := newAdminConfigurationHandlerTest(t)
	router := gin.New()
	handler.RegisterRoutes(router.Group("/api/admin"))

	response := performAdminConfigurationRequest(t, router, http.MethodPut, "/api/admin/configuration", map[string]any{
		"config":  configuration.EditableFromRuntime(configurationHandlerRuntimeConfig()),
		"secrets": map[string]any{},
		"unknown": true,
	})

	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "invalid_request") {
		t.Fatalf("unexpected strict decode response %d: %s", response.Code, response.Body.String())
	}
}

func TestAdminConfigurationPutRejectsStaleRevision(t *testing.T) {
	handler, service, _, _ := newAdminConfigurationHandlerTest(t)
	router := gin.New()
	handler.RegisterRoutes(router.Group("/api/admin"))
	input := configuration.EditableFromRuntime(configurationHandlerRuntimeConfig())
	staleSlot := input.AgentRunner.Connections[configuration.APIFormatAnthropicMessages]
	staleSlot.Model = "stale-model"
	input.AgentRunner.Connections[configuration.APIFormatAnthropicMessages] = staleSlot
	newer := service.Get().Config
	newerSlot := newer.AgentRunner.Connections[configuration.APIFormatAnthropicMessages]
	newerSlot.Model = "newer-model"
	newer.AgentRunner.Connections[configuration.APIFormatAnthropicMessages] = newerSlot
	expectedRevision := uint64(1)
	if _, validationErrors, err := service.Update(context.Background(), configuration.UpdateRequest{Config: newer, ExpectedRevision: &expectedRevision}); err != nil || len(validationErrors) != 0 {
		t.Fatalf("prepare newer runtime configuration: validation=%#v error=%v", validationErrors, err)
	}

	response := performAdminConfigurationRequest(t, router, http.MethodPut, "/api/admin/configuration", map[string]any{
		"expected_revision": 1,
		"config":            input,
		"secrets":           map[string]any{},
	})

	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "revision_conflict") {
		t.Fatalf("unexpected stale revision response %d: %s", response.Code, response.Body.String())
	}
	latest := service.Get()
	if latest.Config.AgentRunner.Connections[configuration.APIFormatAnthropicMessages].Model != "newer-model" || service.Status().Revision != 2 {
		t.Fatalf("stale update changed runtime configuration: status=%#v config=%#v", service.Status(), latest.Config)
	}
}

func TestAdminConfigurationValidateReturnsFieldErrorsWithoutSaving(t *testing.T) {
	handler, service, _, _ := newAdminConfigurationHandlerTest(t)
	router := gin.New()
	handler.RegisterRoutes(router.Group("/api/admin"))
	input := configuration.EditableFromRuntime(configurationHandlerRuntimeConfig())
	input.Scheduler.CallbackBaseURL = "invalid-url"

	response := performAdminConfigurationRequest(t, router, http.MethodPost, "/api/admin/configuration/validate", configuration.UpdateRequest{Config: input})

	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "scheduler.callback_base_url") || !strings.Contains(response.Body.String(), `"valid":false`) {
		t.Fatalf("unexpected validation response %d: %s", response.Code, response.Body.String())
	}
	if service.Status().Revision != 1 || service.Status().Mode != configuration.ModeReady {
		t.Fatalf("validation persisted changes: %#v", service.Status())
	}
}

func TestAdminConfigurationRevisionsListMasksSecrets(t *testing.T) {
	handler, _, repository, _ := newAdminConfigurationHandlerTest(t)
	second := configurationHandlerRuntimeConfig()
	secondSlot := second.AgentRunner.Connections[configuration.APIFormatAnthropicMessages]
	secondSlot.APIKey = "rotated-key"
	secondSlot.Model = "model-b"
	second.AgentRunner.Connections[configuration.APIFormatAnthropicMessages] = secondSlot
	if _, err := repository.Save(context.Background(), configuration.StatusRestartRequired, configuration.SourceUI, second); err != nil {
		t.Fatalf("seed second revision: %v", err)
	}
	router := gin.New()
	handler.RegisterRoutes(router.Group("/api/admin"))

	response := performAdminConfigurationRequest(t, router, http.MethodGet, "/api/admin/configuration/revisions", nil)

	if response.Code != http.StatusOK {
		t.Fatalf("unexpected status %d: %s", response.Code, response.Body.String())
	}
	body := response.Body.String()
	for _, secret := range []string{"runner-key", "rotated-key"} {
		if strings.Contains(body, secret) {
			t.Fatalf("revision history API leaked secret %q: %s", secret, body)
		}
	}
	for _, flag := range []string{`"total":2`, `"page":1`, `"page_size":20`, `"restorable":true`, `"source":"ui"`} {
		if !strings.Contains(body, flag) {
			t.Fatalf("missing revision list field %s: %s", flag, body)
		}
	}
	if strings.Index(body, `"revision":2`) == -1 || strings.Index(body, `"revision":2`) > strings.Index(body, `"revision":1`) {
		t.Fatalf("revision list is not newest-first: %s", body)
	}
}

func TestAdminConfigurationRevisionsPaginationAndInvalidParams(t *testing.T) {
	handler, _, repository, _ := newAdminConfigurationHandlerTest(t)
	for index := 0; index < 2; index++ {
		if _, err := repository.Save(context.Background(), configuration.StatusReady, configuration.SourceUI, configurationHandlerRuntimeConfig()); err != nil {
			t.Fatalf("seed revision: %v", err)
		}
	}
	router := gin.New()
	handler.RegisterRoutes(router.Group("/api/admin"))

	response := performAdminConfigurationRequest(t, router, http.MethodGet, "/api/admin/configuration/revisions?page=2&page_size=2", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("unexpected status %d: %s", response.Code, response.Body.String())
	}
	var page struct {
		Revisions []configuration.RevisionView `json:"revisions"`
		Total     int64                        `json:"total"`
		Page      int                          `json:"page"`
		PageSize  int                          `json:"page_size"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode revision page: %v", err)
	}
	if page.Total != 3 || page.Page != 2 || page.PageSize != 2 || len(page.Revisions) != 1 || page.Revisions[0].Revision != 1 {
		t.Fatalf("unexpected second revision page: %#v", page)
	}

	capped := performAdminConfigurationRequest(t, router, http.MethodGet, "/api/admin/configuration/revisions?page_size=500", nil)
	if capped.Code != http.StatusOK || !strings.Contains(capped.Body.String(), `"page_size":100`) {
		t.Fatalf("page_size above the cap was not normalized %d: %s", capped.Code, capped.Body.String())
	}

	invalid := performAdminConfigurationRequest(t, router, http.MethodGet, "/api/admin/configuration/revisions?page=abc", nil)
	if invalid.Code != http.StatusBadRequest || !strings.Contains(invalid.Body.String(), "invalid_request") {
		t.Fatalf("unexpected invalid page response %d: %s", invalid.Code, invalid.Body.String())
	}
}

func TestAdminConfigurationRevisionDetailMasksAndMapsNotFound(t *testing.T) {
	handler, _, _, _ := newAdminConfigurationHandlerTest(t)
	router := gin.New()
	handler.RegisterRoutes(router.Group("/api/admin"))

	detail := performAdminConfigurationRequest(t, router, http.MethodGet, "/api/admin/configuration/revisions/1", nil)
	if detail.Code != http.StatusOK {
		t.Fatalf("unexpected detail status %d: %s", detail.Code, detail.Body.String())
	}
	body := detail.Body.String()
	if strings.Contains(body, "runner-key") {
		t.Fatalf("revision detail leaked secret value: %s", body)
	}
	for _, flag := range []string{`"revision":1`, `"restorable":true`, `"api_key_configured":true`, "http://agent-runner:8081"} {
		if !strings.Contains(body, flag) {
			t.Fatalf("missing revision detail field %s: %s", flag, body)
		}
	}

	missing := performAdminConfigurationRequest(t, router, http.MethodGet, "/api/admin/configuration/revisions/999", nil)
	if missing.Code != http.StatusNotFound || !strings.Contains(missing.Body.String(), "revision_not_found") {
		t.Fatalf("unexpected missing revision response %d: %s", missing.Code, missing.Body.String())
	}

	malformed := performAdminConfigurationRequest(t, router, http.MethodGet, "/api/admin/configuration/revisions/abc", nil)
	if malformed.Code != http.StatusBadRequest || !strings.Contains(malformed.Body.String(), "invalid_request") {
		t.Fatalf("unexpected malformed revision response %d: %s", malformed.Code, malformed.Body.String())
	}
}

func TestAdminConfigurationRestoreEndpointRestoresHistory(t *testing.T) {
	handler, service, _, _ := newAdminConfigurationHandlerTest(t)
	router := gin.New()
	handler.RegisterRoutes(router.Group("/api/admin"))
	broken := service.Get().Config
	brokenSlot := broken.AgentRunner.Connections[configuration.APIFormatAnthropicMessages]
	brokenSlot.Model = "model-b"
	broken.AgentRunner.Connections[configuration.APIFormatAnthropicMessages] = brokenSlot
	newerRevision := uint64(1)
	rotatedKey := "rotated-runner-key"
	if _, validationErrors, err := service.Update(context.Background(), configuration.UpdateRequest{
		Config: broken, ExpectedRevision: &newerRevision,
		Secrets: configuration.SecretChanges{Connections: map[string]configuration.ConnectionSecretChanges{
			configuration.APIFormatAnthropicMessages: {APIKey: &rotatedKey},
		}},
	}); err != nil || len(validationErrors) != 0 {
		t.Fatalf("prepare broken revision: validation=%#v error=%v", validationErrors, err)
	}

	response := performAdminConfigurationRequest(t, router, http.MethodPost, "/api/admin/configuration/restore", map[string]any{
		"revision":          1,
		"expected_revision": 2,
	})

	if response.Code != http.StatusOK {
		t.Fatalf("unexpected status %d: %s", response.Code, response.Body.String())
	}
	body := response.Body.String()
	for _, secret := range []string{"runner-key", "rotated-runner-key"} {
		if strings.Contains(body, secret) {
			t.Fatalf("restore response leaked secret %q: %s", secret, body)
		}
	}
	for _, flag := range []string{`"revision":3`, `"source":"restore"`, `"mode":"restart_required"`, "model-a"} {
		if !strings.Contains(body, flag) {
			t.Fatalf("missing restore response field %s: %s", flag, body)
		}
	}
	if !strings.Contains(body, `"api_key_configured":true`) {
		t.Fatalf("restored secret state missing: %s", body)
	}
}

func TestAdminConfigurationRestoreMapsConflictValidationAndNotFound(t *testing.T) {
	handler, service, _, db := newAdminConfigurationHandlerTest(t)
	router := gin.New()
	handler.RegisterRoutes(router.Group("/api/admin"))
	broken := service.Get().Config
	brokenSlot := broken.AgentRunner.Connections[configuration.APIFormatAnthropicMessages]
	brokenSlot.Model = "model-b"
	broken.AgentRunner.Connections[configuration.APIFormatAnthropicMessages] = brokenSlot
	newerRevision := uint64(1)
	if _, validationErrors, err := service.Update(context.Background(), configuration.UpdateRequest{Config: broken, ExpectedRevision: &newerRevision}); err != nil || len(validationErrors) != 0 {
		t.Fatalf("prepare broken revision: validation=%#v error=%v", validationErrors, err)
	}

	cases := []struct {
		name   string
		body   map[string]any
		status int
		code   string
	}{
		{"stale expected revision", map[string]any{"revision": 1, "expected_revision": 1}, http.StatusConflict, "revision_conflict"},
		{"missing revision", map[string]any{"revision": 999, "expected_revision": 2}, http.StatusNotFound, "revision_not_found"},
		{"missing expected revision", map[string]any{"revision": 1}, http.StatusBadRequest, "invalid_request"},
		{"unknown field", map[string]any{"revision": 1, "expected_revision": 2, "extra": true}, http.StatusBadRequest, "invalid_request"},
	}
	for _, testCase := range cases {
		response := performAdminConfigurationRequest(t, router, http.MethodPost, "/api/admin/configuration/restore", testCase.body)
		if response.Code != testCase.status || !strings.Contains(response.Body.String(), testCase.code) {
			t.Fatalf("%s: unexpected response %d: %s", testCase.name, response.Code, response.Body.String())
		}
	}

	// schema 过期行会让 Latest 解码失败，必须放在健康链路用例之后单独验证。
	if err := db.Create(&configuration.SnapshotRecord{
		Revision:    3,
		Status:      string(configuration.StatusReady),
		Source:      string(configuration.SourceUI),
		PayloadJSON: "{not-json",
	}).Error; err != nil {
		t.Fatalf("seed schema-expired row: %v", err)
	}
	response := performAdminConfigurationRequest(t, router, http.MethodPost, "/api/admin/configuration/restore", map[string]any{
		"revision":          3,
		"expected_revision": 2,
	})
	if response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), "revision_schema_expired") {
		t.Fatalf("unexpected schema-expired response %d: %s", response.Code, response.Body.String())
	}
}

func TestAdminConfigurationRestoreRejectsHistoricalConfigFailingCurrentRules(t *testing.T) {
	handler, service, _, db := newAdminConfigurationHandlerTest(t)
	router := gin.New()
	handler.RegisterRoutes(router.Group("/api/admin"))
	invalid := configurationHandlerRuntimeConfig()
	invalidSlot := invalid.AgentRunner.Connections[configuration.APIFormatAnthropicMessages]
	invalidSlot.Model = ""
	invalid.AgentRunner.Connections[configuration.APIFormatAnthropicMessages] = invalidSlot
	payload, err := json.Marshal(invalid)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&configuration.SnapshotRecord{
		Revision:    2,
		Status:      string(configuration.StatusReady),
		Source:      string(configuration.SourceUI),
		PayloadJSON: string(payload),
	}).Error; err != nil {
		t.Fatalf("seed rule-expired row: %v", err)
	}

	response := performAdminConfigurationRequest(t, router, http.MethodPost, "/api/admin/configuration/restore", map[string]any{
		"revision":          2,
		"expected_revision": 2,
	})

	if response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), "validation_failed") || !strings.Contains(response.Body.String(), "agent_runner.connections.anthropic-messages") {
		t.Fatalf("restore must fail closed with field errors %d: %s", response.Code, response.Body.String())
	}
	if service.Status().Revision != 1 {
		t.Fatalf("failed restore wrote a revision: %#v", service.Status())
	}
}

func TestAdminConfigurationRestoreMapsActiveRunConflictTo409(t *testing.T) {
	handler, service, _, _ := newAdminConfigurationHandlerTest(t)
	router := gin.New()
	handler.RegisterRoutes(router.Group("/api/admin"))
	service.SetActiveRunGuard(stubActiveRunGuard{runs: []configuration.ActiveRun{{
		RunID: "run-1", Provider: "claude-cli",
	}}})

	response := performAdminConfigurationRequest(t, router, http.MethodPost, "/api/admin/configuration/restore", map[string]any{
		"revision":          1,
		"expected_revision": 1,
	})

	if response.Code != http.StatusConflict {
		t.Fatalf("unexpected conflict status %d: %s", response.Code, response.Body.String())
	}
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Details struct {
				Runs []struct {
					RunID    string `json:"run_id"`
					Provider string `json:"provider"`
					API      string `json:"api"`
				} `json:"runs"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode conflict response: %v", err)
	}
	if body.Error.Code != "active_runs_conflict" || body.Error.Message == "" {
		t.Fatalf("unexpected conflict body: %s", response.Body.String())
	}
	if len(body.Error.Details.Runs) != 1 || body.Error.Details.Runs[0].RunID != "run-1" || body.Error.Details.Runs[0].API != configuration.APIFormatAnthropicMessages {
		t.Fatalf("conflict details missing: %#v", body.Error.Details.Runs)
	}
	if service.Status().Revision != 1 {
		t.Fatalf("conflict must not create a revision: %#v", service.Status())
	}
}

func TestAdminConfigurationRestartRespondsBeforeRequestingShutdown(t *testing.T) {
	handler, service, _, _ := newAdminConfigurationHandlerTest(t)
	restart := &recordingShutdownRequester{called: make(chan struct{}, 1)}
	handler.shutdown = restart
	handler.restartDelay = 10 * time.Millisecond
	input := service.Get().Config
	input.Scheduler.Interval = "60s"
	expectedRevision := uint64(1)
	if _, validationErrors, err := service.Update(context.Background(), configuration.UpdateRequest{Config: input, ExpectedRevision: &expectedRevision}); err != nil || len(validationErrors) != 0 {
		t.Fatalf("prepare restart-required state: validation=%#v error=%v", validationErrors, err)
	}
	router := gin.New()
	handler.RegisterRoutes(router.Group("/api/admin"))

	response := performAdminConfigurationRequest(t, router, http.MethodPost, "/api/admin/configuration/restart", map[string]any{})

	if response.Code != http.StatusAccepted {
		t.Fatalf("unexpected restart response %d: %s", response.Code, response.Body.String())
	}
	if restart.count.Load() != 0 {
		t.Fatal("shutdown was requested before HTTP handler returned")
	}
	select {
	case <-restart.called:
	case <-time.After(time.Second):
		t.Fatal("shutdown was not requested after accepted response")
	}
}

func TestAdminConfigurationRestartAcceptsNewerSharedRevision(t *testing.T) {
	handlerB, serviceB, repository, _ := newAdminConfigurationHandlerTest(t)
	initial, err := repository.Latest(context.Background())
	if err != nil {
		t.Fatalf("load initial snapshot: %v", err)
	}
	serviceA := configuration.NewService(repository, configuration.Resolution{
		Mode: configuration.ModeReady, Prefill: serviceB.Runtime(),
		Snapshot: initial,
	})
	input := serviceA.Get().Config
	input.Scheduler.Interval = "60s"
	expectedRevision := serviceA.Status().Revision
	if _, validationErrors, err := serviceA.Update(context.Background(), configuration.UpdateRequest{Config: input, ExpectedRevision: &expectedRevision}); err != nil || len(validationErrors) != 0 {
		t.Fatalf("prepare shared restart-required state: validation=%#v error=%v", validationErrors, err)
	}
	latest, err := repository.Latest(context.Background())
	if err != nil {
		t.Fatalf("load updated snapshot: %v", err)
	}
	if err := repository.MarkApplied(context.Background(), latest.Revision, time.Now()); err != nil {
		t.Fatalf("mark newer revision applied: %v", err)
	}
	restart := &recordingShutdownRequester{called: make(chan struct{}, 1)}
	handlerB.shutdown = restart
	handlerB.restartDelay = 0
	router := gin.New()
	handlerB.RegisterRoutes(router.Group("/api/admin"))

	response := performAdminConfigurationRequest(t, router, http.MethodPost, "/api/admin/configuration/restart", map[string]any{})
	if response.Code != http.StatusAccepted {
		t.Fatalf("stale replica rejected newer shared revision: %d %s", response.Code, response.Body.String())
	}
	select {
	case <-restart.called:
	case <-time.After(time.Second):
		t.Fatal("stale replica did not request shutdown")
	}
}

type recordingShutdownRequester struct {
	count  atomic.Int32
	called chan struct{}
}

func (requester *recordingShutdownRequester) RequestShutdown() bool {
	requester.count.Add(1)
	select {
	case requester.called <- struct{}{}:
	default:
	}
	return true
}

func newAdminConfigurationHandlerTest(t *testing.T) (*AdminConfigurationHandler, *configuration.Service, *configuration.Repository, *gorm.DB) {
	handler, service, repository, db := newAdminConfigurationHandlerWithConfig(t, configurationHandlerRuntimeConfig())
	return handler, service, repository, db
}

func newAdminConfigurationHandlerWithConfig(t *testing.T, runtimeConfig configuration.RuntimeConfig) (*AdminConfigurationHandler, *configuration.Service, *configuration.Repository, *gorm.DB) {
	t.Helper()
	db, err := store.Open("file:" + strings.ReplaceAll(t.Name(), "/", "-") + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	repository := configuration.NewRepository(db)
	if err := repository.Migrate(); err != nil {
		t.Fatalf("migrate configuration repository: %v", err)
	}
	snapshot, err := repository.Save(context.Background(), configuration.StatusReady, configuration.SourceUI, runtimeConfig)
	if err != nil {
		t.Fatalf("seed configuration: %v", err)
	}
	service := configuration.NewService(repository, configuration.Resolution{
		Mode: configuration.ModeReady, Prefill: runtimeConfig, Snapshot: snapshot,
	})
	return NewAdminConfigurationHandler(service, configuration.NewShutdownSignal()), service, repository, db
}

func configurationHandlerRuntimeConfig() configuration.RuntimeConfig {
	return configuration.RuntimeConfig{
		AgentRunner: configuration.AgentRunnerConfig{
			ServiceURL: "http://agent-runner:8081", Provider: "claude-cli",
			Connections: map[string]configuration.ConnectionSlot{
				configuration.APIFormatAnthropicMessages: {BaseURL: "https://gateway.example", APIKey: "runner-key", Model: "model-a"},
			},
			Effort: "high",
		},
		Scheduler: configuration.SchedulerConfig{
			Enabled: true, Interval: "30s",
			CallbackBaseURL: "https://coordinator.example.com",
			DispatchLimit:   1, PollLimit: 5, ReconciliationLimit: 5, FinalizationLimit: 5, RecoveryLimit: 5, EffectLimit: 5,
		},
	}
}

func performAdminConfigurationRequest(t *testing.T, router http.Handler, method, path string, body any) *httptest.ResponseRecorder {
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
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}
