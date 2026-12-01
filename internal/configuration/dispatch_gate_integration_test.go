package configuration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/orchestrator"
	"sdlc-coordinator/internal/runner"
	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/store/repository"
	"sdlc-coordinator/internal/store/storetest"

	"gorm.io/gorm"
)

func TestDispatchConfigurationOrdering(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql"} {
		t.Run(dialect, func(t *testing.T) {
			adminDSN := ""
			if dialect == "mysql" {
				adminDSN = storetest.RequireMySQL(t)
			}
			t.Run("dispatch first", func(t *testing.T) {
				w := newDispatchGateWorld(t, adminDSN)
				entered, resume, pause := dispatchGatePause()
				w.intent.before = pause
				dispatchDone := w.start(func() error { return w.dispatch("first", "pi-cli", APIFormatOpenAICompletions, 1) })
				w.wait(t, entered)
				saveDone := w.start(func() error { return w.save(w.changedCompletions()) })
				assertGateWaits(t, saveDone)
				close(resume)
				if err := w.result(t, dispatchDone); err != nil {
					t.Fatalf("dispatch did not commit: %v", err)
				}
				var conflict *ActiveRunsConflictError
				if err := w.result(t, saveDone); !errors.As(err, &conflict) || len(conflict.Runs) != 1 || conflict.Runs[0].RunID != "first" {
					t.Fatalf("save did not observe the committed intent: %v", err)
				}
				if latest, err := w.repository.Latest(w.ctx); err != nil || latest.Revision != 1 {
					t.Fatalf("conflicting save appended a revision: %v", err)
				}
			})
			t.Run("canceled dispatch finishes the tenant write before unlocking", func(t *testing.T) {
				w := newDispatchGateWorld(t, adminDSN)
				entered, resume, pause := dispatchGatePause()
				dispatchCtx, cancel := context.WithCancel(w.ctx)
				defer cancel()
				dispatchDone := w.start(func() error {
					return w.dispatcher.WithDispatchIntent(dispatchCtx, 1, "pi-cli", APIFormatOpenAICompletions, func(context.Context) error {
						if err := pause(w.ctx); err != nil {
							return err
						}
						spec, err := json.Marshal(runner.CreateExecutionRequest{Provider: runner.ProviderConfig{Name: "pi-cli", API: APIFormatOpenAICompletions}})
						if err != nil {
							return err
						}
						return w.intent.AgentExecutionRepository.Create(w.ctx, &model.AgentExecution{RunID: "canceled", ExecutionID: "canceled", Provider: "pi-cli", CreateSpecJSON: string(spec), Status: model.AgentExecutionStatusDispatching})
					})
				})
				w.wait(t, entered)
				cancel()
				saveDone := w.start(func() error { return w.save(w.changedCompletions()) })
				assertGateWaits(t, saveDone)
				close(resume)
				if err := w.result(t, dispatchDone); err != nil {
					t.Fatalf("tenant write already in progress had an unexpected outcome: %v", err)
				}
				var conflict *ActiveRunsConflictError
				if err := w.result(t, saveDone); !errors.As(err, &conflict) || len(conflict.Runs) != 1 || conflict.Runs[0].RunID != "canceled" {
					t.Fatalf("save missed the tenant write in progress during cancellation: %v", err)
				}
			})
			t.Run("save first", func(t *testing.T) {
				w := newDispatchGateWorld(t, adminDSN)
				entered, resume, pause := dispatchGatePause()
				w.scan.after = pause
				saveDone := w.start(func() error { return w.save(w.changedCompletions()) })
				w.wait(t, entered)
				dispatchDone := w.start(func() error { return w.dispatch("affected", "pi-cli", APIFormatOpenAICompletions, 1) })
				assertGateWaits(t, dispatchDone)
				close(resume)
				if err := w.result(t, saveDone); err != nil {
					t.Fatalf("save did not commit: %v", err)
				}
				if err := w.result(t, dispatchDone); !errors.Is(err, orchestrator.ErrDispatchRevisionStale) {
					t.Fatalf("old dispatch crossed the save of its slot: %v", err)
				}
				if _, err := w.intent.GetByRunID(w.ctx, "affected"); !errors.Is(err, repository.ErrNotFound) {
					t.Fatalf("blocked dispatch persisted an intent: %v", err)
				}
				if err := w.dispatch("unaffected", "codex-cli", APIFormatOpenAIResponses, 1); err != nil {
					t.Fatalf("pending change blocked an unaffected slot: %v", err)
				}
			})
			t.Run("save permits a Pi execution pinned to an unchanged slot", func(t *testing.T) {
				w := newDispatchGateWorld(t, adminDSN)
				if err := w.dispatch("responses", "pi-cli", APIFormatOpenAIResponses, 1); err != nil {
					t.Fatal(err)
				}
				if err := w.save(w.changedCompletions()); err != nil {
					t.Fatalf("changing Completions blocked a Responses-pinned execution: %v", err)
				}
			})
			t.Run("activation waits for dispatch", func(t *testing.T) {
				w := newDispatchGateWorld(t, adminDSN)
				next := cloneRuntimeConfig(w.applied.Config)
				next.Scheduler.DispatchLimit++
				if err := w.save(next); err != nil {
					t.Fatal(err)
				}
				entered, resume, pause := dispatchGatePause()
				w.intent.before = pause
				dispatchDone := w.start(func() error { return w.dispatch("first", "pi-cli", APIFormatOpenAICompletions, 1) })
				w.wait(t, entered)
				activation := w.start(func() error { return w.repository.MarkApplied(w.ctx, 2, time.Now()) })
				assertGateWaits(t, activation)
				close(resume)
				if err := w.result(t, dispatchDone); err != nil {
					t.Fatalf("scheduler-only save blocked dispatch: %v", err)
				}
				if err := w.result(t, activation); err != nil {
					t.Fatalf("activation did not complete: %v", err)
				}
				w.intent.before = nil
				if err := w.dispatch("old", "pi-cli", APIFormatOpenAICompletions, 1); !errors.Is(err, orchestrator.ErrDispatchRevisionStale) {
					t.Fatalf("activation did not fence out old dispatch: %v", err)
				}
				if err := w.dispatch("new", "pi-cli", APIFormatOpenAICompletions, 2); err != nil {
					t.Fatalf("activated revision cannot dispatch: %v", err)
				}
			})
		})
	}
}

func TestDispatchConfigurationComparesPendingSnapshotWithApplied(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*RuntimeConfig)
	}{
		{"model address", func(cfg *RuntimeConfig) {
			slot := cfg.AgentRunner.Connections[APIFormatOpenAICompletions]
			slot.BaseURL = "https://another-model-endpoint.example"
			cfg.AgentRunner.Connections[APIFormatOpenAICompletions] = slot
		}},
		{"key only", func(cfg *RuntimeConfig) {
			slot := cfg.AgentRunner.Connections[APIFormatOpenAICompletions]
			slot.APIKey = "rotated-test-key"
			cfg.AgentRunner.Connections[APIFormatOpenAICompletions] = slot
		}},
		{"custom headers", func(cfg *RuntimeConfig) {
			slot := cfg.AgentRunner.Connections[APIFormatOpenAICompletions]
			slot.CustomHeadersJSON = `{"X-Test":"updated"}`
			cfg.AgentRunner.Connections[APIFormatOpenAICompletions] = slot
		}},
		{"slot removed", func(cfg *RuntimeConfig) { delete(cfg.AgentRunner.Connections, APIFormatOpenAICompletions) }},
		{"Runner address", func(cfg *RuntimeConfig) { cfg.AgentRunner.ServiceURL = "http://another-runner.example" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newDispatchGateWorld(t, "")
			pending := cloneRuntimeConfig(w.applied.Config)
			tc.change(&pending)
			if _, err := w.repository.Save(w.ctx, StatusRestartRequired, SourceUI, pending); err != nil {
				t.Fatal(err)
			}
			if err := w.dispatch("blocked", "pi-cli", APIFormatOpenAICompletions, 1); !errors.Is(err, orchestrator.ErrDispatchRevisionStale) {
				t.Fatalf("pending connection change permitted an old dispatch: %v", err)
			}
			if _, err := w.repository.Save(w.ctx, StatusRestartRequired, SourceUI, w.applied.Config); err != nil {
				t.Fatal(err)
			}
			if err := w.dispatch("unblocked", "pi-cli", APIFormatOpenAICompletions, 1); err != nil {
				t.Fatalf("a reverted pending edit still blocked dispatch: %v", err)
			}
		})
	}
}

type dispatchGateWorld struct {
	ctx         context.Context
	workers     sync.WaitGroup
	repository  *Repository
	dispatcher  *Repository
	applied     *Snapshot
	service     *Service
	coordinator *orchestrator.AgentRunnerCoordinator
	tasks       *repository.TaskRepository
	runs        *repository.RunRepository
	intent      *dispatchGateIntentWriter
	scan        *dispatchGateActiveRuns
}

func newDispatchGateWorld(t *testing.T, adminDSN string) *dispatchGateWorld {
	t.Helper()
	dir := t.TempDir()
	dsn := func(name string) string {
		if adminDSN != "" {
			return storetest.NewDatabase(t, adminDSN, name)
		}
		return "file:" + filepath.ToSlash(filepath.Join(dir, name+".db")) + "?_pragma=busy_timeout(5000)"
	}
	open := func(dsn string) *gorm.DB {
		db, err := store.Open(dsn)
		if err != nil {
			t.Fatal(err)
		}
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = sqlDB.Close() })
		return db
	}
	platformDSN, tenantDSN := dsn("configuration_gate"), dsn("dispatch_gate_tenant")
	writer, dispatcher := NewRepository(open(platformDSN)), NewRepository(open(platformDSN))
	tenant, observer := open(tenantDSN), open(tenantDSN)
	if err := writer.Migrate(); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(tenant, &model.Task{}, &model.Run{}, &model.AgentExecution{}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	w := &dispatchGateWorld{ctx: ctx, repository: writer, dispatcher: dispatcher}
	t.Cleanup(func() { cancel(); w.workers.Wait() })
	applied, err := writer.Save(ctx, StatusReady, SourceUI, twoSlotRuntimeConfig())
	if err != nil {
		t.Fatal(err)
	}
	w.applied = applied
	w.service = NewService(writer, Resolution{Mode: ModeReady, Snapshot: applied, Prefill: applied.Config})
	w.scan = &dispatchGateActiveRuns{executions: repository.NewAgentExecutionRepository(observer)}
	w.service.SetActiveRunGuard(w.scan)
	w.tasks, w.runs = repository.NewTaskRepository(tenant), repository.NewRunRepository(tenant)
	w.intent = &dispatchGateIntentWriter{AgentExecutionRepository: repository.NewAgentExecutionRepository(tenant)}
	w.coordinator = orchestrator.NewAgentRunnerCoordinator(w.tasks, w.runs, w.intent, dispatchGateRunner{})
	w.coordinator.SetDispatchRevisionGuard(dispatcher)
	return w
}

func (w *dispatchGateWorld) dispatch(id, cli, protocol string, revision int64) error {
	task := &model.Task{TaskID: id, DedupeKey: id, Type: "develop_from_issue", Role: "DeveloperWorker", Status: model.TaskStatusRunning, CurrentRunID: &id}
	run := &model.Run{RunID: id, TaskID: id, WorkerRole: task.Role, Status: model.RunStatusRunning}
	if err := w.tasks.Create(w.ctx, task); err != nil {
		return err
	}
	if err := w.runs.Create(w.ctx, run); err != nil {
		return err
	}
	slot := w.applied.Config.AgentRunner.Connections[protocol]
	_, err := w.coordinator.Start(w.ctx, task, run, runner.CreateExecutionRequest{
		TaskID: id, ExecutionID: id, Role: task.Role, WorkspacePath: "/workspace/" + id, PromptFile: "prompt.md", SchemaFile: "schema.json",
		Provider: runner.ProviderConfig{Name: cli, API: protocol, Revision: revision, BaseURL: slot.BaseURL, Model: slot.Model, APIKey: slot.APIKey},
	})
	return err
}

func (w *dispatchGateWorld) changedCompletions() RuntimeConfig {
	next := cloneRuntimeConfig(w.applied.Config)
	slot := next.AgentRunner.Connections[APIFormatOpenAICompletions]
	slot.Model = "next-model"
	next.AgentRunner.Connections[APIFormatOpenAICompletions] = slot
	return next
}

func (w *dispatchGateWorld) save(next RuntimeConfig) error {
	_, invalid, err := w.service.Update(w.ctx, UpdateRequest{Config: EditableFromRuntime(next), ExpectedRevision: &w.applied.Revision})
	if len(invalid) > 0 {
		return fmt.Errorf("configuration validation failed: %v", invalid)
	}
	return err
}

func (w *dispatchGateWorld) start(call func() error) <-chan error {
	done := make(chan error, 1)
	w.workers.Add(1)
	go func() {
		defer w.workers.Done()
		done <- call()
	}()
	return done
}

func (w *dispatchGateWorld) wait(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-w.ctx.Done():
		t.Fatal("operation did not reach its pause point")
	}
}

func (w *dispatchGateWorld) result(t *testing.T, ch <-chan error) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-w.ctx.Done():
		t.Fatal("operation did not finish")
		return nil
	}
}

func assertGateWaits(t *testing.T, contender <-chan error) {
	t.Helper()
	select {
	case err := <-contender:
		t.Fatalf("contending operation finished before the gate holder: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
}

func dispatchGatePause() (<-chan struct{}, chan<- struct{}, func(context.Context) error) {
	entered, resume := make(chan struct{}), make(chan struct{})
	return entered, resume, func(ctx context.Context) error {
		close(entered)
		select {
		case <-resume:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

type dispatchGateIntentWriter struct {
	*repository.AgentExecutionRepository
	before func(context.Context) error
}

func (w *dispatchGateIntentWriter) Create(ctx context.Context, execution *model.AgentExecution) error {
	if w.before != nil {
		if err := w.before(ctx); err != nil {
			return err
		}
	}
	return w.CreateDispatchIntent(ctx, execution)
}

type dispatchGateActiveRuns struct {
	executions *repository.AgentExecutionRepository
	after      func(context.Context) error
}

func (s *dispatchGateActiveRuns) ActiveRuns(ctx context.Context) ([]ActiveRun, error) {
	rows, err := s.executions.ListActiveRuns(ctx, 0)
	if err != nil {
		return nil, err
	}
	if s.after != nil {
		if err := s.after(ctx); err != nil {
			return nil, err
		}
	}
	runs := make([]ActiveRun, 0, len(rows))
	for _, row := range rows {
		var spec runner.CreateExecutionRequest
		err := json.Unmarshal([]byte(row.CreateSpecJSON), &spec)
		runs = append(runs, ActiveRun{RunID: row.RunID, Provider: row.Provider, API: spec.Provider.API, SpecUnparseable: err != nil})
	}
	return runs, nil
}

type dispatchGateRunner struct {
	orchestrator.ReviewerRunnerClient
}

func (dispatchGateRunner) Create(_ context.Context, request runner.CreateExecutionRequest) (*runner.Execution, error) {
	hash, err := runner.RequestHash(request)
	if err != nil {
		return nil, err
	}
	return &runner.Execution{ExecutionID: request.ExecutionID, Provider: request.Provider.Name, RequestHash: hash, Status: runner.StatusRunning}, nil
}
