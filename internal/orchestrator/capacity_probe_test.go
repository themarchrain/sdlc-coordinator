package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/runner"
)

type capacityProbeClient struct {
	scriptedRunnerClient
	busy         bool
	capacityErr  error
	checkCalls   int
	releaseCalls []string
	releaseErr   error
}

func (c *capacityProbeClient) CheckCapacity(context.Context) (bool, error) {
	c.checkCalls++
	return c.busy, c.capacityErr
}

func (c *capacityProbeClient) ReleaseCapacity(_ context.Context, runID string) error {
	c.releaseCalls = append(c.releaseCalls, runID)
	return c.releaseErr
}

func newCapacityProbeCoordinator(router TenantRunnerRouter, client ReviewerRunnerClient) *AgentRunnerCoordinator {
	return &AgentRunnerCoordinator{router: router, runner: client}
}

func chainAttempts(attempts ...RunnerAttempt) RunnerAttempt {
	var build func(index int) RunnerAttempt
	build = func(index int) RunnerAttempt {
		attempt := attempts[index]
		if index+1 < len(attempts) {
			attempt.next = func() (RunnerAttempt, bool) { return build(index + 1), true }
		}
		return attempt
	}
	return build(0)
}

func probeTask() *model.Task {
	return &model.Task{TaskID: "task-probe", DedupeKey: "task-probe", Role: "DeveloperWorker"}
}

func TestProbeRunnerCapacitySelectsFirstIdleAttempt(t *testing.T) {
	busy := &capacityProbeClient{scriptedRunnerClient: scriptedRunnerClient{endpoint: "http://runner-a"}, busy: true}
	idle := &capacityProbeClient{scriptedRunnerClient: scriptedRunnerClient{endpoint: "http://runner-b"}, busy: false}
	attempt := chainAttempts(
		RunnerAttempt{Client: busy, Endpoint: "http://runner-a"},
		RunnerAttempt{Client: idle, Endpoint: "http://runner-b"},
	)
	router := &fakeTenantRouter{attempt: attempt}
	coordinator := newCapacityProbeCoordinator(router, &scriptedRunnerClient{})

	selected, err := coordinator.probeRunnerCapacity(context.Background(), probeTask())
	if err != nil {
		t.Fatalf("probe capacity: %v", err)
	}
	if selected.Endpoint != "http://runner-b" || selected.Client != idle {
		t.Fatalf("selected attempt = %+v", selected)
	}
	if busy.checkCalls != 1 || idle.checkCalls != 1 || router.taskCalls != 1 {
		t.Fatalf("calls busy=%d idle=%d router=%d", busy.checkCalls, idle.checkCalls, router.taskCalls)
	}
}

func TestProbeRunnerCapacitySkipsUnavailableAttempts(t *testing.T) {
	disconnected := &capacityProbeClient{
		scriptedRunnerClient: scriptedRunnerClient{endpoint: "http://runner-a"},
		capacityErr:          errors.New("connection refused"),
	}
	failed := &capacityProbeClient{
		scriptedRunnerClient: scriptedRunnerClient{endpoint: "http://runner-b"},
		capacityErr:          &runner.HTTPError{Method: http.MethodGet, Path: "/internal/capacity", StatusCode: http.StatusInternalServerError, Body: "boom"},
	}
	idle := &capacityProbeClient{scriptedRunnerClient: scriptedRunnerClient{endpoint: "http://runner-c"}}
	attempt := chainAttempts(
		RunnerAttempt{Client: disconnected, Endpoint: "http://runner-a"},
		RunnerAttempt{Client: failed, Endpoint: "http://runner-b"},
		RunnerAttempt{Client: idle, Endpoint: "http://runner-c"},
	)
	coordinator := newCapacityProbeCoordinator(&fakeTenantRouter{attempt: attempt}, &scriptedRunnerClient{})

	selected, err := coordinator.probeRunnerCapacity(context.Background(), probeTask())
	if err != nil {
		t.Fatalf("probe capacity: %v", err)
	}
	if selected.Endpoint != "http://runner-c" || selected.Client != idle {
		t.Fatalf("selected attempt = %+v", selected)
	}
	if disconnected.checkCalls != 1 || failed.checkCalls != 1 || idle.checkCalls != 1 {
		t.Fatalf("probe attempts = %d/%d/%d", disconnected.checkCalls, failed.checkCalls, idle.checkCalls)
	}
}

func TestProbeRunnerCapacityReturnsExhaustedWhenAllBusyOrUnavailable(t *testing.T) {
	tests := []struct {
		name     string
		attempts []RunnerAttempt
	}{
		{
			name: "all busy",
			attempts: []RunnerAttempt{
				{Client: &capacityProbeClient{busy: true}, Endpoint: "http://runner-a"},
				{Client: &capacityProbeClient{busy: true}, Endpoint: "http://runner-b"},
			},
		},
		{
			name: "all probe error",
			attempts: []RunnerAttempt{
				{Client: &capacityProbeClient{capacityErr: errors.New("connection refused")}, Endpoint: "http://runner-a"},
				{Client: &capacityProbeClient{capacityErr: errors.New("timeout")}, Endpoint: "http://runner-b"},
			},
		},
		{
			name: "mixed busy and error",
			attempts: []RunnerAttempt{
				{Client: &capacityProbeClient{busy: true}, Endpoint: "http://runner-a"},
				{Client: &capacityProbeClient{capacityErr: errors.New("connection refused")}, Endpoint: "http://runner-b"},
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			coordinator := newCapacityProbeCoordinator(&fakeTenantRouter{attempt: chainAttempts(test.attempts...)}, &scriptedRunnerClient{})
			if _, err := coordinator.probeRunnerCapacity(context.Background(), probeTask()); !errors.Is(err, ErrRunnerCapacityExhausted) {
				t.Fatalf("probe err = %v, want ErrRunnerCapacityExhausted", err)
			}
		})
	}
}

func TestProbeRunnerCapacityWithoutRouterProbesDefaultClient(t *testing.T) {
	busy := &capacityProbeClient{busy: true}
	coordinator := newCapacityProbeCoordinator(nil, busy)
	if _, err := coordinator.probeRunnerCapacity(context.Background(), probeTask()); !errors.Is(err, ErrRunnerCapacityExhausted) {
		t.Fatalf("busy default probe err = %v, want ErrRunnerCapacityExhausted", err)
	}
	if busy.checkCalls != 1 {
		t.Fatalf("default client check calls = %d, want 1", busy.checkCalls)
	}

	idle := &capacityProbeClient{scriptedRunnerClient: scriptedRunnerClient{endpoint: "default"}}
	coordinator = newCapacityProbeCoordinator(nil, idle)
	selected, err := coordinator.probeRunnerCapacity(context.Background(), probeTask())
	if err != nil || selected.Client != idle || selected.Endpoint != "" {
		t.Fatalf("idle default probe selected=%+v err=%v", selected, err)
	}
}

func TestProbeRunnerCapacityTreatsClientWithoutProbeAsAvailable(t *testing.T) {
	legacy := &scriptedRunnerClient{endpoint: "legacy"}
	attempt := RunnerAttempt{Client: legacy, Endpoint: "http://legacy-runner"}
	coordinator := newCapacityProbeCoordinator(&fakeTenantRouter{attempt: attempt}, legacy)
	selected, err := coordinator.probeRunnerCapacity(context.Background(), probeTask())
	if err != nil || selected.Client != legacy || selected.Endpoint != "http://legacy-runner" {
		t.Fatalf("legacy probe selected=%+v err=%v", selected, err)
	}
}

func TestIsRunnerCapacityExhaustedClassification(t *testing.T) {
	capacityError := &runner.HTTPError{
		Method: http.MethodPost, Path: "/api/v1/executions", StatusCode: http.StatusServiceUnavailable,
		Body: `{"error":{"code":"capacity_exhausted","message":"runner workspace operation capacity is exhausted"}}`,
	}
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "capacity exhausted 503", err: capacityError, want: true},
		{name: "wrapped capacity exhausted 503", err: fmt.Errorf("create runner execution: %w", capacityError), want: true},
		{name: "channel closed 503", err: &runner.HTTPError{StatusCode: http.StatusServiceUnavailable, Body: `{"error":{"code":"channel_closed"}}`}, want: false},
		{name: "unauthorized 401", err: &runner.HTTPError{StatusCode: http.StatusUnauthorized, Body: `{"error":{"code":"unauthorized"}}`}, want: false},
		{name: "bad request 400", err: &runner.HTTPError{StatusCode: http.StatusBadRequest, Body: `{"error":{"code":"invalid_json"}}`}, want: false},
		{name: "invalid body", err: &runner.HTTPError{StatusCode: http.StatusServiceUnavailable, Body: "not-json"}, want: false},
		{name: "plain error", err: errors.New("capacity_exhausted"), want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isRunnerCapacityExhausted(test.err); got != test.want {
				t.Fatalf("isRunnerCapacityExhausted(%v) = %v, want %v", test.err, got, test.want)
			}
		})
	}
}
