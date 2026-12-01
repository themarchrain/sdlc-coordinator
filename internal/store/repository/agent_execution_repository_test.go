package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/store/storetest"
)

func TestAgentExecutionRepositoryPersistsRunnerProjection(t *testing.T) {
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.AgentExecution{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewAgentExecutionRepository(db)
	ctx := context.Background()
	observedAt := time.Date(2026, 8, 18, 10, 0, 0, 0, time.UTC)
	startedAt := observedAt.Add(-time.Minute)
	finishedAt := observedAt.Add(time.Minute)
	execution := &model.AgentExecution{
		RunID: "run-projection", ExecutionID: "run-projection", Provider: "claude_cli",
		ProviderConfigRevision: 7, Status: model.AgentExecutionStatusSucceeded,
		RequestHash: "request-hash", LastEventSeq: 4, LastObservedAt: &observedAt,
		ResultHash: "result-hash", StartedAt: &startedAt, FinishedAt: &finishedAt,
	}
	if err := repo.Create(ctx, execution); err != nil {
		t.Fatalf("create projection: %v", err)
	}

	loaded, err := repo.GetByRunID(ctx, execution.RunID)
	if err != nil {
		t.Fatalf("get projection: %v", err)
	}
	if loaded.ExecutionID != execution.RunID || loaded.Provider != "claude_cli" || loaded.ProviderConfigRevision != 7 {
		t.Fatalf("unexpected identity fields: %#v", loaded)
	}
	if loaded.Status != model.AgentExecutionStatusSucceeded || loaded.RequestHash != "request-hash" || loaded.LastEventSeq != 4 {
		t.Fatalf("unexpected observation fields: %#v", loaded)
	}
	if loaded.ResultHash != "result-hash" || loaded.StartedAt == nil || loaded.FinishedAt == nil || loaded.LastObservedAt == nil {
		t.Fatalf("unexpected result fields: %#v", loaded)
	}

	loaded.Status = model.AgentExecutionStatusFailed
	loaded.ErrorCode = "provider_failed"
	loaded.ErrorMessage = "provider exited"
	if err := repo.Update(ctx, loaded); err != nil {
		t.Fatalf("update projection: %v", err)
	}
	updated, err := repo.GetByRunID(ctx, execution.RunID)
	if err != nil || updated.Status != model.AgentExecutionStatusSucceeded || updated.ErrorCode != "" || updated.ErrorMessage != "" {
		t.Fatalf("unexpected updated projection: projection=%#v err=%v", updated, err)
	}
}

func TestAgentExecutionRepositoryUpsertsEventsByExecutionAndSequence(t *testing.T) {
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.AgentExecution{}, &model.AgentExecutionEvent{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewAgentExecutionRepository(db)
	ctx := context.Background()
	occurredAt := time.Date(2026, 8, 19, 10, 0, 0, 0, time.UTC)
	events := []model.AgentExecutionEvent{
		{ExecutionID: "run-events", RunID: "run-events", Provider: "codex-cli", Seq: 1, Type: "codex_session", OccurredAt: occurredAt, PayloadJSON: `{"thread_id":"thread-1"}`},
		{ExecutionID: "run-events", RunID: "run-events", Provider: "codex-cli", Seq: 2, Type: "codex_usage", OccurredAt: occurredAt.Add(time.Second), PayloadJSON: `{"input_tokens":120,"cached_input_tokens":80}`},
	}
	if err := repo.UpsertEvents(ctx, events); err != nil {
		t.Fatalf("upsert events: %v", err)
	}
	if err := repo.UpsertEvents(ctx, events); err != nil {
		t.Fatalf("repeat upsert events: %v", err)
	}

	var stored []model.AgentExecutionEvent
	if err := db.Order("seq ASC").Find(&stored).Error; err != nil {
		t.Fatalf("list events: %v", err)
	}
	if len(stored) != 2 || stored[1].Type != "codex_usage" || !json.Valid([]byte(stored[1].PayloadJSON)) {
		t.Fatalf("unexpected persisted events: %#v", stored)
	}
}

func TestAgentExecutionRepositoryEnforcesOneExecutionPerRun(t *testing.T) {
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.AgentExecution{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewAgentExecutionRepository(db)
	ctx := context.Background()
	if err := repo.Create(ctx, &model.AgentExecution{RunID: "run-one", ExecutionID: "execution-one", Provider: "fake", Status: model.AgentExecutionStatusAccepted}); err != nil {
		t.Fatalf("create first projection: %v", err)
	}
	if err := repo.Create(ctx, &model.AgentExecution{RunID: "run-one", ExecutionID: "execution-two", Provider: "fake", Status: model.AgentExecutionStatusAccepted}); err == nil {
		t.Fatal("expected duplicate run id to fail")
	}
	if err := repo.Create(ctx, &model.AgentExecution{RunID: "run-two", ExecutionID: "execution-one", Provider: "fake", Status: model.AgentExecutionStatusAccepted}); err == nil {
		t.Fatal("expected duplicate execution id to fail")
	}
}

func TestAgentExecutionRepositoryListsOnlyActiveOldestFirst(t *testing.T) {
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.AgentExecution{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewAgentExecutionRepository(db)
	ctx := context.Background()
	now := time.Date(2026, 8, 18, 11, 0, 0, 0, time.UTC)
	older := now.Add(-time.Minute)
	newer := now
	items := []*model.AgentExecution{
		{RunID: "run-finished", ExecutionID: "run-finished", Provider: "fake", Status: model.AgentExecutionStatusSucceeded, LastObservedAt: &older},
		{RunID: "run-running-newer", ExecutionID: "run-running-newer", Provider: "fake", Status: model.AgentExecutionStatusRunning, LastObservedAt: &newer},
		{RunID: "run-accepted", ExecutionID: "run-accepted", Provider: "fake", Status: model.AgentExecutionStatusAccepted},
		{RunID: "run-starting", ExecutionID: "run-starting", Provider: "fake", Status: model.AgentExecutionStatusStarting, LastObservedAt: &older},
	}
	for _, item := range items {
		if err := repo.Create(ctx, item); err != nil {
			t.Fatalf("create %s: %v", item.RunID, err)
		}
	}

	active, err := repo.ListActive(ctx, 10)
	if err != nil {
		t.Fatalf("list active: %v", err)
	}
	if len(active) != 3 {
		t.Fatalf("expected three active projections, got %#v", active)
	}
	if active[0].RunID != "run-accepted" || active[1].RunID != "run-starting" || active[2].RunID != "run-running-newer" {
		t.Fatalf("unexpected active ordering: %#v", active)
	}

	limited, err := repo.ListActive(ctx, 1)
	if err != nil || len(limited) != 1 || limited[0].RunID != "run-accepted" {
		t.Fatalf("unexpected limited active list: items=%#v err=%v", limited, err)
	}
}

// TestAgentExecutionRepositoryListActiveRunsIncludesDispatching 在途拦截的
// 范围比对账更宽：dispatching 意图行已写入钉定的接入快照，同样算在途。
func TestAgentExecutionRepositoryListActiveRunsIncludesDispatching(t *testing.T) {
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.AgentExecution{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewAgentExecutionRepository(db)
	ctx := context.Background()
	items := []*model.AgentExecution{
		{RunID: "run-dispatching", ExecutionID: "run-dispatching", Provider: "pi-cli", Status: model.AgentExecutionStatusDispatching},
		{RunID: "run-failed", ExecutionID: "run-failed", Provider: "pi-cli", Status: model.AgentExecutionStatusFailed},
		{RunID: "run-cancelled", ExecutionID: "run-cancelled", Provider: "pi-cli", Status: model.AgentExecutionStatusCancelled},
		{RunID: "run-interrupted", ExecutionID: "run-interrupted", Provider: "pi-cli", Status: model.AgentExecutionStatusInterrupted},
	}
	for _, item := range items {
		if err := repo.Create(ctx, item); err != nil {
			t.Fatalf("create %s: %v", item.RunID, err)
		}
	}

	runs, err := repo.ListActiveRuns(ctx, 10)
	if err != nil {
		t.Fatalf("list active runs: %v", err)
	}
	if len(runs) != 1 || runs[0].RunID != "run-dispatching" {
		t.Fatalf("dispatching intent row must be in-flight, terminal rows must not: %#v", runs)
	}
}

// TestAgentExecutionRepositoryListActiveRunsUnbounded 在途拦截必须覆盖全部
// 在途执行：limit<=0 表示不截断，超过旧默认 100 行的在途 run 也要被保护，
// 否则保存会静默漏拦。
func TestAgentExecutionRepositoryListActiveRunsUnbounded(t *testing.T) {
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.AgentExecution{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewAgentExecutionRepository(db)
	ctx := context.Background()
	for index := 0; index < 150; index += 1 {
		row := &model.AgentExecution{
			RunID: fmt.Sprintf("run-%03d", index), ExecutionID: fmt.Sprintf("run-%03d", index),
			Provider: "pi-cli", Status: model.AgentExecutionStatusDispatching,
		}
		if err := repo.Create(ctx, row); err != nil {
			t.Fatalf("create row %d: %v", index, err)
		}
	}

	runs, err := repo.ListActiveRuns(ctx, 0)
	if err != nil {
		t.Fatalf("list active runs: %v", err)
	}
	if len(runs) != 150 {
		t.Fatalf("in-flight interception must see all rows, got %d", len(runs))
	}
}

// TestSettleOrphanedDispatchIntentsCoversUnpairedIntents dispatching 意图行的
// 兜底收敛出口：任务不再对应该 run（租约回收、改派到新 run、转人工）时，该行
// 永远等不到对账收敛，只会一直充当在途执行阻塞配置保存与恢复。tick 结算这类
// 行为 interrupted；仍配对且任务处于活跃状态的意图行与非 dispatching 行不动。
func TestSettleOrphanedDispatchIntentsCoversUnpairedIntents(t *testing.T) {
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.Task{}, &model.Run{}, &model.AgentExecution{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewAgentExecutionRepository(db)
	ctx := context.Background()
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)

	pairedRun := "run-paired"
	recoveredRun := "run-orphan-recovered"
	switchedCurrent := "run-switched-current"
	rows := []struct {
		task  *model.Task
		run   *model.Run
		execs []*model.AgentExecution
	}{
		{
			task:  &model.Task{TaskID: "task-paired", DedupeKey: "d-paired", Type: "review_mr", Role: "ReviewerWorker", Status: model.TaskStatusRunning, CurrentRunID: &pairedRun},
			run:   &model.Run{RunID: pairedRun, TaskID: "task-paired", WorkerRole: "ReviewerWorker", Status: model.RunStatusRunning},
			execs: []*model.AgentExecution{{RunID: pairedRun, ExecutionID: pairedRun, Provider: "pi-cli", Status: model.AgentExecutionStatusDispatching}},
		},
		{
			task:  &model.Task{TaskID: "task-recovered", DedupeKey: "d-recovered", Type: "review_mr", Role: "ReviewerWorker", Status: model.TaskStatusRetryPending, CurrentRunID: &recoveredRun},
			run:   &model.Run{RunID: "run-orphan-recovered", TaskID: "task-recovered", WorkerRole: "ReviewerWorker", Status: model.RunStatusRunning},
			execs: []*model.AgentExecution{{RunID: "run-orphan-recovered", ExecutionID: "run-orphan-recovered", Provider: "pi-cli", Status: model.AgentExecutionStatusDispatching}},
		},
		{
			task:  &model.Task{TaskID: "task-switched", DedupeKey: "d-switched", Type: "review_mr", Role: "ReviewerWorker", Status: model.TaskStatusRunning, CurrentRunID: &switchedCurrent},
			run:   &model.Run{RunID: "run-orphan-switched", TaskID: "task-switched", WorkerRole: "ReviewerWorker", Status: model.RunStatusRunning},
			execs: []*model.AgentExecution{{RunID: "run-orphan-switched", ExecutionID: "run-orphan-switched", Provider: "pi-cli", Status: model.AgentExecutionStatusDispatching}},
		},
		{
			task:  &model.Task{TaskID: "task-human", DedupeKey: "d-human", Type: "review_mr", Role: "ReviewerWorker", Status: model.TaskStatusHumanRequired},
			run:   &model.Run{RunID: "run-orphan-human", TaskID: "task-human", WorkerRole: "ReviewerWorker", Status: model.RunStatusRunning},
			execs: []*model.AgentExecution{{RunID: "run-orphan-human", ExecutionID: "run-orphan-human", Provider: "pi-cli", Status: model.AgentExecutionStatusDispatching}},
		},
		{
			task:  &model.Task{TaskID: "task-accepted", DedupeKey: "d-accepted", Type: "review_mr", Role: "ReviewerWorker", Status: model.TaskStatusRetryPending},
			run:   &model.Run{RunID: "run-orphan-accepted", TaskID: "task-accepted", WorkerRole: "ReviewerWorker", Status: model.RunStatusRunning},
			execs: []*model.AgentExecution{{RunID: "run-orphan-accepted", ExecutionID: "run-orphan-accepted", Provider: "pi-cli", Status: model.AgentExecutionStatusAccepted}},
		},
		{
			task:  &model.Task{TaskID: "task-terminal", DedupeKey: "d-terminal", Type: "review_mr", Role: "ReviewerWorker", Status: model.TaskStatusHumanRequired},
			run:   &model.Run{RunID: "run-orphan-failed", TaskID: "task-terminal", WorkerRole: "ReviewerWorker", Status: model.RunStatusFailed},
			execs: []*model.AgentExecution{{RunID: "run-orphan-failed", ExecutionID: "run-orphan-failed", Provider: "pi-cli", Status: model.AgentExecutionStatusFailed}},
		},
		{
			// run 行缺失：意图行成了彻底的孤儿（runs.run_id IS NULL 分支）。
			task:  nil,
			run:   nil,
			execs: []*model.AgentExecution{{RunID: "run-no-run-row", ExecutionID: "run-no-run-row", Provider: "pi-cli", Status: model.AgentExecutionStatusDispatching}},
		},
		{
			// run 行在、任务行缺失（tasks.task_id IS NULL 分支）。
			task:  nil,
			run:   &model.Run{RunID: "run-no-task-row", TaskID: "task-gone", WorkerRole: "ReviewerWorker", Status: model.RunStatusRunning},
			execs: []*model.AgentExecution{{RunID: "run-no-task-row", ExecutionID: "run-no-task-row", Provider: "pi-cli", Status: model.AgentExecutionStatusDispatching}},
		},
	}
	tasks := NewTaskRepository(db)
	runsRepo := NewRunRepository(db)
	for _, item := range rows {
		if item.task != nil {
			if err := tasks.Create(ctx, item.task); err != nil {
				t.Fatalf("create task %s: %v", item.task.TaskID, err)
			}
		}
		if item.run != nil {
			if err := runsRepo.Create(ctx, item.run); err != nil {
				t.Fatalf("create run %s: %v", item.run.RunID, err)
			}
		}
		for _, exec := range item.execs {
			if err := repo.Create(ctx, exec); err != nil {
				t.Fatalf("create execution %s: %v", exec.RunID, err)
			}
		}
	}

	settled, err := repo.SettleOrphanedDispatchIntents(ctx, now)
	if err != nil {
		t.Fatalf("settle orphaned intents: %v", err)
	}
	if settled != 5 {
		t.Fatalf("expected 5 orphaned dispatch intents settled, got %d", settled)
	}
	for _, runID := range []string{"run-orphan-recovered", "run-orphan-switched", "run-orphan-human", "run-no-run-row", "run-no-task-row"} {
		row, err := repo.GetByRunID(ctx, runID)
		if err != nil {
			t.Fatalf("load %s: %v", runID, err)
		}
		if row.Status != model.AgentExecutionStatusInterrupted || row.ErrorCode != "dispatch_intent_orphaned" || row.FinishedAt == nil {
			t.Fatalf("%s must be settled as interrupted with error code, got %#v", runID, row)
		}
	}
	kept, err := repo.GetByRunID(ctx, pairedRun)
	if err != nil {
		t.Fatalf("load paired intent: %v", err)
	}
	if kept.Status != model.AgentExecutionStatusDispatching || kept.ErrorCode != "" {
		t.Fatalf("a live paired dispatch intent must not be settled: %#v", kept)
	}
	for _, runID := range []string{"run-orphan-accepted", "run-orphan-failed"} {
		row, err := repo.GetByRunID(ctx, runID)
		if err != nil {
			t.Fatalf("load %s: %v", runID, err)
		}
		if row.Status == model.AgentExecutionStatusInterrupted {
			t.Fatalf("%s is not a dispatching row and must be left to its own lifecycle: %#v", runID, row)
		}
	}

	again, err := repo.SettleOrphanedDispatchIntents(ctx, now)
	if err != nil {
		t.Fatalf("second settle: %v", err)
	}
	if again != 0 {
		t.Fatalf("settlement must be idempotent, got %d on rerun", again)
	}
}

// TestMySQLSettleOrphanedDispatchIntents 是孤儿意图结算的 MySQL 变体：UPDATE
// 目标表内嵌同表子查询会触发 MySQL ERROR 1093，结算因此拆成先查后改两步。
// SQLite 无法暴露该方言限制，本用例仅在提供真实 MySQL DSN 时运行。
func TestMySQLSettleOrphanedDispatchIntents(t *testing.T) {
	admin := storetest.RequireMySQL(t)
	dsn := storetest.NewDatabase(t, admin, "settle_orphan_intents")
	db, err := store.Open(dsn)
	if err != nil {
		t.Fatalf("open mysql db: %v", err)
	}
	if err := store.Migrate(db, &model.Task{}, &model.Run{}, &model.AgentExecution{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewAgentExecutionRepository(db)
	ctx := context.Background()
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)

	pairedRun := "run-paired"
	recoveredRun := "run-orphan-recovered"
	rows := []any{
		&model.Task{TaskID: "task-paired", DedupeKey: "d-paired", Type: "review_mr", Role: "ReviewerWorker", Status: model.TaskStatusRunning, CurrentRunID: &pairedRun},
		&model.Run{RunID: pairedRun, TaskID: "task-paired", WorkerRole: "ReviewerWorker", Status: model.RunStatusRunning},
		&model.AgentExecution{RunID: pairedRun, ExecutionID: pairedRun, Provider: "pi-cli", Status: model.AgentExecutionStatusDispatching},
		&model.Task{TaskID: "task-recovered", DedupeKey: "d-recovered", Type: "review_mr", Role: "ReviewerWorker", Status: model.TaskStatusRetryPending, CurrentRunID: &recoveredRun},
		&model.Run{RunID: recoveredRun, TaskID: "task-recovered", WorkerRole: "ReviewerWorker", Status: model.RunStatusRunning},
		&model.AgentExecution{RunID: recoveredRun, ExecutionID: recoveredRun, Provider: "pi-cli", Status: model.AgentExecutionStatusDispatching},
		&model.AgentExecution{RunID: "run-no-run-row", ExecutionID: "run-no-run-row", Provider: "pi-cli", Status: model.AgentExecutionStatusDispatching},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}

	settled, err := repo.SettleOrphanedDispatchIntents(ctx, now)
	if err != nil {
		t.Fatalf("settle on mysql: %v", err)
	}
	if settled != 2 {
		t.Fatalf("expected 2 orphaned intents settled on mysql, got %d", settled)
	}
	row, err := repo.GetByRunID(ctx, recoveredRun)
	if err != nil {
		t.Fatalf("load settled row: %v", err)
	}
	if row.Status != model.AgentExecutionStatusInterrupted || row.ErrorCode != "dispatch_intent_orphaned" {
		t.Fatalf("mysql settlement must mark interrupted with error code, got %#v", row)
	}
	again, err := repo.SettleOrphanedDispatchIntents(ctx, now)
	if err != nil {
		t.Fatalf("second settle on mysql: %v", err)
	}
	if again != 0 {
		t.Fatalf("mysql settlement must be idempotent, got %d on rerun", again)
	}
}
