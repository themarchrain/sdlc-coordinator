package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"sdlc-coordinator/internal/adapters/agentrunner"
	"sdlc-coordinator/internal/config"
	"sdlc-coordinator/internal/configuration"
	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/orchestrator"
	"sdlc-coordinator/internal/orgconfig"
	"sdlc-coordinator/internal/registeredrepo"
	"sdlc-coordinator/internal/runner"
	"sdlc-coordinator/internal/runnerpool"
	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/workspaceproto"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/gorm"
)

func newOrgConfigTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := store.Open("file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "orgconfig.db")) + "?_busy_timeout=5000")
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	if err := orgconfig.NewStore(db).Migrate(); err != nil {
		t.Fatalf("migrate org config: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

func TestTenantEffectExecutorFollowsConfigSaves(t *testing.T) {
	db := newOrgConfigTestDB(t)
	ctx := context.Background()
	executor := newTenantEffectExecutor(orgconfig.NewProvider(db), zap.NewNop(), 1)

	if executor.EffectExecutionEnabled(ctx) {
		t.Fatalf("executor must be disabled without org config")
	}

	_, err := orgconfig.NewStore(db).Save(ctx, orgconfig.Config{
		CodeHost: configuration.CodeHostConfig{Provider: "gitlab", BaseURL: "https://gitlab.example.com"},
		IM:       configuration.IMConfig{Provider: "feishu", Feishu: configuration.IMFeishuConfig{WebhookURL: "https://example.com/hook"}},
	}, 0)
	if err != nil {
		t.Fatalf("save org config: %v", err)
	}
	if !executor.EffectExecutionEnabled(ctx) {
		t.Fatalf("executor did not observe the save")
	}

	// 换回未配置渠道：执行器回落未启用，效果留在队列等待重放。
	_, err = orgconfig.NewStore(db).Save(ctx, orgconfig.Config{
		CodeHost: configuration.CodeHostConfig{Provider: "gitlab", BaseURL: "https://gitlab.example.com"},
	}, 1)
	if err != nil {
		t.Fatalf("second save: %v", err)
	}
	if executor.EffectExecutionEnabled(ctx) {
		t.Fatalf("executor stayed enabled after the channel was removed")
	}
}

func TestTenantReviewerMentionsProviderFollowsConfigSaves(t *testing.T) {
	db := newOrgConfigTestDB(t)
	ctx := context.Background()
	provider := tenantReviewerMentionsProvider(orgconfig.NewProvider(db), zap.NewNop(), 1)

	if mentions := provider(ctx); len(mentions) != 0 {
		t.Fatalf("mentions must be empty without org config: %#v", mentions)
	}

	_, err := orgconfig.NewStore(db).Save(ctx, orgconfig.Config{
		CodeHost: configuration.CodeHostConfig{Provider: "gitlab", BaseURL: "https://gitlab.example.com"},
		IM:       configuration.IMConfig{Provider: "telegram", Telegram: configuration.IMTelegramConfig{BotToken: "t"}, ReviewerMentions: []string{"alice"}},
	}, 0)
	if err != nil {
		t.Fatalf("save org config: %v", err)
	}
	if mentions := provider(ctx); len(mentions) != 1 || mentions[0] != "alice" {
		t.Fatalf("mentions did not observe the save: %#v", mentions)
	}
}

func TestTenantWebhookViewRejectsColdConfigReadAndDegradesWhenWarm(t *testing.T) {
	db := newOrgConfigTestDB(t)
	ctx := context.Background()
	engine := &tenantEngine{orgConfig: orgconfig.NewProvider(db), logger: zap.NewNop(), tenantID: 1}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("raw db handle: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	// 冷启动首读失败:没有可降级的已知配置,必须拒收让平台重试。
	if _, err := engine.tenantWebhookView(ctx); err == nil {
		t.Fatalf("cold failed read must reject the view, got nil error")
	}
}

func TestTenantWebhookViewDegradesToLastKnownConfigWhenWarm(t *testing.T) {
	db := newOrgConfigTestDB(t)
	ctx := context.Background()
	engine := &tenantEngine{orgConfig: orgconfig.NewProvider(db), logger: zap.NewNop(), tenantID: 1}

	if _, err := orgconfig.NewStore(db).Save(ctx, orgconfig.Config{
		CodeHost: configuration.CodeHostConfig{Provider: "gitlab", BaseURL: "https://gitlab.example.com", ReworkAllowedUserIDs: []string{"7"}},
	}, 0); err != nil {
		t.Fatalf("save org config: %v", err)
	}
	if _, err := engine.orgConfig.Get(ctx); err != nil {
		t.Fatalf("warm read: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("raw db handle: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	// 已有已知快照:降级用旧值组装视图,而不是拒收。
	view, err := engine.tenantWebhookView(ctx)
	if err != nil || view == nil {
		t.Fatalf("warm degraded read must still build a view, got %v", err)
	}
}

func TestTenantReworkAllowlistLookupFollowsConfigSaves(t *testing.T) {
	db := newOrgConfigTestDB(t)
	lookup := tenantReworkAllowlistLookup(orgconfig.NewProvider(db), zap.NewNop(), 1)

	if ids := lookup(context.Background()); len(ids) != 0 {
		t.Fatalf("allowlist must be empty without org config: %#v", ids)
	}

	_, err := orgconfig.NewStore(db).Save(context.Background(), orgconfig.Config{
		CodeHost: configuration.CodeHostConfig{Provider: "gitlab", BaseURL: "https://gitlab.example.com", ReworkAllowedUserIDs: []string{"7", "9"}},
	}, 0)
	if err != nil {
		t.Fatalf("save org config: %v", err)
	}
	ids := lookup(context.Background())
	if len(ids) != 2 || ids[0] != 7 || ids[1] != 9 {
		t.Fatalf("allowlist did not observe the save: %#v", ids)
	}
}

func TestTenantRunnerProviderLookupFollowsConfigSaves(t *testing.T) {
	db := newOrgConfigTestDB(t)
	ctx := context.Background()
	lookup := tenantRunnerProviderLookup(orgconfig.NewProvider(db), zap.NewNop(), 1)

	// 未配置 = 两字段空串,调用方回落系统默认。
	if selection := lookup(ctx); selection.Provider != "" || selection.Effort != "" {
		t.Fatalf("runner selection must be empty without org config: %#v", selection)
	}

	if _, err := orgconfig.NewStore(db).Save(ctx, orgconfig.Config{
		CodeHost: configuration.CodeHostConfig{Provider: "gitlab", BaseURL: "https://gitlab.example.com"},
		Runner:   orgconfig.RunnerConfig{Provider: "codex-cli", Effort: "high", TaskTimeout: "45m"},
	}, 0); err != nil {
		t.Fatalf("save org config: %v", err)
	}
	selection := lookup(ctx)
	if selection.Provider != "codex-cli" || selection.Effort != "high" || selection.TaskTimeout != 45*time.Minute {
		t.Fatalf("runner selection did not observe the save: %#v", selection)
	}

	// 坏值只可能是历史脏数据(保存链已按区间校验):记日志并按未配置回落。
	if _, err := orgconfig.NewStore(db).Save(ctx, orgconfig.Config{
		CodeHost: configuration.CodeHostConfig{Provider: "gitlab", BaseURL: "https://gitlab.example.com"},
		Runner:   orgconfig.RunnerConfig{TaskTimeout: "not-a-duration"},
	}, 1); err != nil {
		t.Fatalf("save org config with bad timeout: %v", err)
	}
	if bad := lookup(ctx); bad.TaskTimeout != 0 {
		t.Fatalf("unparsable timeout must fall back to zero, got %s", bad.TaskTimeout)
	}
}

func TestTenantRunnerProviderLookupForRolePrefersRoleEffort(t *testing.T) {
	db := newOrgConfigTestDB(t)
	ctx := context.Background()
	if _, err := orgconfig.NewStore(db).Save(ctx, orgconfig.Config{
		CodeHost: configuration.CodeHostConfig{Provider: "gitlab", BaseURL: "https://gitlab.example.com"},
		Runner: orgconfig.RunnerConfig{
			Provider:    "codex-cli",
			Effort:      "medium",
			RoleEfforts: orgconfig.RoleEffortConfig{Developer: "high", Reviewer: "xhigh", Tester: "low"},
			TaskTimeout: "45m",
		},
	}, 0); err != nil {
		t.Fatalf("save org config: %v", err)
	}
	provider := orgconfig.NewProvider(db)

	for role, want := range map[string]string{
		"DeveloperWorker": "high",
		"ReviewerWorker":  "xhigh",
		"TesterWorker":    "low",
	} {
		selection := tenantRunnerProviderLookupForRole(provider, zap.NewNop(), 1, role)(ctx)
		if selection.Provider != "codex-cli" || selection.Effort != want || selection.TaskTimeout != 45*time.Minute {
			t.Fatalf("runner selection for %s = %+v, want effort %q", role, selection, want)
		}
	}

	generic := tenantRunnerProviderLookup(provider, zap.NewNop(), 1)(ctx)
	if generic.Provider != "codex-cli" || generic.Effort != "medium" || generic.TaskTimeout != 45*time.Minute {
		t.Fatalf("generic runner selection = %+v, want common effort medium", generic)
	}
	if unknown := tenantRunnerProviderLookupForRole(provider, zap.NewNop(), 1, "UnknownWorker")(ctx); unknown.Effort != "medium" {
		t.Fatalf("unknown role must fall back to common effort, got %+v", unknown)
	}
}

func TestTenantRunnerProviderLookupForRoleFallsBackToCommonEffort(t *testing.T) {
	db := newOrgConfigTestDB(t)
	ctx := context.Background()
	if _, err := orgconfig.NewStore(db).Save(ctx, orgconfig.Config{
		CodeHost: configuration.CodeHostConfig{Provider: "gitlab", BaseURL: "https://gitlab.example.com"},
		Runner:   orgconfig.RunnerConfig{Provider: "codex-cli", Effort: "medium", RoleEfforts: orgconfig.RoleEffortConfig{Developer: "high"}},
	}, 0); err != nil {
		t.Fatalf("save org config: %v", err)
	}
	provider := orgconfig.NewProvider(db)

	for role, want := range map[string]string{
		"DeveloperWorker": "high",
		"ReviewerWorker":  "medium",
		"TesterWorker":    "medium",
	} {
		selection := tenantRunnerProviderLookupForRole(provider, zap.NewNop(), 1, role)(ctx)
		if selection.Effort != want {
			t.Fatalf("runner selection for %s effort = %q, want %q", role, selection.Effort, want)
		}
	}

	if _, err := orgconfig.NewStore(db).Save(ctx, orgconfig.Config{
		CodeHost: configuration.CodeHostConfig{Provider: "gitlab", BaseURL: "https://gitlab.example.com"},
		Runner:   orgconfig.RunnerConfig{Provider: "codex-cli"},
	}, 1); err != nil {
		t.Fatalf("save org config without effort: %v", err)
	}
	for _, role := range []string{"DeveloperWorker", "ReviewerWorker", "TesterWorker"} {
		if selection := tenantRunnerProviderLookupForRole(provider, zap.NewNop(), 1, role)(ctx); selection.Effort != "" {
			t.Fatalf("runner selection for %s without any effort must be empty, got %+v", role, selection)
		}
	}
}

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

func TestTenantRunnerProviderLookupForRoleLogsAndReturnsZeroOnReadFailure(t *testing.T) {
	db := newOrgConfigTestDB(t)
	core, observed := observer.New(zapcore.WarnLevel)
	logger := zap.New(core)

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("raw db handle: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	selection := tenantRunnerProviderLookupForRole(orgconfig.NewProvider(db), logger, 7, "DeveloperWorker")(context.Background())
	if selection != (orchestrator.RunnerSelection{}) {
		t.Fatalf("failed org config read must produce zero selection, got %+v", selection)
	}
	entries := observed.FilterMessage("load tenant runtime config for runner selection failed").All()
	if len(entries) != 1 {
		t.Fatalf("failed org config read must log a warning, got %+v", observed.All())
	}
	if entries[0].ContextMap()["tenant_id"] != uint64(7) {
		t.Fatalf("warning must carry tenant id, got %+v", entries[0].ContextMap())
	}
}

func TestTenantEnginePinnedEffortSurvivesRoleEffortConfigOnReplay(t *testing.T) {
	const (
		runID  = "run-pinned-effort"
		taskID = "task-pinned-effort"
	)
	ctx := context.Background()
	var (
		mu      sync.Mutex
		creates []runner.CreateExecutionRequest
		created runner.Execution
	)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/internal/workspace/prepare":
			var req workspaceproto.PrepareRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode workspace prepare: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(workspaceproto.PrepareResult{
				OperationID: req.OperationID, RunID: req.RunID, WorkspacePath: "/work/" + req.RunID,
				BaselineSHA: strings.Repeat("a", 40), DeliveryBranch: req.DeliveryBranch,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/internal/workspace/bundle":
			var req workspaceproto.TaskBundleRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode task bundle: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(workspaceproto.TaskBundleResult{OperationID: req.OperationID, WorkspacePath: "/work/" + req.RunID})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/executions":
			var req runner.CreateExecutionRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode execution request: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			hash, err := runner.RequestHash(req)
			if err != nil {
				t.Errorf("hash execution request: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			creates = append(creates, req)
			created = runner.Execution{
				ExecutionID: req.ExecutionID, TaskID: req.TaskID, Role: req.Role,
				Provider: req.Provider.Name, RequestHash: hash, Status: runner.StatusRunning,
			}
			execution := created
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(execution)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/executions/"+runID:
			mu.Lock()
			execution := created
			mu.Unlock()
			if execution.ExecutionID == "" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(execution)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/executions/"+runID+"/events":
			_, _ = w.Write([]byte(`{"items":[]}`))
		default:
			t.Errorf("unexpected Runner request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer remote.Close()

	db := openRecoveryTenantDB(t)
	if _, err := orgconfig.NewStore(db).Save(ctx, orgconfig.Config{
		CodeHost: configuration.CodeHostConfig{Provider: "github", BaseURL: "https://forge.example"},
		Runner: orgconfig.RunnerConfig{
			Provider:    "codex-cli",
			Effort:      "low",
			RoleEfforts: orgconfig.RoleEffortConfig{Developer: "high", Reviewer: "high", Tester: "high"},
		},
	}, 0); err != nil {
		t.Fatalf("save org config: %v", err)
	}
	repoID := "pinned-effort-repo"
	if err := registeredrepo.NewStore(db).Create(ctx, &registeredrepo.RegisteredRepository{
		RepositoryID: repoID, DisplayName: "Pinned effort", Provider: "github", BaseURL: "https://forge.example",
		PathWithNamespace: "group/project", Status: registeredrepo.StatusEnabled,
	}); err != nil {
		t.Fatalf("create registered repository: %v", err)
	}
	currentRun := runID
	if err := db.Create(&model.Task{
		TaskID: taskID, DedupeKey: taskID, Type: "develop_from_issue", Role: "DeveloperWorker",
		TargetRepo: "group/project", SourceRepo: "group/project", RepositoryID: &repoID,
		DeliveryBranch: "agent/pinned-effort", Status: model.TaskStatusRunning, CurrentRunID: &currentRun,
		ContextJSON: `{"project":{"path":"group/project"},"repos":[{"name":"project","url":"https://forge.example/group/project.git","branch":"main","access":"writable"}]}`,
	}).Error; err != nil {
		t.Fatalf("create task: %v", err)
	}
	if err := db.Create(&model.Run{
		RunID: runID, TaskID: taskID, WorkerRole: "DeveloperWorker",
		Status: model.RunStatusRunning, RunnerEndpoint: remote.URL, Effort: "medium",
	}).Error; err != nil {
		t.Fatalf("create run: %v", err)
	}

	settings := config.AgentRunnerSettings{
		ServiceURL: remote.URL, Provider: "codex-cli", ProviderConfigRevision: 1,
		Connections: map[string]config.ConnectionSettings{
			configuration.APIFormatOpenAIResponses: {
				BaseURL: "https://responses.example", APIKey: "synthetic-responses-key", Model: "responses-model",
			},
		},
	}
	engine, err := buildTenantEngine(db, 7, engineShared{
		cfg: config.Config{AgentRunner: settings}, logger: zap.NewNop(),
		defaultRunner: agentrunner.NewClient(remote.URL, nil),
		poolSource:    runnerpool.NewControlPlanePoolSource(nil, []string{remote.URL}),
		runnerClientFactory: func(endpoint string) orchestrator.ReviewerRunnerClient {
			return agentrunner.NewClient(endpoint, nil)
		},
		resultTokenSecret: []byte("synthetic-test-result-channel-secret"),
	})
	if err != nil {
		t.Fatalf("build tenant engine: %v", err)
	}
	if _, err := engine.orch.ReconcileDeveloperRunner(ctx, runID); err != nil {
		t.Fatalf("reconcile developer runner: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(creates) != 1 {
		t.Fatalf("expected one replayed create request, got %d", len(creates))
	}
	replayed := creates[0]
	if replayed.Provider.Name != "codex-cli" || replayed.Provider.Effort != "medium" {
		t.Fatalf("replayed create must keep pinned effort and resolve provider from role lookup, got %+v", replayed.Provider)
	}
}
