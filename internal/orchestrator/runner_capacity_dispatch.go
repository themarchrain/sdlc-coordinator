package orchestrator

import (
	"context"
	"errors"
	"strings"
	"time"

	"sdlc-coordinator/internal/model"

	"go.uber.org/zap"
)

type runnerCapacityReleaser interface {
	ReleaseCapacity(context.Context, string) (bool, error)
}

type capacityStage string

const (
	capacityStagePrepare capacityStage = "prepare"
	capacityStageCreate  capacityStage = "create"
)

type runnerCapacityError struct {
	stage capacityStage
	cause error
}

func (e *runnerCapacityError) Error() string {
	return e.cause.Error()
}

func (e *runnerCapacityError) Unwrap() []error {
	return []error{ErrRunnerCapacityExhausted, e.cause}
}

func capacityStageError(stage capacityStage, err error) error {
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

func runnerCapacityErrorStage(err error) capacityStage {
	var capacityErr *runnerCapacityError
	if errors.As(err, &capacityErr) {
		return capacityErr.stage
	}
	return ""
}

type runnerCapacityLifecycle struct {
	coordinator *AgentRunnerCoordinator
	ctx         context.Context
	run         *model.Run
	held        bool
}

func (c *AgentRunnerCoordinator) trackRunnerCapacity(ctx context.Context, run *model.Run) *runnerCapacityLifecycle {
	return &runnerCapacityLifecycle{coordinator: c, ctx: ctx, run: run}
}

func (l *runnerCapacityLifecycle) Reserve() {
	if l != nil {
		l.held = true
	}
}

func (l *runnerCapacityLifecycle) Settle(err error) {
	if l != nil && err == nil {
		l.held = false
	}
}

func (l *runnerCapacityLifecycle) Close() {
	if l == nil || !l.held {
		return
	}
	l.held = false
	l.coordinator.releaseRunnerCapacity(l.ctx, l.run)
}

func (c *AgentRunnerCoordinator) releaseRunnerCapacity(ctx context.Context, run *model.Run) {
	if c == nil || run == nil {
		return
	}
	endpoint := strings.TrimSpace(run.RunnerEndpoint)
	var client ReviewerRunnerClient
	if c.router != nil {
		if endpoint == "" {
			c.runnerLogger().Warn("skip runner capacity release: run endpoint is empty", zap.String("run_id", run.RunID))
			return
		}
		pinned, ok := c.router.ClientForEndpoint(endpoint)
		if !ok {
			c.runnerLogger().Warn("skip runner capacity release: router has no client for endpoint",
				zap.String("run_id", run.RunID),
				zap.String("endpoint", endpoint),
			)
			return
		}
		client = pinned
	} else {
		client = c.runner
	}
	if client == nil {
		c.runnerLogger().Warn("skip runner capacity release: runner client is unavailable",
			zap.String("run_id", run.RunID),
			zap.String("endpoint", endpoint),
		)
		return
	}
	releaser, ok := client.(runnerCapacityReleaser)
	if !ok {
		c.runnerLogger().Warn("skip runner capacity release: runner client does not support capacity release",
			zap.String("run_id", run.RunID),
			zap.String("endpoint", endpoint),
		)
		return
	}
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := releaser.ReleaseCapacity(releaseCtx, run.RunID); err != nil {
		c.runnerLogger().Warn("release runner capacity failed",
			zap.String("run_id", run.RunID),
			zap.String("endpoint", endpoint),
			zap.Error(err),
		)
	}
}
