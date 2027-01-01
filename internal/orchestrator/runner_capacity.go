package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/runner"
)

var ErrRunnerCapacityExhausted = errors.New("runner capacity is exhausted")

type runnerCapacityChecker interface {
	CheckCapacity(context.Context) (bool, error)
}

func isRunnerCapacityExhausted(err error) bool {
	var httpErr *runner.HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusServiceUnavailable {
		return false
	}
	var payload struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(httpErr.Body), &payload) != nil {
		return false
	}
	return payload.Error.Code == "capacity_exhausted"
}

func (c *AgentRunnerCoordinator) probeRunnerCapacity(ctx context.Context, task *model.Task) (RunnerAttempt, error) {
	attempt, err := c.attemptForTask(ctx, task)
	if err != nil {
		return RunnerAttempt{}, err
	}
	for {
		checker, ok := attempt.Client.(runnerCapacityChecker)
		if !ok {
			return attempt, nil
		}
		busy, probeErr := checker.CheckCapacity(ctx)
		if probeErr == nil && !busy {
			return attempt, nil
		}
		if probeErr != nil {
			log.Printf("orchestrator: runner capacity probe failed on %q: %v", attempt.Endpoint, probeErr)
		}
		next, ok := attempt.Next()
		if !ok {
			return RunnerAttempt{}, ErrRunnerCapacityExhausted
		}
		attempt = next
	}
}
