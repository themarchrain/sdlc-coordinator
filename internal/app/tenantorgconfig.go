package app

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"sdlc-coordinator/internal/adapters/im"
	"sdlc-coordinator/internal/config"
	"sdlc-coordinator/internal/configuration"
	effectexec "sdlc-coordinator/internal/effects"
	"sdlc-coordinator/internal/events"
	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/orchestrator"
	"sdlc-coordinator/internal/orgconfig"
	"sdlc-coordinator/internal/runner"
	"sdlc-coordinator/internal/store/repository"

	handlers "sdlc-coordinator/internal/http/handlers"

	"go.uber.org/zap"
)

// runnerProviderResolver 按最终 CLI 从生效配置的接入槽位现解析派发连接：
// ErrCLIUnsupported 原样上抛，派发以明确错误失败，不落到 provider 层。
// Headers 复制后返回，避免派发链路共享 map 引用。
func runnerProviderResolver(settings config.AgentRunnerSettings) func(string) (runner.ProviderConfig, error) {
	return func(cli string) (runner.ProviderConfig, error) {
		return resolveRunnerProvider(settings, cli, "")
	}
}

func runnerIntentProviderResolver(settings config.AgentRunnerSettings) func(runner.ProviderConfig) (runner.ProviderConfig, error) {
	return func(snapshot runner.ProviderConfig) (runner.ProviderConfig, error) {
		if snapshot.Name == "pi-cli" && snapshot.API == "" {
			return runner.ProviderConfig{}, configuration.ErrCLIUnsupported
		}
		return resolveRunnerProvider(settings, snapshot.Name, snapshot.API)
	}
}

func resolveRunnerProvider(settings config.AgentRunnerSettings, cli, pinnedAPI string) (runner.ProviderConfig, error) {
	slotViews := make(map[string]configuration.ConnectionSlot, len(settings.Connections))
	for format, connection := range settings.Connections {
		if pinnedAPI == "" || format == pinnedAPI {
			slotViews[format] = configuration.ConnectionSlot{BaseURL: connection.BaseURL, APIKey: connection.APIKey, Model: connection.Model}
		}
	}
	_, format, err := configuration.ResolveCLIConnection(cli, slotViews)
	if err != nil {
		return runner.ProviderConfig{}, err
	}
	connection := settings.Connections[format]
	headers := make(map[string]string, len(connection.Headers))
	for name, value := range connection.Headers {
		headers[name] = value
	}
	return runner.ProviderConfig{
		Name: cli, Revision: int64(settings.ProviderConfigRevision), API: format,
		BaseURL: connection.BaseURL, APIKey: connection.APIKey,
		Headers: headers, Model: connection.Model,
	}, nil
}

// runnerConsumerGuard 收集所有活跃租户的执行 CLI 依赖，供系统配置保存时的
// 消费者校验消费。租户枚举失败或任一租户的组织配置读取失败即整体失败
// （fail closed，不静默跳过可能失去依赖的消费者）。
type runnerConsumerGuard struct {
	pool *enginePool
}

func (guard runnerConsumerGuard) ListRunnerConsumers(ctx context.Context) ([]configuration.ConsumerDependency, error) {
	engines, err := guard.pool.allStrict(ctx)
	if err != nil {
		return nil, fmt.Errorf("enumerate tenant engines for consumer check: %w", err)
	}
	consumers := []configuration.ConsumerDependency{}
	for _, engine := range engines {
		config, err := engine.orgConfig.Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("load tenant %d org config for consumer check: %w", engine.tenantID, err)
		}
		defaultProvider := strings.TrimSpace(config.Runner.Provider)
		consumers = append(consumers, configuration.ConsumerDependency{
			TenantID: engine.tenantID,
			Provider: defaultProvider,
		})
		seen := map[string]struct{}{defaultProvider: {}}
		for _, roleProvider := range []string{
			config.Runner.RoleProviders.Developer,
			config.Runner.RoleProviders.Reviewer,
			config.Runner.RoleProviders.Tester,
		} {
			provider := strings.TrimSpace(roleProvider)
			if provider == "" {
				continue
			}
			if _, ok := seen[provider]; ok {
				continue
			}
			seen[provider] = struct{}{}
			consumers = append(consumers, configuration.ConsumerDependency{
				TenantID: engine.tenantID,
				Provider: provider,
			})
		}
	}
	return consumers, nil
}

// runnerActiveRunGuard 收集所有活跃租户库的在途执行（含 dispatching 意图行），
// 供系统配置保存的在途拦截消费。create_spec_json 缺失或解析失败的行置
// SpecUnparseable，由拦截侧按 fail closed 处理；header 值已脱敏，只取名集合。
// 租户枚举失败同样整体失败，不把失败当成"没有在途执行"。
type runnerActiveRunGuard struct {
	pool *enginePool
}

func (guard runnerActiveRunGuard) ActiveRuns(ctx context.Context) ([]configuration.ActiveRun, error) {
	engines, err := guard.pool.allStrict(ctx)
	if err != nil {
		return nil, fmt.Errorf("enumerate tenant engines for active run check: %w", err)
	}
	runs := []configuration.ActiveRun{}
	for _, engine := range engines {
		executions, err := repository.NewAgentExecutionRepository(engine.db).ListActiveRuns(ctx, 0)
		if err != nil {
			return nil, fmt.Errorf("list tenant %d active runs: %w", engine.tenantID, err)
		}
		for _, execution := range executions {
			run := configuration.ActiveRun{RunID: execution.RunID, Provider: execution.Provider}
			var spec runner.CreateExecutionRequest
			if err := json.Unmarshal([]byte(execution.CreateSpecJSON), &spec); err != nil {
				run.SpecUnparseable = true
			} else {
				run.API = spec.Provider.API
				run.BaseURL = spec.Provider.BaseURL
				for name := range spec.Provider.Headers {
					run.HeaderNames = append(run.HeaderNames, name)
				}
				sort.Strings(run.HeaderNames)
			}
			runs = append(runs, run)
		}
	}
	return runs, nil
}

// tenantIMSettings 把组织段 IM 配置换算为 IM 后端构造入参。
func tenantIMSettings(config orgconfig.Config) im.Settings {
	return im.Settings{
		Provider: strings.ToLower(strings.TrimSpace(config.IM.Provider)),
		Telegram: im.TelegramSettings{
			BotToken:      config.IM.Telegram.BotToken,
			APIBase:       config.IM.Telegram.APIBase,
			DefaultChatID: config.IM.Telegram.DefaultChatID,
			Mentions:      config.IM.Telegram.MentionMap,
		},
		Feishu: im.FeishuSettings{
			WebhookURL: config.IM.Feishu.WebhookURL,
			Secret:     config.IM.Feishu.Secret,
			Mentions:   config.IM.Feishu.MentionMap,
		},
	}
}

// tenantEffectExecutor 把 IM 发送按组织段配置动态化：每次执行前经
// Provider 读当前配置（revision 缓存）；未配置渠道时申报未启用，效果留
// 在队列等待配置后重放（与全局无执行器语义一致）。后端构造轻量，按需
// 重建不做缓存。
type tenantEffectExecutor struct {
	provider *orgconfig.Provider
	logger   *zap.Logger
	tenantID uint
}

func newTenantEffectExecutor(provider *orgconfig.Provider, logger *zap.Logger, tenantID uint) *tenantEffectExecutor {
	return &tenantEffectExecutor{provider: provider, logger: logger, tenantID: tenantID}
}

func (e *tenantEffectExecutor) EffectExecutionEnabled(ctx context.Context) bool {
	_, enabled := e.current(ctx)
	return enabled
}

func (e *tenantEffectExecutor) ExecuteEffect(ctx context.Context, effect *model.Effect) (string, error) {
	executor, enabled := e.current(ctx)
	if !enabled {
		return "", fmt.Errorf("im channel not configured: %w", orchestrator.ErrEffectExecutorDisabled)
	}
	return executor.ExecuteEffect(ctx, effect)
}

func (e *tenantEffectExecutor) current(ctx context.Context) (*effectexec.Executor, bool) {
	config, err := e.provider.Get(ctx)
	if err != nil && e.logger != nil {
		e.logger.Warn("load tenant runtime config for IM failed", zap.Uint("tenant_id", e.tenantID), zap.Error(err))
	}
	backend := im.NewBackend(tenantIMSettings(config))
	if backend == nil {
		return nil, false
	}
	return effectexec.NewExecutor(backend), true
}

// tenantReviewerMentionsProvider 产出提醒人名单的动态来源（审查收尾现取）。
func tenantReviewerMentionsProvider(provider *orgconfig.Provider, logger *zap.Logger, tenantID uint) func(context.Context) []string {
	return func(ctx context.Context) []string {
		config, err := provider.Get(ctx)
		if err != nil && logger != nil {
			logger.Warn("load tenant runtime config for reviewer mentions failed", zap.Uint("tenant_id", tenantID), zap.Error(err))
		}
		return config.IM.ReviewerMentions
	}
}

// tenantRunnerProviderLookup 产出执行选择（CLI/推理强度/单任务超时）的
// 动态来源（审查/开发派发预检时现取）：未配置的字段返回零值（调用方回落
// 系统默认值）。超时坏值（保存链已按 1 分钟到 4 小时校验，只可能是历史
// 脏数据）记日志并按未配置处理。
func tenantRunnerProviderLookup(provider *orgconfig.Provider, logger *zap.Logger, tenantID uint) func(context.Context) orchestrator.RunnerSelection {
	return tenantRunnerProviderLookupForRole(provider, logger, tenantID, "")
}

// tenantRunnerProviderLookupForRole 产出指定 Agent 角色执行选择的动态来源
// （派发时现取）：推理强度优先取角色专用值，空串回落组织级通用值；其余
// 字段与通用执行选择一致。
func tenantRunnerProviderLookupForRole(provider *orgconfig.Provider, logger *zap.Logger, tenantID uint, role string) func(context.Context) orchestrator.RunnerSelection {
	return func(ctx context.Context) orchestrator.RunnerSelection {
		config, err := provider.Get(ctx)
		if err != nil && logger != nil {
			logger.Warn("load tenant runtime config for runner selection failed", zap.Uint("tenant_id", tenantID), zap.Error(err))
		}
		selection := orchestrator.RunnerSelection{
			Provider: config.Runner.ProviderForRole(role),
			Effort:   config.Runner.EffortForRole(role),
		}
		if raw := strings.TrimSpace(config.Runner.TaskTimeoutForRole(role)); raw != "" {
			if value, parseErr := time.ParseDuration(raw); parseErr == nil {
				selection.TaskTimeout = value
			} else if logger != nil {
				logger.Warn("tenant runner task timeout unparsable, falling back to system default", zap.Uint("tenant_id", tenantID), zap.String("raw", raw))
			}
		}
		return selection
	}
}

// tenantReworkAllowlistLookup 产出接续开发白名单的动态来源（处理器在每次
// GitLab webhook 投递时以请求 ctx 现取，组织段配置保存即生效）。
func tenantReworkAllowlistLookup(provider *orgconfig.Provider, logger *zap.Logger, tenantID uint) func(context.Context) []int {
	return func(ctx context.Context) []int {
		config, err := provider.Get(ctx)
		if err != nil && logger != nil {
			logger.Warn("load tenant runtime config for allowlist failed", zap.Uint("tenant_id", tenantID), zap.Error(err))
		}
		return config.ReworkAllowedIDs()
	}
}

// tenantWebhookView 为一次 webhook 请求组装处理器与 Gitea/GitHub
// normalizer；normalizer 按当前组织段配置现建，白名单保存即生效。
// GitLab 侧由处理器自身按构造期 lookup 选项现建，不在本视图内。
// 配置读失败时:已有已知快照则降级用旧值;冷启动首读失败没有降级
// 来源,返回 error 由 handler 拒收(503)让平台重试,避免把空白名单
// 当作配置处理业务事件。
func (e *tenantEngine) tenantWebhookView(ctx context.Context) (*handlers.WebhookEngineView, error) {
	config, err := e.orgConfig.Get(ctx)
	if err != nil {
		if !e.orgConfig.HasSnapshot() {
			return nil, fmt.Errorf("tenant runtime config unavailable: %w", err)
		}
		if e.logger != nil {
			e.logger.Warn("load tenant runtime config for webhook failed, using last known", zap.Uint("tenant_id", e.tenantID), zap.Error(err))
		}
	}
	ids := config.ReworkAllowedIDs()
	return &handlers.WebhookEngineView{
		Processor:        e.processor,
		GiteaNormalizer:  events.NewGiteaNormalizer(events.WithGiteaReworkAllowedUserIDs(ids)),
		GitHubNormalizer: events.NewGitHubNormalizer(events.WithGitHubReworkAllowedUserIDs(ids)),
	}, nil
}

// tenantAutoMergeEnabledLookup 产出自动合并门禁的组织级开关来源(评估时
// 现取,保存即生效);配置读失败按关闭处理——握有合并写权限的能力,在
// 无法确认授权状态时一律不动(fail-closed)。
func tenantAutoMergeEnabledLookup(provider *orgconfig.Provider, logger *zap.Logger, tenantID uint) func(context.Context) bool {
	return func(ctx context.Context) bool {
		config, err := provider.Get(ctx)
		if err != nil {
			if logger != nil {
				logger.Warn("load tenant runtime config for auto merge failed", zap.Uint("tenant_id", tenantID), zap.Error(err))
			}
			return false
		}
		return config.CodeHost.AutoMergeEnabled
	}
}
