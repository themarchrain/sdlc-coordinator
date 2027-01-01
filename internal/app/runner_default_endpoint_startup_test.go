package app

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"sdlc-coordinator/internal/config"
	"sdlc-coordinator/internal/controlplane"
	"sdlc-coordinator/internal/runnerpool"
	"sdlc-coordinator/internal/store"

	"go.uber.org/zap"
)

func TestNewReadyRejectsStartupOnDefaultRunnerEndpointConflict(t *testing.T) {
	settings := testControlPlaneSettings(t)
	seedDefaultRunnerEndpointConflict(t, settings)
	db, err := store.Open("file:" + filepath.Join(t.TempDir(), "main.db") + "?_busy_timeout=1000")
	if err != nil {
		t.Fatalf("open main database: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	cfg := config.Config{
		HTTPAddr:      ":0",
		ControlPlane:  settings,
		TenantDataDir: t.TempDir(),
		AgentRunner:   config.AgentRunnerSettings{ServiceURL: "HTTP://Runner-1:8081/"},
	}
	application, err := New(withTestControlPlane(t, cfg), zap.NewNop(), db)
	if application != nil {
		if closer, ok := application.TenantStores.(interface{ Close() }); ok {
			closer.Close()
		}
	}
	if err == nil {
		t.Fatal("expected startup rejection on default runner endpoint conflict")
	}
	if !errors.Is(err, runnerpool.ErrSharedEndpoint) || !strings.Contains(err.Error(), "default runner endpoint") {
		t.Fatalf("startup error = %v, want ErrSharedEndpoint naming default runner endpoint", err)
	}
}

func seedDefaultRunnerEndpointConflict(t *testing.T, settings config.ControlPlaneSettings) {
	t.Helper()
	db, err := store.Open(settings.DSN)
	if err != nil {
		t.Fatalf("open control plane database: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	repository := controlplane.NewRepository(db)
	if err := repository.Migrate(); err != nil {
		t.Fatalf("migrate control plane: %v", err)
	}
	ctx := context.Background()
	for _, tenant := range []*controlplane.Tenant{
		{ID: 1, Slug: "acme", DisplayName: "Acme"},
		{ID: 2, Slug: "globex", DisplayName: "Globex"},
	} {
		if err := repository.CreateTenant(ctx, tenant); err != nil {
			t.Fatalf("create tenant %s: %v", tenant.Slug, err)
		}
	}
	if err := repository.ReplaceRunnerAssignments(ctx, 1, []string{"http://runner-1:8081"}); err != nil {
		t.Fatalf("seed conflicting assignment: %v", err)
	}
}
