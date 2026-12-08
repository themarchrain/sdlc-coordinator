package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"sdlc-coordinator/internal/controlplane"
	"sdlc-coordinator/internal/orchestrator"

	"go.uber.org/zap"
)

type fakeHotSettings struct {
	bools     map[string]bool
	durations map[string]time.Duration
	err       error
	boolReads int
}

func (f *fakeHotSettings) SettingBool(_ context.Context, key string) (bool, error) {
	f.boolReads++
	if f.err != nil {
		return false, f.err
	}
	return f.bools[key], nil
}

func (f *fakeHotSettings) SettingDuration(_ context.Context, key string) (time.Duration, error) {
	if f.err != nil {
		return 0, f.err
	}
	return f.durations[key], nil
}

type recordingTick struct {
	calls   int
	request orchestrator.TickRequest
}

func (r *recordingTick) tick(_ context.Context, request orchestrator.TickRequest) (*orchestrator.TickResult, error) {
	r.calls++
	r.request = request
	return &orchestrator.TickResult{}, nil
}

func TestScheduledTickPollsRunningRunsWhenSchedulingIsPaused(t *testing.T) {
	settings := &fakeHotSettings{bools: map[string]bool{controlplane.SchedulerPausedSetting: true}}
	inner := &recordingTick{}

	result, err := scheduledTick(settings, inner.tick, zap.NewNop())(context.Background(), orchestrator.TickRequest{})
	if err != nil || result == nil {
		t.Fatalf("paused tick = %#v, %v; want a poll result, nil", result, err)
	}
	if inner.calls != 1 {
		t.Fatalf("paused scheduling must poll running runs, got %d calls", inner.calls)
	}
	if !inner.request.PollOnly {
		t.Fatalf("paused tick request = %#v, want PollOnly", inner.request)
	}
	if settings.boolReads != 1 {
		t.Fatalf("one round must read the pause setting once, got %d reads", settings.boolReads)
	}
}

func TestScheduledTickRunsWhenPauseSettingIsUnreadable(t *testing.T) {
	settings := &fakeHotSettings{err: errors.New("control plane unavailable")}
	inner := &recordingTick{}

	if _, err := scheduledTick(settings, inner.tick, zap.NewNop())(context.Background(), orchestrator.TickRequest{}); err != nil {
		t.Fatalf("unreadable pause setting must not fail the tick: %v", err)
	}
	if inner.calls != 1 {
		t.Fatalf("unreadable pause setting must keep scheduling, got %d calls", inner.calls)
	}
	if inner.request.PollOnly {
		t.Fatalf("unreadable pause setting must run the normal tick, got %#v", inner.request)
	}
}

func TestScheduledTickRunsWhenNotPaused(t *testing.T) {
	settings := &fakeHotSettings{bools: map[string]bool{controlplane.SchedulerPausedSetting: false}}
	inner := &recordingTick{}
	request := orchestrator.TickRequest{DispatchLimit: 5, EffectLimit: 3}

	if _, err := scheduledTick(settings, inner.tick, zap.NewNop())(context.Background(), request); err != nil {
		t.Fatalf("scheduled tick: %v", err)
	}
	if inner.calls != 1 || inner.request != request {
		t.Fatalf("tick calls=%d request=%#v, want one call with the original request", inner.calls, inner.request)
	}
	if inner.request.PollOnly {
		t.Fatalf("unpaused tick must not be poll-only")
	}
	if settings.boolReads != 1 {
		t.Fatalf("one round must read the pause setting once, got %d reads", settings.boolReads)
	}
}
