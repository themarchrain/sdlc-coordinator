package app

import (
	"errors"
	"testing"

	"sdlc-coordinator/internal/config"
	"sdlc-coordinator/internal/configuration"
)

// TestRunnerProviderResolverResolvesSlotConnections 派发闭包按最终 CLI 解析
// 槽位连接；无可用槽位时 ErrCLIUnsupported 原样上抛。
func TestRunnerProviderResolverResolvesSlotConnections(t *testing.T) {
	settings := config.AgentRunnerSettings{
		Provider:               "pi-cli",
		ProviderConfigRevision: 9,
		Connections: map[string]config.ConnectionSettings{
			configuration.APIFormatOpenAICompletions: {APIFormat: configuration.APIFormatOpenAICompletions, BaseURL: "https://completions.example", APIKey: "completions-key", Model: "m-completions"},
		},
	}
	resolver := runnerProviderResolver(settings)

	connection, err := resolver("pi-cli")
	if err != nil {
		t.Fatalf("pi-cli must resolve completions slot: %v", err)
	}
	if connection.Name != "pi-cli" || connection.Revision != 9 || connection.API != configuration.APIFormatOpenAICompletions {
		t.Fatalf("unexpected resolved connection: %#v", connection)
	}
	if connection.BaseURL != "https://completions.example" || connection.APIKey != "completions-key" || connection.Model != "m-completions" {
		t.Fatalf("slot connection fields must pass through: %#v", connection)
	}

	_, err = resolver("claude-cli")
	if !errors.Is(err, configuration.ErrCLIUnsupported) {
		t.Fatalf("claude-cli without anthropic slot must fail with ErrCLIUnsupported: %v", err)
	}
	_, err = resolver("codex-cli")
	if !errors.Is(err, configuration.ErrCLIUnsupported) {
		t.Fatalf("codex-cli without responses slot must fail with ErrCLIUnsupported: %v", err)
	}
}
