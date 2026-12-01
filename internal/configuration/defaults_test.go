package configuration

import (
	"testing"

	"sdlc-coordinator/internal/config"
)

func TestToEffectiveConfigConnections(t *testing.T) {
	runtimeConfig := validRuntimeConfig()
	runtimeConfig.AgentRunner.Provider = "pi-cli"
	runtimeConfig.AgentRunner.Connections = map[string]ConnectionSlot{
		APIFormatOpenAICompletions: {BaseURL: "https://completions.example/", APIKey: "completions-key", Model: "completions-model", CustomHeadersJSON: `{"X-Tenant":"example-tenant"}`},
		APIFormatOpenAIResponses:   {BaseURL: "https://responses.example", APIKey: "responses-key", Model: "responses-model"},
	}
	bootstrap := config.BootstrapConfig{HTTPAddr: ":9090", DatabaseDSN: "file:test.db"}

	effective, err := ToEffectiveConfig(bootstrap, runtimeConfig)
	if err != nil {
		t.Fatalf("convert effective config: %v", err)
	}

	if effective.AgentRunner.Provider != "pi-cli" {
		t.Fatalf("effective provider = %q, want pi-cli", effective.AgentRunner.Provider)
	}
	completions, ok := effective.AgentRunner.Connections[APIFormatOpenAICompletions]
	if !ok {
		t.Fatalf("completions connection missing: %#v", effective.AgentRunner.Connections)
	}
	if completions.BaseURL != "https://completions.example" {
		t.Fatalf("completions base url trailing slash not trimmed: %q", completions.BaseURL)
	}
	if completions.APIFormat != APIFormatOpenAICompletions || completions.APIKey != "completions-key" || completions.Model != "completions-model" {
		t.Fatalf("completions connection not converted: %#v", completions)
	}
	if completions.Headers["X-Tenant"] != "example-tenant" {
		t.Fatalf("custom headers json was not decoded: %#v", completions.Headers)
	}
	responses, ok := effective.AgentRunner.Connections[APIFormatOpenAIResponses]
	if !ok || responses.Model != "responses-model" {
		t.Fatalf("responses connection missing or wrong model: %#v", effective.AgentRunner.Connections)
	}

	brokenHeaders := validRuntimeConfig()
	brokenHeaders.AgentRunner.Connections = map[string]ConnectionSlot{
		APIFormatOpenAIResponses: {BaseURL: "https://responses.example", APIKey: "responses-key", Model: "m", CustomHeadersJSON: `{"X-Tenant":7}`},
	}
	if _, err := ToEffectiveConfig(bootstrap, brokenHeaders); err == nil {
		t.Fatal("malformed slot headers json must fail effective config assembly")
	}

	withoutSlots := validRuntimeConfig()
	withoutSlots.AgentRunner.Connections = nil
	if _, err := ToEffectiveConfig(bootstrap, withoutSlots); err == nil {
		t.Fatal("no complete slots must fail effective config assembly")
	}
}
