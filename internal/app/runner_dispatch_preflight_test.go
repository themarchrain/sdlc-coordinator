package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"
	"sdlc-coordinator/internal/adapters/agentrunner"
	"sdlc-coordinator/internal/config"
	"sdlc-coordinator/internal/configuration"
	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/orchestrator"
	"sdlc-coordinator/internal/orgconfig"
	"sdlc-coordinator/internal/registeredrepo"
	"sdlc-coordinator/internal/runner"
	"sdlc-coordinator/internal/workspaceproto"
)

func TestTenantTickPreflightUsesRoleProviderSelection(t *testing.T) {
	const responses = configuration.APIFormatOpenAIResponses
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	platformDB := openAppTestDB(t)
	platformSQL, err := platformDB.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer platformSQL.Close()
	platform := configuration.NewRepository(platformDB)
	if err := platform.Migrate(); err != nil {
		t.Fatal(err)
	}
	var prepares atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /internal/capacity":
			_ = json.NewEncoder(w).Encode(map[string]any{"busy": false, "state": "idle"})
		case "POST /internal/workspace/prepare":
			prepares.Add(1)
			var req workspaceproto.PrepareRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(workspaceproto.PrepareResult{OperationID: req.OperationID, RunID: req.RunID, WorkspacePath: "/work/" + req.RunID, BaselineSHA: strings.Repeat("a", 40), DeliveryBranch: req.DeliveryBranch})
		case "POST /internal/workspace/bundle":
			var req workspaceproto.TaskBundleRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(workspaceproto.TaskBundleResult{OperationID: req.OperationID, WorkspacePath: "/work/" + req.RunID})
		case "POST /api/v1/executions":
			t.Error("unsupported role CLI must be rejected before any execution is created")
			w.WriteHeader(http.StatusInternalServerError)
		default:
			t.Errorf("unexpected Runner request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer remote.Close()
	applied := configuration.RuntimeConfig{
		Scheduler: configuration.SchedulerConfig{CallbackBaseURL: "https://coordinator.example"},
		AgentRunner: configuration.AgentRunnerConfig{
			Provider: "codex-cli",
			Connections: map[string]configuration.ConnectionSlot{
				responses: {BaseURL: "https://responses.example", APIKey: "synthetic-responses-key", Model: "responses-model"},
			},
		},
	}
	snapshot, err := platform.Save(ctx, configuration.StatusReady, configuration.SourceUI, applied)
	if err != nil {
		t.Fatal(err)
	}
	effective, err := configuration.ToEffectiveConfig(config.BootstrapConfig{}, applied)
	if err != nil {
		t.Fatal(err)
	}
	effective.AgentRunner.ProviderConfigRevision = snapshot.Revision
	tenantDB := openRecoveryTenantDB(t)
	if _, err := orgconfig.NewStore(tenantDB).Save(ctx, orgconfig.Config{
		Runner: orgconfig.RunnerConfig{
			Provider:      "codex-cli",
			RoleProviders: orgconfig.RoleProviderConfig{Developer: "claude-cli"},
		},
	}, 0); err != nil {
		t.Fatal(err)
	}
	repoID := "role-preflight"
	if err := registeredrepo.NewStore(tenantDB).Create(ctx, &registeredrepo.RegisteredRepository{
		RepositoryID: repoID, DisplayName: "Role preflight", Provider: "github", BaseURL: "https://forge.example",
		PathWithNamespace: "group/project", Status: registeredrepo.StatusEnabled,
	}); err != nil {
		t.Fatal(err)
	}
	task := &model.Task{
		TaskID: "role-preflight-task", DedupeKey: "role-preflight-task", Type: "develop_from_issue", Role: "DeveloperWorker",
		TargetRepo: "group/project", SourceRepo: "group/project", RepositoryID: &repoID,
		DeliveryBranch: "agent/role-preflight-task", Status: model.TaskStatusPending,
		ContextJSON: `{"project":{"path":"group/project"},"repos":[{"name":"project","url":"https://forge.example/group/project.git","branch":"main","access":"writable"}]}`,
	}
	if err := tenantDB.Create(task).Error; err != nil {
		t.Fatal(err)
	}
	engine, err := buildTenantEngine(tenantDB, 7, engineShared{
		cfg: effective, logger: zap.NewNop(),
		poolSource: staticPoolSource(remote.URL),
		runnerClientFactory: func(endpoint string) orchestrator.ReviewerRunnerClient {
			return agentrunner.NewClient(endpoint, nil)
		},
		resultTokenSecret:     []byte("synthetic-test-result-channel-secret"),
		dispatchRevisionGuard: platform,
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := engine.orch.Tick(ctx, orchestrator.TickRequest{DispatchLimit: 1})
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if len(result.DispatchedTasks) != 0 || len(result.DispatchFailures) != 1 {
		t.Fatalf("role provider preflight must reject the dispatch: %+v", result)
	}
	failure := result.DispatchFailures[0].Error
	if !strings.Contains(failure, "claude-cli") || strings.Contains(failure, "runner pool is empty") {
		t.Fatalf("role provider preflight failure = %q, want unsupported claude-cli error", failure)
	}
	var runCount int64
	if err := tenantDB.Model(&model.Run{}).Count(&runCount).Error; err != nil {
		t.Fatal(err)
	}
	if runCount != 0 || prepares.Load() != 0 {
		t.Fatalf("rejected preflight must not create a run or prepare a workspace: runs=%d prepares=%d", runCount, prepares.Load())
	}
	if err := tenantDB.Where("task_id = ?", task.TaskID).Take(task).Error; err != nil {
		t.Fatal(err)
	}
	if task.Status != model.TaskStatusPending || task.AttemptCount != 0 {
		t.Fatalf("rejected preflight must leave the task queued: status=%s attempts=%d", task.Status, task.AttemptCount)
	}
}

func TestTenantTickChecksPendingRunnerConfigurationBeforePreparing(t *testing.T) {
	const completions, responses = configuration.APIFormatOpenAICompletions, configuration.APIFormatOpenAIResponses
	for _, tc := range []struct {
		name              string
		organizationCLI   string
		saveDuringPrepare bool
		ticks             int
		wantRuns          int64
		wantPrepares      int32
		wantAttempts      int
		wantStatus        model.TaskStatus
	}{
		{name: "affected slot stays queued", ticks: 2, wantStatus: model.TaskStatusPending},
		{name: "organization uses an unaffected slot", organizationCLI: "codex-cli", ticks: 1, wantRuns: 1, wantPrepares: 1, wantAttempts: 1, wantStatus: model.TaskStatusRunning},
		{name: "save races with preparation", saveDuringPrepare: true, ticks: 2, wantRuns: 1, wantPrepares: 1, wantStatus: model.TaskStatusRetryPending},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			platformDB := openAppTestDB(t)
			platformSQL, err := platformDB.DB()
			if err != nil {
				t.Fatal(err)
			}
			defer platformSQL.Close()
			platform := configuration.NewRepository(platformDB)
			if err := platform.Migrate(); err != nil {
				t.Fatal(err)
			}
			var prepares atomic.Int32
			var pending configuration.RuntimeConfig
			savePending := func() error {
				_, err := platform.Save(ctx, configuration.StatusRestartRequired, configuration.SourceUI, pending)
				return err
			}
			remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /internal/capacity":
					_ = json.NewEncoder(w).Encode(map[string]any{"busy": false, "state": "idle"})
				case "POST /internal/capacity/release":
					_ = json.NewEncoder(w).Encode(map[string]any{"released": true})
				case "POST /internal/workspace/prepare":
					var req workspaceproto.PrepareRequest
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						t.Error("cannot decode workspace request")
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					if prepares.Add(1) == 1 && tc.saveDuringPrepare {
						if err := savePending(); err != nil {
							t.Errorf("save pending configuration during prepare: %v", err)
							w.WriteHeader(http.StatusInternalServerError)
							return
						}
					}
					_ = json.NewEncoder(w).Encode(workspaceproto.PrepareResult{OperationID: req.OperationID, RunID: req.RunID, WorkspacePath: "/work/" + req.RunID, BaselineSHA: strings.Repeat("a", 40), DeliveryBranch: req.DeliveryBranch})
				case "POST /internal/workspace/bundle":
					var req workspaceproto.TaskBundleRequest
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						t.Error("cannot decode task bundle")
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					_ = json.NewEncoder(w).Encode(workspaceproto.TaskBundleResult{OperationID: req.OperationID, WorkspacePath: "/work/" + req.RunID})
				case "POST /api/v1/executions":
					var req runner.CreateExecutionRequest
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						t.Error("cannot decode execution request")
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					if tc.organizationCLI == "" || req.Provider.Name != "codex-cli" || req.Provider.API != responses {
						t.Error("Runner received a create for the affected slot")
					}
					hash, err := runner.RequestHash(req)
					if err != nil {
						t.Error("cannot hash execution request")
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					_ = json.NewEncoder(w).Encode(runner.Execution{ExecutionID: req.ExecutionID, TaskID: req.TaskID, Role: req.Role, Provider: req.Provider.Name, RequestHash: hash, Status: runner.StatusRunning})
				default:
					t.Errorf("unexpected Runner request: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer remote.Close()
			applied := configuration.RuntimeConfig{
				Scheduler: configuration.SchedulerConfig{CallbackBaseURL: "https://coordinator.example"},
				AgentRunner: configuration.AgentRunnerConfig{
					Provider: "pi-cli",
					Connections: map[string]configuration.ConnectionSlot{
						completions: {BaseURL: "https://completions.example", APIKey: "test-completions-key", Model: "completions-model"},
						responses:   {BaseURL: "https://responses.example", APIKey: "test-responses-key", Model: "responses-model"},
					},
				},
			}
			snapshot, err := platform.Save(ctx, configuration.StatusReady, configuration.SourceUI, applied)
			if err != nil {
				t.Fatal(err)
			}
			effective, err := configuration.ToEffectiveConfig(config.BootstrapConfig{}, applied)
			if err != nil {
				t.Fatal(err)
			}
			effective.AgentRunner.ProviderConfigRevision = snapshot.Revision
			pending = applied
			pending.AgentRunner.Connections = map[string]configuration.ConnectionSlot{
				completions: {BaseURL: "https://completions.example", APIKey: "rotated-test-completions-key", Model: "completions-model"},
				responses:   applied.AgentRunner.Connections[responses],
			}
			if !tc.saveDuringPrepare {
				if err := savePending(); err != nil {
					t.Fatal(err)
				}
			}
			tenantDB := openRecoveryTenantDB(t)
			if tc.organizationCLI != "" {
				if _, err := orgconfig.NewStore(tenantDB).Save(ctx, orgconfig.Config{Runner: orgconfig.RunnerConfig{Provider: tc.organizationCLI}}, 0); err != nil {
					t.Fatal(err)
				}
			}
			repoID := "dispatch-preflight"
			if err := registeredrepo.NewStore(tenantDB).Create(ctx, &registeredrepo.RegisteredRepository{
				RepositoryID: repoID, DisplayName: "Dispatch preflight", Provider: "github", BaseURL: "https://forge.example", PathWithNamespace: "group/project", Status: registeredrepo.StatusEnabled,
			}); err != nil {
				t.Fatal(err)
			}
			task := &model.Task{
				TaskID: "pending-task", DedupeKey: "pending-task", Type: "develop_from_issue", Role: "DeveloperWorker", TargetRepo: "group/project", SourceRepo: "group/project",
				RepositoryID: &repoID, DeliveryBranch: "agent/pending-task", Status: model.TaskStatusPending,
				ContextJSON: `{"project":{"path":"group/project"},"repos":[{"name":"project","url":"https://forge.example/group/project.git","branch":"main","access":"writable"}]}`,
			}
			if err := tenantDB.Create(task).Error; err != nil {
				t.Fatal(err)
			}
			engine, err := buildTenantEngine(tenantDB, 7, engineShared{
				cfg: effective, logger: zap.NewNop(),
				poolSource: staticPoolSource(remote.URL),
				runnerClientFactory: func(endpoint string) orchestrator.ReviewerRunnerClient {
					return agentrunner.NewClient(endpoint, nil)
				},
				resultTokenSecret:     []byte("synthetic-test-result-channel-secret"),
				dispatchRevisionGuard: platform,
			})
			if err != nil {
				t.Fatal(err)
			}
			for range tc.ticks {
				result, err := engine.orch.Tick(ctx, orchestrator.TickRequest{DispatchLimit: 1})
				if err != nil || len(result.DispatchFailures) != 0 || len(result.DispatchedTasks) != tc.wantAttempts {
					t.Fatalf("unexpected tick outcome: %+v, %v", result, err)
				}
			}
			var runs, intents int64
			if err := tenantDB.Model(&model.Run{}).Where("task_id = ?", task.TaskID).Count(&runs).Error; err != nil {
				t.Fatal(err)
			}
			if err := tenantDB.Model(&model.AgentExecution{}).Count(&intents).Error; err != nil {
				t.Fatal(err)
			}
			if runs != tc.wantRuns || prepares.Load() != tc.wantPrepares || intents != int64(tc.wantAttempts) {
				t.Fatalf("dispatch work: runs=%d preparations=%d intents=%d; want %d, %d, %d", runs, prepares.Load(), intents, tc.wantRuns, tc.wantPrepares, tc.wantAttempts)
			}
			if err := tenantDB.Where("task_id = ?", task.TaskID).Take(task).Error; err != nil {
				t.Fatal(err)
			}
			if task.AttemptCount != tc.wantAttempts || task.Status != tc.wantStatus {
				t.Fatalf("task has status=%s attempts=%d; want %s, %d", task.Status, task.AttemptCount, tc.wantStatus, tc.wantAttempts)
			}
		})
	}
}
