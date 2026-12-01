package orchestrator

import (
	"context"
	"errors"
	"testing"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/runner"
	"sdlc-coordinator/internal/store/repository"
)

type stubDispatchRevisionGuard struct{ err, releaseErr error }

func (guard stubDispatchRevisionGuard) CheckDispatchRevision(context.Context, int64, string, string) error {
	return guard.err
}

func (guard stubDispatchRevisionGuard) WithDispatchIntent(ctx context.Context, _ int64, _, _ string, persist func(context.Context) error) error {
	if guard.err != nil {
		return guard.err
	}
	if err := persist(ctx); err != nil {
		return err
	}
	return guard.releaseErr
}

func TestDispatchIntentAbandonedOnStaleRevision(t *testing.T) {
	w := newIntentWorld(t)
	w.coord.SetDispatchRevisionGuard(stubDispatchRevisionGuard{err: ErrDispatchRevisionStale})
	ctx := context.Background()
	if _, err := w.coord.Start(ctx, w.task, w.run, w.request); !errors.Is(err, ErrDispatchRevisionStale) {
		t.Fatalf("stale configuration must defer the dispatch: %v", err)
	}
	if w.runnerA.createCalls != 0 || w.runnerB.createCalls != 0 {
		t.Fatal("runner must not be called for a deferred dispatch")
	}
	if _, err := w.executions.GetByRunID(ctx, w.run.RunID); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("configuration veto left an intent: %v", err)
	}
}

func TestDispatchIntentPinsRevisionWhenGuardPasses(t *testing.T) {
	w := newIntentWorld(t)
	w.coord.SetDispatchRevisionGuard(stubDispatchRevisionGuard{})
	hash, err := runner.RequestHash(w.request)
	if err != nil {
		t.Fatal(err)
	}
	intent, err := w.coord.persistIntent(context.Background(), w.run, w.request, "runner-a", hash)
	if err != nil || intent.ProviderConfigRevision != w.request.Provider.Revision {
		t.Fatalf("guard-passed dispatch must persist the intent with its revision: %v", err)
	}
	if w.runnerA.createCalls != 0 || w.runnerB.createCalls != 0 {
		t.Fatal("persisting an intent must not call the runner")
	}
}

func TestDispatchKeepsIntentPendingWhenPlatformTransactionFailsAfterTenantCommit(t *testing.T) {
	w := newIntentWorld(t)
	w.coord.SetDispatchRevisionGuard(stubDispatchRevisionGuard{releaseErr: errors.New("platform transaction commit unavailable")})
	ctx := context.Background()
	intent, err := w.coord.Start(ctx, w.task, w.run, w.request)
	if err != nil || intent.Status != model.AgentExecutionStatusDispatching {
		t.Fatalf("durable intent must be left for reconciliation: %v", err)
	}
	if w.runnerA.createCalls != 0 || w.runnerB.createCalls != 0 {
		t.Fatal("a platform transaction error cannot authorize a new runner call")
	}
	stored, err := w.executions.GetByRunID(ctx, w.run.RunID)
	if err != nil || stored.Status != model.AgentExecutionStatusDispatching || stored.RunnerEndpoint != "runner-a" {
		t.Fatalf("committed intent was lost or changed: %v", err)
	}
}
