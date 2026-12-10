package configuration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"sdlc-coordinator/internal/i18n"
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

// RevisionView 是历史 revision 的脱敏视图：config/secrets 仅在 payload 可按
// 当前结构解码时返回；restorable 是按当前校验规则重演恢复路径后的预检结论，
// 不可恢复时 unrestorable_reason 给出可读原因（恢复入口据此 fail closed）。
type RevisionView struct {
	Revision           uint64                 `json:"revision"`
	Status             SnapshotStatus         `json:"status"`
	Source             SnapshotSource         `json:"source"`
	AppliedAt          *time.Time             `json:"applied_at,omitempty"`
	CreatedAt          time.Time              `json:"created_at"`
	Restorable         bool                   `json:"restorable"`
	UnrestorableReason string                 `json:"unrestorable_reason,omitempty"`
	Config             *EditableRuntimeConfig `json:"config,omitempty"`
	Secrets            *SecretStatus          `json:"secrets,omitempty"`
}

type StatusView struct {
	Mode                   Mode           `json:"mode"`
	Revision               uint64         `json:"revision"`
	Source                 SnapshotSource `json:"source,omitempty"`
	AppliedAt              *time.Time     `json:"applied_at,omitempty"`
	ConfigurationError     string         `json:"configuration_error,omitempty"`
	ReviewTemplatesEnabled bool           `json:"review_templates_enabled"`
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

// ErrSnapshotSchemaExpired 表示历史快照 payload 无法按当前结构解码：恢复入口
// 对此 fail closed，历史视图里该条目标注"不可恢复（schema 过期）"。
var ErrSnapshotSchemaExpired = errors.New("runtime configuration snapshot schema expired")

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

// defaultGuardScanBudget 是一次保存的守卫扫描预算：跨租户读取与在途扫描
// 可能远慢于单次库读，超时即放弃保存（fail closed），避免配置写锁与平台
// 写事务被慢租户无限期占用。
const defaultGuardScanBudget = 30 * time.Second

type Service struct {
	mu                 sync.RWMutex
	repository         *Repository
	consumerGuard      ConsumerGuard
	activeRunGuard     ActiveRunGuard
	reviewTemplates    ReviewTemplatesGate
	mode               Mode
	current            RuntimeConfig
	snapshot           *Snapshot
	configurationError string
	guardScanBudget    time.Duration
}

// ReviewTemplatesGate 是审查模板全站开关的只读端口；状态回包按它决定
// 前端是否显示模板入口，读失败一律按关闭暴露。
type ReviewTemplatesGate interface {
	ReviewTemplatesEnabled(ctx context.Context) (bool, error)
}

func NewService(repository *Repository, resolution Resolution) *Service {
	return &Service{
		repository:         repository,
		mode:               resolution.Mode,
		current:            resolution.Prefill,
		snapshot:           resolution.Snapshot,
		configurationError: resolution.ConfigurationError,
		guardScanBudget:    defaultGuardScanBudget,
	}
}

// guardBudget 返回守卫扫描预算；零值（字面构造）回落到默认预算。
func (service *Service) guardBudget() time.Duration {
	if service.guardScanBudget > 0 {
		return service.guardScanBudget
	}
	return defaultGuardScanBudget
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

// SetReviewTemplatesGate 注入审查模板开关的只读端口（app 装配期调用）。
func (service *Service) SetReviewTemplatesGate(gate ReviewTemplatesGate) {
	service.mu.Lock()
	defer service.mu.Unlock()
	service.reviewTemplates = gate
}

// Status 返回纯内存快照，不做任何 IO。/healthz、/readyz 与版本比较都消费
// 它：探针是未认证端点，必须与控制面库的健康状况解耦，否则库抖动会把
// 存活探针拖到超时、触发节点误重启。
func (service *Service) Status() StatusView {
	service.mu.RLock()
	defer service.mu.RUnlock()
	return service.statusLocked()
}

// StatusWithSwitch 在内存快照之上追加审查模板全站开关的实时读值。只有管理
// 面状态接口消费它；读失败按关闭暴露（前端隐藏入口，后端鉴权不依赖此值）。
func (service *Service) StatusWithSwitch() StatusView {
	service.mu.RLock()
	status := service.statusLocked()
	gate := service.reviewTemplates
	service.mu.RUnlock()
	if gate != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		enabled, err := gate.ReviewTemplatesEnabled(ctx)
		status.ReviewTemplatesEnabled = err == nil && enabled
	}
	return status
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

// CapabilitySlots 返回组织配置能力校验使用的接入槽位：派发当前生效
// （applied）与重启后生效（latest）两组快照槽位的交集。组织配置跨重启
// 存活，只有两边都完整的槽位才可被组织选择；只按一侧校验会在另一侧留下
// 派发失败窗口。无已生效快照时回落到最新快照（此时尚无引擎派发）。
func (service *Service) CapabilitySlots(ctx context.Context) (map[string]ConnectionSlot, error) {
	latest, err := service.repository.Latest(ctx)
	switch {
	case errors.Is(err, ErrSnapshotNotFound):
		return map[string]ConnectionSlot{}, nil
	case err != nil:
		return nil, fmt.Errorf("load latest runtime configuration: %w", err)
	}
	applied, err := service.repository.latestApplied(ctx)
	switch {
	case errors.Is(err, ErrSnapshotNotFound):
		return latest.Config.AgentRunner.Connections, nil
	case err != nil:
		return nil, fmt.Errorf("load applied runtime configuration: %w", err)
	}
	slots := map[string]ConnectionSlot{}
	for key, latestSlot := range latest.Config.AgentRunner.Connections {
		appliedSlot, ok := applied.Config.AgentRunner.Connections[key]
		if !ok || !slotComplete(latestSlot) || !slotComplete(appliedSlot) {
			continue
		}
		slots[key] = latestSlot
	}
	return slots, nil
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

// Revisions 分页返回脱敏历史视图（revision 倒序）；page/pageSize 的合法化
// 由 HTTP 层负责，调用方须传 page>=1、pageSize>=1。
func (service *Service) Revisions(ctx context.Context, page, pageSize int) ([]RevisionView, int64, error) {
	records, total, err := service.repository.ListRecords(ctx, (page-1)*pageSize, pageSize)
	if err != nil {
		return nil, 0, fmt.Errorf("list runtime configuration revisions: %w", err)
	}
	views := make([]RevisionView, 0, len(records))
	for _, record := range records {
		views = append(views, revisionViewFromRecord(record, i18n.FromContext(ctx)))
	}
	return views, total, nil
}

func (service *Service) Revision(ctx context.Context, revision uint64) (*RevisionView, error) {
	record, err := service.repository.GetRecord(ctx, revision)
	if err != nil {
		return nil, err
	}
	view := revisionViewFromRecord(*record, i18n.FromContext(ctx))
	return &view, nil
}

// revisionViewFromRecord 重演恢复路径的前半段做预检：payload 先按当前结构
// 解码（失败即 schema 过期），再 ApplyDefaults+Validate 按当前校验规则重验
// ——两者都拒绝恢复；视图本身始终脱敏，密钥只保留 configured 状态。
func revisionViewFromRecord(record SnapshotRecord, locale i18n.Locale) RevisionView {
	view := RevisionView{
		Revision:  record.Revision,
		Status:    SnapshotStatus(record.Status),
		Source:    SnapshotSource(record.Source),
		AppliedAt: record.AppliedAt,
		CreatedAt: record.CreatedAt,
	}
	var cfg RuntimeConfig
	if err := json.Unmarshal([]byte(record.PayloadJSON), &cfg); err != nil {
		view.UnrestorableReason = i18n.Text(locale, i18n.KeyConfigurationSnapshotSchemaExpired)
		return view
	}
	cfg = ApplyDefaults(cfg)
	masked := MaskRuntimeConfig(cfg)
	view.Config = &masked.Config
	view.Secrets = &masked.Secrets
	if validationErrors := ValidateForLocale(cfg, locale); len(validationErrors) > 0 {
		view.UnrestorableReason = i18n.Text(locale, i18n.KeyConfigurationRevisionInvalidReason, formatValidationErrors(validationErrors))
		return view
	}
	view.Restorable = true
	return view
}

func (service *Service) Validate(request UpdateRequest) ValidationErrors {
	return service.ValidateForLocale(request, i18n.ZhCN)
}

func (service *Service) ValidateForLocale(request UpdateRequest, locale i18n.Locale) ValidationErrors {
	service.mu.RLock()
	baseline := service.current
	service.mu.RUnlock()
	candidate := mergeUpdate(baseline, request)
	return ValidateForLocale(candidate, locale)
}

func (service *Service) Update(ctx context.Context, request UpdateRequest) (*UpdateResult, ValidationErrors, error) {
	return service.save(ctx, request, SourceUI)
}

// Restore 以历史快照为候选提交一次保存（历史快照完整
// 候选，含密钥——快照链本身就是不可变密钥历史）。全链路复用 save：CAS、
// 字段校验与手工保存完全一致，任何一步失败都拒绝恢复；历史链只追加不改写。
func (service *Service) Restore(ctx context.Context, revision uint64, expectedRevision *uint64) (*UpdateResult, ValidationErrors, error) {
	if expectedRevision == nil {
		return nil, nil, ErrExpectedRevisionRequired
	}
	record, err := service.repository.GetRecord(ctx, revision)
	if err != nil {
		return nil, nil, err
	}
	var historical RuntimeConfig
	if err := json.Unmarshal([]byte(record.PayloadJSON), &historical); err != nil {
		return nil, nil, fmt.Errorf("%w: revision %d payload no longer decodes: %v", ErrSnapshotSchemaExpired, revision, err)
	}
	return service.save(ctx, restoreRequestFromSnapshot(historical, *expectedRevision), SourceRestore)
}

// restoreRequestFromSnapshot 把历史配置原样构造成保存请求：每个槽位的密钥与
// 自定义 header 经 SecretChanges 注入（非空 set、空 clear），保证候选与历史
// 逐字段一致，不绕过任何校验。
func restoreRequestFromSnapshot(historical RuntimeConfig, expectedRevision uint64) UpdateRequest {
	request := UpdateRequest{
		Config:           EditableFromRuntime(historical),
		ExpectedRevision: &expectedRevision,
	}
	secrets := make(map[string]ConnectionSecretChanges, len(historical.AgentRunner.Connections))
	for key, slot := range historical.AgentRunner.Connections {
		changes := ConnectionSecretChanges{}
		if strings.TrimSpace(slot.APIKey) != "" {
			apiKey := slot.APIKey
			changes.APIKey = &apiKey
		} else {
			changes.ClearAPIKey = true
		}
		if strings.TrimSpace(slot.CustomHeadersJSON) != "" {
			headers := slot.CustomHeadersJSON
			changes.CustomHeadersJSON = &headers
		} else {
			changes.ClearCustomHeadersJSON = true
		}
		secrets[key] = changes
	}
	request.Secrets.Connections = secrets
	return request
}

// save 是系统级运行配置唯一的写入通道：Update（手工保存）与 Restore（历史
// 恢复）都收敛到这里，仅快照来源不同。合并基线必须取库内最新快照而非本进程
// 缓存：负载均衡下 A 改字段 X 后 B 的提交可能仍带着 B 的旧缓存，按旧缓存
// 整包发新 revision 会把 X 恢复成旧值（多实例配置回退）。库内最新快照是唯一
// 权威基线，CAS 期望版本与其绑定——保存窗口内的并发提交由 ErrRevisionConflict
// 拒绝。
func (service *Service) save(ctx context.Context, request UpdateRequest, source SnapshotSource) (*UpdateResult, ValidationErrors, error) {
	service.mu.Lock()
	defer service.mu.Unlock()
	if request.ExpectedRevision == nil {
		return nil, nil, ErrExpectedRevisionRequired
	}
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
	locale := i18n.FromContext(ctx)
	validationErrors := ValidateForLocale(candidate, locale)
	if len(validationErrors) > 0 {
		return nil, validationErrors, nil
	}
	// 守卫扫描有预算：跨租户读取慢于单次库读时按超时放弃保存（fail closed），
	// 不让配置写锁与平台写事务被无限期占用。
	consumerCtx, cancelConsumer := context.WithTimeout(ctx, service.guardBudget())
	consumerErrors, err := service.checkConsumerDependencies(consumerCtx, candidate)
	cancelConsumer()
	if err != nil {
		return nil, nil, err
	}
	if len(consumerErrors) > 0 {
		return nil, consumerErrors, nil
	}
	// 在途扫描和快照提交与派发意图写入共用平台库锁，消费者扫描不占用此锁。
	guardCtx, cancelGuard := context.WithTimeout(ctx, service.guardBudget())
	defer cancelGuard()
	snapshot, err := service.repository.SaveGuardedCheck(guardCtx, StatusRestartRequired, source, candidate, expectedRevision, func(checkCtx context.Context) error {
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
	locale := i18n.FromContext(ctx)
	stranded := []string{}
	for _, consumer := range consumers {
		cli := strings.TrimSpace(consumer.Provider)
		if cli == "" {
			cli = strings.TrimSpace(candidate.AgentRunner.Provider)
		}
		if !CLISupportedBySlots(cli, candidate.AgentRunner.Connections) {
			stranded = append(stranded, i18n.Text(locale, i18n.KeyConfigurationConsumerEntry, consumer.TenantID, cli))
		}
	}
	if len(stranded) == 0 {
		return nil, nil
	}
	separator := i18n.Text(locale, i18n.KeyCommonListSeparator)
	return ValidationErrors{
		"agent_runner.connections": i18n.Text(locale, i18n.KeyConfigurationConsumerStranded, strings.Join(stranded, separator)),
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
