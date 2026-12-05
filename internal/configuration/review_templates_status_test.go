package configuration

import (
	"context"
	"errors"
	"testing"
)

type stubReviewTemplatesGate struct {
	enabled bool
	err     error
	calls   int
}

func (gate *stubReviewTemplatesGate) ReviewTemplatesEnabled(context.Context) (bool, error) {
	gate.calls++
	return gate.enabled, gate.err
}

func TestStatusWithSwitchIncludesReviewTemplatesSwitch(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)
	service := NewService(repository, Resolution{Mode: ModeReady})

	gate := &stubReviewTemplatesGate{enabled: true}
	service.SetReviewTemplatesGate(gate)
	view := service.StatusWithSwitch()
	if !view.ReviewTemplatesEnabled {
		t.Fatal("status with switch did not expose the enabled switch")
	}
	if gate.calls != 1 {
		t.Fatalf("gate calls = %d, want 1", gate.calls)
	}

	gate.err = errors.New("control plane down")
	view = service.StatusWithSwitch()
	if view.ReviewTemplatesEnabled {
		t.Fatal("switch read failure must be exposed as disabled")
	}
	if view.Mode != ModeReady {
		t.Fatalf("status mode = %q, want ready", view.Mode)
	}
}

// TestStatusStaysOffTheControlPlaneDatabase 锁定纯内存状态契约：/healthz、
// /readyz 与版本比较都走 Status()，它们不得为开关值打控制面库，否则探针
// 会被无关的库抖动拖到超时。
func TestStatusStaysOffTheControlPlaneDatabase(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)
	service := NewService(repository, Resolution{Mode: ModeReady})

	gate := &stubReviewTemplatesGate{enabled: true}
	service.SetReviewTemplatesGate(gate)
	if view := service.Status(); view.ReviewTemplatesEnabled {
		t.Fatal("in-memory status must not carry the live switch value")
	}
	if gate.calls != 0 {
		t.Fatalf("status touched the gate %d times, want 0", gate.calls)
	}
}
