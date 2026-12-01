package orchestrator

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/store/repository"
	"sdlc-coordinator/internal/store/storetest"

	"gorm.io/gorm"
)

func TestTickDefersConfigurationVetoWithoutChargingAttempt(t *testing.T) {
	for _, role := range []string{"DeveloperWorker", "ReviewerWorker", "TesterWorker"} {
		t.Run(role, func(t *testing.T) {
			ctx := context.Background()
			db := openDispatchDeferralDB(t, testDatabaseDSN(t))
			tasks, runs := repository.NewTaskRepository(db), repository.NewRunRepository(db)
			settings := ReviewerRunnerSettings{ResolveRepository: stubRunnerRepository()}
			developer := &configurationVetoDeveloper{beforeVeto: func(DeveloperRunnerStartRequest) {}}
			reviewer := &fakeReviewerRunnerCoordinator{startErrors: []error{ErrDispatchRevisionStale}}
			tester := &fakeTesterRunnerCoordinator{startErrors: []error{ErrDispatchRevisionStale}}
			orch := New(tasks, runs, WithDeveloperRunner(developer, settings), WithReviewerRunner(reviewer, settings), WithTesterRunner(tester, settings))
			var task *model.Task
			switch role {
			case "DeveloperWorker":
				task = prescriptionDeveloperTask("deferred", "agent/deferred")
				repositoryID := fixtureRepositoryID
				task.RepositoryID = &repositoryID
			case "ReviewerWorker":
				task = reviewerRunnerTickTask("deferred", model.TaskStatusRetryPending)
			case "TesterWorker":
				task = testerVerificationTickTask("deferred", model.TaskStatusRetryPending)
			}
			task.Status = model.TaskStatusRetryPending
			task.RecoveryGeneration, task.RetryCycleBaseCount, task.RetryCycleMaxAttempts, task.AttemptCount = 1, 3, 1, 3
			task.LastError = "previous execution failure"
			if err := tasks.Create(ctx, task); err != nil {
				t.Fatal(err)
			}
			tick, err := orch.Tick(ctx, TickRequest{DispatchLimit: 1})
			if err != nil {
				t.Fatal(err)
			}
			current, err := tasks.GetByTaskID(ctx, task.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			if current.AttemptCount != task.AttemptCount || current.Status != model.TaskStatusRetryPending || current.LeaseUntil != nil || current.CurrentRunID != nil || current.LastError != task.LastError {
				t.Fatalf("temporary veto still charged the last attempt: status=%s attempts=%d lease=%v run=%v error=%q", current.Status, current.AttemptCount, current.LeaseUntil, current.CurrentRunID, current.LastError)
			}
			if len(tick.DispatchedTasks) != 0 || len(tick.DispatchFailures) != 0 {
				t.Fatalf("configuration veto was reported as an execution: %+v", tick)
			}
			var deferred model.Run
			if err := db.Where("task_id = ?", task.TaskID).Take(&deferred).Error; err != nil {
				t.Fatal(err)
			}
			if deferred.Status != model.RunStatusInterrupted || deferred.CompletedAt == nil {
				t.Fatalf("deferred run was not closed: status=%s", deferred.Status)
			}
			if _, err := repository.NewAgentExecutionRepository(db).GetByRunID(ctx, deferred.RunID); !errors.Is(err, repository.ErrNotFound) {
				t.Fatalf("deferral left a dispatch intent: %v", err)
			}
			developer.beforeVeto = nil
			retry, err := orch.Tick(ctx, TickRequest{DispatchLimit: 1})
			if err != nil || len(retry.DispatchedTasks) != 1 || retry.DispatchedTasks[0].RunID == deferred.RunID {
				t.Fatalf("next dispatch did not use the preserved attempt: %+v, %v", retry, err)
			}
			current, err = tasks.GetByTaskID(ctx, task.TaskID)
			if err != nil || current.Status != model.TaskStatusRunning || current.AttemptCount != task.AttemptCount+1 {
				t.Fatalf("next dispatch did not charge exactly one attempt: %+v, %v", current, err)
			}
		})
	}
}

func TestConfigurationVetoPreservesInterveningRunState(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql"} {
		t.Run(dialect, func(t *testing.T) {
			ownerDSN := ""
			if dialect == "mysql" {
				ownerDSN = storetest.RequireMySQL(t)
			}
			for _, state := range []string{"stopped", "finalizing", "finalized", "taken over", "intent exists"} {
				t.Run(state, func(t *testing.T) {
					dsn := testDatabaseDSN(t)
					if ownerDSN != "" {
						dsn = storetest.NewDatabase(t, ownerDSN, "dispatch_deferral")
					}
					db := openDispatchDeferralDB(t, dsn)
					other := openDispatchDeferralDB(t, dsn)
					tasks, runs := repository.NewTaskRepository(db), repository.NewRunRepository(db)
					ctx := context.Background()
					task := prescriptionDeveloperTask("deferred", "agent/deferred")
					task.Status = model.TaskStatusPending
					if err := tasks.Create(ctx, task); err != nil {
						t.Fatal(err)
					}
					var beforeTask *model.Task
					var beforeRun *model.Run
					developer := &configurationVetoDeveloper{beforeVeto: func(request DeveloperRunnerStartRequest) {
						runID := request.Run.RunID
						err := other.Transaction(func(tx *gorm.DB) error {
							updates := map[string]any{}
							var runStatus model.RunStatus
							switch state {
							case "stopped":
								updates["status"], runStatus = model.TaskStatusInterrupted, model.RunStatusInterrupted
							case "finalizing":
								updates["status"], runStatus = model.TaskStatusFinalizing, model.RunStatusFinalizing
							case "finalized":
								updates["status"], runStatus = model.TaskStatusSucceeded, model.RunStatusSucceeded
							case "taken over":
								updates["current_run_id"], updates["attempt_count"] = "replacement-run", request.Task.AttemptCount+1
								if err := tx.Create(&model.Run{RunID: "replacement-run", TaskID: task.TaskID, WorkerRole: task.Role, Status: model.RunStatusRunning}).Error; err != nil {
									return err
								}
							case "intent exists":
								return tx.Create(&model.AgentExecution{RunID: runID, ExecutionID: runID, Provider: "pi-cli", Status: model.AgentExecutionStatusDispatching}).Error
							}
							if runStatus != "" {
								if err := tx.Model(&model.Run{}).Where("run_id = ?", runID).Update("status", runStatus).Error; err != nil {
									return err
								}
							}
							return tx.Model(&model.Task{}).Where("task_id = ?", task.TaskID).Updates(updates).Error
						})
						if err != nil {
							t.Fatal(err)
						}
						beforeTask, err = tasks.GetByTaskID(ctx, task.TaskID)
						if err != nil {
							t.Fatal(err)
						}
						beforeRun, err = runs.GetByRunID(ctx, runID)
						if err != nil {
							t.Fatal(err)
						}
					}}
					orch := New(tasks, runs, WithDeveloperRunner(developer, ReviewerRunnerSettings{ResolveRepository: stubRunnerRepository()}))
					if _, err := orch.DispatchDeveloperTask(ctx, task.TaskID); !errors.Is(err, ErrDispatchRevisionStale) || beforeTask == nil || beforeRun == nil {
						t.Fatalf("did not reach the configuration veto: %v", err)
					}
					currentTask, err := tasks.GetByTaskID(ctx, task.TaskID)
					if err != nil || !reflect.DeepEqual(currentTask, beforeTask) {
						t.Errorf("deferral overwrote concurrent task state: before=%+v after=%+v err=%v", beforeTask, currentTask, err)
					}
					currentRun, err := runs.GetByRunID(ctx, beforeRun.RunID)
					if err != nil || !reflect.DeepEqual(currentRun, beforeRun) {
						t.Errorf("deferral overwrote concurrent run state: before=%+v after=%+v err=%v", beforeRun, currentRun, err)
					}
				})
			}
		})
	}
}

func openDispatchDeferralDB(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
	db, err := store.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := store.Migrate(db, &model.Task{}, &model.Run{}, &model.AgentExecution{}); err != nil {
		t.Fatal(err)
	}
	return db
}

type configurationVetoDeveloper struct {
	fakeDeveloperRunnerCoordinator
	beforeVeto func(DeveloperRunnerStartRequest)
}

func (f *configurationVetoDeveloper) Start(ctx context.Context, request DeveloperRunnerStartRequest) (*model.AgentExecution, error) {
	if f.beforeVeto != nil {
		f.beforeVeto(request)
		return nil, ErrDispatchRevisionStale
	}
	return f.fakeDeveloperRunnerCoordinator.Start(ctx, request)
}
