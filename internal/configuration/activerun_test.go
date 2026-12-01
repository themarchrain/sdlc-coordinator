package configuration

import (
	"context"
	"errors"
	"testing"
)

func twoSlotRuntimeConfig() RuntimeConfig {
	cfg := validRuntimeConfig()
	cfg.AgentRunner.Provider = "pi-cli"
	cfg.AgentRunner.Connections = map[string]ConnectionSlot{
		APIFormatOpenAICompletions: slotFixture(APIFormatOpenAICompletions, "m-completions"),
		APIFormatOpenAIResponses:   slotFixture(APIFormatOpenAIResponses, "m-responses"),
	}
	return cfg
}

// cloneRuntimeConfig copies the connections map: a RuntimeConfig value copy
// shares the underlying map, so change-set evaluation needs an independent
// copy to produce a real diff against the baseline.
func cloneRuntimeConfig(cfg RuntimeConfig) RuntimeConfig {
	connections := make(map[string]ConnectionSlot, len(cfg.AgentRunner.Connections))
	for key, slot := range cfg.AgentRunner.Connections {
		connections[key] = slot
	}
	cfg.AgentRunner.Connections = connections
	return cfg
}

func TestEvaluateSlotChanges(t *testing.T) {
	current := twoSlotRuntimeConfig()

	changedBaseURL := cloneRuntimeConfig(current)
	completions := changedBaseURL.AgentRunner.Connections[APIFormatOpenAICompletions]
	completions.BaseURL = "https://completions-changed.example"
	changedBaseURL.AgentRunner.Connections[APIFormatOpenAICompletions] = completions
	changed := evaluateSlotChanges(current, changedBaseURL, SecretChanges{})
	if !changed[APIFormatOpenAICompletions] || changed[APIFormatOpenAIResponses] {
		t.Fatalf("base_url change must hit only its slot: %#v", changed)
	}

	renamedHeaders := cloneRuntimeConfig(current)
	completions = renamedHeaders.AgentRunner.Connections[APIFormatOpenAICompletions]
	completions.CustomHeadersJSON = `{"X-Other":"example-tenant"}`
	renamedHeaders.AgentRunner.Connections[APIFormatOpenAICompletions] = completions
	changed = evaluateSlotChanges(current, renamedHeaders, SecretChanges{})
	if !changed[APIFormatOpenAICompletions] {
		t.Fatalf("header name-set change must hit the slot: %#v", changed)
	}

	nonConnectionChange := cloneRuntimeConfig(current)
	nonConnectionChange.AgentRunner.Effort = "low"
	nonConnectionChange.AgentRunner.TaskTimeout = "60m"
	nonConnectionChange.AgentRunner.Provider = "codex-cli"
	changed = evaluateSlotChanges(current, nonConnectionChange, SecretChanges{})
	if len(changed) != 0 {
		t.Fatalf("effort/task_timeout/provider changes must not hit slots: %#v", changed)
	}

	serviceURLChange := cloneRuntimeConfig(current)
	serviceURLChange.AgentRunner.ServiceURL = "http://agent-runner-2:8081"
	changed = evaluateSlotChanges(current, serviceURLChange, SecretChanges{})
	for _, format := range []string{APIFormatAnthropicMessages, APIFormatOpenAICompletions, APIFormatOpenAIResponses} {
		if !changed[format] {
			t.Fatalf("service_url change must mark every protocol as hit: %#v", changed)
		}
	}

	secretSet := evaluateSlotChanges(current, current, SecretChanges{Connections: map[string]ConnectionSecretChanges{
		APIFormatOpenAICompletions: {APIKey: stringPointer("new-key")},
	}})
	if !secretSet[APIFormatOpenAICompletions] || secretSet[APIFormatOpenAIResponses] {
		t.Fatalf("explicit api_key set must hit its slot: %#v", secretSet)
	}

	secretClear := evaluateSlotChanges(current, current, SecretChanges{Connections: map[string]ConnectionSecretChanges{
		APIFormatOpenAIResponses: {ClearAPIKey: true},
	}})
	if secretSet[APIFormatOpenAIResponses] || !secretClear[APIFormatOpenAIResponses] {
		t.Fatalf("explicit api_key clear must hit its slot: %#v", secretClear)
	}
}

type stubActiveRunGuard struct {
	runs []ActiveRun
	err  error
}

func (guard stubActiveRunGuard) ActiveRuns(context.Context) ([]ActiveRun, error) {
	return guard.runs, guard.err
}

func TestActiveRunHitMatrix(t *testing.T) {
	current := twoSlotRuntimeConfig()

	// 在途 pi(API=completions) × 改 completions → conflict 含 runID/provider/API
	changed := cloneRuntimeConfig(current)
	completions := changed.AgentRunner.Connections[APIFormatOpenAICompletions]
	completions.BaseURL = "https://completions-changed.example"
	changed.AgentRunner.Connections[APIFormatOpenAICompletions] = completions
	guard := stubActiveRunGuard{runs: []ActiveRun{{RunID: "run-pi", Provider: "pi-cli", API: APIFormatOpenAICompletions}}}
	service := newConsumerDependencyTestService(t, stubConsumerGuard{})
	service.SetActiveRunGuard(guard)
	err := service.checkActiveRuns(context.Background(), current, changed, UpdateRequest{})
	conflict, ok := err.(*ActiveRunsConflictError)
	if !ok {
		t.Fatalf("pinned completions slot edit must conflict, got %v", err)
	}
	if len(conflict.Runs) != 1 || conflict.Runs[0].RunID != "run-pi" || conflict.Runs[0].Provider != "pi-cli" || conflict.Runs[0].API != APIFormatOpenAICompletions {
		t.Fatalf("conflict details missing: %#v", conflict.Runs)
	}

	// 同在途 × 删 responses → 不冲突
	withoutResponses := cloneRuntimeConfig(current)
	delete(withoutResponses.AgentRunner.Connections, APIFormatOpenAIResponses)
	if err := service.checkActiveRuns(context.Background(), current, withoutResponses, UpdateRequest{}); err != nil {
		t.Fatalf("editing another protocol must not conflict: %v", err)
	}

	// 在途 codex × 删 responses → conflict
	codexGuard := stubActiveRunGuard{runs: []ActiveRun{{RunID: "run-codex", Provider: "codex-cli"}}}
	codexService := newConsumerDependencyTestService(t, stubConsumerGuard{})
	codexService.SetActiveRunGuard(codexGuard)
	if err := codexService.checkActiveRuns(context.Background(), current, withoutResponses, UpdateRequest{}); err == nil {
		t.Fatal("deleting the responses slot under an active codex run must conflict")
	}

	// SpecUnparseable=true × 只改 effort → conflict（fail closed）
	effortOnly := cloneRuntimeConfig(current)
	effortOnly.AgentRunner.Effort = "low"
	unparseableGuard := stubActiveRunGuard{runs: []ActiveRun{{RunID: "run-unknown", Provider: "pi-cli", SpecUnparseable: true}}}
	unparseableService := newConsumerDependencyTestService(t, stubConsumerGuard{})
	unparseableService.SetActiveRunGuard(unparseableGuard)
	if err := unparseableService.checkActiveRuns(context.Background(), current, effortOnly, UpdateRequest{}); err == nil {
		t.Fatal("unparseable dispatch spec must fail closed on any save")
	}

	// guard 查询失败 → 内部错误（不落库）
	failingService := newConsumerDependencyTestService(t, stubConsumerGuard{})
	failingService.SetActiveRunGuard(stubActiveRunGuard{err: errors.New("guard down")})
	if err := failingService.checkActiveRuns(context.Background(), current, changed, UpdateRequest{}); err == nil {
		t.Fatal("active run guard failure must fail closed")
	}
}
