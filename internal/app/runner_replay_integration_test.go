package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.uber.org/zap"
	"sdlc-coordinator/internal/adapters/agentrunner"
	"sdlc-coordinator/internal/config"
	"sdlc-coordinator/internal/configuration"
	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/orchestrator"
	"sdlc-coordinator/internal/runner"
	"sdlc-coordinator/internal/store/repository"
)

func TestTenantEngineReplaysPiWithPinnedSlotCredentials(t *testing.T) {
	const (
		responses   = configuration.APIFormatOpenAIResponses
		completions = configuration.APIFormatOpenAICompletions
		originalURL = "https://responses.example"
		otherURL    = "https://completions.example"
	)
	for _, tc := range []struct {
		name           string
		completionsURL string
		responsesURL   string
		intentRevision int64
		removeHeader   bool
		wantReplay     bool
	}{
		{name: "higher priority at different address", completionsURL: otherURL, responsesURL: originalURL, wantReplay: true},
		{name: "higher priority at same address", completionsURL: originalURL, responsesURL: originalURL, wantReplay: true},
		{name: "original slot missing", completionsURL: originalURL},
		{name: "original address changed", completionsURL: originalURL, responsesURL: otherURL},
		{name: "original header missing", completionsURL: originalURL, responsesURL: originalURL, removeHeader: true},
		{name: "engine older than recorded intent", completionsURL: originalURL, responsesURL: originalURL, intentRevision: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const runID, taskID, role = "run-pi", "task-pi", "DeveloperWorker"
			ctx := context.Background()
			revision := tc.intentRevision
			if revision == 0 {
				revision = 1
			}
			request := runner.CreateExecutionRequest{
				ExecutionID: runID, TaskID: taskID, Role: role, WorkspacePath: "/work/run-pi", PromptFile: "prompt.md", SchemaFile: "schema.json",
				Provider: runner.ProviderConfig{Name: "pi-cli", API: responses, BaseURL: originalURL, Model: "original-model", Revision: revision, Headers: map[string]string{"X-Gateway": ""}},
			}
			hash, err := runner.RequestHash(request)
			if err != nil {
				t.Fatal(err)
			}
			spec, err := json.Marshal(request)
			if err != nil {
				t.Fatal(err)
			}
			creates := make(chan runner.CreateExecutionRequest, 1)
			remote := runner.Execution{ExecutionID: runID, TaskID: taskID, Role: role, Provider: "pi-cli", Status: runner.StatusRunning, RequestHash: hash}
			original := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /api/v1/executions/" + runID:
					if len(creates) == 0 {
						w.WriteHeader(http.StatusNotFound)
						return
					}
					_ = json.NewEncoder(w).Encode(remote)
				case "POST /api/v1/executions":
					var received runner.CreateExecutionRequest
					if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
						t.Error("cannot decode replay request")
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					select {
					case creates <- received:
					default:
						t.Error("Runner received more than one replay")
					}
					_ = json.NewEncoder(w).Encode(remote)
				case "GET /api/v1/executions/" + runID + "/events":
					_, _ = w.Write([]byte(`{"items":[]}`))
				default:
					t.Errorf("unexpected Runner request: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer original.Close()

			db := openAppTestDB(t)
			sqlDB, _ := db.DB()
			defer sqlDB.Close()
			if err := migrateBusinessStore(db); err != nil {
				t.Fatal(err)
			}
			currentRun := runID
			if err := db.Create(&model.Task{TaskID: taskID, DedupeKey: taskID, Type: "develop_from_issue", Role: role, Status: model.TaskStatusRunning, CurrentRunID: &currentRun}).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Create(&model.Run{RunID: runID, TaskID: taskID, WorkerRole: role, Status: model.RunStatusRunning, RunnerEndpoint: original.URL}).Error; err != nil {
				t.Fatal(err)
			}
			executions := repository.NewAgentExecutionRepository(db)
			if err := executions.Create(ctx, &model.AgentExecution{
				RunID: runID, ExecutionID: runID, Provider: "pi-cli", ProviderConfigRevision: revision, RunnerEndpoint: original.URL,
				RequestHash: hash, CreateSpecJSON: string(spec), Status: model.AgentExecutionStatusDispatching,
			}); err != nil {
				t.Fatal(err)
			}

			settings := config.AgentRunnerSettings{Provider: "pi-cli", ProviderConfigRevision: 2, Connections: map[string]config.ConnectionSettings{
				completions: {BaseURL: tc.completionsURL, APIKey: "completions-test-key", Model: "completions-model", Headers: map[string]string{"X-Gateway": "completions-test-header"}},
			}}
			if tc.responsesURL != "" {
				slot := config.ConnectionSettings{BaseURL: tc.responsesURL, APIKey: "responses-test-key", Model: "original-model"}
				if !tc.removeHeader {
					slot.Headers = map[string]string{"x-gateway": "responses-test-header"}
				}
				settings.Connections[responses] = slot
			}
			newDispatch, err := runnerProviderResolver(settings)("pi-cli")
			if err != nil || newDispatch.API != completions {
				t.Fatalf("new dispatch does not prefer Completions: %v", err)
			}
			engine, err := buildTenantEngine(db, 7, engineShared{
				cfg: config.Config{AgentRunner: settings}, logger: zap.NewNop(), defaultRunner: agentrunner.NewClient(original.URL, nil),
				runnerClientFactory: func(endpoint string) orchestrator.ReviewerRunnerClient {
					if endpoint != original.URL {
						t.Fatalf("replay did not use recorded Runner: %s", endpoint)
					}
					return agentrunner.NewClient(endpoint, nil)
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			observation, err := engine.orch.ReconcileDeveloperRunner(ctx, runID)
			if !tc.wantReplay {
				if err == nil || len(creates) != 0 {
					t.Fatalf("replay proceeded without usable credentials for the recorded intent: creates=%d err=%v", len(creates), err)
				}
				stored, err := executions.GetByRunID(ctx, runID)
				if err != nil || stored.Status != model.AgentExecutionStatusDispatching {
					t.Fatalf("original intent not preserved: %v", err)
				}
				return
			}
			if err != nil || observation.Execution.Status != model.AgentExecutionStatusRunning || len(creates) != 1 {
				t.Fatalf("pinned Responses intent was not replayed: creates=%d err=%v", len(creates), err)
			}
			replayed := <-creates
			if replayed.Provider.APIKey != "responses-test-key" || replayed.Provider.Headers["X-Gateway"] != "responses-test-header" {
				t.Error("replay did not use credentials from the pinned Responses slot")
			}
			if replayHash, err := runner.RequestHash(replayed); err != nil || replayHash != hash {
				t.Fatalf("replay changed the request identity: %v", err)
			}
			stored, err := executions.GetByRunID(ctx, runID)
			if err != nil || stored.CreateSpecJSON != string(spec) {
				t.Fatalf("replay changed the persisted request snapshot: %v", err)
			}
		})
	}
}
