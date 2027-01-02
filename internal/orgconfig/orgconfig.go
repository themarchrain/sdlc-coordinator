// Package orgconfig 承载组织段运行配置（代码仓库默认值、接续开发白名单、
// IM 通知、固定提醒人）：每组织一份，落在该组织的租户库，保存即热生效。
package orgconfig

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"sdlc-coordinator/internal/configuration"
	"sdlc-coordinator/internal/i18n"
	"sdlc-coordinator/internal/store"

	"gorm.io/gorm"
)

// Record 是组织段配置在租户库中的存储形态：每库至多一行（固定主键 1），
// revision 单调递增，是热生效消费点的版本锚点。密钥内联在载荷里，
// 与平台快照的持有方式一致。
type Record struct {
	ID          uint   `gorm:"primaryKey"`
	Revision    int64  `gorm:"not null"`
	PayloadJSON string `gorm:"type:text;not null"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func (Record) TableName() string { return "tenant_runtime_config" }

// Config 复用系统段既有类型，不发明新形状。
type Config struct {
	CodeHost configuration.CodeHostConfig `json:"codehost"`
	IM       configuration.IMConfig       `json:"im"`
	Runner   RunnerConfig                 `json:"runner"`
}

// RoleEffortConfig 是组织段按 Agent 角色覆盖的推理强度；空串表示回落
// 到同级 RunnerConfig.Effort（再空则回落系统默认）。
type RoleEffortConfig struct {
	Developer string `json:"developer"`
	Reviewer  string `json:"reviewer"`
	Tester    string `json:"tester"`
}

// RoleProviderConfig 是组织段按 Agent 角色覆盖的执行 CLI；空串表示回落
// 到同级 RunnerConfig.Provider（再空则回落系统默认）。
type RoleProviderConfig struct {
	Developer string `json:"developer"`
	Reviewer  string `json:"reviewer"`
	Tester    string `json:"tester"`
}

// RoleTaskTimeoutConfig 是组织段按 Agent 角色覆盖的单任务超时；空串表示
// 回落到同级 RunnerConfig.TaskTimeout（再空则回落系统默认）。
type RoleTaskTimeoutConfig struct {
	Developer string `json:"developer"`
	Reviewer  string `json:"reviewer"`
	Tester    string `json:"tester"`
}

// RunnerConfig 是组织段的执行选择：provider/effort 空串与 task_timeout
// 空串均表示跟随系统默认；合法取值与系统段 agent_runner 同名字段一致
// （CLI 为 codex-cli/claude-cli/pi-cli，推理强度为 low/medium/high/xhigh/max
// 五档，单任务超时为 1 分钟到 4 小时的时长；可选集合由系统接入槽位派生）。
// RoleEfforts 按 Agent 角色覆盖推理强度，空串跟随 Effort；RoleProviders
// 按 Agent 角色覆盖执行 CLI，空串跟随 Provider；RoleTaskTimeouts 按 Agent
// 角色覆盖单任务超时，空串跟随 TaskTimeout。字段独立解析：组织只设其中
// 一个时，派发不覆盖另一个。
type RunnerConfig struct {
	Provider         string                `json:"provider"`
	Effort           string                `json:"effort"`
	RoleProviders    RoleProviderConfig    `json:"role_providers"`
	RoleEfforts      RoleEffortConfig      `json:"role_efforts"`
	RoleTaskTimeouts RoleTaskTimeoutConfig `json:"role_task_timeouts"`
	TaskTimeout      string                `json:"task_timeout"`
}

// ProviderForRole 返回指定 Agent 角色的有效执行 CLI 配置：优先取角色专用
// 值，空串或未识别角色回落到组织级通用 Provider（再空则交由调用方回落系统默认）。
func (c RunnerConfig) ProviderForRole(role string) string {
	var scoped string
	switch strings.TrimSpace(role) {
	case "DeveloperWorker":
		scoped = strings.TrimSpace(c.RoleProviders.Developer)
	case "ReviewerWorker":
		scoped = strings.TrimSpace(c.RoleProviders.Reviewer)
	case "TesterWorker":
		scoped = strings.TrimSpace(c.RoleProviders.Tester)
	}
	if scoped != "" {
		return scoped
	}
	return strings.TrimSpace(c.Provider)
}

// EffortForRole 返回指定 Agent 角色的有效推理强度配置：优先取角色专用
// 值，空串或未识别角色回落到组织级通用 Effort（再空则交由调用方回落系统默认）。
func (c RunnerConfig) EffortForRole(role string) string {
	var scoped string
	switch strings.TrimSpace(role) {
	case "DeveloperWorker":
		scoped = strings.TrimSpace(c.RoleEfforts.Developer)
	case "ReviewerWorker":
		scoped = strings.TrimSpace(c.RoleEfforts.Reviewer)
	case "TesterWorker":
		scoped = strings.TrimSpace(c.RoleEfforts.Tester)
	}
	if scoped != "" {
		return scoped
	}
	return strings.TrimSpace(c.Effort)
}

// TaskTimeoutForRole 返回指定 Agent 角色的有效单任务超时配置：优先取角色
// 专用值，空串或未识别角色回落到组织级通用 TaskTimeout（再空则交由调用方
// 回落系统默认）。
func (c RunnerConfig) TaskTimeoutForRole(role string) string {
	var scoped string
	switch strings.TrimSpace(role) {
	case "DeveloperWorker":
		scoped = strings.TrimSpace(c.RoleTaskTimeouts.Developer)
	case "ReviewerWorker":
		scoped = strings.TrimSpace(c.RoleTaskTimeouts.Reviewer)
	case "TesterWorker":
		scoped = strings.TrimSpace(c.RoleTaskTimeouts.Tester)
	}
	if scoped != "" {
		return scoped
	}
	return strings.TrimSpace(c.TaskTimeout)
}

// ReworkAllowedIDs 把白名单字符串转为三平台 normalizer 消费的数值 id；
// 校验保证为正整数字符串，解析失败项（含超长溢出）静默跳过（防御旧数据）。
func (c Config) ReworkAllowedIDs() []int {
	ids := make([]int, 0, len(c.CodeHost.ReworkAllowedUserIDs))
	for _, raw := range c.CodeHost.ReworkAllowedUserIDs {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value <= 0 {
			continue
		}
		ids = append(ids, int(value))
	}
	return ids
}

// ErrConfigConflict 表示提交所基于的 revision 已过期(保存窗口内已被
// 其他提交覆盖);调用方应提示刷新后重试,而不是静默整行覆盖。
var ErrConfigConflict = errors.New("tenant runtime config revision conflict")

// Store 提供组织段配置在单个库句柄上的读写；无状态，可按请求构造。
type Store struct {
	db *gorm.DB
}

func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

func (s *Store) Migrate() error { return s.db.AutoMigrate(&Record{}) }

// Load 返回当前配置；无行时 found=false（组织段未配置是合法状态）。
func (s *Store) Load(ctx context.Context) (Config, int64, bool, error) {
	var record Record
	err := s.db.WithContext(ctx).First(&record, 1).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Config{}, 0, false, nil
	}
	if err != nil {
		return Config{}, 0, false, fmt.Errorf("load tenant runtime config: %w", err)
	}
	var config Config
	if err := json.Unmarshal([]byte(record.PayloadJSON), &config); err != nil {
		return Config{}, 0, false, fmt.Errorf("decode tenant runtime config: %w", err)
	}
	return config, record.Revision, true, nil
}

// Save 整行覆盖保存（校验由调用方先行完成）。仅当当前行 revision 等于
// expectedRevision 时写入，revision 在 SQL 侧自增；无行且 expectedRevision
// 为 0 视为首次保存。并发覆盖的提交以 ErrConfigConflict 拒绝。
func (s *Store) Save(ctx context.Context, config Config, expectedRevision int64) (int64, error) {
	payload, err := json.Marshal(config)
	if err != nil {
		return 0, fmt.Errorf("encode tenant runtime config: %w", err)
	}
	var revision int64
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&Record{}).Where("id = ? AND revision = ?", 1, expectedRevision).Updates(map[string]any{
			"revision":     gorm.Expr("revision + 1"),
			"payload_json": string(payload),
			"updated_at":   time.Now().UTC(),
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 1 {
			revision = expectedRevision + 1
			return nil
		}
		var current Record
		err := tx.First(&current, 1).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			if expectedRevision != 0 {
				return ErrConfigConflict
			}
			record := Record{ID: 1, Revision: 1, PayloadJSON: string(payload)}
			if err := tx.Create(&record).Error; err != nil {
				// 并发首次保存双双落 Create 时,输家收到主键唯一约束冲突:
				// 语义是「行已被别人抢先建好」的保存冲突,映射为同一哨兵,
				// 调用方统一 409 提示刷新重试。按驱动错误码判定(MySQL 1062/
				// SQLite 2067),不依赖错误文本。
				if store.IsDuplicateKey(err) {
					return ErrConfigConflict
				}
				return fmt.Errorf("create tenant runtime config: %w", err)
			}
			revision = 1
			return nil
		case err != nil:
			return err
		default:
			return ErrConfigConflict
		}
	})
	if err != nil {
		return 0, fmt.Errorf("save tenant runtime config: %w", err)
	}
	return revision, nil
}

type EditableConfig struct {
	CodeHost configuration.EditableCodeHostConfig `json:"codehost"`
	IM       configuration.EditableIMConfig       `json:"im"`
	Runner   EditableRunnerConfig                 `json:"runner"`
}

// EditableRunnerConfig 与 RunnerConfig 同形状（执行选择无密钥语义，
// 编辑面直接读写原值）。
type EditableRunnerConfig struct {
	Provider         string                `json:"provider"`
	Effort           string                `json:"effort"`
	RoleProviders    RoleProviderConfig    `json:"role_providers"`
	RoleEfforts      RoleEffortConfig      `json:"role_efforts"`
	RoleTaskTimeouts RoleTaskTimeoutConfig `json:"role_task_timeouts"`
	TaskTimeout      string                `json:"task_timeout"`
}

type SecretChanges struct {
	TelegramBotToken      *string `json:"telegram_bot_token,omitempty"`
	FeishuSecret          *string `json:"feishu_secret,omitempty"`
	ClearTelegramBotToken bool    `json:"clear_telegram_bot_token,omitempty"`
	ClearFeishuSecret     bool    `json:"clear_feishu_secret,omitempty"`
}

type SecretStatus struct {
	TelegramBotTokenConfigured bool `json:"telegram_bot_token_configured"`
	FeishuSecretConfigured     bool `json:"feishu_secret_configured"`
}

type View struct {
	Config     EditableConfig `json:"config"`
	Secrets    SecretStatus   `json:"secrets"`
	Revision   int64          `json:"revision"`
	Configured bool           `json:"configured"`
}

type UpdateRequest struct {
	Config           EditableConfig `json:"config"`
	Secrets          SecretChanges  `json:"secrets"`
	ExpectedRevision int64          `json:"expected_revision"`
}

// Validate keeps the Chinese default for internal startup checks.
func Validate(config Config) configuration.ValidationErrors {
	return ValidateForLocale(config, i18n.ZhCN)
}

// ValidateForLocale renders field errors in the request language without
// changing any validation rule.
func ValidateForLocale(config Config, locale i18n.Locale) configuration.ValidationErrors {
	errs := configuration.ValidationErrors{}
	provider := strings.ToLower(strings.TrimSpace(config.CodeHost.Provider))
	if provider != "gitlab" && provider != "gitea" && provider != "github" {
		errs["codehost.provider"] = i18n.Text(locale, i18n.KeyTenantValidationProvider)
	}
	requireAbsoluteHTTPURL(errs, locale, "codehost.base_url", config.CodeHost.BaseURL)
	for _, id := range config.CodeHost.ReworkAllowedUserIDs {
		if !configuration.IsValidPlatformUserID(id) {
			errs["codehost.rework_allowed_user_ids"] = i18n.Text(locale, i18n.KeyTenantValidationReworkUserIDs)
			break
		}
	}
	switch strings.ToLower(strings.TrimSpace(config.IM.Provider)) {
	case "", "none", "telegram", "feishu":
	default:
		errs["im.provider"] = i18n.Text(locale, i18n.KeyTenantValidationIMProvider)
	}
	if strings.EqualFold(strings.TrimSpace(config.IM.Provider), "telegram") && strings.TrimSpace(config.IM.Telegram.BotToken) == "" {
		errs["im.telegram.bot_token"] = i18n.Text(locale, i18n.KeyTenantValidationTelegramToken)
	}
	if strings.EqualFold(strings.TrimSpace(config.IM.Provider), "feishu") && strings.TrimSpace(config.IM.Feishu.WebhookURL) == "" {
		errs["im.feishu.webhook_url"] = i18n.Text(locale, i18n.KeyTenantValidationFeishuWebhook)
	}
	// 出网地址可空(空=渠道官方默认/必填由上面分支管),非空时必须是完整
	// http(s) 地址:配置面通过校验的值,运行期才能直接消费。
	optionalAbsoluteHTTPURL(errs, locale, "im.telegram.api_base", config.IM.Telegram.APIBase)
	optionalAbsoluteHTTPURL(errs, locale, "im.feishu.webhook_url", config.IM.Feishu.WebhookURL)
	for _, mention := range config.IM.ReviewerMentions {
		if strings.TrimSpace(mention) == "" {
			errs["im.reviewer_mentions"] = i18n.Text(locale, i18n.KeyTenantValidationMentionEmpty)
			break
		}
	}
	// 执行 CLI 选择可空(空=跟随系统默认),非空时合法值与系统段
	// agent_runner.provider 规则一致;角色覆盖走同一规则。
	if !validateProvider(config.Runner.Provider) {
		errs["runner.provider"] = i18n.Text(locale, i18n.KeyConfigurationValidationProviderInvalid)
	}
	if !validateProvider(config.Runner.RoleProviders.Developer) {
		errs["runner.role_providers.developer"] = i18n.Text(locale, i18n.KeyConfigurationValidationProviderInvalid)
	}
	if !validateProvider(config.Runner.RoleProviders.Reviewer) {
		errs["runner.role_providers.reviewer"] = i18n.Text(locale, i18n.KeyConfigurationValidationProviderInvalid)
	}
	if !validateProvider(config.Runner.RoleProviders.Tester) {
		errs["runner.role_providers.tester"] = i18n.Text(locale, i18n.KeyConfigurationValidationProviderInvalid)
	}
	// 推理强度可空(空=跟随系统默认),非空时合法值与系统段
	// agent_runner.effort 规则一致(五档);角色覆盖走同一规则。
	if !validateEffort(config.Runner.Effort) {
		errs["runner.effort"] = i18n.Text(locale, i18n.KeyTenantValidationEffort)
	}
	if !validateEffort(config.Runner.RoleEfforts.Developer) {
		errs["runner.role_efforts.developer"] = i18n.Text(locale, i18n.KeyTenantValidationEffort)
	}
	if !validateEffort(config.Runner.RoleEfforts.Reviewer) {
		errs["runner.role_efforts.reviewer"] = i18n.Text(locale, i18n.KeyTenantValidationEffort)
	}
	if !validateEffort(config.Runner.RoleEfforts.Tester) {
		errs["runner.role_efforts.tester"] = i18n.Text(locale, i18n.KeyTenantValidationEffort)
	}
	// 单任务超时可空(空=跟随系统默认),非空时须为 1 分钟到 4 小时的时长。
	if !validateTaskTimeout(config.Runner.TaskTimeout) {
		errs["runner.task_timeout"] = i18n.Text(locale, i18n.KeyTenantValidationTaskTimeout)
	}
	if !validateTaskTimeout(config.Runner.RoleTaskTimeouts.Developer) {
		errs["runner.role_task_timeouts.developer"] = i18n.Text(locale, i18n.KeyTenantValidationTaskTimeout)
	}
	if !validateTaskTimeout(config.Runner.RoleTaskTimeouts.Reviewer) {
		errs["runner.role_task_timeouts.reviewer"] = i18n.Text(locale, i18n.KeyTenantValidationTaskTimeout)
	}
	if !validateTaskTimeout(config.Runner.RoleTaskTimeouts.Tester) {
		errs["runner.role_task_timeouts.tester"] = i18n.Text(locale, i18n.KeyTenantValidationTaskTimeout)
	}
	return errs
}

// Merge 以提交的编辑面覆盖现值，密钥按「留空保留/填新替换/勾选清除」合并。
func Merge(current Config, request UpdateRequest) Config {
	result := Config{
		CodeHost: configuration.CodeHostConfig{
			Provider:             request.Config.CodeHost.Provider,
			BaseURL:              request.Config.CodeHost.BaseURL,
			ReworkAllowedUserIDs: cloneStringSlice(request.Config.CodeHost.ReworkAllowedUserIDs),
			AutoMergeEnabled:     request.Config.CodeHost.AutoMergeEnabled,
		},
		IM: configuration.IMConfig{
			Provider: request.Config.IM.Provider,
			Telegram: configuration.IMTelegramConfig{
				BotToken:      current.IM.Telegram.BotToken,
				APIBase:       request.Config.IM.Telegram.APIBase,
				DefaultChatID: request.Config.IM.Telegram.DefaultChatID,
				MentionMap:    cloneStringMap(request.Config.IM.Telegram.MentionMap),
			},
			Feishu: configuration.IMFeishuConfig{
				WebhookURL: request.Config.IM.Feishu.WebhookURL,
				Secret:     current.IM.Feishu.Secret,
				MentionMap: cloneStringMap(request.Config.IM.Feishu.MentionMap),
			},
			ReviewerMentions: cloneStringSlice(request.Config.IM.ReviewerMentions),
		},
		// 执行选择无密钥语义,直接取提交值(空=跟随系统默认)。
		Runner: RunnerConfig{
			Provider:         request.Config.Runner.Provider,
			Effort:           request.Config.Runner.Effort,
			RoleProviders:    request.Config.Runner.RoleProviders,
			RoleEfforts:      request.Config.Runner.RoleEfforts,
			RoleTaskTimeouts: request.Config.Runner.RoleTaskTimeouts,
			TaskTimeout:      request.Config.Runner.TaskTimeout,
		},
	}
	applySecretChange(&result.IM.Telegram.BotToken, request.Secrets.TelegramBotToken, request.Secrets.ClearTelegramBotToken)
	applySecretChange(&result.IM.Feishu.Secret, request.Secrets.FeishuSecret, request.Secrets.ClearFeishuSecret)
	return result
}

// cloneStringSlice 空输入返回空切片(非 nil):集合字段编码为 [] 而非
// null,与系统段 API 契约一致(前端类型声明为非可选数组)。
func cloneStringSlice(input []string) []string {
	result := make([]string, len(input))
	copy(result, input)
	return result
}

// Mask 产出 API 视图：密钥置空、只留「已配置」标记。
func Mask(config Config) View {
	return View{
		Config: EditableConfig{
			CodeHost: configuration.EditableCodeHostConfig{
				Provider:             config.CodeHost.Provider,
				BaseURL:              config.CodeHost.BaseURL,
				ReworkAllowedUserIDs: cloneStringSlice(config.CodeHost.ReworkAllowedUserIDs),
				AutoMergeEnabled:     config.CodeHost.AutoMergeEnabled,
			},
			IM: configuration.EditableIMConfig{
				Provider: config.IM.Provider,
				Telegram: configuration.EditableIMTelegram{
					APIBase:       config.IM.Telegram.APIBase,
					DefaultChatID: config.IM.Telegram.DefaultChatID,
					MentionMap:    cloneStringMap(config.IM.Telegram.MentionMap),
				},
				Feishu: configuration.EditableIMFeishu{
					WebhookURL: config.IM.Feishu.WebhookURL,
					MentionMap: cloneStringMap(config.IM.Feishu.MentionMap),
				},
				ReviewerMentions: cloneStringSlice(config.IM.ReviewerMentions),
			},
			Runner: EditableRunnerConfig{
				Provider:         config.Runner.Provider,
				Effort:           config.Runner.Effort,
				RoleProviders:    config.Runner.RoleProviders,
				RoleEfforts:      config.Runner.RoleEfforts,
				RoleTaskTimeouts: config.Runner.RoleTaskTimeouts,
				TaskTimeout:      config.Runner.TaskTimeout,
			},
		},
		Secrets: SecretStatus{
			TelegramBotTokenConfigured: strings.TrimSpace(config.IM.Telegram.BotToken) != "",
			FeishuSecretConfigured:     strings.TrimSpace(config.IM.Feishu.Secret) != "",
		},
	}
}

func validateProvider(value string) bool {
	switch strings.TrimSpace(value) {
	case "", "codex-cli", "claude-cli", "pi-cli":
		return true
	default:
		return false
	}
}

func validateEffort(value string) bool {
	switch strings.TrimSpace(value) {
	case "", "low", "medium", "high", "xhigh", "max":
		return true
	default:
		return false
	}
}

func validateTaskTimeout(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return true
	}
	value, err := time.ParseDuration(raw)
	return err == nil && value >= time.Minute && value <= 4*time.Hour
}

func applySecretChange(target *string, replacement *string, clear bool) {
	if clear {
		*target = ""
		return
	}
	if replacement != nil && strings.TrimSpace(*replacement) != "" {
		*target = *replacement
	}
}

func cloneStringMap(source map[string]string) map[string]string {
	if source == nil {
		return nil
	}
	cloned := make(map[string]string, len(source))
	for key, value := range source {
		cloned[key] = value
	}
	return cloned
}

func requireAbsoluteHTTPURL(errs configuration.ValidationErrors, locale i18n.Locale, field, value string) {
	value = strings.TrimSpace(value)
	if value == "" {
		errs[field] = i18n.Text(locale, i18n.KeyConfigurationValidationRequired)
		return
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		errs[field] = i18n.Text(locale, i18n.KeyConfigurationValidationAbsoluteURL)
	}
}

// optionalAbsoluteHTTPURL 空值合法(字段可选),非空时须为完整 http(s) 地址。
func optionalAbsoluteHTTPURL(errs configuration.ValidationErrors, locale i18n.Locale, field, value string) {
	if strings.TrimSpace(value) == "" {
		return
	}
	requireAbsoluteHTTPURL(errs, locale, field, value)
}
