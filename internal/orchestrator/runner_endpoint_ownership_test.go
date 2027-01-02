package orchestrator

import (
	"context"
	"errors"
	"strings"
	"testing"

	"sdlc-coordinator/internal/model"
)

func TestTickDefersWhenPinnedEndpointIsReassigned(t *testing.T) {
	ctx := context.Background()
	client := &statefulCapacityClient{endpoint: "http://runner-a"}
	router := &fakeTenantRouter{
		attempt: RunnerAttempt{Client: client, Endpoint: "http://runner-a"},
		pinned:  map[string]ReviewerRunnerClient{"http://runner-a": client},
	}
	world := newCapacityDispatchWorld(t, testDatabaseDSN(t), client, WithTenantRunnerRouter(router))
	verified := 0
	world.coordinator.core.SetRunnerEndpointOwnershipVerifier(func(_ context.Context, endpoint string) (bool, error) {
		verified++
		if endpoint != "http://runner-a" {
			t.Errorf("ownership verifier endpoint = %q, want http://runner-a", endpoint)
		}
		return false, nil
	})
	task := world.createPendingDeveloperTask(t, "task-endpoint-reassigned")

	tick, err := world.orchestrator().Tick(ctx, TickRequest{DispatchLimit: 1})
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if verified != 1 {
		t.Fatalf("ownership verifications = %d, want 1", verified)
	}
	if len(tick.DispatchedTasks) != 0 || len(tick.DispatchFailures) != 0 {
		t.Fatalf("reassigned endpoint must defer quietly: dispatched=%#v failures=%#v", tick.DispatchedTasks, tick.DispatchFailures)
	}
	if world.preparer.calls != 0 || world.bundleSink.calls != 0 {
		t.Fatalf("reassigned endpoint must abort before prepare/bundle: prepares=%d bundles=%d", world.preparer.calls, world.bundleSink.calls)
	}
	checks, creates, releases := client.counts()
	if checks != 1 || creates != 0 || len(releases) != 0 {
		t.Fatalf("reassigned endpoint runner calls: checks=%d creates=%d releases=%v", checks, creates, releases)
	}
	current, err := world.tasks.GetByTaskID(ctx, task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Status != model.TaskStatusRetryPending || current.AttemptCount != 0 || current.CurrentRunID != nil || current.LeaseUntil != nil {
		t.Fatalf("reassigned endpoint did not roll back task: %+v", current)
	}
	var runs []model.Run
	if err := world.db.Where("task_id = ?", task.TaskID).Find(&runs).Error; err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 {
		t.Fatalf("runs = %#v, want one interrupted run", runs)
	}
	if runs[0].Status != model.RunStatusInterrupted || runs[0].CompletedAt == nil || runs[0].RunnerEndpoint != "" || !strings.Contains(runs[0].ErrorMessage, ErrRunnerEndpointReassigned.Error()) {
		t.Fatalf("reassigned endpoint run was not rolled back cleanly: %+v", runs[0])
	}
	var intents int64
	if err := world.db.Model(&model.AgentExecution{}).Count(&intents).Error; err != nil || intents != 0 {
		t.Fatalf("reassigned endpoint left intents=%d err=%v", intents, err)
	}
}

func TestResolveAndPinEndpointOwnershipVerificationFailsClosed(t *testing.T) {
	world := newAgentRunnerRoutingWorld(t)
	clientA := &scriptedRunnerClient{endpoint: "http://runner-a"}
	attempt := RunnerAttempt{Client: clientA, Endpoint: "http://runner-a"}
	world.coordinator.SetRunnerEndpointOwnershipVerifier(func(context.Context, string) (bool, error) {
		return false, errors.New("control plane unavailable")
	})

	_, err := world.coordinator.resolveAndPinEndpointWithCandidate(context.Background(), world.task, world.run, &attempt)
	if err == nil || !strings.Contains(err.Error(), "verify runner endpoint ownership") {
		t.Fatalf("verification error must fail closed, got %v", err)
	}
	if errors.Is(err, ErrRunnerEndpointReassigned) {
		t.Fatalf("verification error must not be treated as reassignment: %v", err)
	}
	if clientA.createCalls != 0 {
		t.Fatalf("verification error must not touch runner, creates=%d", clientA.createCalls)
	}
	stored, err := world.coordinator.runs.GetByRunID(context.Background(), world.run.RunID)
	if err != nil {
		t.Fatalf("reload run after failed verification: %v", err)
	}
	if stored.RunnerEndpoint != "http://runner-a" {
		t.Fatalf("failed verification must not clear the pin: %q", stored.RunnerEndpoint)
	}
}
