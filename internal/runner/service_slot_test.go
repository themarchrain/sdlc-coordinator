package runner_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"sdlc-coordinator/internal/runner"
)

type invalidResultProvider struct{}

func (*invalidResultProvider) Execute(context.Context, runner.ProviderRequest, runner.EmitFunc) (json.RawMessage, error) {
	return json.RawMessage("not-json"), nil
}

func createWhenSlotFree(t *testing.T, service *runner.Service, request runner.CreateExecutionRequest) *runner.Execution {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		created, err := service.Create(context.Background(), request)
		if err == nil {
			return created
		}
		if !errors.Is(err, runner.ErrTooManyOperations) || time.Now().After(deadline) {
			t.Fatalf("create execution: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestServiceCreateRejectsSecondActiveExecutionWithCapacityError(t *testing.T) {
	provider := &blockingProvider{started: make(chan struct{})}
	dataRoot := t.TempDir()
	service, err := runner.NewService(dataRoot, map[string]runner.Provider{"fake": provider})
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	first := sampleRequest()
	first.ExecutionID = "run-slot-first"
	first.TaskID = "task-slot-first"
	if _, err := service.Create(context.Background(), first); err != nil {
		t.Fatalf("create first execution: %v", err)
	}
	waitForStatus(t, service, first.ExecutionID, runner.StatusRunning)

	second := sampleRequest()
	second.ExecutionID = "run-slot-second"
	second.TaskID = "task-slot-second"
	if _, err := service.Create(context.Background(), second); !errors.Is(err, runner.ErrTooManyOperations) {
		t.Fatalf("second create err = %v, want ErrTooManyOperations", err)
	}
	if _, err := service.Get(second.ExecutionID); !errors.Is(err, runner.ErrNotFound) {
		t.Fatalf("rejected execution is visible: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataRoot, "executions", second.ExecutionID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rejected execution directory exists: %v", err)
	}

	if _, err := service.Cancel(first.ExecutionID); err != nil {
		t.Fatalf("cancel first execution: %v", err)
	}
	waitForStatus(t, service, first.ExecutionID, runner.StatusCancelled)

	if _, err := service.Create(context.Background(), second); err != nil {
		t.Fatalf("create after first execution finished: %v", err)
	}
	waitForStatus(t, service, second.ExecutionID, runner.StatusRunning)
	if _, err := service.Cancel(second.ExecutionID); err != nil {
		t.Fatalf("cancel second execution: %v", err)
	}
	waitForStatus(t, service, second.ExecutionID, runner.StatusCancelled)
}

func TestServiceCreateChecksCancellationAndReplayBeforeCapacity(t *testing.T) {
	provider := &blockingProvider{started: make(chan struct{})}
	service, err := runner.NewService(t.TempDir(), map[string]runner.Provider{"fake": provider})
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	first := sampleRequest()
	first.ExecutionID = "run-slot-replay"
	first.TaskID = "task-slot-replay"
	created, err := service.Create(context.Background(), first)
	if err != nil {
		t.Fatalf("create first execution: %v", err)
	}
	waitForStatus(t, service, first.ExecutionID, runner.StatusRunning)

	replayed, err := service.Create(context.Background(), first)
	if err != nil || replayed.RequestHash != created.RequestHash {
		t.Fatalf("idempotent replay failed: execution=%#v err=%v", replayed, err)
	}
	conflict := first
	conflict.TaskID = "task-slot-replay-changed"
	if _, err := service.Create(context.Background(), conflict); !errors.Is(err, runner.ErrConflict) {
		t.Fatalf("conflicting replay err = %v, want ErrConflict", err)
	}

	if _, err := service.CancelDurable("run-slot-cancelled", runner.CancellationRequest{StopID: "stop-slot", TaskID: "task-slot-cancelled"}); err != nil {
		t.Fatalf("persist cancellation: %v", err)
	}
	cancelled := sampleRequest()
	cancelled.ExecutionID = "run-slot-cancelled"
	cancelled.TaskID = "task-slot-cancelled"
	if _, err := service.Create(context.Background(), cancelled); !errors.Is(err, runner.ErrExecutionCancelled) {
		t.Fatalf("cancelled create err = %v, want ErrExecutionCancelled", err)
	}

	other := sampleRequest()
	other.ExecutionID = "run-slot-other"
	other.TaskID = "task-slot-other"
	if _, err := service.Create(context.Background(), other); !errors.Is(err, runner.ErrTooManyOperations) {
		t.Fatalf("other create err = %v, want ErrTooManyOperations", err)
	}
	if _, err := service.Cancel(first.ExecutionID); err != nil {
		t.Fatalf("cancel first execution: %v", err)
	}
	waitForStatus(t, service, first.ExecutionID, runner.StatusCancelled)
}

func TestServiceReleasesActiveSlotAfterRunTermination(t *testing.T) {
	tests := []struct {
		name     string
		provider func() runner.Provider
		cancel   bool
		want     runner.Status
	}{
		{
			name:     "success",
			provider: func() runner.Provider { return &successfulProvider{result: json.RawMessage(`{"ok":true}`)} },
			want:     runner.StatusSucceeded,
		},
		{
			name:     "provider failure",
			provider: func() runner.Provider { return &failedProvider{err: errors.New("provider failed")} },
			want:     runner.StatusFailed,
		},
		{
			name:     "invalid structured result",
			provider: func() runner.Provider { return &invalidResultProvider{} },
			want:     runner.StatusFailed,
		},
		{
			name:     "cancelled execution",
			provider: func() runner.Provider { return &blockingProvider{started: make(chan struct{})} },
			cancel:   true,
			want:     runner.StatusCancelled,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service, err := runner.NewService(t.TempDir(), map[string]runner.Provider{"fake": test.provider()})
			if err != nil {
				t.Fatalf("new service: %v", err)
			}
			first := sampleRequest()
			first.ExecutionID = "run-terminal-first"
			first.TaskID = "task-terminal-first"
			if _, err := service.Create(context.Background(), first); err != nil {
				t.Fatalf("create first execution: %v", err)
			}
			if test.cancel {
				waitForStatus(t, service, first.ExecutionID, runner.StatusRunning)
				if _, err := service.Cancel(first.ExecutionID); err != nil {
					t.Fatalf("cancel first execution: %v", err)
				}
			}
			waitForStatus(t, service, first.ExecutionID, test.want)

			second := sampleRequest()
			second.ExecutionID = "run-terminal-second"
			second.TaskID = "task-terminal-second"
			if createWhenSlotFree(t, service, second) == nil {
				t.Fatal("create after terminal state returned nil execution")
			}
			if test.cancel {
				waitForStatus(t, service, second.ExecutionID, runner.StatusRunning)
				if _, err := service.Cancel(second.ExecutionID); err != nil {
					t.Fatalf("cancel second execution: %v", err)
				}
			}
			waitForStatus(t, service, second.ExecutionID, test.want)
		})
	}
}

func TestServiceHTTPMapsCapacityExhaustedTo503(t *testing.T) {
	provider := &blockingProvider{started: make(chan struct{})}
	service, err := runner.NewService(t.TempDir(), map[string]runner.Provider{"fake": provider})
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	server := httptest.NewServer(runner.NewHTTPHandler(service, runner.WithInternalToken("deployment")))
	t.Cleanup(server.Close)

	first := sampleRequest()
	first.ExecutionID = "run-http-busy"
	first.TaskID = "task-http-busy"
	if _, err := service.Create(context.Background(), first); err != nil {
		t.Fatalf("create first execution: %v", err)
	}
	waitForStatus(t, service, first.ExecutionID, runner.StatusRunning)

	second := sampleRequest()
	second.ExecutionID = "run-http-rejected"
	second.TaskID = "task-http-rejected"
	raw, err := json.Marshal(second)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	request, err := http.NewRequest(http.MethodPost, server.URL+"/api/v1/executions", bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	request.Header.Set("Authorization", "Bearer deployment")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatalf("post execution: %v", err)
	}
	defer response.Body.Close()
	var errorBody struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.NewDecoder(response.Body).Decode(&errorBody); err != nil {
		t.Fatalf("decode error response: %v", err)
	}
	if response.StatusCode != http.StatusServiceUnavailable || errorBody.Error.Code != "capacity_exhausted" {
		t.Fatalf("status=%d error_code=%q, want 503 capacity_exhausted", response.StatusCode, errorBody.Error.Code)
	}
	if _, err := service.Cancel(first.ExecutionID); err != nil {
		t.Fatalf("cancel first execution: %v", err)
	}
	waitForStatus(t, service, first.ExecutionID, runner.StatusCancelled)
}

func TestServiceRejectedCreateDoesNotLaunchOrEmitLifecycle(t *testing.T) {
	provider := &blockingProvider{started: make(chan struct{})}
	dataRoot := t.TempDir()
	service, err := runner.NewService(dataRoot, map[string]runner.Provider{"fake": provider})
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	first := sampleRequest()
	first.ExecutionID = "run-busy"
	first.TaskID = "task-busy"
	if _, err := service.Create(context.Background(), first); err != nil {
		t.Fatalf("create first execution: %v", err)
	}
	waitForStatus(t, service, first.ExecutionID, runner.StatusRunning)

	rejected := sampleRequest()
	rejected.ExecutionID = "run-rejected"
	rejected.TaskID = "task-rejected"
	rejected.TimeoutSeconds = 1
	if _, err := service.Create(context.Background(), rejected); !errors.Is(err, runner.ErrTooManyOperations) {
		t.Fatalf("create err = %v, want ErrTooManyOperations", err)
	}
	time.Sleep(150 * time.Millisecond)
	if _, err := service.Get(rejected.ExecutionID); !errors.Is(err, runner.ErrNotFound) {
		t.Fatalf("rejected execution became visible: %v", err)
	}
	if _, err := service.Events(rejected.ExecutionID, 0); !errors.Is(err, runner.ErrNotFound) {
		t.Fatalf("rejected execution emitted events: %v", err)
	}
	if _, err := service.Cancel(first.ExecutionID); err != nil {
		t.Fatalf("cancel first execution: %v", err)
	}
	waitForStatus(t, service, first.ExecutionID, runner.StatusCancelled)
}
