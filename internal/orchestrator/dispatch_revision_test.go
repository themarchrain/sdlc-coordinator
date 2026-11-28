package orchestrator

import (
	"context"
	"errors"
	"strings"
	"testing"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/runner"
	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/store/repository"

	"gorm.io/gorm"
)

type stubDispatchRevisionGuard struct{ err error }

func (guard stubDispatchRevisionGuard) EnsureLatestRevision(context.Context, int64) error {
	return guard.err
}

func newDispatchRevisionTestCoordinator(t *testing.T, guard DispatchRevisionGuard) (*AgentRunnerCoordinator, *fakeReviewerRunnerClient, *gorm.DB) {
	t.Helper()
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(db, &model.Task{}, &model.Run{}, &model.AgentExecution{}, &model.AgentExecutionEvent{}); err != nil {
		t.Fatal(err)
	}
	tasks := repository.NewTaskRepository(db)
	runs := repository.NewRunRepository(db)
	executions := repository.NewAgentExecutionRepository(db)
	runID := "run-dispatch-revision-" + strings.ReplaceAll(t.Name(), "/", "-")
	task := &model.Task{TaskID: "task-" + runID, DedupeKey: runID, Type: "review_mr", Role: "ReviewerWorker", Status: model.TaskStatusRunning, CurrentRunID: &runID}
	run := &model.Run{RunID: runID, TaskID: task.TaskID, WorkerRole: task.Role, Status: model.RunStatusRunning}
	if err := tasks.Create(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	if err := runs.Create(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	client := &fakeReviewerRunnerClient{}
	coordinator := NewAgentRunnerCoordinator(tasks, runs, executions, client)
	coordinator.SetDispatchRevisionGuard(guard)
	return coordinator, client, db
}

// TestDispatchIntentAbandonedOnStaleRevision 派发意图写入前复核配置 revision：
// 已过期 → 放弃本次派发（不写意图行、不调 Runner），run 留待下一轮 tick 按
// 新配置重派；仍最新 → 意图行钉定所用 revision。
func TestDispatchIntentAbandonedOnStaleRevision(t *testing.T) {
	coordinator, client, db := newDispatchRevisionTestCoordinator(t, stubDispatchRevisionGuard{err: errors.New("dispatch revision stale")})
	task := &model.Task{TaskID: "task-stale", Role: "ReviewerWorker"}
	run := &model.Run{RunID: "run-stale", TaskID: task.TaskID, WorkerRole: task.Role, Status: model.RunStatusRunning}
	request := runner.CreateExecutionRequest{
		ExecutionID: run.RunID, TaskID: task.TaskID, Role: task.Role,
		Provider: runner.ProviderConfig{Name: "fake", Revision: 3, Model: "model-a", Effort: "high"},
	}
	if _, err := coordinator.persistIntent(context.Background(), run, request, "http://runner.example", "hash-stale"); err == nil {
		t.Fatal("stale revision must abandon the dispatch intent")
	}
	if client.createCalls != 0 {
		t.Fatalf("runner client must not be called for abandoned dispatches: %d", client.createCalls)
	}
	var count int64
	if err := db.Model(&model.AgentExecution{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("abandoned dispatch must not create an intent row, got %d", count)
	}
}

func TestDispatchIntentPinsRevisionWhenGuardPasses(t *testing.T) {
	coordinator, client, _ := newDispatchRevisionTestCoordinator(t, stubDispatchRevisionGuard{})
	task := &model.Task{TaskID: "task-fresh", Role: "ReviewerWorker"}
	run := &model.Run{RunID: "run-fresh", TaskID: task.TaskID, WorkerRole: task.Role, Status: model.RunStatusRunning}
	request := runner.CreateExecutionRequest{
		ExecutionID: run.RunID, TaskID: task.TaskID, Role: task.Role,
		Provider: runner.ProviderConfig{Name: "fake", Revision: 7, Model: "model-a", Effort: "high"},
	}
	intent, err := coordinator.persistIntent(context.Background(), run, request, "http://runner.example", "hash-fresh")
	if err != nil {
		t.Fatalf("guard-passed dispatch must persist the intent: %v", err)
	}
	if intent.ProviderConfigRevision != 7 {
		t.Fatalf("intent must pin the used config revision, got %d", intent.ProviderConfigRevision)
	}
	if client.createCalls != 0 {
		t.Fatalf("persistIntent alone must not call the runner client: %d", client.createCalls)
	}
}
