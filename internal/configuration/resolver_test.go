package configuration

import (
	"context"
	"strings"
	"testing"
	"time"

	"encoding/json"
	"sdlc-coordinator/internal/config"
)

// TestResolverKeepsSetupPendingWhenLegacyEnvLacksSlots 槽位化后 env 导入不再
// 能产出可用接入（Connections 置空），首启校验失败不落快照，停在 setup_pending
// 等 UI 按新 schema 重新配置。
func TestResolverKeepsSetupPendingWhenLegacyEnvLacksSlots(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)
	resolver := NewResolver(repository)

	result := resolver.Resolve(context.Background(), testBootstrapConfig(), completeLegacyConfig())

	if result.Mode != ModeSetupPending || result.Snapshot != nil {
		t.Fatalf("legacy environment without slots must stay setup pending: %#v", result)
	}
	if result.Prefill.AgentRunner.ServiceURL != "http://agent-runner:8081" {
		t.Fatalf("prefill was not preserved: %#v", result.Prefill)
	}
	if _, err := repository.Latest(context.Background()); err != ErrSnapshotNotFound {
		t.Fatalf("failed validation must not create a snapshot, got %v", err)
	}
}

func TestResolverIgnoresLegacyEnvironmentWhenSnapshotExists(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)
	persisted := validRuntimeConfig()
	persistedSlot := persisted.AgentRunner.Connections[APIFormatOpenAIResponses]
	persistedSlot.Model = "sqlite-model"
	persisted.AgentRunner.Connections[APIFormatOpenAIResponses] = persistedSlot
	if _, err := repository.Save(context.Background(), StatusReady, SourceUI, persisted); err != nil {
		t.Fatalf("seed snapshot: %v", err)
	}
	legacy := completeLegacyConfig()

	result := NewResolver(repository).Resolve(context.Background(), testBootstrapConfig(), legacy)

	if result.Mode != ModeReady || result.Prefill.AgentRunner.Connections[APIFormatOpenAIResponses].Model != persistedSlot.Model {
		t.Fatalf("legacy environment overrode SQLite: %#v", result)
	}
	if result.Snapshot == nil || result.Snapshot.Revision != 1 || result.Snapshot.Source != SourceUI {
		t.Fatalf("unexpected snapshot: %#v", result.Snapshot)
	}
}

func TestResolverRetainsDeploymentCredentialsOutsideSnapshots(t *testing.T) {
	for _, existingSnapshot := range []bool{false, true} {
		t.Run(map[bool]string{false: "environment_import", true: "existing_snapshot"}[existingSnapshot], func(t *testing.T) {
			repository := newConfigurationRepositoryTestDB(t)
			if existingSnapshot {
				if _, err := repository.Save(context.Background(), StatusReady, SourceUI, validRuntimeConfig()); err != nil {
					t.Fatal(err)
				}
			}
			deployment := completeLegacyConfig()
			deployment.AgentRunner.InternalToken = "deployment-runner-token"
			deployment.ResultChannelSecret = strings.Repeat("ab", 32)
			result := NewResolver(repository).Resolve(context.Background(), testBootstrapConfig(), deployment)
			if !existingSnapshot {
				if result.Mode != ModeSetupPending || result.Snapshot != nil {
					t.Fatalf("environment-only start must stay setup pending without a snapshot: %#v", result)
				}
			} else {
				if result.Mode != ModeReady || result.EffectiveConfig.AgentRunner.InternalToken != deployment.AgentRunner.InternalToken || result.EffectiveConfig.ResultChannelSecret != deployment.ResultChannelSecret {
					t.Fatal("deployment credentials were lost while resolving runtime configuration")
				}
			}
			var records []SnapshotRecord
			if err := repository.db.Find(&records).Error; err != nil {
				t.Fatal(err)
			}
			for _, record := range records {
				if strings.Contains(record.PayloadJSON, deployment.AgentRunner.InternalToken) || strings.Contains(record.PayloadJSON, deployment.ResultChannelSecret) {
					t.Fatal("deployment credentials must not be stored in runtime snapshots")
				}
			}
		})
	}
}

func TestResolverReturnsSetupPendingWithPartialLegacyPrefill(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)
	legacy := config.Config{
		AgentRunner: config.AgentRunnerSettings{
			ServiceURL: "http://agent-runner:8081",
			Provider:   "claude-cli",
		},
		Scheduler: completeLegacyConfig().Scheduler,
	}

	result := NewResolver(repository).Resolve(context.Background(), testBootstrapConfig(), legacy)

	if result.Mode != ModeSetupPending || result.Snapshot != nil {
		t.Fatalf("unexpected resolution: %#v", result)
	}
	if result.Prefill.AgentRunner.ServiceURL != legacy.AgentRunner.ServiceURL {
		t.Fatalf("partial values were not preserved for prefill: %#v", result.Prefill)
	}
	if _, err := repository.Latest(context.Background()); err != ErrSnapshotNotFound {
		t.Fatalf("partial legacy config must not create snapshot, got %v", err)
	}
}

func TestResolverMovesSavedRestartRequiredSnapshotToReadyOnNewProcess(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)
	saved, err := repository.Save(context.Background(), StatusRestartRequired, SourceUI, validRuntimeConfig())
	if err != nil {
		t.Fatalf("seed snapshot: %v", err)
	}

	result := NewResolver(repository).Resolve(context.Background(), testBootstrapConfig(), config.Config{})

	if result.Mode != ModeReady || result.Snapshot == nil || result.Snapshot.Revision != saved.Revision || result.Snapshot.Status != StatusReady || result.Snapshot.AppliedAt == nil {
		t.Fatalf("saved configuration was not marked applied: %#v", result)
	}
}

func TestResolverRejectsActivationOfSupersededSnapshot(t *testing.T) {
	repo := newConfigurationRepositoryTestDB(t)
	ctx := context.Background()
	pending, err := repo.Save(ctx, StatusRestartRequired, SourceUI, validRuntimeConfig())
	if err != nil {
		t.Fatal(err)
	}
	resolver := NewResolver(repo)
	resolver.now = func() time.Time {
		newer := validRuntimeConfig()
		newer.Scheduler.DispatchLimit++
		if _, err := repo.SaveGuarded(ctx, StatusRestartRequired, SourceUI, newer, pending.Revision); err != nil {
			t.Fatal(err)
		}
		return time.Now()
	}
	result := resolver.Resolve(ctx, testBootstrapConfig(), config.Config{})
	if result.Mode == ModeReady {
		t.Fatal("startup built a ready engine from a snapshot superseded during activation")
	}
	record, err := repo.GetRecord(ctx, pending.Revision)
	if err != nil || record.Status != string(StatusRestartRequired) {
		t.Fatalf("superseded revision was marked applied: %v", err)
	}
}

func TestStartupRejectsLegacyPayload(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)
	if err := repository.db.Create(&SnapshotRecord{
		Revision: 1,
		Status:   string(StatusReady),
		Source:   string(SourceUI),
		PayloadJSON: `{"agent_runner":{"service_url":"http://agent-runner:8081","provider":"pi-cli",` +
			`"pi_api":"openai-completions","provider_base_url":"https://gateway.example","api_key":"legacy-key",` +
			`"model":"legacy-model","effort":"high","task_timeout":"45m"},"scheduler":{}}`,
	}).Error; err != nil {
		t.Fatalf("seed legacy payload: %v", err)
	}

	result := NewResolver(repository).Resolve(context.Background(), testBootstrapConfig(), config.Config{})

	if result.Mode != ModeConfigurationError || result.Snapshot == nil {
		t.Fatalf("legacy payload must fail startup into configuration_error, got %#v", result)
	}
	if !strings.Contains(result.ConfigurationError, "validation") || !strings.Contains(result.ConfigurationError, "重新配置") {
		t.Fatalf("configuration error must be readable about reconfiguration: %q", result.ConfigurationError)
	}
}

func TestResolverReturnsConfigurationErrorForInvalidStoredSnapshot(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)
	invalid := validRuntimeConfig()
	invalid.AgentRunner.Provider = "gemini-cli"
	if _, err := repository.Save(context.Background(), StatusReady, SourceUI, invalid); err != nil {
		t.Fatalf("seed invalid snapshot: %v", err)
	}

	result := NewResolver(repository).Resolve(context.Background(), testBootstrapConfig(), completeLegacyConfig())

	if result.Mode != ModeConfigurationError || result.Snapshot == nil || !strings.Contains(result.ConfigurationError, "validation") {
		t.Fatalf("unexpected invalid snapshot resolution: %#v", result)
	}
	if result.EffectiveConfig.AgentRunner.Provider != "" {
		t.Fatal("invalid stored snapshot must not assemble runtime config")
	}
}

func testBootstrapConfig() config.BootstrapConfig {
	return config.BootstrapConfig{
		HTTPAddr:    ":8080",
		DatabaseDSN: "file:test.db",
		LogLevel:    "info",
		LogDir:      "logs",
		Environment: "test",
	}
}

func completeLegacyConfig() config.Config {
	effective, err := ToEffectiveConfig(testBootstrapConfig(), validRuntimeConfig())
	if err != nil {
		panic(err)
	}
	return effective
}

func legacyControlPlane() config.ControlPlaneSettings {
	return config.ControlPlaneSettings{
		DSN:                "file:/app/data/control-plane.db?_foreign_keys=on",
		SuperAdminUsername: "seed-root",
		SuperAdminPassword: "seed-pass-not-default",
		SuperAdminReset:    true,
	}
}

func assertEffectiveControlPlane(t *testing.T, got config.ControlPlaneSettings, want config.ControlPlaneSettings) {
	t.Helper()
	if got.DSN != want.DSN || got.SuperAdminUsername != want.SuperAdminUsername ||
		got.SuperAdminPassword != want.SuperAdminPassword || got.SuperAdminReset != want.SuperAdminReset {
		t.Fatalf("EffectiveConfig.ControlPlane mismatch: got %#v want %#v", got, want)
	}
}

// TestResolverReadyExistingSnapshotCarriesLegacyControlPlane 锁定 ready 路径
// 一：库中已有运行时快照时，控制面配置仍从 legacy（env）回填。控制面是基础
// 设施配置，不进快照 schema；丢弃会让生产永远落到内存库且不建种子超管。
func TestResolverReadyExistingSnapshotCarriesLegacyControlPlane(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)
	if _, err := repository.Save(context.Background(), StatusReady, SourceUI, validRuntimeConfig()); err != nil {
		t.Fatalf("seed snapshot: %v", err)
	}
	legacy := completeLegacyConfig()
	legacy.ControlPlane = legacyControlPlane()

	result := NewResolver(repository).Resolve(context.Background(), testBootstrapConfig(), legacy)

	if result.Mode != ModeReady {
		t.Fatalf("unexpected resolution: %#v", result)
	}
	assertEffectiveControlPlane(t, result.EffectiveConfig.ControlPlane, legacy.ControlPlane)
}

// TestResolverFirstStartFromLegacyEnvStaysSetupPending 槽位化后首启不再从 env
// 自动落 ready 快照：FromLegacyConfig 无接入槽位，校验失败不落库，停在
// setup_pending 等待 UI 配置；此前"首启即 ready"的路径随之消失。
func TestResolverFirstStartFromLegacyEnvStaysSetupPending(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)
	legacy := completeLegacyConfig()
	legacy.ControlPlane = legacyControlPlane()

	result := NewResolver(repository).Resolve(context.Background(), testBootstrapConfig(), legacy)

	if result.Mode != ModeSetupPending || result.Snapshot != nil {
		t.Fatalf("first start from legacy env must stay setup pending: %#v", result)
	}
	if _, err := repository.Latest(context.Background()); err != ErrSnapshotNotFound {
		t.Fatalf("setup pending must not create a snapshot, got %v", err)
	}
}

// TestFromLegacyConfigDropsWebhookSecretChannel 锁定全局 secret 通道退役:
// env 直配(CODEHOST_WEBHOOK_SECRET/GITLAB_WEBHOOK_SECRET)经 Load→FromLegacyConfig
// 导入链被忽略,验签凭据唯一归属注册仓,env 导入不再产生任何 webhook secret。
func TestFromLegacyConfigDropsWebhookSecretChannel(t *testing.T) {
	t.Setenv("GITLAB_WEBHOOK_SECRET", "old-secret")
	t.Setenv("CODEHOST_WEBHOOK_SECRET", "new-secret")
	runtime, err := FromLegacyConfig(config.Load())
	if err != nil {
		t.Fatalf("import legacy config: %v", err)
	}
	encoded, err := json.Marshal(ApplyDefaults(runtime))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "new-secret") || strings.Contains(string(encoded), "old-secret") ||
		strings.Contains(string(encoded), "webhook_secret") {
		t.Fatalf("legacy webhook secret channel was re-emitted: %s", encoded)
	}
}
