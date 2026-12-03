package controlplane

import (
	"context"
	"errors"
	"testing"
)

func TestReviewTemplateToggleVisibleAcrossInstances(t *testing.T) {
	repository := openTestControlPlane(t)
	if err := repository.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	first := NewService(repository)
	second := NewService(NewRepository(repository.db))
	ctx := context.Background()

	if enabled, err := second.ReviewTemplatesEnabled(ctx); err != nil || enabled {
		t.Fatalf("default switch = %v, %v; want false, nil", enabled, err)
	}
	if err := first.SetReviewTemplatesEnabled(ctx, &testActor, true); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if enabled, err := second.ReviewTemplatesEnabled(ctx); err != nil || !enabled {
		t.Fatalf("switch after enable = %v, %v; want true, nil", enabled, err)
	}
	if err := second.SetReviewTemplatesEnabled(ctx, &testActor, false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if enabled, err := first.ReviewTemplatesEnabled(ctx); err != nil || enabled {
		t.Fatalf("switch after disable = %v, %v; want false, nil", enabled, err)
	}

	logs := repository.listAuditLogsByAction(ctx, "review_templates.switch")
	if len(logs) != 2 {
		t.Fatalf("audit rows = %d, want 2", len(logs))
	}
	if logs[0].ActorUsername != testActor.Username || logs[0].Detail == "" {
		t.Fatalf("audit row = %+v", logs[0])
	}

	if err := first.SetReviewTemplatesEnabled(ctx, nil, true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("nil actor err = %v, want ErrForbidden", err)
	}
}
