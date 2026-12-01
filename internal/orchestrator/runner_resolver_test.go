package orchestrator

import (
	"context"
	"errors"
	"testing"
	"time"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/runner"
)

// slotResolverStub 复刻 app 层闭包的契约：按最终 CLI 从槽位集合现解析连接，
// 解析失败原样上抛。orchestrator 测试不能反向依赖 configuration 包（它会
// 回导 orchestrator），故此处自带映射表；ErrCLIUnsupported 的真值断言在
// internal/app 的闭包测试完成。
var errResolverUnsupported = errors.New("no complete connection slot supports this cli")

func slotResolverStub(connections map[string]runner.ProviderConfig, revision int64) func(string) (runner.ProviderConfig, error) {
	return func(cli string) (runner.ProviderConfig, error) {
		connection, ok := connections[cli]
		if !ok {
			return runner.ProviderConfig{}, errResolverUnsupported
		}
		resolved := connection
		resolved.Name = cli
		resolved.Revision = int64(revision)
		return resolved, nil
	}
}

func resolverTestConnections() map[string]runner.ProviderConfig {
	return map[string]runner.ProviderConfig{
		"pi-cli":    {API: "openai-completions", BaseURL: "https://completions.example", APIKey: "completions-key", Model: "m-completions"},
		"codex-cli": {API: "openai-responses", BaseURL: "https://responses.example", APIKey: "responses-key", Model: "m-responses"},
	}
}

// TestDispatchResolvesOrgCLIConnection 组织覆盖 CLI 时派发按该 CLI 的槽位
// 现解析连接；无可用槽位的覆盖派发即失败，不落到 provider 层。
func TestDispatchResolvesOrgCLIConnection(t *testing.T) {
	fallback := runner.ProviderConfig{Name: "pi-cli", Revision: 9, Effort: "high"}
	resolver := slotResolverStub(resolverTestConnections(), 9)
	lookup := func(context.Context) RunnerSelection { return RunnerSelection{Provider: "codex-cli"} }

	providerConfig, timeout, err := resolveRunnerExecution(context.Background(), lookup, resolver, fallback, 30*time.Minute, &model.Run{})
	if err != nil {
		t.Fatalf("org codex-cli override must resolve: %v", err)
	}
	if timeout != 30*time.Minute {
		t.Fatalf("default timeout must stay: %s", timeout)
	}
	if providerConfig.Name != "codex-cli" || providerConfig.API != "openai-responses" || providerConfig.BaseURL != "https://responses.example" || providerConfig.Model != "m-responses" {
		t.Fatalf("org override must resolve the cli's own slot: %#v", providerConfig)
	}
	if providerConfig.Revision != 9 || providerConfig.APIKey != "responses-key" {
		t.Fatalf("resolved connection must carry revision and credentials: %#v", providerConfig)
	}

	// 组织覆盖的 CLI 没有可用槽位 → 派发解析即失败。
	lookup = func(context.Context) RunnerSelection { return RunnerSelection{Provider: "claude-cli"} }
	_, _, err = resolveRunnerExecution(context.Background(), lookup, resolver, fallback, 30*time.Minute, &model.Run{})
	if !errors.Is(err, errResolverUnsupported) {
		t.Fatalf("unsupported org cli must fail dispatch resolution: %v", err)
	}

	// 无覆盖（run 未钉、lookup 未注入）→ 系统默认 CLI 走自己的槽位。
	providerConfig, _, err = resolveRunnerExecution(context.Background(), nil, resolver, fallback, 30*time.Minute, &model.Run{})
	if err != nil {
		t.Fatalf("default cli must resolve: %v", err)
	}
	if providerConfig.Name != "pi-cli" || providerConfig.API != "openai-completions" || providerConfig.Model != "m-completions" {
		t.Fatalf("default cli connection wrong: %#v", providerConfig)
	}
}

// TestDispatchPinsEffortAndTimeout 组织段 effort/task_timeout 覆盖仍生效；
// run 行已钉住的字段优先于 lookup（恢复/重建回归保护）。
func TestDispatchPinsEffortAndTimeout(t *testing.T) {
	resolver := slotResolverStub(resolverTestConnections(), 9)
	lookup := func(context.Context) RunnerSelection {
		return RunnerSelection{Provider: "codex-cli", Effort: "low", TaskTimeout: 30 * time.Minute}
	}

	pinned := &model.Run{Provider: "codex-cli", Effort: "xhigh", TaskTimeoutSeconds: 4500}
	providerConfig, timeout, err := resolveRunnerExecution(context.Background(), lookup, resolver, runner.ProviderConfig{Name: "pi-cli"}, 30*time.Minute, pinned)
	if err != nil {
		t.Fatalf("pinned run must resolve: %v", err)
	}
	if providerConfig.Name != "codex-cli" || providerConfig.Effort != "xhigh" || timeout != 4500*time.Second {
		t.Fatalf("pinned values must win over lookup: %#v timeout=%s", providerConfig, timeout)
	}

	providerConfig, timeout, err = resolveRunnerExecution(context.Background(), lookup, resolver, runner.ProviderConfig{Name: "pi-cli"}, 30*time.Minute, &model.Run{})
	if err != nil {
		t.Fatalf("lookup-driven run must resolve: %v", err)
	}
	if providerConfig.Name != "codex-cli" || providerConfig.Effort != "low" || timeout != 30*time.Minute {
		t.Fatalf("org overrides must apply: %#v timeout=%s", providerConfig, timeout)
	}
}
