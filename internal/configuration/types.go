package configuration

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"sdlc-coordinator/internal/i18n"
)

type Mode string

const (
	ModeSetupPending       Mode = "setup_pending"
	ModeReady              Mode = "ready"
	ModeRestartRequired    Mode = "restart_required"
	ModeConfigurationError Mode = "configuration_error"
)

type SnapshotStatus string

const (
	StatusReady           SnapshotStatus = "ready"
	StatusRestartRequired SnapshotStatus = "restart_required"
)

type SnapshotSource string

const (
	SourceUI        SnapshotSource = "ui"
	SourceEnvImport SnapshotSource = "env_import"
	// SourceRestore 标记从历史 revision 恢复产生的新快照：恢复产生的
	// revision 与手工保存不可区分地参与后续历史，仅来源字段可追溯。
	SourceRestore SnapshotSource = "restore"
)

type RuntimeConfig struct {
	AgentRunner AgentRunnerConfig `json:"agent_runner"`
	Scheduler   SchedulerConfig   `json:"scheduler"`
}

const (
	APIFormatAnthropicMessages = "anthropic-messages"
	APIFormatOpenAICompletions = "openai-completions"
	APIFormatOpenAIResponses   = "openai-responses"
)

type ConnectionSlot struct {
	BaseURL           string `json:"base_url"`
	APIKey            string `json:"api_key"`
	Model             string `json:"model"`
	CustomHeadersJSON string `json:"custom_headers_json,omitempty"`
}

type AgentRunnerConfig struct {
	ServiceURL  string                    `json:"service_url"`
	Provider    string                    `json:"provider"`
	Connections map[string]ConnectionSlot `json:"connections"`
	Effort      string                    `json:"effort"`
	TaskTimeout string                    `json:"task_timeout"`
}

type CodeHostConfig struct {
	Provider             string   `json:"provider"`
	BaseURL              string   `json:"base_url"`
	ReworkAllowedUserIDs []string `json:"rework_allowed_user_ids"`
	// AutoMergeEnabled 是自动合并门禁的组织级开关:握有合并写权限的能力
	// 必须显式开启,缺省零值=关闭(观察期取证不受开关影响)。
	AutoMergeEnabled bool `json:"auto_merge_enabled"`
}

// UnmarshalJSON 兼容历史快照:rework_allowed_user_ids 曾以数字数组落库,
// 现统一为字符串数组(跨平台数值域),解码时两种形态都接受。
func (c *CodeHostConfig) UnmarshalJSON(raw []byte) error {
	type codeHostConfigAlias CodeHostConfig
	var flexible struct {
		codeHostConfigAlias
		ReworkAllowedUserIDs json.RawMessage `json:"rework_allowed_user_ids"`
	}
	if err := json.Unmarshal(raw, &flexible); err != nil {
		return err
	}
	*c = CodeHostConfig(flexible.codeHostConfigAlias)

	rawIDs := strings.TrimSpace(string(flexible.ReworkAllowedUserIDs))
	if rawIDs == "" || rawIDs == "null" {
		return nil
	}
	var ids []string
	if err := json.Unmarshal(flexible.ReworkAllowedUserIDs, &ids); err == nil {
		c.ReworkAllowedUserIDs = ids
		return nil
	}
	var numericIDs []int
	if err := json.Unmarshal(flexible.ReworkAllowedUserIDs, &numericIDs); err != nil {
		return fmt.Errorf("decode codehost.rework_allowed_user_ids: %w", err)
	}
	ids = make([]string, 0, len(numericIDs))
	for _, id := range numericIDs {
		ids = append(ids, strconv.Itoa(id))
	}
	c.ReworkAllowedUserIDs = ids
	return nil
}

type IMConfig struct {
	Provider         string           `json:"provider"`
	Telegram         IMTelegramConfig `json:"telegram"`
	Feishu           IMFeishuConfig   `json:"feishu"`
	ReviewerMentions []string         `json:"reviewer_mentions"`
}

type IMTelegramConfig struct {
	BotToken      string            `json:"bot_token"`
	APIBase       string            `json:"api_base,omitempty"`
	DefaultChatID string            `json:"default_chat_id,omitempty"`
	MentionMap    map[string]string `json:"mention_map,omitempty"`
}

type IMFeishuConfig struct {
	WebhookURL string            `json:"webhook_url,omitempty"`
	Secret     string            `json:"secret,omitempty"`
	MentionMap map[string]string `json:"mention_map,omitempty"`
}

type SchedulerConfig struct {
	Enabled             bool   `json:"enabled"`
	Interval            string `json:"interval"`
	CallbackBaseURL     string `json:"callback_base_url"`
	DispatchLimit       int    `json:"dispatch_limit"`
	PollLimit           int    `json:"poll_limit"`
	ReconciliationLimit int    `json:"reconciliation_limit"`
	FinalizationLimit   int    `json:"finalization_limit"`
	RecoveryLimit       int    `json:"recovery_limit"`
	EffectLimit         int    `json:"effect_limit"`
}

type ValidationErrors map[string]string

func (e ValidationErrors) Has(field string) bool {
	_, exists := e[field]
	return exists
}

func (e ValidationErrors) Error() string {
	if len(e) == 0 {
		return ""
	}
	return fmt.Sprintf("runtime configuration has %d validation error(s): %s", len(e), formatValidationErrors(e))
}

// formatValidationErrors 生成按字段名排序的可读错误清单（field: 原因; …），
// 供 Error() 与历史 revision 预检原因共用。
func formatValidationErrors(e ValidationErrors) string {
	fields := make([]string, 0, len(e))
	for field := range e {
		fields = append(fields, field)
	}
	sort.Strings(fields)
	parts := make([]string, 0, len(fields))
	for _, field := range fields {
		parts = append(parts, field+": "+e[field])
	}
	return strings.Join(parts, "; ")
}

func validAgentRunnerEffort(value string) bool {
	switch strings.TrimSpace(value) {
	case "low", "medium", "high", "xhigh", "max":
		return true
	default:
		return false
	}
}

func validateDurationRange(errs ValidationErrors, locale i18n.Locale, field, raw string, minimum, maximum time.Duration) {
	value, err := time.ParseDuration(strings.TrimSpace(raw))
	if err != nil || value < minimum || value > maximum {
		errs[field] = i18n.Text(locale, i18n.KeyConfigurationValidationDurationRange, minimum, maximum)
	}
}

// Validate keeps the Chinese default for internal startup and runtime checks.
func Validate(cfg RuntimeConfig) ValidationErrors {
	return ValidateForLocale(cfg, i18n.ZhCN)
}

// ValidateForLocale renders field errors in the request language without
// changing any validation rule.
func ValidateForLocale(cfg RuntimeConfig, locale i18n.Locale) ValidationErrors {
	errs := ValidationErrors{}
	requireAbsoluteHTTPURL(errs, locale, "agent_runner.service_url", cfg.AgentRunner.ServiceURL, true)
	agentProvider := strings.TrimSpace(cfg.AgentRunner.Provider)
	if agentProvider != "codex-cli" && agentProvider != "claude-cli" && agentProvider != "pi-cli" {
		errs["agent_runner.provider"] = i18n.Text(locale, i18n.KeyConfigurationValidationProviderInvalid)
	}
	completeSlots := map[string]bool{}
	for key, slot := range cfg.AgentRunner.Connections {
		field := "agent_runner.connections." + key
		switch key {
		case APIFormatAnthropicMessages, APIFormatOpenAICompletions, APIFormatOpenAIResponses:
		default:
			errs[field] = i18n.Text(locale, i18n.KeyConfigurationValidationConnectionFormat)
			continue
		}
		if !slotComplete(slot) {
			errs[field] = i18n.Text(locale, i18n.KeyConfigurationValidationSlotIncomplete)
			continue
		}
		completeSlots[key] = true
		requireAbsoluteHTTPURL(errs, locale, field+".base_url", slot.BaseURL, true)
		if raw := strings.TrimSpace(slot.CustomHeadersJSON); raw != "" {
			var headers map[string]string
			if err := json.Unmarshal([]byte(raw), &headers); err != nil || headers == nil {
				errs[field+".custom_headers_json"] = i18n.Text(locale, i18n.KeyConfigurationValidationCustomHeaders)
			}
		}
	}
	if len(completeSlots) == 0 {
		errs["agent_runner.connections"] = i18n.Text(locale, i18n.KeyConfigurationValidationSlotRequired)
	}
	if !errs.Has("agent_runner.provider") && agentProvider != "" && !CLISupportedBySlots(agentProvider, cfg.AgentRunner.Connections) {
		errs["agent_runner.provider"] = i18n.Text(locale, i18n.KeyConfigurationValidationProviderUnsupported, agentProvider)
	}
	if !validAgentRunnerEffort(cfg.AgentRunner.Effort) {
		errs["agent_runner.effort"] = i18n.Text(locale, i18n.KeyConfigurationValidationEffort)
	}
	validateDurationRange(errs, locale, "agent_runner.task_timeout", cfg.AgentRunner.TaskTimeout, time.Minute, 4*time.Hour)

	requireAbsoluteHTTPURL(errs, locale, "scheduler.callback_base_url", cfg.Scheduler.CallbackBaseURL, true)
	validateDuration(errs, locale, "scheduler.interval", cfg.Scheduler.Interval, 5*time.Second)
	validateNonNegative(errs, locale, "scheduler.dispatch_limit", cfg.Scheduler.DispatchLimit)
	validateNonNegative(errs, locale, "scheduler.poll_limit", cfg.Scheduler.PollLimit)
	validateNonNegative(errs, locale, "scheduler.reconciliation_limit", cfg.Scheduler.ReconciliationLimit)
	validateNonNegative(errs, locale, "scheduler.finalization_limit", cfg.Scheduler.FinalizationLimit)
	validateNonNegative(errs, locale, "scheduler.recovery_limit", cfg.Scheduler.RecoveryLimit)
	validateNonNegative(errs, locale, "scheduler.effect_limit", cfg.Scheduler.EffectLimit)

	return errs
}

func requireTrimmed(errs ValidationErrors, field, value string) {
	if strings.TrimSpace(value) == "" {
		errs[field] = "不能为空"
	}
}

func slotComplete(slot ConnectionSlot) bool {
	return strings.TrimSpace(slot.BaseURL) != "" && strings.TrimSpace(slot.APIKey) != "" && strings.TrimSpace(slot.Model) != ""
}

func requireAbsoluteHTTPURL(errs ValidationErrors, locale i18n.Locale, field, value string, required bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		if required {
			errs[field] = i18n.Text(locale, i18n.KeyConfigurationValidationRequired)
		}
		return
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		errs[field] = i18n.Text(locale, i18n.KeyConfigurationValidationAbsoluteURL)
	}
}

func validateDuration(errs ValidationErrors, locale i18n.Locale, field, raw string, minimum time.Duration) {
	value, err := time.ParseDuration(strings.TrimSpace(raw))
	if err != nil || value < minimum {
		errs[field] = i18n.Text(locale, i18n.KeyConfigurationValidationDurationMinimum, minimum)
	}
}

func validateNonNegative(errs ValidationErrors, locale i18n.Locale, field string, value int) {
	if value < 0 {
		errs[field] = i18n.Text(locale, i18n.KeyConfigurationValidationNonNegative)
	}
}
