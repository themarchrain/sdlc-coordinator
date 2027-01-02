package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/runner"

	"go.uber.org/zap"
)

var ErrRunnerCapacityExhausted = errors.New("runner capacity is exhausted")

var runnerCapacityProbeBudget = 10 * time.Second

type capacityProbeState string

const (
	capacityProbeIdle   capacityProbeState = "idle"
	capacityProbeBusy   capacityProbeState = "busy"
	capacityProbeError  capacityProbeState = "probe_error"
)

type capacityProbeDiagnosticError struct {
	failures []string
}

func (e *capacityProbeDiagnosticError) Error() string {
	return "runner capacity probe failed: " + strings.Join(e.failures, "; ")
}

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

func classifyRunnerCapacityProbe(busy bool, err error) capacityProbeState {
	if err != nil {
		return capacityProbeError
	}
	if busy {
		return capacityProbeBusy
	}
	return capacityProbeIdle
}

func capacityProbeAuthRejected(err error) bool {
	return runnerHTTPStatus(err, http.StatusUnauthorized) ||
		runnerHTTPStatus(err, http.StatusForbidden) ||
		runnerHTTPStatus(err, http.StatusNotFound)
}

func capacityProbeFailureSummary(endpoint string, err error) string {
	name := strings.TrimSpace(endpoint)
	if name == "" {
		name = "default runner"
	}
	var httpErr *runner.HTTPError
	if errors.As(err, &httpErr) {
		return fmt.Sprintf("%s returned HTTP %d", name, httpErr.StatusCode)
	}
	return fmt.Sprintf("%s probe error", name)
}

func (c *AgentRunnerCoordinator) runnerLogger() *zap.Logger {
	if c != nil && c.logger != nil {
		return c.logger
	}
	return zap.NewNop()
}

func (c *AgentRunnerCoordinator) probeRunnerCapacity(ctx context.Context, task *model.Task) (RunnerAttempt, error) {
	attempt, err := c.attemptForTask(ctx, task)
	if err != nil {
		return RunnerAttempt{}, err
	}
	logger := c.runnerLogger()
	probeCtx, cancel := context.WithTimeout(ctx, runnerCapacityProbeBudget)
	defer cancel()
	var sawBusy bool
	var sawTransient bool
	rejected := []string{}
	for {
		if err := ctx.Err(); err != nil {
			return RunnerAttempt{}, err
		}
		if probeCtx.Err() != nil {
			logger.Warn("runner capacity probe budget exhausted")
			return RunnerAttempt{}, ErrRunnerCapacityExhausted
		}
		checker, ok := attempt.Client.(runnerCapacityChecker)
		if !ok {
			return attempt, nil
		}
		busy, probeErr := checker.CheckCapacity(probeCtx)
		switch classifyRunnerCapacityProbe(busy, probeErr) {
		case capacityProbeIdle:
			return attempt, nil
		case capacityProbeBusy:
			sawBusy = true
			logger.Debug("runner capacity probe busy", zap.String("endpoint", attempt.Endpoint))
		case capacityProbeError:
			if err := ctx.Err(); err != nil {
				return RunnerAttempt{}, err
			}
			if probeCtx.Err() != nil {
				logger.Warn("runner capacity probe budget exhausted")
				return RunnerAttempt{}, ErrRunnerCapacityExhausted
			}
			logger.Warn("runner capacity probe failed",
				zap.String("endpoint", attempt.Endpoint),
				zap.String("state", string(capacityProbeError)),
				zap.Error(probeErr),
			)
			if capacityProbeAuthRejected(probeErr) {
				rejected = append(rejected, capacityProbeFailureSummary(attempt.Endpoint, probeErr))
			} else {
				sawTransient = true
			}
		}
		next, ok := attempt.Next()
		if !ok {
			if sawBusy || sawTransient {
				return RunnerAttempt{}, ErrRunnerCapacityExhausted
			}
			if len(rejected) > 0 {
				logger.Warn("runner capacity probe rejected by all candidates", zap.Strings("rejections", rejected))
				return RunnerAttempt{}, &capacityProbeDiagnosticError{failures: rejected}
			}
			return RunnerAttempt{}, ErrRunnerCapacityExhausted
		}
		attempt = next
	}
}
