package app

import (
	"context"
	"testing"
	"time"

	"sdlc-coordinator/internal/configuration"
	"sdlc-coordinator/internal/orgconfig"

	"go.uber.org/zap"
)

func TestTenantRunnerProviderLookupForRoleResolvesProviderAndEffortIndependently(t *testing.T) {
	db := newOrgConfigTestDB(t)
	ctx := context.Background()
	if _, err := orgconfig.NewStore(db).Save(ctx, orgconfig.Config{
		CodeHost: configuration.CodeHostConfig{Provider: "gitlab", BaseURL: "https://gitlab.example.com"},
		Runner: orgconfig.RunnerConfig{
			Provider: "pi-cli",
			Effort:   "medium",
			RoleProviders: orgconfig.RoleProviderConfig{
				Developer: "codex-cli",
				Reviewer:  "claude-cli",
			},
			RoleEfforts: orgconfig.RoleEffortConfig{Developer: "high", Reviewer: "xhigh"},
			TaskTimeout: "45m",
		},
	}, 0); err != nil {
		t.Fatalf("save org config: %v", err)
	}
	provider := orgconfig.NewProvider(db)

	expected := map[string]struct {
		provider string
		effort   string
	}{
		"DeveloperWorker": {provider: "codex-cli", effort: "high"},
		"ReviewerWorker":  {provider: "claude-cli", effort: "xhigh"},
		"TesterWorker":    {provider: "pi-cli", effort: "medium"},
	}
	for role, want := range expected {
		selection := tenantRunnerProviderLookupForRole(provider, zap.NewNop(), 1, role)(ctx)
		if selection.Provider != want.provider || selection.Effort != want.effort || selection.TaskTimeout != 45*time.Minute {
			t.Fatalf("runner selection for %s = %+v, want provider %q effort %q", role, selection, want.provider, want.effort)
		}
	}
	generic := tenantRunnerProviderLookup(provider, zap.NewNop(), 1)(ctx)
	if generic.Provider != "pi-cli" || generic.Effort != "medium" {
		t.Fatalf("generic runner selection = %+v, want organization defaults", generic)
	}
}

func TestTenantRunnerProviderLookupForRoleResolvesTaskTimeoutPerRole(t *testing.T) {
	db := newOrgConfigTestDB(t)
	ctx := context.Background()
	if _, err := orgconfig.NewStore(db).Save(ctx, orgconfig.Config{
		CodeHost: configuration.CodeHostConfig{Provider: "gitlab", BaseURL: "https://gitlab.example.com"},
		Runner: orgconfig.RunnerConfig{
			TaskTimeout: "45m",
			RoleTaskTimeouts: orgconfig.RoleTaskTimeoutConfig{
				Developer: "90m",
				Reviewer:  "2h",
			},
		},
	}, 0); err != nil {
		t.Fatalf("save org config: %v", err)
	}
	provider := orgconfig.NewProvider(db)

	expected := map[string]time.Duration{
		"DeveloperWorker": 90 * time.Minute,
		"ReviewerWorker":  2 * time.Hour,
		"TesterWorker":    45 * time.Minute,
		"UnknownWorker":   45 * time.Minute,
	}
	for role, want := range expected {
		selection := tenantRunnerProviderLookupForRole(provider, zap.NewNop(), 1, role)(ctx)
		if selection.TaskTimeout != want {
			t.Fatalf("runner selection task timeout for %s = %s, want %s", role, selection.TaskTimeout, want)
		}
	}
	if generic := tenantRunnerProviderLookup(provider, zap.NewNop(), 1)(ctx); generic.TaskTimeout != 45*time.Minute {
		t.Fatalf("generic runner selection task timeout = %s, want 45m", generic.TaskTimeout)
	}

	if _, err := orgconfig.NewStore(db).Save(ctx, orgconfig.Config{
		CodeHost: configuration.CodeHostConfig{Provider: "gitlab", BaseURL: "https://gitlab.example.com"},
		Runner: orgconfig.RunnerConfig{
			TaskTimeout:      "45m",
			RoleTaskTimeouts: orgconfig.RoleTaskTimeoutConfig{Developer: "not-a-duration"},
		},
	}, 1); err != nil {
		t.Fatalf("save org config with bad role timeout: %v", err)
	}
	if selection := tenantRunnerProviderLookupForRole(provider, zap.NewNop(), 1, "DeveloperWorker")(ctx); selection.TaskTimeout != 0 {
		t.Fatalf("bad role timeout must fall back to system default, got %s", selection.TaskTimeout)
	}
	if selection := tenantRunnerProviderLookupForRole(provider, zap.NewNop(), 1, "ReviewerWorker")(ctx); selection.TaskTimeout != 45*time.Minute {
		t.Fatalf("unset role timeout must keep falling back to common timeout, got %s", selection.TaskTimeout)
	}
}
