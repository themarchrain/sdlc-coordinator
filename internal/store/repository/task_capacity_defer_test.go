package repository

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/store/storetest"

	"gorm.io/gorm"
)

func openCapacityDeferDB(t *testing.T, backend, prefix string) *gorm.DB {
	t.Helper()
	dsn := "file:" + t.Name() + "?mode=memory&cache=shared"
	if backend == "mysql" {
		dsn = storetest.NewDatabase(t, storetest.RequireMySQL(t), prefix)
	}
	db, err := store.Open(dsn)
	if err != nil {
		t.Fatalf("open %s: %v", backend, err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := store.Migrate(db, &model.Task{}, &model.Run{}, &model.AgentExecution{}); err != nil {
		t.Fatalf("migrate %s: %v", backend, err)
	}
	return db
}

func seedCapacityDeferState(t *testing.T, db *gorm.DB, suffix string, status model.AgentExecutionStatus) (*model.Task, *model.Run, *model.AgentExecution) {
	t.Helper()
	ctx := context.Background()
	runID := "run-capacity-" + suffix
	taskID := "task-capacity-" + suffix
	lease := time.Now().UTC().Add(time.Hour)
	task := &model.Task{
		TaskID: taskID, DedupeKey: "capacity-defer:" + suffix, Type: "develop_from_issue", Role: "DeveloperWorker",
		Status: model.TaskStatusRunning, CurrentRunID: &runID, AttemptCount: 3, LeaseUntil: &lease,
	}
	if err := NewTaskRepository(db).Create(ctx, task); err != nil {
		t.Fatal(err)
	}
	run := &model.Run{RunID: runID, TaskID: taskID, WorkerRole: "DeveloperWorker", Status: model.RunStatusRunning}
	if err := NewRunRepository(db).Create(ctx, run); err != nil {
		t.Fatal(err)
	}
	execution := &model.AgentExecution{
		RunID: runID, ExecutionID: runID, Provider: "developer-cli",
		Status: status, RequestHash: fmt.Sprintf("%064d", len(suffix)),
	}
	if err := db.Create(execution).Error; err != nil {
		t.Fatal(err)
	}
	return task, run, execution
}

func TestDeferCapacityRejectedDispatchRollsBackDispatchingIntent(t *testing.T) {
	for _, backend := range []string{"sqlite", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			db := openCapacityDeferDB(t, backend, "capacity_defer")
			ctx := context.Background()
			task, run, _ := seedCapacityDeferState(t, db, backend+"-ok", model.AgentExecutionStatusDispatching)
			repo := NewTaskRepository(db)
			reason := "runner capacity exhausted during execution creation"
			if err := repo.DeferCapacityRejectedDispatch(ctx, task.TaskID, run.RunID, reason); err != nil {
				t.Fatalf("defer capacity rejected dispatch: %v", err)
			}
			reloadedTask, err := repo.GetByTaskID(ctx, task.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			if reloadedTask.Status != model.TaskStatusRetryPending || reloadedTask.CurrentRunID != nil || reloadedTask.LeaseUntil != nil || reloadedTask.AttemptCount != task.AttemptCount-1 {
				t.Fatalf("task was not rolled back: %+v", reloadedTask)
			}
			reloadedRun, err := NewRunRepository(db).GetByRunID(ctx, run.RunID)
			if err != nil {
				t.Fatal(err)
			}
			if reloadedRun.Status != model.RunStatusInterrupted || reloadedRun.CompletedAt == nil || reloadedRun.ErrorMessage != reason {
				t.Fatalf("run was not closed: %+v", reloadedRun)
			}
			if _, err := NewAgentExecutionRepository(db).GetByRunID(ctx, run.RunID); !errors.Is(err, ErrNotFound) {
				t.Fatalf("dispatching intent was not deleted: %v", err)
			}
		})
	}
}

func TestDeferCapacityRejectedDispatchRefusesNonDispatchingIntent(t *testing.T) {
	for _, backend := range []string{"sqlite", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			db := openCapacityDeferDB(t, backend, "capacity_defer_status")
			ctx := context.Background()
			repo := NewTaskRepository(db)
			for _, status := range []model.AgentExecutionStatus{
				model.AgentExecutionStatusAccepted,
				model.AgentExecutionStatusStarting,
				model.AgentExecutionStatusRunning,
				model.AgentExecutionStatusSucceeded,
				model.AgentExecutionStatusFailed,
			} {
				t.Run(string(status), func(t *testing.T) {
					task, run, execution := seedCapacityDeferState(t, db, backend+"-"+string(status), status)
					if err := repo.DeferCapacityRejectedDispatch(ctx, task.TaskID, run.RunID, "capacity rejected"); err != nil {
						t.Fatalf("defer capacity rejected dispatch: %v", err)
					}
					reloadedTask, err := repo.GetByTaskID(ctx, task.TaskID)
					if err != nil {
						t.Fatal(err)
					}
					if reloadedTask.Status != model.TaskStatusRunning || reloadedTask.CurrentRunID == nil || *reloadedTask.CurrentRunID != run.RunID || reloadedTask.AttemptCount != task.AttemptCount {
						t.Fatalf("task changed for %s intent: %+v", status, reloadedTask)
					}
					reloadedRun, err := NewRunRepository(db).GetByRunID(ctx, run.RunID)
					if err != nil {
						t.Fatal(err)
					}
					if reloadedRun.Status != model.RunStatusRunning || reloadedRun.CompletedAt != nil {
						t.Fatalf("run changed for %s intent: %+v", status, reloadedRun)
					}
					stored, err := NewAgentExecutionRepository(db).GetByRunID(ctx, run.RunID)
					if err != nil {
						t.Fatalf("execution for %s intent disappeared: %v", status, err)
					}
					if stored.Status != status || stored.ID != execution.ID {
						t.Fatalf("execution changed for %s intent: %+v", status, stored)
					}
				})
			}
		})
	}
}

func TestDeferCapacityRejectedDispatchRequiresMatchingRunningState(t *testing.T) {
	for _, backend := range []string{"sqlite", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			db := openCapacityDeferDB(t, backend, "capacity_defer_guard")
			ctx := context.Background()
			repo := NewTaskRepository(db)
			scenarios := []struct {
				name   string
				mutate func(tx *gorm.DB, task *model.Task, run *model.Run)
			}{
				{
					name: "task not running",
					mutate: func(tx *gorm.DB, task *model.Task, _ *model.Run) {
						tx.Model(&model.Task{}).Where("task_id = ?", task.TaskID).Update("status", model.TaskStatusWaitingMerge)
					},
				},
				{
					name: "task current run differs",
					mutate: func(tx *gorm.DB, task *model.Task, _ *model.Run) {
						tx.Model(&model.Task{}).Where("task_id = ?", task.TaskID).Update("current_run_id", "other-run")
					},
				},
				{
					name: "run not running",
					mutate: func(tx *gorm.DB, _ *model.Task, run *model.Run) {
						tx.Model(&model.Run{}).Where("run_id = ?", run.RunID).Update("status", model.RunStatusSucceeded)
					},
				},
				{
					name: "attempt count zero",
					mutate: func(tx *gorm.DB, task *model.Task, _ *model.Run) {
						tx.Model(&model.Task{}).Where("task_id = ?", task.TaskID).Update("attempt_count", 0)
					},
				},
				{
					name: "intent missing",
					mutate: func(tx *gorm.DB, _ *model.Task, run *model.Run) {
						tx.Where("run_id = ?", run.RunID).Delete(&model.AgentExecution{})
					},
				},
			}
			for _, scenario := range scenarios {
				t.Run(scenario.name, func(t *testing.T) {
					task, run, execution := seedCapacityDeferState(t, db, backend+"-"+scenario.name, model.AgentExecutionStatusDispatching)
					if err := db.Transaction(func(tx *gorm.DB) error {
						scenario.mutate(tx, task, run)
						return nil
					}); err != nil {
						t.Fatal(err)
					}
					beforeTask, err := repo.GetByTaskID(ctx, task.TaskID)
					if err != nil {
						t.Fatal(err)
					}
					beforeRun, err := NewRunRepository(db).GetByRunID(ctx, run.RunID)
					if err != nil {
						t.Fatal(err)
					}
					if err := repo.DeferCapacityRejectedDispatch(ctx, task.TaskID, run.RunID, "capacity rejected"); err != nil {
						t.Fatalf("defer capacity rejected dispatch: %v", err)
					}
					afterTask, err := repo.GetByTaskID(ctx, task.TaskID)
					if err != nil {
						t.Fatal(err)
					}
					if afterTask.Status != beforeTask.Status || afterTask.AttemptCount != beforeTask.AttemptCount ||
						!sameStringPointer(afterTask.CurrentRunID, beforeTask.CurrentRunID) || !sameTimePointer(afterTask.LeaseUntil, beforeTask.LeaseUntil) {
						t.Fatalf("task changed in guard scenario %s: before=%+v after=%+v", scenario.name, beforeTask, afterTask)
					}
					afterRun, err := NewRunRepository(db).GetByRunID(ctx, run.RunID)
					if err != nil {
						t.Fatal(err)
					}
					if afterRun.Status != beforeRun.Status || afterRun.CompletedAt != nil {
						t.Fatalf("run changed in guard scenario %s: before=%+v after=%+v", scenario.name, beforeRun, afterRun)
					}
					if scenario.name == "intent missing" {
						if _, err := NewAgentExecutionRepository(db).GetByRunID(ctx, run.RunID); !errors.Is(err, ErrNotFound) {
							t.Fatalf("missing intent reappeared: %v", err)
						}
						return
					}
					stored, err := NewAgentExecutionRepository(db).GetByRunID(ctx, run.RunID)
					if err != nil || stored.ID != execution.ID || stored.Status != model.AgentExecutionStatusDispatching {
						t.Fatalf("execution changed in guard scenario %s: stored=%+v err=%v", scenario.name, stored, err)
					}
				})
			}
		})
	}
}

func sameStringPointer(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func sameTimePointer(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}
