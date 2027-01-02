package app

import (
	"context"
	"testing"
	"time"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/store/repository"
	"sdlc-coordinator/internal/workspaceproto"

	"gorm.io/gorm"
)

func newCapacityRollbackAuthorizationWorld(t *testing.T) (*gorm.DB, *model.Task, *model.Run) {
	t.Helper()
	db, err := store.Open("file:" + model.NewID("capacity_auth") + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := store.Migrate(db,
		&model.Task{}, &model.Run{}, &model.AgentExecution{}, &model.StopRequest{},
		&model.ActionAdmission{}, &model.ResultSubmission{}, &model.WorkItemLease{},
		&model.Effect{}, &model.Writeback{}, &model.MergeGateAudit{},
	); err != nil {
		t.Fatal(err)
	}
	runID := "run-capacity-" + model.NewID("x")
	task := &model.Task{
		TaskID: "task-" + runID, DedupeKey: "dedupe-" + runID, Type: "develop_from_issue", Role: "DeveloperWorker",
		Status: model.TaskStatusRetryPending,
	}
	completed := time.Now().UTC().Add(-time.Minute)
	run := &model.Run{
		RunID: runID, TaskID: task.TaskID, WorkerRole: "DeveloperWorker",
		Status: model.RunStatusInterrupted, ErrorMessage: "runner capacity rejected", CompletedAt: &completed,
	}
	if err := db.Create(task).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(run).Error; err != nil {
		t.Fatal(err)
	}
	return db, task, run
}

func TestCapacityRollbackCleanupAuthorization(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		mutate func(t *testing.T, db *gorm.DB, task *model.Task, run *model.Run)
		want   bool
	}{
		{
			name: "capacity rollback run is cleanable",
			want: true,
		},
		{
			name: "current run is denied",
			mutate: func(t *testing.T, db *gorm.DB, task *model.Task, run *model.Run) {
				if err := db.Model(task).Update("current_run_id", run.RunID).Error; err != nil {
					t.Fatal(err)
				}
			},
			want: false,
		},
		{
			name: "stop request is denied",
			mutate: func(t *testing.T, db *gorm.DB, task *model.Task, run *model.Run) {
				if err := db.Create(&model.StopRequest{
					StopID: "stop-" + run.RunID, DedupeKey: task.TaskID + ":stop", TaskID: task.TaskID, RunID: run.RunID,
					Scope: "task", RequestedBy: "admin", DeliveryStatus: model.StopDeliveryWaitingExit,
				}).Error; err != nil {
					t.Fatal(err)
				}
			},
			want: false,
		},
		{
			name: "agent execution is denied",
			mutate: func(t *testing.T, db *gorm.DB, task *model.Task, run *model.Run) {
				if err := db.Create(&model.AgentExecution{
					RunID: run.RunID, ExecutionID: run.RunID, Provider: "codex-cli",
					Status: model.AgentExecutionStatusFailed, RequestHash: "hash",
				}).Error; err != nil {
					t.Fatal(err)
				}
			},
			want: false,
		},
		{
			name: "pending writeback is denied",
			mutate: func(t *testing.T, db *gorm.DB, task *model.Task, run *model.Run) {
				if err := db.Create(&model.Writeback{
					TaskID: task.TaskID, RunID: run.RunID, DedupeKey: "wb-" + run.RunID, Kind: "create_merge_request",
					ProjectID: "group/project", Status: model.WritebackStatusPending,
				}).Error; err != nil {
					t.Fatal(err)
				}
			},
			want: false,
		},
		{
			name: "pending effect is denied",
			mutate: func(t *testing.T, db *gorm.DB, task *model.Task, run *model.Run) {
				if err := db.Create(&model.Effect{
					TaskID: task.TaskID, RunID: run.RunID, DedupeKey: "effect-" + run.RunID, Kind: "send_im_message",
					Target: "team", Status: model.EffectStatusPending,
				}).Error; err != nil {
					t.Fatal(err)
				}
			},
			want: false,
		},
		{
			name: "active delivery lease is denied",
			mutate: func(t *testing.T, db *gorm.DB, task *model.Task, run *model.Run) {
				if _, won, err := repository.NewWorkItemLeaseRepository(db).Acquire(ctx, "developer-delivery:"+run.RunID, "owner", "op", time.Hour); err != nil || !won {
					t.Fatalf("acquire delivery lease: won=%v err=%v", won, err)
				}
			},
			want: false,
		},
		{
			name: "expired lease and terminal records are cleanable",
			mutate: func(t *testing.T, db *gorm.DB, task *model.Task, run *model.Run) {
				lease, won, err := repository.NewWorkItemLeaseRepository(db).Acquire(ctx, "developer-delivery:"+run.RunID, "owner", "op", time.Minute)
				if err != nil || !won {
					t.Fatalf("acquire lease: won=%v err=%v", won, err)
				}
				if err := db.Model(&model.WorkItemLease{}).Where("scope = ?", lease.Scope).Update("lease_until", time.Now().UTC().Add(-time.Minute)).Error; err != nil {
					t.Fatal(err)
				}
				if err := db.Create(&model.Writeback{
					TaskID: task.TaskID, RunID: run.RunID, DedupeKey: "wb-" + run.RunID, Kind: "create_merge_request",
					ProjectID: "group/project", Status: model.WritebackStatusFailed,
				}).Error; err != nil {
					t.Fatal(err)
				}
				if err := db.Create(&model.Effect{
					TaskID: task.TaskID, RunID: run.RunID, DedupeKey: "effect-" + run.RunID, Kind: "send_im_message",
					Target: "team", Status: model.EffectStatusSkipped,
				}).Error; err != nil {
					t.Fatal(err)
				}
			},
			want: true,
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			db, task, run := newCapacityRollbackAuthorizationWorld(t)
			if test.mutate != nil {
				test.mutate(t, db, task, run)
			}
			decision, err := authorizeRunnerOperation(ctx, db, workspaceproto.AuthorizationRequest{
				OperationID: "op", Kind: workspaceproto.KindCleanup, TaskID: task.TaskID, RunID: run.RunID,
			})
			if err != nil {
				t.Fatalf("authorize cleanup: %v", err)
			}
			if decision.Authorized != test.want {
				t.Fatalf("cleanup authorized = %v (reason=%q), want %v", decision.Authorized, decision.Reason, test.want)
			}
		})
	}
}
