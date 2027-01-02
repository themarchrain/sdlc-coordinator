package controlplane

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/store/storetest"
)

func assertRunnerPoolSlots(t *testing.T, slots []uint64) {
	t.Helper()
	seen := make(map[uint64]bool, len(slots))
	for _, slot := range slots {
		if seen[slot] {
			t.Fatalf("runner pool slot %d was claimed more than once", slot)
		}
		seen[slot] = true
	}
	for slot := uint64(0); slot < uint64(len(slots)); slot++ {
		if !seen[slot] {
			t.Fatalf("runner pool slot %d was not claimed", slot)
		}
	}
}

func TestServiceClaimRunnerPoolConcurrentSQLite(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "control-plane.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	repository := NewRepository(db)
	if err := repository.Migrate(); err != nil {
		t.Fatal(err)
	}
	service := NewService(repository)

	const claims = 32
	start := make(chan struct{})
	slots := make([]uint64, claims)
	errs := make([]error, claims)
	var wg sync.WaitGroup
	for i := range slots {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, slots[i], errs[i] = service.ClaimRunnerPool(context.Background(), 7)
		}(i)
	}
	close(start)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("claim %d: %v", i, err)
		}
	}
	assertRunnerPoolSlots(t, slots)

	_, slot, err := service.ClaimRunnerPool(context.Background(), 0)
	if err != nil || slot != 0 {
		t.Fatalf("tenant 0 first slot = %d, error = %v; want 0, nil", slot, err)
	}
}

func TestServiceClaimRunnerPoolReturnsOrderedSnapshotSQLite(t *testing.T) {
	repository := openTestControlPlane(t)
	if err := repository.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	service := NewService(repository)
	first, err := service.RegisterRunnerInstance(ctx, nil, "a", "http://runner-a")
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.RegisterRunnerInstance(ctx, nil, "b", "http://runner-b")
	if err != nil {
		t.Fatal(err)
	}
	tenant, _, err := service.CreateTenantWithRunner(ctx, nil, TenantInput{Slug: "runner-pool", DisplayName: "Runner Pool"})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.ReplaceTenantRunners(ctx, nil, tenant.ID, []uint{second.ID, first.ID}); err != nil {
		t.Fatal(err)
	}

	assignments, slot, err := service.ClaimRunnerPool(ctx, tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if slot != 0 {
		t.Fatalf("first claimed slot = %d, want 0", slot)
	}
	got := make([]string, len(assignments))
	for i := range assignments {
		got[i] = assignments[i].EndpointURL
	}
	want := []string{"http://runner-a", "http://runner-b"}
	if !equalStrings(got, want) {
		t.Fatalf("claimed runner snapshot = %v, want %v", got, want)
	}
	if _, slot, err := service.ClaimRunnerPool(ctx, tenant.ID); err != nil || slot != 1 {
		t.Fatalf("second claimed slot = %d, error = %v; want 1, nil", slot, err)
	}
}

func TestServiceClaimRunnerPoolConcurrentMySQL(t *testing.T) {
	adminDSN := storetest.RequireMySQL(t)
	dsn := storetest.NewDatabase(t, adminDSN, "cp_runner_pool_cursor")
	services := make([]*Service, 2)
	for i := range services {
		db, err := store.Open(dsn)
		if err != nil {
			t.Fatalf("open connection %d: %v", i, err)
		}
		t.Cleanup(func() {
			if sqlDB, err := db.DB(); err == nil {
				_ = sqlDB.Close()
			}
		})
		services[i] = NewService(NewRepository(db))
	}
	if err := services[0].repository.Migrate(); err != nil {
		t.Fatal(err)
	}

	const claims = 40
	start := make(chan struct{})
	slots := make([]uint64, claims)
	errs := make([]error, claims)
	var wg sync.WaitGroup
	for i := range slots {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			service := services[i%len(services)]
			_, slots[i], errs[i] = service.ClaimRunnerPool(context.Background(), 7)
		}(i)
	}
	close(start)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("claim %d: %v", i, err)
		}
	}
	assertRunnerPoolSlots(t, slots)

	_, slot, err := services[0].ClaimRunnerPool(context.Background(), 0)
	if err != nil || slot != 0 {
		t.Fatalf("tenant 0 first slot = %d, error = %v; want 0, nil", slot, err)
	}
	if _, slot, err = services[1].ClaimRunnerPool(context.Background(), 0); err != nil || slot != 1 {
		t.Fatalf("tenant 0 second slot = %d, error = %v; want 1, nil", slot, err)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
