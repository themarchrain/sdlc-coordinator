package configuration

import (
	"context"
	"errors"
	"testing"
)

type stubReviewTemplatesGate struct {
	enabled bool
	err     error
}

func (gate stubReviewTemplatesGate) ReviewTemplatesEnabled(context.Context) (bool, error) {
	return gate.enabled, gate.err
}

func TestStatusIncludesReviewTemplatesSwitch(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)
	service := NewService(repository, Resolution{Mode: ModeReady})

	service.SetReviewTemplatesGate(stubReviewTemplatesGate{enabled: true})
	if view := service.Status(); !view.ReviewTemplatesEnabled {
		t.Fatal("status did not expose the enabled switch")
	}

	service.SetReviewTemplatesGate(stubReviewTemplatesGate{err: errors.New("control plane down")})
	view := service.Status()
	if view.ReviewTemplatesEnabled {
		t.Fatal("switch read failure must be exposed as disabled")
	}
	if view.Mode != ModeReady {
		t.Fatalf("status mode = %q, want ready", view.Mode)
	}
}
