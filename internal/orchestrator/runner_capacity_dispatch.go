package orchestrator

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"sdlc-coordinator/internal/model"
)

type runnerCapacityReleaser interface {
	ReleaseCapacity(context.Context, string) error
}

type runnerCapacityError struct {
	stage string
	cause error
}

func (e *runnerCapacityError) Error() string {
	return e.cause.Error()
}

func (e *runnerCapacityError) Unwrap() []error {
	return []error{ErrRunnerCapacityExhausted, e.cause}
}

func capacityStageError(stage string, err error) error {
	if err == nil || !isRunnerCapacityExhausted(err) {
		return err
	}
	if errors.Is(err, ErrRunnerCapacityExhausted) {
		var existing *runnerCapacityError
		if errors.As(err, &existing) {
			return err
		}
	}
	return &runnerCapacityError{stage: stage, cause: err}
}

func runnerCapacityErrorStage(err error) string {
	var capacityErr *runnerCapacityError
	if errors.As(err, &capacityErr) {
		return capacityErr.stage
	}
	return ""
}

type runnerCapacityAttemptProber interface {
	ProbeRunnerAttempt(context.Context, *model.Task) (RunnerAttempt, error)
}

type runnerCandidateAttemptKey struct{}

func withRunnerCandidateAttempt(ctx context.Context, attempt RunnerAttempt) context.Context {
	return context.WithValue(ctx, runnerCandidateAttemptKey{}, attempt)
}

func runnerCandidateAttempt(ctx context.Context) (RunnerAttempt, bool) {
	attempt, ok := ctx.Value(runnerCandidateAttemptKey{}).(RunnerAttempt)
	return attempt, ok
}

func probeRunnerCapacityAttempt(ctx context.Context, coordinator any, task *model.Task) (RunnerAttempt, bool, error) {
	prober, ok := coordinator.(runnerCapacityAttemptProber)
	if !ok {
		return RunnerAttempt{}, false, nil
	}
	attempt, err := prober.ProbeRunnerAttempt(ctx, task)
	if err != nil {
		return RunnerAttempt{}, true, err
	}
	return attempt, true, nil
}

func withCapacityCandidate(ctx context.Context, task *model.Task, coordinator any) (context.Context, error) {
	attempt, ok, err := probeRunnerCapacityAttempt(ctx, coordinator, task)
	if err != nil {
		return ctx, err
	}
	if !ok {
		return ctx, nil
	}
	return withRunnerCandidateAttempt(ctx, attempt), nil
}

func (c *AgentRunnerCoordinator) releaseRunnerCapacity(ctx context.Context, run *model.Run) {
	if c == nil || run == nil {
		return
	}
	endpoint := strings.TrimSpace(run.RunnerEndpoint)
	var client ReviewerRunnerClient
	if c.router != nil {
		if endpoint == "" {
			return
		}
		pinned, ok := c.router.ClientForEndpoint(endpoint)
		if !ok {
			return
		}
		client = pinned
	} else {
		client = c.runner
	}
	releaser, ok := client.(runnerCapacityReleaser)
	if !ok {
		return
	}
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := releaser.ReleaseCapacity(releaseCtx, run.RunID); err != nil {
		log.Printf("orchestrator: release runner capacity for run %s on %q: %v", run.RunID, endpoint, err)
	}
}
