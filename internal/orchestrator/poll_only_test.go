package orchestrator

import (
	"context"
	"fmt"
	"testing"
	"time"

	"sdlc-coordinator/internal/model"
)

func TestTickPollOnlyRenewsLeasesWithoutRecovering(t *testing.T) {
	ctx := context.Background()
	taskRepo, runRepo := newTickRepositories(t)
	developer := &fakeDeveloperRunnerCoordinator{reconcileResult: &DeveloperRunnerReconcileResult{
		Execution: &model.AgentExecution{Status: model.AgentExecutionStatusRunning},
	}}
	orch := New(taskRepo, runRepo, WithDeveloperRunner(developer, ReviewerRunnerSettings{ResolveRepository: stubRunnerRepository()}))

	expired := time.Now().UTC().Add(-time.Hour)
	currentRunID := "run-poll-only"
	if err := taskRepo.Create(ctx, &model.Task{
		TaskID: "task-poll-only", DedupeKey: "task-poll-only", Type: "bugfix", Role: "DeveloperWorker",
		Status: model.TaskStatusRunning, CurrentRunID: &currentRunID, LeaseUntil: &expired,
	}); err != nil {
		t.Fatalf("create polled task: %v", err)
	}
	if err := runRepo.Create(ctx, &model.Run{
		RunID: currentRunID, TaskID: "task-poll-only", WorkerRole: "DeveloperWorker",
		Status: model.RunStatusRunning, ExternalSystem: agentRunnerExternalSystem, ExternalID: "execution-poll-only",
	}); err != nil {
		t.Fatalf("create polled run: %v", err)
	}

	legacyRunID := "run-legacy-expired"
	if err := taskRepo.Create(ctx, &model.Task{
		TaskID: "task-legacy-expired", DedupeKey: "task-legacy-expired", Type: "bugfix", Role: "DeveloperWorker",
		Status: model.TaskStatusRunning, CurrentRunID: &legacyRunID, LeaseUntil: &expired,
	}); err != nil {
		t.Fatalf("create legacy task: %v", err)
	}
	if err := runRepo.Create(ctx, &model.Run{
		RunID: legacyRunID, TaskID: "task-legacy-expired", WorkerRole: "DeveloperWorker",
		Status: model.RunStatusRunning, ExternalSystem: "legacy-agent-server", ExternalID: "legacy-execution",
	}); err != nil {
		t.Fatalf("create legacy run: %v", err)
	}

	result, err := orch.Tick(ctx, TickRequest{PollOnly: true, PollLimit: 10})
	if err != nil {
		t.Fatalf("poll-only tick: %v", err)
	}
	if developer.reconcileCalls != 1 {
		t.Fatalf("poll-only tick must poll the running agent run, got %d reconciles", developer.reconcileCalls)
	}
	if len(result.PolledRuns) != 1 || result.PolledRuns[0].RunID != currentRunID {
		t.Fatalf("polled runs = %+v, want only %s", result.PolledRuns, currentRunID)
	}
	if len(result.Recoveries) != 0 || len(result.DispatchedTasks) != 0 || len(result.CleanedArtifacts) != 0 {
		t.Fatalf("poll-only tick must not recover, dispatch, or clean: %+v", result)
	}

	polledTask, err := taskRepo.GetByTaskID(ctx, "task-poll-only")
	if err != nil {
		t.Fatalf("reload polled task: %v", err)
	}
	if polledTask.LeaseUntil == nil || !polledTask.LeaseUntil.After(time.Now().UTC()) {
		t.Fatalf("poll-only tick must renew the lease, got %v", polledTask.LeaseUntil)
	}
	legacyTask, err := taskRepo.GetByTaskID(ctx, "task-legacy-expired")
	if err != nil {
		t.Fatalf("reload legacy task: %v", err)
	}
	if legacyTask.Status != model.TaskStatusRunning {
		t.Fatalf("poll-only tick must not recover expired tasks, got %s", legacyTask.Status)
	}
}

func TestTickPollOnlyCoversEveryRunningRun(t *testing.T) {
	ctx := context.Background()
	taskRepo, runRepo := newTickRepositories(t)
	developer := &fakeDeveloperRunnerCoordinator{reconcileResult: &DeveloperRunnerReconcileResult{
		Execution: &model.AgentExecution{Status: model.AgentExecutionStatusRunning},
	}}
	orch := New(taskRepo, runRepo, WithDeveloperRunner(developer, ReviewerRunnerSettings{ResolveRepository: stubRunnerRepository()}))

	const total = 101
	for i := 0; i < total; i++ {
		taskID := fmt.Sprintf("task-poll-all-%03d", i)
		runID := fmt.Sprintf("run-poll-all-%03d", i)
		currentRunID := runID
		if err := taskRepo.Create(ctx, &model.Task{
			TaskID: taskID, DedupeKey: taskID, Type: "bugfix", Role: "DeveloperWorker",
			Status: model.TaskStatusRunning, CurrentRunID: &currentRunID,
		}); err != nil {
			t.Fatalf("create task %s: %v", taskID, err)
		}
		if err := runRepo.Create(ctx, &model.Run{
			RunID: runID, TaskID: taskID, WorkerRole: "DeveloperWorker",
			Status: model.RunStatusRunning, ExternalSystem: agentRunnerExternalSystem, ExternalID: "execution-" + runID,
		}); err != nil {
			t.Fatalf("create run %s: %v", runID, err)
		}
	}

	if _, err := orch.Tick(ctx, TickRequest{PollOnly: true}); err != nil {
		t.Fatalf("poll-only tick: %v", err)
	}
	if developer.reconcileCalls != total {
		t.Fatalf("poll-only tick reconciled %d runs, want %d", developer.reconcileCalls, total)
	}
}
