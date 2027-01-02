package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"sdlc-coordinator/internal/controlplane"
	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/tenantdb"
)

func TestCreateTenantConcurrentLastRunnerLeavesOneProvisionedWorkspace(t *testing.T) {
	ctx := context.Background()
	controlDB, err := store.Open("file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "control.db")) + "?_busy_timeout=5000")
	if err != nil {
		t.Fatalf("open control db: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := controlDB.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	repository := controlplane.NewRepository(controlDB)
	if err := repository.Migrate(); err != nil {
		t.Fatalf("migrate control plane: %v", err)
	}
	tenantRoot := t.TempDir()
	resolver := tenantdb.NewSqliteFileResolver(&tenantdb.Store{DB: controlDB}, tenantRoot, 0)
	t.Cleanup(resolver.Close)
	control := controlplane.NewService(repository)
	control.SetTenantProvisioner(&tenantStoreProvisioner{resolver: resolver})
	if _, err := control.RegisterRunnerInstance(ctx, nil, "only", "http://runner-1:8081"); err != nil {
		t.Fatalf("register runner: %v", err)
	}

	const tenants = 4
	created := make([]*controlplane.Tenant, tenants)
	errs := make([]error, tenants)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < tenants; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			tenant, _, err := control.CreateTenantWithRunner(ctx, nil, controlplane.TenantInput{
				Slug: "org-" + strconv.Itoa(i), DisplayName: "Org " + strconv.Itoa(i),
			})
			created[i] = tenant
			errs[i] = err
		}(i)
	}
	close(start)
	wg.Wait()

	var winner *controlplane.Tenant
	for i := range created {
		if errs[i] == nil {
			if winner != nil {
				t.Fatalf("more than one creation succeeded: %v and %v", winner.Slug, created[i].Slug)
			}
			winner = created[i]
			continue
		}
		if !errors.Is(errs[i], controlplane.ErrNoAvailableRunner) {
			t.Fatalf("loser create %d error = %v, want ErrNoAvailableRunner", i, errs[i])
		}
	}
	if winner == nil {
		t.Fatalf("no creation succeeded: %v", errs)
	}
	entries, err := os.ReadDir(tenantRoot)
	if err != nil {
		t.Fatalf("read tenant root: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != strconv.FormatUint(uint64(winner.ID), 10) {
		t.Fatalf("tenant directories = %v, want only winner %d", entries, winner.ID)
	}
	handle, err := resolver.Handle(ctx, winner.ID)
	if err != nil {
		t.Fatalf("open winner tenant store: %v", err)
	}
	for _, table := range []string{"tasks", "runs", "agent_executions"} {
		if !handle.DB.Migrator().HasTable(table) {
			t.Fatalf("winner tenant table %s missing", table)
		}
	}
	if resolver.Len() != 1 {
		t.Fatalf("cached tenant handles = %d, want 1", resolver.Len())
	}
}
