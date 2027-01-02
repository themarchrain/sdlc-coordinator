package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/runner"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

type capacityProbeFuncClient struct {
	scriptedRunnerClient
	check func(context.Context) (bool, error)
	calls int
}

func (c *capacityProbeFuncClient) CheckCapacity(ctx context.Context) (bool, error) {
	c.calls++
	return c.check(ctx)
}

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

func (c *capacityProbeClient) ReleaseCapacity(_ context.Context, runID string) (bool, error) {
	c.releaseCalls = append(c.releaseCalls, runID)
	return c.releaseErr == nil, c.releaseErr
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

func TestProbeRunnerCapacityDiagnosesAuthRejectedEndpoints(t *testing.T) {
	for _, statuses := range [][]int{
		{http.StatusUnauthorized},
		{http.StatusForbidden, http.StatusNotFound},
	} {
		attempts := make([]RunnerAttempt, 0, len(statuses))
		for i, status := range statuses {
			endpoint := fmt.Sprintf("http://runner-%d", i)
			attempts = append(attempts, RunnerAttempt{
				Client: &capacityProbeClient{
					scriptedRunnerClient: scriptedRunnerClient{endpoint: endpoint},
					capacityErr:          &runner.HTTPError{Method: http.MethodGet, Path: "/internal/capacity", StatusCode: status, Body: "rejected"},
				},
				Endpoint: endpoint,
			})
		}
		coordinator := newCapacityProbeCoordinator(&fakeTenantRouter{attempt: chainAttempts(attempts...)}, &scriptedRunnerClient{})
		_, err := coordinator.probeRunnerCapacity(context.Background(), probeTask())
		if err == nil {
			t.Fatalf("statuses %v: probe error is nil", statuses)
		}
		if errors.Is(err, ErrRunnerCapacityExhausted) {
			t.Fatalf("statuses %v: auth rejection folded into capacity exhaustion: %v", statuses, err)
		}
		for _, status := range statuses {
			if !strings.Contains(err.Error(), fmt.Sprintf("HTTP %d", status)) {
				t.Fatalf("statuses %v: error lacks HTTP %d: %v", statuses, status, err)
			}
		}
		if strings.Contains(err.Error(), "http://runner-") || strings.Contains(err.Error(), "runner-0") || strings.Contains(err.Error(), "runner-1") {
			t.Fatalf("statuses %v: diagnostic error leaked runner endpoint: %v", statuses, err)
		}
	}
}

func TestProbeRunnerCapacityKeepsSilentDeferralWhenAuthAndBusyOrTransientMix(t *testing.T) {
	unauthorized := &capacityProbeClient{
		capacityErr: &runner.HTTPError{Method: http.MethodGet, Path: "/internal/capacity", StatusCode: http.StatusUnauthorized},
	}
	cases := map[string]*capacityProbeClient{
		"busy":          {busy: true},
		"transient":     {capacityErr: errors.New("connection refused")},
		"server failed": {capacityErr: &runner.HTTPError{Method: http.MethodGet, Path: "/internal/capacity", StatusCode: http.StatusInternalServerError}},
	}
	for name, other := range cases {
		t.Run(name, func(t *testing.T) {
			attempt := chainAttempts(
				RunnerAttempt{Client: unauthorized, Endpoint: "http://runner-auth"},
				RunnerAttempt{Client: other, Endpoint: "http://runner-other"},
			)
			coordinator := newCapacityProbeCoordinator(&fakeTenantRouter{attempt: attempt}, &scriptedRunnerClient{})
			if _, err := coordinator.probeRunnerCapacity(context.Background(), probeTask()); !errors.Is(err, ErrRunnerCapacityExhausted) {
				t.Fatalf("probe err = %v, want silent capacity exhaustion", err)
			}
		})
	}
}

func TestProbeRunnerCapacityStopsOnCanceledContext(t *testing.T) {
	client := &capacityProbeClient{}
	coordinator := newCapacityProbeCoordinator(&fakeTenantRouter{attempt: RunnerAttempt{Client: client, Endpoint: "http://runner-a"}}, &scriptedRunnerClient{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := coordinator.probeRunnerCapacity(ctx, probeTask()); !errors.Is(err, context.Canceled) {
		t.Fatalf("probe err = %v, want context.Canceled", err)
	}
	if client.checkCalls != 0 {
		t.Fatalf("canceled context still probed %d times", client.checkCalls)
	}

	canceling := &capacityProbeFuncClient{check: func(context.Context) (bool, error) {
		cancel()
		return true, nil
	}}
	second := &capacityProbeClient{}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	attempt := chainAttempts(
		RunnerAttempt{Client: canceling, Endpoint: "http://runner-a"},
		RunnerAttempt{Client: second, Endpoint: "http://runner-b"},
	)
	coordinator = newCapacityProbeCoordinator(&fakeTenantRouter{attempt: attempt}, &scriptedRunnerClient{})
	_, err := coordinator.probeRunnerCapacity(ctx, probeTask())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("mid-loop cancellation err = %v, want context.Canceled", err)
	}
	if canceling.calls != 1 || second.checkCalls != 0 {
		t.Fatalf("mid-loop cancellation did not stop candidate walk: calls=%d/%d", canceling.calls, second.checkCalls)
	}
}

func TestProbeRunnerCapacityHonorsTotalBudget(t *testing.T) {
	previousBudget := runnerCapacityProbeBudget
	runnerCapacityProbeBudget = 20 * time.Millisecond
	t.Cleanup(func() { runnerCapacityProbeBudget = previousBudget })
	clientA := &capacityProbeFuncClient{check: func(ctx context.Context) (bool, error) {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(time.Second):
			return false, nil
		}
	}}
	clientB := &capacityProbeClient{}
	attempt := chainAttempts(
		RunnerAttempt{Client: clientA, Endpoint: "http://runner-a"},
		RunnerAttempt{Client: clientB, Endpoint: "http://runner-b"},
	)
	coordinator := newCapacityProbeCoordinator(&fakeTenantRouter{attempt: attempt}, &scriptedRunnerClient{})
	start := time.Now()
	_, err := coordinator.probeRunnerCapacity(context.Background(), probeTask())
	if !errors.Is(err, ErrRunnerCapacityExhausted) {
		t.Fatalf("budget exhaustion err = %v, want ErrRunnerCapacityExhausted", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("capacity probe exceeded budget: %v", elapsed)
	}
	if clientA.calls != 1 || clientB.checkCalls != 0 {
		t.Fatalf("budget did not stop candidate walk: calls=%d/%d", clientA.calls, clientB.checkCalls)
	}
}

func TestProbeRunnerCapacityUsesInjectedLogger(t *testing.T) {
	core, observed := observer.New(zap.WarnLevel)
	failing := &capacityProbeClient{
		scriptedRunnerClient: scriptedRunnerClient{endpoint: "http://runner-a"},
		capacityErr:          errors.New("connection refused"),
	}
	coordinator := NewReviewerRunnerCoordinator(nil, nil, nil, nil, failing, nil, WithRunnerCoordinatorLogger(zap.New(core)))
	coordinator.core.router = &fakeTenantRouter{attempt: RunnerAttempt{Client: failing, Endpoint: "http://runner-a"}}
	if _, err := coordinator.core.probeRunnerCapacity(context.Background(), probeTask()); !errors.Is(err, ErrRunnerCapacityExhausted) {
		t.Fatalf("probe err = %v, want ErrRunnerCapacityExhausted", err)
	}
	entries := observed.All()
	if len(entries) == 0 {
		t.Fatal("injected logger received no capacity probe entry")
	}
	found := false
	for _, entry := range entries {
		if entry.Message != "runner capacity probe failed" {
			continue
		}
		fields := entry.ContextMap()
		if fields["endpoint"] == "http://runner-a" && fields["state"] == "probe_error" && fields["error"] != nil {
			found = true
		}
	}
	if !found {
		t.Fatalf("structured probe failure entry missing: %#v", entries)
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

func TestProbeRunnerCapacityTreatsChannelClosedAsDeterministicRejection(t *testing.T) {
	closed := &runner.HTTPError{
		Method: http.MethodGet, Path: "/internal/capacity", StatusCode: http.StatusServiceUnavailable,
		Body: `{"error":{"code":"channel_closed","message":"runner internal token is not configured"}}`,
	}
	first := &capacityProbeClient{
		scriptedRunnerClient: scriptedRunnerClient{endpoint: "http://internal-runner-a:8091"},
		capacityErr:          closed,
	}
	second := &capacityProbeClient{
		scriptedRunnerClient: scriptedRunnerClient{endpoint: "http://internal-runner-b:8092"},
		capacityErr:          closed,
	}
	attempt := chainAttempts(
		RunnerAttempt{Client: first, Endpoint: "http://internal-runner-a:8091"},
		RunnerAttempt{Client: second, Endpoint: "http://internal-runner-b:8092"},
	)
	coordinator := newCapacityProbeCoordinator(&fakeTenantRouter{attempt: attempt}, &scriptedRunnerClient{})
	_, err := coordinator.probeRunnerCapacity(context.Background(), probeTask())
	if err == nil {
		t.Fatal("channel_closed probe error is nil")
	}
	if errors.Is(err, ErrRunnerCapacityExhausted) {
		t.Fatalf("channel_closed folded into silent capacity exhaustion: %v", err)
	}
	message := err.Error()
	if !strings.Contains(message, "internal channel closed") || !strings.Contains(message, "2 candidates") {
		t.Fatalf("channel_closed diagnostic = %q", message)
	}
	if strings.Contains(message, "internal-runner") || strings.Contains(message, "8091") || strings.Contains(message, "8092") {
		t.Fatalf("channel_closed diagnostic leaked endpoint: %q", message)
	}
}
