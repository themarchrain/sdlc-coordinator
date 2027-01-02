package app

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"sdlc-coordinator/internal/controlplane"
	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/store/storetest"
)

func TestCreateTenantConcurrentLastRunnerLeavesNoOrphanDatabaseMySQL(t *testing.T) {
	adminDSN := storetest.RequireMySQL(t)
	control, resolver, prefix := mysqlTenantWorld(t)
	ctx := context.Background()
	rows, _, err := control.ListRunnerInstances(ctx)
	if err != nil {
		t.Fatalf("list runners: %v", err)
	}
	for _, row := range rows[1:] {
		if err := control.DeleteRunnerInstance(ctx, nil, row.ID); err != nil {
			t.Fatalf("delete extra runner %d: %v", row.ID, err)
		}
	}
	control.SetTenantProvisioner(&tenantStoreProvisioner{resolver: resolver})

	const tenants = 3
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
				Slug: fmt.Sprintf("org-%d", i), DisplayName: fmt.Sprintf("Org %d", i),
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
	admin, err := store.Open(adminDSN)
	if err != nil {
		t.Fatalf("open mysql admin: %v", err)
	}
	defer func() {
		if sqlDB, err := admin.DB(); err == nil {
			_ = sqlDB.Close()
		}
	}()
	var names []string
	if err := admin.Raw("SELECT SCHEMA_NAME FROM information_schema.SCHEMATA WHERE SCHEMA_NAME LIKE ?", prefix+"%").Scan(&names).Error; err != nil {
		t.Fatalf("list tenant databases: %v", err)
	}
	wantName, err := resolver.DatabaseName(winner.ID)
	if err != nil {
		t.Fatalf("winner database name: %v", err)
	}
	if len(names) != 1 || names[0] != wantName {
		t.Fatalf("tenant databases = %v, want only %s", names, wantName)
	}
	handle, err := resolver.Handle(ctx, winner.ID)
	if err != nil {
		t.Fatalf("open winner tenant store: %v", err)
	}
	if !handle.DB.Migrator().HasTable("tasks") {
		t.Fatal("winner tenant tables missing")
	}
}
