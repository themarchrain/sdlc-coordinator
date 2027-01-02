package controlplane

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/store/storetest"
)

func newRunnerPoolMySQLService(t *testing.T) (*Service, *Repository) {
	t.Helper()
	admin := storetest.RequireMySQL(t)
	db := storetest.OpenDatabase(t, admin, "cp_runner_instances")
	repository := NewRepository(db)
	if err := store.MigrateGuarded(context.Background(), db, "controlplane", repository.Migrate); err != nil {
		t.Fatalf("migrate control plane: %v", err)
	}
	return NewService(repository), repository
}

func TestCreateTenantConcurrentClaimsDistinctRunnersMySQL(t *testing.T) {
	service, repository := newRunnerPoolMySQLService(t)
	ctx := context.Background()
	registerTestRunner(t, service, "r1", "http://runner-1:8081")
	registerTestRunner(t, service, "r2", "http://runner-2:8081")

	const tenants = 3
	results := make([]*RunnerInstance, tenants)
	errs := make([]error, tenants)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < tenants; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, runner, err := service.CreateTenantWithRunner(ctx, &testActor, TenantInput{
				Slug: fmt.Sprintf("org-%d", i), DisplayName: fmt.Sprintf("Org %d", i),
			})
			results[i] = runner
			errs[i] = err
		}(i)
	}
	close(start)
	wg.Wait()
	successes := 0
	claimed := map[uint]bool{}
	for i := range results {
		if errors.Is(errs[i], ErrNoAvailableRunner) {
			continue
		}
		if errs[i] != nil {
			t.Fatalf("create tenant %d: %v", i, errs[i])
		}
		successes++
		claimed[results[i].ID] = true
	}
	if successes != 2 || len(claimed) != 2 {
		t.Fatalf("successful creates=%d claimed=%v errs=%v", successes, claimed, errs)
	}
	var tenantCount int64
	if err := repository.db.Model(&Tenant{}).Count(&tenantCount).Error; err != nil || tenantCount != 2 {
		t.Fatalf("persisted tenants = %d err=%v", tenantCount, err)
	}
	var assigned int64
	if err := repository.db.Model(&RunnerInstance{}).Where("tenant_id IS NOT NULL").Count(&assigned).Error; err != nil || assigned != 2 {
		t.Fatalf("assigned runners = %d err=%v", assigned, err)
	}
}

func TestCreateTenantWithoutAvailableRunnerRollsBackMySQL(t *testing.T) {
	service, repository := newRunnerPoolMySQLService(t)
	ctx := context.Background()
	if _, err := service.CreateTenant(ctx, &testActor, TenantInput{Slug: "acme", DisplayName: "Acme"}); !errors.Is(err, ErrNoAvailableRunner) {
		t.Fatalf("create without runner error = %v, want ErrNoAvailableRunner", err)
	}
	if existing, err := repository.GetTenantBySlug(ctx, "acme"); err != nil || existing != nil {
		t.Fatalf("tenant persisted without runner: %+v err=%v", existing, err)
	}
	if logs := repository.listAuditLogsByAction(ctx, "tenant.created"); len(logs) != 0 {
		t.Fatalf("tenant.created wrote without runner: %+v", logs)
	}
}

func TestReleaseDisabledTenantRunnersRacesRestoreTenantMySQL(t *testing.T) {
	service, repository := newRunnerPoolMySQLService(t)
	ctx := context.Background()
	registerTestRunner(t, service, "r1", "http://runner-1:8081")
	tenant, _, err := service.CreateTenantWithRunner(ctx, &testActor, TenantInput{Slug: "acme", DisplayName: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.DisableTenant(ctx, &testActor, tenant.ID); err != nil {
		t.Fatal(err)
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	var releaseErr, restoreErr error
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		_, releaseErr = service.ReleaseDisabledTenantRunners(ctx, tenant.ID)
	}()
	go func() {
		defer wg.Done()
		<-start
		_, _, restoreErr = service.RestoreTenantWithRunner(ctx, &testActor, tenant.ID, 0)
	}()
	close(start)
	wg.Wait()
	if releaseErr != nil || restoreErr != nil {
		t.Fatalf("concurrent release/restore errors: release=%v restore=%v", releaseErr, restoreErr)
	}
	stored, err := repository.GetTenant(ctx, tenant.ID)
	if err != nil || stored.Status != TenantStatusActive {
		t.Fatalf("tenant after concurrent restore = %+v err=%v", stored, err)
	}
	if ids := ownedRunnerIDs(t, repository, tenant.ID); len(ids) != 1 {
		t.Fatalf("restored tenant runners = %v, want exactly one", ids)
	}
}

func TestCreateTenantConcurrentLastRunnerProvisionsOnlyWinnerMySQL(t *testing.T) {
	service, repository := newRunnerPoolMySQLService(t)
	ctx := context.Background()
	registerTestRunner(t, service, "only", "http://runner-1:8081")
	provisioner := &trackingTenantProvisioner{entered: make(chan uint, 4), release: make(chan struct{})}
	service.SetTenantProvisioner(provisioner)

	const tenants = 3
	results := make([]*RunnerInstance, tenants)
	errs := make([]error, tenants)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < tenants; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, runner, err := service.CreateTenantWithRunner(ctx, &testActor, TenantInput{
				Slug: fmt.Sprintf("org-%d", i), DisplayName: fmt.Sprintf("Org %d", i),
			})
			results[i] = runner
			errs[i] = err
		}(i)
	}
	close(start)
	select {
	case <-provisioner.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("no creation reached provisioning")
	}
	// 给竞争请求留出推进到认领锁的窗口：先认领者尚未提交通知前其余请求会被挡住。
	time.Sleep(150 * time.Millisecond)
	close(provisioner.release)
	wg.Wait()

	successes := 0
	for i := range results {
		if errs[i] == nil {
			successes++
			continue
		}
		if !errors.Is(errs[i], ErrNoAvailableRunner) {
			t.Fatalf("create tenant %d: %v", i, errs[i])
		}
	}
	if successes != 1 {
		t.Fatalf("successful creates = %d, want 1; errs=%v", successes, errs)
	}
	if provisioned := provisioner.provisionedIDs(); len(provisioned) != 1 {
		t.Fatalf("only winner may provision: %v", provisioned)
	}
	if cleaned := provisioner.cleanedIDs(); len(cleaned) != 0 {
		t.Fatalf("losers must not provision or clean: %v", cleaned)
	}
	var tenantCount int64
	if err := repository.db.Model(&Tenant{}).Count(&tenantCount).Error; err != nil || tenantCount != 1 {
		t.Fatalf("persisted tenants = %d err=%v", tenantCount, err)
	}
	var assigned int64
	if err := repository.db.Model(&RunnerInstance{}).Where("tenant_id IS NOT NULL").Count(&assigned).Error; err != nil || assigned != 1 {
		t.Fatalf("assigned runners = %d err=%v", assigned, err)
	}
}
