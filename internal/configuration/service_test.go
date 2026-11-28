package configuration

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type stubConsumerGuard struct {
	consumers []ConsumerDependency
	err       error
}

func (guard stubConsumerGuard) ListRunnerConsumers(context.Context) ([]ConsumerDependency, error) {
	return guard.consumers, guard.err
}

func newConsumerDependencyTestService(t *testing.T, guard ConsumerGuard) *Service {
	t.Helper()
	repository := newConfigurationRepositoryTestDB(t)
	initial := validRuntimeConfig()
	initial.AgentRunner.Provider = "pi-cli"
	initial.AgentRunner.Connections = map[string]ConnectionSlot{
		APIFormatOpenAICompletions: slotFixture(APIFormatOpenAICompletions, "m-completions"),
		APIFormatOpenAIResponses:   slotFixture(APIFormatOpenAIResponses, "m-responses"),
	}
	saved, err := repository.Save(context.Background(), StatusReady, SourceUI, initial)
	if err != nil {
		t.Fatalf("seed runtime configuration: %v", err)
	}
	service := NewService(repository, Resolution{Mode: ModeReady, Prefill: initial, Snapshot: saved})
	service.SetConsumerGuard(guard)
	return service
}

func TestUpdateBlocksConsumerDependencyLoss(t *testing.T) {
	service := newConsumerDependencyTestService(t, stubConsumerGuard{consumers: []ConsumerDependency{{TenantID: 2, Provider: "codex-cli"}}})

	withoutResponses := service.Get().Config
	delete(withoutResponses.AgentRunner.Connections, APIFormatOpenAIResponses)
	result, validationErrors, err := service.Update(context.Background(), UpdateRequest{Config: withoutResponses, ExpectedRevision: uint64Pointer(1)})
	if err != nil {
		t.Fatalf("consumer loss must be a field error, got %v", err)
	}
	if result != nil || !validationErrors.Has("agent_runner.connections") {
		t.Fatalf("deleting a slot a consumer depends on must be blocked: result=%#v validation=%#v", result, validationErrors)
	}
	if message := validationErrors["agent_runner.connections"]; !strings.Contains(message, "2") || !strings.Contains(message, "codex-cli") {
		t.Fatalf("validation message must list tenant id and cli: %q", message)
	}

	withInternalChange := service.Get().Config
	completions := withInternalChange.AgentRunner.Connections[APIFormatOpenAICompletions]
	completions.BaseURL = "https://completions-changed.example"
	withInternalChange.AgentRunner.Connections[APIFormatOpenAICompletions] = completions
	result, validationErrors, err = service.Update(context.Background(), UpdateRequest{Config: withInternalChange, ExpectedRevision: uint64Pointer(1)})
	if err != nil || len(validationErrors) != 0 {
		t.Fatalf("internal slot change must not be blocked: validation=%#v err=%v", validationErrors, err)
	}
	if result == nil || result.Revision != 2 {
		t.Fatalf("internal slot change must save: %#v", result)
	}
}

func TestUpdateAllowsSlotRemovalWithoutConsumers(t *testing.T) {
	service := newConsumerDependencyTestService(t, stubConsumerGuard{})

	withoutResponses := service.Get().Config
	delete(withoutResponses.AgentRunner.Connections, APIFormatOpenAIResponses)
	result, validationErrors, err := service.Update(context.Background(), UpdateRequest{Config: withoutResponses, ExpectedRevision: uint64Pointer(1)})
	if err != nil || len(validationErrors) != 0 {
		t.Fatalf("no consumers must allow slot removal: validation=%#v err=%v", validationErrors, err)
	}
	if result == nil || result.Revision != 2 {
		t.Fatalf("slot removal must save without consumers: %#v", result)
	}
}

func TestUpdateFailClosedOnConsumerGuardError(t *testing.T) {
	service := newConsumerDependencyTestService(t, stubConsumerGuard{err: errors.New("guard unavailable")})

	input := service.Get().Config
	input.Scheduler.Interval = "60s"
	result, validationErrors, err := service.Update(context.Background(), UpdateRequest{Config: input, ExpectedRevision: uint64Pointer(1)})
	if err == nil {
		t.Fatalf("consumer guard failure must fail closed, got result=%#v validation=%#v", result, validationErrors)
	}
	if result != nil || len(validationErrors) != 0 {
		t.Fatalf("guard failure is not a field error: result=%#v validation=%#v", result, validationErrors)
	}
	if status := service.Status(); status.Revision != 1 || status.Mode != ModeReady {
		t.Fatalf("failed save must not change service state: %#v", status)
	}
}

func TestUpdateRejectsWithoutRevisionBump(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)
	initial := twoSlotRuntimeConfig()
	saved, err := repository.Save(context.Background(), StatusReady, SourceUI, initial)
	if err != nil {
		t.Fatalf("seed runtime configuration: %v", err)
	}
	service := NewService(repository, Resolution{Mode: ModeReady, Prefill: initial, Snapshot: saved})
	service.SetActiveRunGuard(stubActiveRunGuard{runs: []ActiveRun{{
		RunID: "run-pi", Provider: "pi-cli", API: APIFormatOpenAICompletions,
	}}})

	changed := service.Get().Config
	completions := changed.AgentRunner.Connections[APIFormatOpenAICompletions]
	completions.BaseURL = "https://completions-changed.example"
	changed.AgentRunner.Connections[APIFormatOpenAICompletions] = completions
	result, validationErrors, err := service.Update(context.Background(), UpdateRequest{Config: changed, ExpectedRevision: uint64Pointer(1)})
	if err == nil {
		t.Fatalf("pinned slot edit must be rejected, got result=%#v validation=%#v", result, validationErrors)
	}
	var conflict *ActiveRunsConflictError
	if !errors.As(err, &conflict) || len(conflict.Runs) != 1 || conflict.Runs[0].RunID != "run-pi" {
		t.Fatalf("update must return structured active run conflict, got %v", err)
	}
	if result != nil || len(validationErrors) != 0 {
		t.Fatalf("conflict is not a field error: result=%#v validation=%#v", result, validationErrors)
	}
	latest, err := repository.Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if latest.Revision != 1 || latest.Config.AgentRunner.Connections[APIFormatOpenAICompletions].BaseURL != "https://openai-completions.example" {
		t.Fatalf("rejected save must not create a revision: %#v", latest)
	}
	var rows int64
	if err := repository.db.Model(&SnapshotRecord{}).Count(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Fatalf("rejected save must not append snapshot rows, got %d", rows)
	}
}

func TestMergeUpdatePerSlotSecrets(t *testing.T) {
	current := validRuntimeConfig()
	current.AgentRunner.Connections = map[string]ConnectionSlot{
		APIFormatOpenAICompletions: {BaseURL: "https://completions.example", APIKey: "completions-key", Model: "completions-model", CustomHeadersJSON: `{"X-C":"old"}`},
		APIFormatOpenAIResponses:   {BaseURL: "https://responses.example", APIKey: "responses-key", Model: "responses-model", CustomHeadersJSON: `{"X-R":"keep"}`},
	}
	request := UpdateRequest{
		Config: EditableRuntimeConfig{
			AgentRunner: EditableAgentRunnerConfig{
				ServiceURL: current.AgentRunner.ServiceURL,
				Provider:   current.AgentRunner.Provider,
				Connections: map[string]EditableConnectionSlot{
					APIFormatOpenAICompletions: {BaseURL: "https://completions.example", Model: "completions-model"},
					APIFormatOpenAIResponses:   {BaseURL: "https://responses.example", Model: "responses-model"},
				},
				Effort:      current.AgentRunner.Effort,
				TaskTimeout: current.AgentRunner.TaskTimeout,
			},
			Scheduler: current.Scheduler,
		},
		Secrets: SecretChanges{Connections: map[string]ConnectionSecretChanges{
			APIFormatOpenAICompletions: {APIKey: stringPointer("new-completions-key"), ClearCustomHeadersJSON: true},
		}},
	}

	merged := mergeUpdate(current, request)

	completions := merged.AgentRunner.Connections[APIFormatOpenAICompletions]
	if completions.APIKey != "new-completions-key" || completions.CustomHeadersJSON != "" {
		t.Fatalf("completions slot secrets were not updated: %#v", completions)
	}
	if completions.BaseURL != "https://completions.example" || completions.Model != "completions-model" {
		t.Fatalf("completions slot non-secret fields were not replaced: %#v", completions)
	}
	responses := merged.AgentRunner.Connections[APIFormatOpenAIResponses]
	if responses.APIKey != "responses-key" || responses.CustomHeadersJSON != `{"X-R":"keep"}` {
		t.Fatalf("responses slot secrets were not retained: %#v", responses)
	}
}

func TestMaskRuntimeConfigPerSlotStatus(t *testing.T) {
	cfg := validRuntimeConfig()
	cfg.AgentRunner.Connections = map[string]ConnectionSlot{
		APIFormatOpenAICompletions: {BaseURL: "https://completions.example", APIKey: "completions-key", Model: "completions-model", CustomHeadersJSON: `{"X-Tenant":"example-tenant"}`},
		APIFormatOpenAIResponses:   {BaseURL: "https://responses.example", Model: "responses-model"},
	}

	view := MaskRuntimeConfig(cfg)

	encoded, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"completions-key", "example-tenant"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("masked view leaked secret %q: %s", secret, encoded)
		}
	}
	completions, ok := view.Secrets.Connections[APIFormatOpenAICompletions]
	if !ok || !completions.APIKeyConfigured || !completions.CustomHeadersConfigured {
		t.Fatalf("configured slot status missing: %#v", view.Secrets.Connections)
	}
	responses, ok := view.Secrets.Connections[APIFormatOpenAIResponses]
	if !ok || responses.APIKeyConfigured || responses.CustomHeadersConfigured {
		t.Fatalf("unconfigured slot must appear with all-false status: %#v", view.Secrets.Connections)
	}
	if view.Config.AgentRunner.Connections[APIFormatOpenAICompletions].Model != "completions-model" {
		t.Fatalf("non-secret slot values missing from editable view: %#v", view.Config.AgentRunner.Connections)
	}
}

func TestServiceUpdateRetainsReplacesAndExplicitlyClearsSecrets(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)
	initial := validRuntimeConfig()
	saved, err := repository.Save(context.Background(), StatusReady, SourceUI, initial)
	if err != nil {
		t.Fatalf("seed runtime configuration: %v", err)
	}
	service := NewService(repository, Resolution{Mode: ModeReady, Prefill: initial, Snapshot: saved})
	input := EditableFromRuntime(initial)
	updatedSlot := input.AgentRunner.Connections[APIFormatOpenAIResponses]
	updatedSlot.Model = "updated-model"
	input.AgentRunner.Connections[APIFormatOpenAIResponses] = updatedSlot

	result, validationErrors, err := service.Update(context.Background(), UpdateRequest{
		Config: input, ExpectedRevision: uint64Pointer(1),
		Secrets: SecretChanges{Connections: map[string]ConnectionSecretChanges{
			APIFormatOpenAIResponses: {APIKey: stringPointer("new-runner-key"), ClearCustomHeadersJSON: true},
		}},
	})
	if err != nil || len(validationErrors) != 0 {
		t.Fatalf("update runtime configuration: result=%#v validation=%#v error=%v", result, validationErrors, err)
	}

	latest, err := repository.Latest(context.Background())
	if err != nil {
		t.Fatalf("load latest snapshot: %v", err)
	}
	slot := latest.Config.AgentRunner.Connections[APIFormatOpenAIResponses]
	if slot.APIKey != "new-runner-key" || slot.CustomHeadersJSON != "" {
		t.Fatalf("agent runner slot secret changes were not applied: %#v", slot)
	}
	if slot.Model != "updated-model" || latest.Status != StatusRestartRequired {
		t.Fatalf("unexpected latest configuration: %#v", latest)
	}
	if result.Mode != ModeRestartRequired || result.Revision != latest.Revision || result.Configuration.Revision != latest.Revision {
		t.Fatalf("unexpected update result: %#v", result)
	}
}

func TestServiceUpdateKeepsCallbackWhenSubmissionOmitsIt(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)
	initial := validRuntimeConfig()
	saved, err := repository.Save(context.Background(), StatusReady, SourceUI, initial)
	if err != nil {
		t.Fatalf("seed runtime configuration: %v", err)
	}
	service := NewService(repository, Resolution{Mode: ModeReady, Prefill: initial, Snapshot: saved})
	input := EditableFromRuntime(initial)
	input.Scheduler.CallbackBaseURL = ""

	result, validationErrors, err := service.Update(context.Background(), UpdateRequest{Config: input, ExpectedRevision: uint64Pointer(1)})
	if err != nil || len(validationErrors) != 0 {
		t.Fatalf("update runtime configuration: result=%#v validation=%#v error=%v", result, validationErrors, err)
	}
	if result.Configuration.Config.Scheduler.CallbackBaseURL != "https://coordinator.example.com" {
		t.Fatalf("omitted scheduler fields were not retained: %#v", result.Configuration.Config.Scheduler)
	}
}

func TestServiceUpdateDoesNotPersistWorkspacePaths(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)
	initial := validRuntimeConfig()
	saved, err := repository.Save(context.Background(), StatusReady, SourceUI, initial)
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(repository, Resolution{Mode: ModeReady, Prefill: initial, Snapshot: saved})
	request := UpdateRequest{Config: EditableFromRuntime(initial), ExpectedRevision: uint64Pointer(1)}
	updatedSlot := request.Config.AgentRunner.Connections[APIFormatOpenAIResponses]
	updatedSlot.Model = "updated-model"
	request.Config.AgentRunner.Connections[APIFormatOpenAIResponses] = updatedSlot
	result, validationErrors, err := service.Update(context.Background(), request)
	if err != nil || len(validationErrors) != 0 {
		t.Fatalf("update configuration: validation=%v error=%v", validationErrors, err)
	}
	latest, err := repository.Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var record SnapshotRecord
	if err := repository.db.Where("revision = ?", result.Revision).First(&record).Error; err != nil {
		t.Fatal(err)
	}
	if strings.Contains(record.PayloadJSON, "workspace_root") {
		t.Fatalf("deployment-only workspace paths persisted in runtime snapshot: %s", record.PayloadJSON)
	}
	raw, err := json.Marshal(result.Configuration)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "workspace_root") {
		t.Fatalf("configuration response exposes deployment-only workspace paths: %s", raw)
	}
	if latest.Config.AgentRunner.Connections[APIFormatOpenAIResponses].Model != "updated-model" || result.Revision != 2 {
		t.Fatal("configuration update was not persisted")
	}
}

func TestServiceUpdateDropsLegacyTranslatorFields(t *testing.T) {
	service := newReadyConfigurationService(t)
	input := service.Get().Config

	result, validationErrors, err := service.Update(context.Background(), UpdateRequest{Config: input, ExpectedRevision: uint64Pointer(1)})
	if err != nil || len(validationErrors) != 0 {
		t.Fatalf("update without translator settings: result=%#v validation=%#v error=%v", result, validationErrors, err)
	}
	raw, err := json.Marshal(result.Configuration.Config)
	if err != nil {
		t.Fatalf("marshal persisted config: %v", err)
	}
	if strings.Contains(string(raw), "translator_url") || strings.Contains(string(raw), "normalize_to_chat") {
		t.Fatalf("legacy translator fields were persisted: %s", raw)
	}
}

func TestServiceViewNeverContainsSecretValues(t *testing.T) {
	service := newReadyConfigurationService(t)

	view := service.Get()

	if !view.Secrets.Connections[APIFormatOpenAIResponses].APIKeyConfigured || !view.Secrets.Connections[APIFormatOpenAIResponses].CustomHeadersConfigured {
		t.Fatalf("configured flags are incomplete: %#v", view.Secrets)
	}
	if view.Config.AgentRunner.ServiceURL == "" || view.Config.AgentRunner.Connections[APIFormatOpenAIResponses].Model == "" {
		t.Fatalf("non-secret agent runner values missing: %#v", view.Config.AgentRunner)
	}
}

func TestServiceRejectsInvalidUpdateWithoutCreatingRevision(t *testing.T) {
	service := newReadyConfigurationService(t)
	input := service.Get().Config
	input.Scheduler.CallbackBaseURL = "not-a-url"

	result, validationErrors, err := service.Update(context.Background(), UpdateRequest{Config: input, ExpectedRevision: uint64Pointer(1)})

	if err != nil {
		t.Fatalf("invalid request should return field errors, got %v", err)
	}
	if result != nil || !validationErrors.Has("scheduler.callback_base_url") {
		t.Fatalf("unexpected invalid update result=%#v validation=%#v", result, validationErrors)
	}
	status := service.Status()
	if status.Revision != 1 || status.Mode != ModeReady {
		t.Fatalf("invalid update changed service state: %#v", status)
	}
}

func TestServiceValidationDoesNotPersistConfiguration(t *testing.T) {
	service := newReadyConfigurationService(t)
	input := service.Get().Config
	input.Scheduler.Interval = "60s"

	validationErrors := service.Validate(UpdateRequest{Config: input})

	if len(validationErrors) != 0 {
		t.Fatalf("expected valid configuration, got %#v", validationErrors)
	}
	if status := service.Status(); status.Revision != 1 || status.Mode != ModeReady {
		t.Fatalf("validation persisted changes: %#v", status)
	}
}

func newReadyConfigurationService(t *testing.T) *Service {
	t.Helper()
	repository := newConfigurationRepositoryTestDB(t)
	runtimeConfig := validRuntimeConfig()
	snapshot, err := repository.Save(context.Background(), StatusReady, SourceUI, runtimeConfig)
	if err != nil {
		t.Fatalf("seed runtime configuration: %v", err)
	}
	return NewService(repository, Resolution{Mode: ModeReady, Prefill: runtimeConfig, Snapshot: snapshot})
}

func stringPointer(value string) *string {
	return &value
}

func uint64Pointer(value uint64) *uint64 {
	return &value
}
