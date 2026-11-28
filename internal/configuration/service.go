package configuration

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

type EditableRuntimeConfig struct {
	AgentRunner EditableAgentRunnerConfig `json:"agent_runner"`
	Scheduler   SchedulerConfig           `json:"scheduler"`
}

type EditableAgentRunnerConfig struct {
	ServiceURL  string                            `json:"service_url"`
	Provider    string                            `json:"provider"`
	Connections map[string]EditableConnectionSlot `json:"connections"`
	Effort      string                            `json:"effort"`
	TaskTimeout string                            `json:"task_timeout"`
}

type EditableConnectionSlot struct {
	BaseURL string `json:"base_url"`
	Model   string `json:"model"`
}

type EditableCodeHostConfig struct {
	Provider             string   `json:"provider"`
	BaseURL              string   `json:"base_url"`
	ReworkAllowedUserIDs []string `json:"rework_allowed_user_ids"`
	AutoMergeEnabled     bool     `json:"auto_merge_enabled"`
}

type EditableIMConfig struct {
	Provider         string             `json:"provider"`
	Telegram         EditableIMTelegram `json:"telegram"`
	Feishu           EditableIMFeishu   `json:"feishu"`
	ReviewerMentions []string           `json:"reviewer_mentions"`
}

type EditableIMTelegram struct {
	APIBase       string            `json:"api_base,omitempty"`
	DefaultChatID string            `json:"default_chat_id,omitempty"`
	MentionMap    map[string]string `json:"mention_map,omitempty"`
}

type EditableIMFeishu struct {
	WebhookURL string            `json:"webhook_url,omitempty"`
	MentionMap map[string]string `json:"mention_map,omitempty"`
}

type ConnectionSecretStatus struct {
	APIKeyConfigured        bool `json:"api_key_configured"`
	CustomHeadersConfigured bool `json:"custom_headers_configured"`
}

type SecretStatus struct {
	Connections map[string]ConnectionSecretStatus `json:"connections"`
}

type ConfigurationView struct {
	Revision uint64                `json:"revision"`
	Config   EditableRuntimeConfig `json:"config"`
	Secrets  SecretStatus          `json:"secrets"`
}

type StatusView struct {
	Mode               Mode           `json:"mode"`
	Revision           uint64         `json:"revision"`
	Source             SnapshotSource `json:"source,omitempty"`
	AppliedAt          *time.Time     `json:"applied_at,omitempty"`
	ConfigurationError string         `json:"configuration_error,omitempty"`
}

type ConnectionSecretChanges struct {
	APIKey                 *string `json:"api_key,omitempty"`
	ClearAPIKey            bool    `json:"clear_api_key,omitempty"`
	CustomHeadersJSON      *string `json:"custom_headers_json,omitempty"`
	ClearCustomHeadersJSON bool    `json:"clear_custom_headers_json,omitempty"`
}

type SecretChanges struct {
	Connections map[string]ConnectionSecretChanges `json:"connections,omitempty"`
}

type UpdateRequest struct {
	Config           EditableRuntimeConfig `json:"config"`
	Secrets          SecretChanges         `json:"secrets"`
	ExpectedRevision *uint64               `json:"expected_revision"`
}

var ErrExpectedRevisionRequired = errors.New("expected runtime configuration revision is required")

// ConsumerDependency 是一个组织消费者的执行 CLI 依赖（Provider 空串 = 继承
// 系统默认 CLI）。
type ConsumerDependency struct {
	TenantID uint
	Provider string
}

// ConsumerGuard 是组织消费者依赖的只读视图：configuration 包不反向依赖
// orchestrator / store，由 app 层注入实现。
type ConsumerGuard interface {
	ListRunnerConsumers(ctx context.Context) ([]ConsumerDependency, error)
}

type UpdateResult struct {
	StatusView
	Configuration ConfigurationView `json:"configuration"`
}

type Service struct {
	mu                 sync.RWMutex
	repository         *Repository
	consumerGuard      ConsumerGuard
	activeRunGuard     ActiveRunGuard
	mode               Mode
	current            RuntimeConfig
	snapshot           *Snapshot
	configurationError string
}

func NewService(repository *Repository, resolution Resolution) *Service {
	return &Service{
		repository:         repository,
		mode:               resolution.Mode,
		current:            resolution.Prefill,
		snapshot:           resolution.Snapshot,
		configurationError: resolution.ConfigurationError,
	}
}

// SetConsumerGuard 注入组织消费者依赖视图（app 装配期注入；未注入视为没有
// 已知消费者，消费者校验跳过）。
func (service *Service) SetConsumerGuard(guard ConsumerGuard) {
	service.mu.Lock()
	defer service.mu.Unlock()
	service.consumerGuard = guard
}

// SetActiveRunGuard 注入在途执行只读视图（app 装配期注入；未注入视为没有
// 在途执行，在途拦截跳过）。
func (service *Service) SetActiveRunGuard(guard ActiveRunGuard) {
	service.mu.Lock()
	defer service.mu.Unlock()
	service.activeRunGuard = guard
}

func (service *Service) Status() StatusView {
	service.mu.RLock()
	defer service.mu.RUnlock()
	return service.statusLocked()
}

func (service *Service) Get() ConfigurationView {
	service.mu.RLock()
	defer service.mu.RUnlock()
	view := MaskRuntimeConfig(service.current)
	view.Revision = service.statusLocked().Revision
	return view
}

func (service *Service) Runtime() RuntimeConfig {
	if service == nil {
		return RuntimeConfig{}
	}
	service.mu.RLock()
	defer service.mu.RUnlock()
	return service.current
}

func (service *Service) HasNewerRevision(ctx context.Context) (bool, error) {
	status := service.Status()
	latest, err := service.repository.Latest(ctx)
	if errors.Is(err, ErrSnapshotNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return latest.Revision > status.Revision, nil
}

func (service *Service) Validate(request UpdateRequest) ValidationErrors {
	service.mu.RLock()
	baseline := service.current
	service.mu.RUnlock()
	candidate := mergeUpdate(baseline, request)
	return Validate(candidate)
}

func (service *Service) Update(ctx context.Context, request UpdateRequest) (*UpdateResult, ValidationErrors, error) {
	service.mu.Lock()
	defer service.mu.Unlock()
	if request.ExpectedRevision == nil {
		return nil, nil, ErrExpectedRevisionRequired
	}
	// 合并基线必须取库内最新快照而非本进程缓存：负载均衡下 A 改字段 X 后
	// B 的提交可能仍带着 B 的旧缓存，按旧缓存整包发新 revision 会把 X
	// 恢复成旧值（多实例配置回退）。库内最新快照是唯一权威基线，CAS 期望
	// 版本与其绑定——保存窗口内的并发提交由 ErrRevisionConflict 拒绝。
	baseline := service.current
	expectedRevision := uint64(0)
	latest, err := service.repository.Latest(ctx)
	switch {
	case err == nil:
		baseline = latest.Config
		expectedRevision = latest.Revision
	case errors.Is(err, ErrSnapshotNotFound):
	default:
		return nil, nil, fmt.Errorf("load latest runtime configuration: %w", err)
	}
	if *request.ExpectedRevision != expectedRevision {
		return nil, nil, ErrRevisionConflict
	}
	candidate := mergeUpdate(baseline, request)
	validationErrors := Validate(candidate)
	if len(validationErrors) > 0 {
		return nil, validationErrors, nil
	}
	consumerErrors, err := service.checkConsumerDependencies(ctx, candidate)
	if err != nil {
		return nil, nil, err
	}
	if len(consumerErrors) > 0 {
		return nil, consumerErrors, nil
	}
	// 在途拦截移入快照写事务（SaveGuardedCheck）：与派发意图写入共享最新
	// 快照行的临界区，保存检查不会看不见刚插入的执行，派发也不会把已过期
	// 的 revision 写成新执行。
	snapshot, err := service.repository.SaveGuardedCheck(ctx, StatusRestartRequired, SourceUI, candidate, expectedRevision, func(checkCtx context.Context) error {
		return service.checkActiveRuns(checkCtx, baseline, candidate, request)
	})
	if err != nil {
		return nil, nil, fmt.Errorf("save runtime configuration: %w", err)
	}
	service.current = candidate
	service.snapshot = snapshot
	service.mode = ModeRestartRequired
	service.configurationError = ""
	configuration := MaskRuntimeConfig(candidate)
	configuration.Revision = snapshot.Revision
	return &UpdateResult{
		StatusView:    service.statusLocked(),
		Configuration: configuration,
	}, nil, nil
}

func EditableFromRuntime(cfg RuntimeConfig) EditableRuntimeConfig {
	connections := map[string]EditableConnectionSlot{}
	for key, slot := range cfg.AgentRunner.Connections {
		connections[key] = EditableConnectionSlot{BaseURL: slot.BaseURL, Model: slot.Model}
	}
	return EditableRuntimeConfig{
		AgentRunner: EditableAgentRunnerConfig{
			ServiceURL:  cfg.AgentRunner.ServiceURL,
			Provider:    cfg.AgentRunner.Provider,
			Connections: connections,
			Effort:      cfg.AgentRunner.Effort,
			TaskTimeout: cfg.AgentRunner.TaskTimeout,
		},
		Scheduler: cfg.Scheduler,
	}
}

func MaskRuntimeConfig(cfg RuntimeConfig) ConfigurationView {
	secrets := SecretStatus{Connections: map[string]ConnectionSecretStatus{}}
	for key, slot := range cfg.AgentRunner.Connections {
		secrets.Connections[key] = ConnectionSecretStatus{
			APIKeyConfigured:        strings.TrimSpace(slot.APIKey) != "",
			CustomHeadersConfigured: strings.TrimSpace(slot.CustomHeadersJSON) != "",
		}
	}
	return ConfigurationView{
		Config:  EditableFromRuntime(cfg),
		Secrets: secrets,
	}
}

// checkConsumerDependencies 校验候选配置下每个组织消费者（Provider 空串按
// 候选默认 CLI 判定）仍有完整槽位支持；guard 未注入视为没有已知消费者。
// 消费者读取失败按内部错误返回（fail closed，不静默放行）。
func (service *Service) checkConsumerDependencies(ctx context.Context, candidate RuntimeConfig) (ValidationErrors, error) {
	if service.consumerGuard == nil {
		return nil, nil
	}
	consumers, err := service.consumerGuard.ListRunnerConsumers(ctx)
	if err != nil {
		return nil, fmt.Errorf("list runner consumers: %w", err)
	}
	stranded := []string{}
	for _, consumer := range consumers {
		cli := strings.TrimSpace(consumer.Provider)
		if cli == "" {
			cli = strings.TrimSpace(candidate.AgentRunner.Provider)
		}
		if !CLISupportedBySlots(cli, candidate.AgentRunner.Connections) {
			stranded = append(stranded, fmt.Sprintf("组织 %d 的执行 CLI %s", consumer.TenantID, cli))
		}
	}
	if len(stranded) == 0 {
		return nil, nil
	}
	return ValidationErrors{
		"agent_runner.connections": fmt.Sprintf("删除或更换槽位导致消费者失去依赖：%s", strings.Join(stranded, "；")),
	}, nil
}

func (service *Service) statusLocked() StatusView {
	status := StatusView{Mode: service.mode, ConfigurationError: service.configurationError}
	if service.snapshot != nil {
		status.Revision = service.snapshot.Revision
		status.Source = service.snapshot.Source
		status.AppliedAt = service.snapshot.AppliedAt
	}
	return status
}

func mergeUpdate(current RuntimeConfig, request UpdateRequest) RuntimeConfig {
	connections := map[string]ConnectionSlot{}
	for key, slot := range request.Config.AgentRunner.Connections {
		merged := ConnectionSlot{BaseURL: slot.BaseURL, Model: slot.Model}
		if existing, ok := current.AgentRunner.Connections[key]; ok {
			merged.APIKey = existing.APIKey
			merged.CustomHeadersJSON = existing.CustomHeadersJSON
		}
		connections[key] = merged
	}
	for key, changes := range request.Secrets.Connections {
		slot, ok := connections[key]
		if !ok {
			continue
		}
		applySecretChange(&slot.APIKey, changes.APIKey, changes.ClearAPIKey)
		applySecretChange(&slot.CustomHeadersJSON, changes.CustomHeadersJSON, changes.ClearCustomHeadersJSON)
		connections[key] = slot
	}
	result := RuntimeConfig{
		AgentRunner: AgentRunnerConfig{
			ServiceURL:  request.Config.AgentRunner.ServiceURL,
			Provider:    request.Config.AgentRunner.Provider,
			Connections: connections,
			Effort:      request.Config.AgentRunner.Effort,
			TaskTimeout: request.Config.AgentRunner.TaskTimeout,
		},
		Scheduler: func() SchedulerConfig {
			scheduler := request.Config.Scheduler
			scheduler.CallbackBaseURL = keepTrimmed(scheduler.CallbackBaseURL, current.Scheduler.CallbackBaseURL)
			return scheduler
		}(),
	}
	return ApplyDefaults(result)
}

func keepTrimmed(next, current string) string {
	if strings.TrimSpace(next) == "" {
		return current
	}
	return strings.TrimSpace(next)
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
