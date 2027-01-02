package runnerpool

import (
	"context"
	"errors"
	"testing"

	"sdlc-coordinator/internal/controlplane"
	"sdlc-coordinator/internal/model"
)

func TestRouterReturnsErrRunnerPoolEmpty(t *testing.T) {
	router := newTestRouter(&fakeTaskTenants{tenant: 7}, &fakePoolSource{pools: map[uint][]string{7: {}}})
	_, err := router.AttemptForTask(context.Background(), &model.Task{TaskID: "task"})
	if !errors.Is(err, ErrRunnerPoolEmpty) {
		t.Fatalf("empty pool error = %v, want ErrRunnerPoolEmpty", err)
	}
}

func TestControlPlanePoolSourceDoesNotUseFallbackPool(t *testing.T) {
	lookup := &fakePoolLookup{pools: map[uint][]controlplane.RunnerInstance{}}
	source := NewControlPlanePoolSource(lookup)
	endpoints, slot, err := source.ClaimPool(context.Background(), 0)
	if err != nil || slot != 0 || len(endpoints) != 0 {
		t.Fatalf("no-tenant claim = %v slot=%d err=%v, want empty", endpoints, slot, err)
	}
	endpoints, slot, err = source.ClaimPool(context.Background(), 9)
	if err != nil || slot != 0 || len(endpoints) != 0 {
		t.Fatalf("unassigned tenant claim = %v slot=%d err=%v, want empty", endpoints, slot, err)
	}
}
