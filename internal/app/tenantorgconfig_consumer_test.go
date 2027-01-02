package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"sdlc-coordinator/internal/configuration"
	"sdlc-coordinator/internal/controlplane"
	"sdlc-coordinator/internal/orgconfig"
	"sdlc-coordinator/internal/store"

	"go.uber.org/zap"
)

func newConsumerGuardTestPool(t *testing.T, runnerConfigs ...orgconfig.RunnerConfig) (*enginePool, []uint) {
	t.Helper()
	ctx := context.Background()
	controlDB, err := store.Open("file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "control.db")) + "?_busy_timeout=5000")
	if err != nil {
		t.Fatalf("open control db: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := controlDB.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	controlRepo := controlplane.NewRepository(controlDB)
	if err := controlRepo.Migrate(); err != nil {
		t.Fatalf("migrate control plane: %v", err)
	}
	pool := newEnginePool(nil, controlplane.NewService(controlRepo), engineShared{}, zap.NewNop())
	ids := make([]uint, 0, len(runnerConfigs))
	for index, runnerConfig := range runnerConfigs {
		orgDB := newOrgConfigTestDB(t)
		if _, err := orgconfig.NewStore(orgDB).Save(ctx, orgconfig.Config{
			CodeHost: configuration.CodeHostConfig{Provider: "gitlab", BaseURL: "https://gitlab.example.com"},
			Runner:   runnerConfig,
		}, 0); err != nil {
			t.Fatalf("save org config: %v", err)
		}
		tenant := &controlplane.Tenant{
			Slug: fmt.Sprintf("consumer-%d", index), DisplayName: fmt.Sprintf("Consumer %d", index),
			Status: controlplane.TenantStatusActive,
		}
		if err := controlRepo.CreateTenant(ctx, tenant); err != nil {
			t.Fatalf("create tenant: %v", err)
		}
		pool.engines[tenant.ID] = &tenantEngine{
			tenantID: tenant.ID, orgConfig: orgconfig.NewProvider(orgDB), logger: zap.NewNop(),
		}
		ids = append(ids, tenant.ID)
	}
	return pool, ids
}

func newConsumerGuardConfigurationService(t *testing.T, guard configuration.ConsumerGuard) *configuration.Service {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open("file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "configuration.db")) + "?_busy_timeout=5000")
	if err != nil {
		t.Fatalf("open configuration db: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	repository := configuration.NewRepository(db)
	if err := repository.Migrate(); err != nil {
		t.Fatalf("migrate configuration repository: %v", err)
	}
	initial := configuration.RuntimeConfig{
		AgentRunner: configuration.AgentRunnerConfig{
			ServiceURL: "http://agent-runner:8081",
			Provider:   "codex-cli",
			Connections: map[string]configuration.ConnectionSlot{
				configuration.APIFormatAnthropicMessages: {BaseURL: "https://anthropic.example", APIKey: "synthetic-anthropic-key", Model: "anthropic-model"},
				configuration.APIFormatOpenAIResponses:   {BaseURL: "https://responses.example", APIKey: "synthetic-responses-key", Model: "responses-model"},
			},
			Effort: "high", TaskTimeout: "45m",
		},
		Scheduler: configuration.SchedulerConfig{
			Enabled: true, Interval: "45s", CallbackBaseURL: "https://coordinator.example.com",
			DispatchLimit: 1, PollLimit: 5, ReconciliationLimit: 5,
			FinalizationLimit: 5, RecoveryLimit: 5, EffectLimit: 5,
		},
	}
	saved, err := repository.Save(ctx, configuration.StatusReady, configuration.SourceUI, initial)
	if err != nil {
		t.Fatalf("seed runtime configuration: %v", err)
	}
	service := configuration.NewService(repository, configuration.Resolution{
		Mode: configuration.ModeReady, Prefill: initial, Snapshot: saved,
	})
	service.SetConsumerGuard(guard)
	return service
}

func TestRunnerConsumerGuardReportsDeduplicatedDefaultAndRoleProviders(t *testing.T) {
	pool, tenantIDs := newConsumerGuardTestPool(t,
		orgconfig.RunnerConfig{
			Provider: " codex-cli ",
			RoleProviders: orgconfig.RoleProviderConfig{
				Developer: "claude-cli", Reviewer: " codex-cli ", Tester: "claude-cli ",
			},
		},
		orgconfig.RunnerConfig{
			RoleProviders: orgconfig.RoleProviderConfig{
				Developer: "claude-cli", Reviewer: "claude-cli", Tester: " ",
			},
		},
	)
	consumers, err := (runnerConsumerGuard{pool: pool}).ListRunnerConsumers(context.Background())
	if err != nil {
		t.Fatalf("list runner consumers: %v", err)
	}
	expected := []configuration.ConsumerDependency{
		{TenantID: tenantIDs[0], Provider: "codex-cli"},
		{TenantID: tenantIDs[0], Provider: "claude-cli"},
		{TenantID: tenantIDs[1], Provider: ""},
		{TenantID: tenantIDs[1], Provider: "claude-cli"},
	}
	if len(consumers) != len(expected) {
		t.Fatalf("consumers = %#v, want %#v", consumers, expected)
	}
	counts := map[configuration.ConsumerDependency]int{}
	for _, consumer := range consumers {
		counts[consumer]++
	}
	for _, want := range expected {
		if counts[want] != 1 {
			t.Fatalf("consumer %#v count = %d in %#v", want, counts[want], consumers)
		}
	}
}

func TestRunnerConsumerGuardBlocksRemovingRoleProviderSlot(t *testing.T) {
	cases := []struct {
		name   string
		runner orgconfig.RunnerConfig
	}{
		{
			name: "empty organization default with role override",
			runner: orgconfig.RunnerConfig{
				RoleProviders: orgconfig.RoleProviderConfig{Reviewer: "claude-cli"},
			},
		},
		{
			name: "codex organization default with role override",
			runner: orgconfig.RunnerConfig{
				Provider:      "codex-cli",
				RoleProviders: orgconfig.RoleProviderConfig{Developer: "claude-cli"},
			},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			pool, tenantIDs := newConsumerGuardTestPool(t, testCase.runner)
			service := newConsumerGuardConfigurationService(t, runnerConsumerGuard{pool: pool})
			candidate := service.Get().Config
			delete(candidate.AgentRunner.Connections, configuration.APIFormatAnthropicMessages)
			expectedRevision := uint64(1)
			result, validationErrors, err := service.Update(context.Background(), configuration.UpdateRequest{
				Config:           candidate,
				ExpectedRevision: &expectedRevision,
			})
			if err != nil {
				t.Fatalf("slot removal must return field errors, got %v", err)
			}
			if result != nil || !validationErrors.Has("agent_runner.connections") {
				t.Fatalf("removing claude-cli slot must be blocked: result=%#v validation=%#v", result, validationErrors)
			}
			message := validationErrors["agent_runner.connections"]
			if !strings.Contains(message, fmt.Sprint(tenantIDs[0])) || !strings.Contains(message, "claude-cli") {
				t.Fatalf("blocked message must name tenant and claude-cli: %q", message)
			}
		})
	}
}
