package controlplane

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"
)

func newRunnerPoolService(t *testing.T) (*Service, *Repository) {
	t.Helper()
	repository := openTestControlPlane(t)
	if err := repository.Migrate(); err != nil {
		t.Fatalf("migrate control plane: %v", err)
	}
	return NewService(repository), repository
}

func registerTestRunner(t *testing.T, service *Service, name, endpoint string) *RunnerInstance {
	t.Helper()
	runner, err := service.RegisterRunnerInstance(context.Background(), &testActor, name, endpoint)
	if err != nil {
		t.Fatalf("register runner %s (%s): %v", name, endpoint, err)
	}
	return runner
}

func ownedRunnerIDs(t *testing.T, repository *Repository, tenantID uint) []uint {
	t.Helper()
	rows, err := repository.ListTenantRunnerInstances(context.Background(), tenantID)
	if err != nil {
		t.Fatalf("list tenant runners %d: %v", tenantID, err)
	}
	ids := make([]uint, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	return ids
}

func TestRegisterRunnerInstanceValidatesAndNormalizesEndpoint(t *testing.T) {
	service, repository := newRunnerPoolService(t)
	ctx := context.Background()

	runner, err := service.RegisterRunnerInstance(ctx, &testActor, "  primary  ", " HTTP://Runner-1:080/ ")
	if err != nil {
		t.Fatalf("register runner: %v", err)
	}
	if runner.Name != "primary" || runner.EndpointURL != "http://runner-1" || runner.TenantID != nil {
		t.Fatalf("registered runner = %+v", runner)
	}
	if _, err := service.RegisterRunnerInstance(ctx, &testActor, "duplicate", "HTTP://RUNNER-1:80"); !errors.Is(err, ErrRunnerEndpointExists) {
		t.Fatalf("duplicate endpoint error = %v, want ErrRunnerEndpointExists", err)
	}
	for _, endpoint := range []string{
		"http://ops@runner-2:8081",
		"http://ops:secret@runner-2:8081",
		"http://runner-2:8081?debug=1",
		"http://runner-2:8081?",
		"http://runner-2:8081#fragment",
		"http:runner-2",
		"http://runner-2.:8081",
		"not-a-url",
	} {
		if _, err := service.RegisterRunnerInstance(ctx, &testActor, "bad", endpoint); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("register endpoint %q error = %v, want ErrInvalidInput", endpoint, err)
		}
	}
	longName := make([]rune, 129)
	for i := range longName {
		longName[i] = 'a'
	}
	if _, err := service.RegisterRunnerInstance(ctx, &testActor, string(longName), "http://runner-3:8081"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("overlong name error = %v, want ErrInvalidInput", err)
	}
	rows, err := repository.ListRunnerInstances(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].EndpointURL != "http://runner-1" {
		t.Fatalf("persisted runners = %+v", rows)
	}
	logs := repository.listAuditLogsByAction(ctx, "runner_instance.created")
	if len(logs) != 1 || logs[0].TenantID != nil {
		t.Fatalf("created audit logs = %+v", logs)
	}
}

func TestListUpdateDeleteRunnerInstance(t *testing.T) {
	service, repository := newRunnerPoolService(t)
	ctx := context.Background()
	first := registerTestRunner(t, service, "first", "http://runner-1:8081")
	second := registerTestRunner(t, service, "second", "http://runner-2:8081")
	third := registerTestRunner(t, service, "third", "http://runner-3:8081")

	tenant, _, err := service.CreateTenantWithRunner(ctx, &testActor, TenantInput{
		Slug: "acme", DisplayName: "Acme", PreferredRunnerID: second.ID,
	})
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	rows, summary, err := service.ListRunnerInstances(ctx)
	if err != nil {
		t.Fatalf("list runners: %v", err)
	}
	if summary.Total != 3 || summary.AvailableCount != 2 || summary.AssignedCount != 1 {
		t.Fatalf("summary = %+v", summary)
	}
	if len(rows) != 3 || rows[0].ID != first.ID || rows[1].ID != second.ID || rows[2].ID != third.ID {
		t.Fatalf("ordered runners = %+v", rows)
	}
	if rows[1].TenantSlug != "acme" || rows[1].TenantDisplayName != "Acme" || rows[1].TenantStatus != TenantStatusActive {
		t.Fatalf("assigned runner tenant join = %+v", rows[1])
	}
	if rows[0].TenantID != nil || rows[0].TenantSlug != "" {
		t.Fatalf("free runner leaked tenant join = %+v", rows[0])
	}

	updated, err := service.UpdateRunnerInstance(ctx, &testActor, first.ID, " renamed ")
	if err != nil || updated.Name != "renamed" || updated.EndpointURL != first.EndpointURL {
		t.Fatalf("update runner = %+v, err=%v", updated, err)
	}
	if _, err := service.UpdateRunnerInstance(ctx, &testActor, 9999, "missing"); !errors.Is(err, ErrRunnerNotFound) {
		t.Fatalf("update missing error = %v, want ErrRunnerNotFound", err)
	}

	if err := service.DeleteRunnerInstance(ctx, &testActor, first.ID); err != nil {
		t.Fatalf("delete free runner: %v", err)
	}
	if err := service.DeleteRunnerInstance(ctx, &testActor, second.ID); !errors.Is(err, ErrRunnerAssigned) {
		t.Fatalf("delete assigned error = %v, want ErrRunnerAssigned", err)
	}
	if err := service.DeleteRunnerInstance(ctx, &testActor, 9999); !errors.Is(err, ErrRunnerNotFound) {
		t.Fatalf("delete missing error = %v, want ErrRunnerNotFound", err)
	}
	if ids := ownedRunnerIDs(t, repository, tenant.ID); len(ids) != 1 || ids[0] != second.ID {
		t.Fatalf("tenant runners after delete attempts = %v", ids)
	}
	if logs := repository.listAuditLogsByAction(ctx, "runner_instance.updated"); len(logs) != 1 {
		t.Fatalf("updated audit logs = %+v", logs)
	}
	if logs := repository.listAuditLogsByAction(ctx, "runner_instance.deleted"); len(logs) != 1 {
		t.Fatalf("deleted audit logs = %+v", logs)
	}
}

func TestCreateTenantAtomicallyClaimsAvailableRunner(t *testing.T) {
	service, repository := newRunnerPoolService(t)
	ctx := context.Background()
	first := registerTestRunner(t, service, "first", "http://runner-1:8081")
	second := registerTestRunner(t, service, "second", "http://runner-2:8081")

	tenant, runner, err := service.CreateTenantWithRunner(ctx, &testActor, TenantInput{Slug: "acme", DisplayName: "Acme"})
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	if runner == nil || runner.ID != first.ID || runner.TenantID == nil || *runner.TenantID != tenant.ID {
		t.Fatalf("claimed runner = %+v", runner)
	}
	if ids := ownedRunnerIDs(t, repository, tenant.ID); len(ids) != 1 || ids[0] != first.ID {
		t.Fatalf("tenant runners = %v", ids)
	}
	tenantLogs := repository.listAuditLogsByAction(ctx, "tenant.created")
	if len(tenantLogs) != 1 || tenantLogs[0].Detail != fmt.Sprintf("slug=acme display_name=Acme runner_id=%d runner_endpoint=http://runner-1:8081", first.ID) {
		t.Fatalf("tenant.created audit = %+v", tenantLogs)
	}

	preferred, _, err := service.CreateTenantWithRunner(ctx, &testActor, TenantInput{
		Slug: "beta", DisplayName: "Beta", PreferredRunnerID: second.ID,
	})
	if err != nil || preferred == nil {
		t.Fatalf("create preferred tenant: tenant=%+v err=%v", preferred, err)
	}
	if ids := ownedRunnerIDs(t, repository, preferred.ID); len(ids) != 1 || ids[0] != second.ID {
		t.Fatalf("preferred tenant runners = %v", ids)
	}
}

func TestCreateTenantWithoutAvailableRunnerRollsBackBeforeProvision(t *testing.T) {
	service, repository := newRunnerPoolService(t)
	ctx := context.Background()
	provisioner := &fakeTenantProvisioner{locators: map[uint]string{}}
	service.SetTenantProvisioner(provisioner)

	if _, err := service.CreateTenant(ctx, &testActor, TenantInput{Slug: "acme", DisplayName: "Acme"}); !errors.Is(err, ErrNoAvailableRunner) {
		t.Fatalf("create without runner error = %v, want ErrNoAvailableRunner", err)
	}
	if len(provisioner.provisioned) != 0 {
		t.Fatalf("provisioner called without runner: %v", provisioner.provisioned)
	}
	if existing, err := repository.GetTenantBySlug(ctx, "acme"); err != nil || existing != nil {
		t.Fatalf("tenant persisted without runner: %+v err=%v", existing, err)
	}
	if logs := repository.listAuditLogsByAction(ctx, "tenant.created"); len(logs) != 0 {
		t.Fatalf("tenant.created wrote without runner: %+v", logs)
	}

	if _, err := service.CreateTenant(ctx, &testActor, TenantInput{Slug: "beta", DisplayName: "Beta", PreferredRunnerID: 99}); !errors.Is(err, ErrRunnerNotFound) {
		t.Fatalf("create with missing preferred runner error = %v, want ErrRunnerNotFound", err)
	}
	occupied := registerTestRunner(t, service, "occupied", "http://runner-1:8081")
	other, _, err := service.CreateTenantWithRunner(ctx, &testActor, TenantInput{Slug: "other", DisplayName: "Other"})
	if err != nil {
		t.Fatalf("seed other tenant: %v", err)
	}
	_ = other
	if _, err := service.CreateTenant(ctx, &testActor, TenantInput{Slug: "gamma", DisplayName: "Gamma", PreferredRunnerID: occupied.ID}); !errors.Is(err, ErrRunnerEndpointAssigned) {
		t.Fatalf("create with occupied preferred runner error = %v, want ErrRunnerEndpointAssigned", err)
	}
	if len(provisioner.provisioned) != 1 {
		t.Fatalf("provisioned tenants = %v, want only the successful one", provisioner.provisioned)
	}
}

type trackingTenantProvisioner struct {
	mu           sync.Mutex
	provisioned  []uint
	cleaned      []uint
	provisionErr error
	entered      chan uint
	release      chan struct{}
}

func (p *trackingTenantProvisioner) ProvisionTenant(_ context.Context, tenant *Tenant) error {
	p.mu.Lock()
	p.provisioned = append(p.provisioned, tenant.ID)
	p.mu.Unlock()
	if p.entered != nil {
		p.entered <- tenant.ID
	}
	if p.release != nil {
		<-p.release
	}
	if p.provisionErr != nil {
		return p.provisionErr
	}
	tenant.DMLocator = fmt.Sprintf("file:///data/tenants/%d/db.sqlite", tenant.ID)
	return nil
}

func (p *trackingTenantProvisioner) DiscardFailedProvision(_ context.Context, tenantID uint) {
	p.mu.Lock()
	p.cleaned = append(p.cleaned, tenantID)
	p.mu.Unlock()
}

func (p *trackingTenantProvisioner) provisionedIDs() []uint {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]uint(nil), p.provisioned...)
}

func (p *trackingTenantProvisioner) cleanedIDs() []uint {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]uint(nil), p.cleaned...)
}

func TestCreateTenantProvisionFailureRollsBackAndCleansProvision(t *testing.T) {
	service, repository := newRunnerPoolService(t)
	ctx := context.Background()
	runner := registerTestRunner(t, service, "only", "http://runner-1:8081")
	provisioner := &trackingTenantProvisioner{provisionErr: errors.New("migrate tenant failed")}
	service.SetTenantProvisioner(provisioner)

	if _, err := service.CreateTenant(ctx, &testActor, TenantInput{Slug: "acme", DisplayName: "Acme"}); err == nil {
		t.Fatal("provision failure must fail tenant creation")
	}
	if provisioned := provisioner.provisionedIDs(); len(provisioned) != 1 {
		t.Fatalf("provision calls = %v, want one", provisioned)
	}
	if cleaned := provisioner.cleanedIDs(); len(cleaned) != 1 || cleaned[0] == 0 {
		t.Fatalf("provision cleanup calls = %v, want one provisioned id", cleaned)
	}
	if existing, err := repository.GetTenantBySlug(ctx, "acme"); err != nil || existing != nil {
		t.Fatalf("tenant must roll back: %+v err=%v", existing, err)
	}
	stored, err := repository.GetRunnerInstance(ctx, runner.ID)
	if err != nil || stored.TenantID != nil {
		t.Fatalf("runner must remain free after rollback: %+v err=%v", stored, err)
	}
	if logs := repository.listAuditLogsByAction(ctx, "tenant.created"); len(logs) != 0 {
		t.Fatalf("rejected create wrote audit: %+v", logs)
	}
}

func TestCreateTenantPostProvisionFailureRollsBackAndCleansProvision(t *testing.T) {
	service, repository := newRunnerPoolService(t)
	ctx := context.Background()
	runner := registerTestRunner(t, service, "only", "http://runner-1:8081")
	provisioner := &trackingTenantProvisioner{}
	service.SetTenantProvisioner(provisioner)
	if err := repository.db.Callback().Create().Before("gorm:create").Register("test:fail_audit_create", func(tx *gorm.DB) {
		if tx.Statement.Table == "audit_log" {
			tx.AddError(errors.New("audit storage unavailable"))
		}
	}); err != nil {
		t.Fatalf("register audit failure callback: %v", err)
	}

	if _, err := service.CreateTenant(ctx, &testActor, TenantInput{Slug: "acme", DisplayName: "Acme"}); err == nil {
		t.Fatal("audit failure must fail tenant creation")
	}
	if provisioned := provisioner.provisionedIDs(); len(provisioned) != 1 {
		t.Fatalf("provision calls = %v, want one", provisioned)
	}
	if cleaned := provisioner.cleanedIDs(); len(cleaned) != 1 || cleaned[0] == 0 {
		t.Fatalf("provision cleanup calls = %v, want one provisioned id", cleaned)
	}
	if existing, err := repository.GetTenantBySlug(ctx, "acme"); err != nil || existing != nil {
		t.Fatalf("tenant must roll back: %+v err=%v", existing, err)
	}
	stored, err := repository.GetRunnerInstance(ctx, runner.ID)
	if err != nil || stored.TenantID != nil {
		t.Fatalf("runner must remain free after rollback: %+v err=%v", stored, err)
	}
}

func TestCreateTenantConcurrentLastRunnerProvisionsOnlyWinner(t *testing.T) {
	service, repository := newRunnerPoolService(t)
	ctx := context.Background()
	registerTestRunner(t, service, "only", "http://runner-1:8081")
	provisioner := &trackingTenantProvisioner{entered: make(chan uint, 1), release: make(chan struct{})}
	service.SetTenantProvisioner(provisioner)

	winnerErr := make(chan error, 1)
	go func() {
		_, _, err := service.CreateTenantWithRunner(ctx, &testActor, TenantInput{Slug: "winner", DisplayName: "Winner"})
		winnerErr <- err
	}()
	select {
	case <-provisioner.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("winner did not reach provisioning")
	}
	loserErr := make(chan error, 1)
	go func() {
		_, _, err := service.CreateTenantWithRunner(ctx, &testActor, TenantInput{Slug: "loser", DisplayName: "Loser"})
		loserErr <- err
	}()
	close(provisioner.release)
	if err := <-winnerErr; err != nil {
		t.Fatalf("winner create failed: %v", err)
	}
	if err := <-loserErr; !errors.Is(err, ErrNoAvailableRunner) {
		t.Fatalf("loser create error = %v, want ErrNoAvailableRunner", err)
	}
	if provisioned := provisioner.provisionedIDs(); len(provisioned) != 1 {
		t.Fatalf("only winner may provision: %v", provisioned)
	}
	if cleaned := provisioner.cleanedIDs(); len(cleaned) != 0 {
		t.Fatalf("loser must not trigger failed provision cleanup: %v", cleaned)
	}
	var count int64
	if err := repository.db.Model(&Tenant{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("persisted tenants = %d err=%v", count, err)
	}
}

func TestCreateTenantConcurrentClaimsDistinctRunners(t *testing.T) {
	service, repository := newRunnerPoolService(t)
	ctx := context.Background()
	registerTestRunner(t, service, "r1", "http://runner-1:8081")
	registerTestRunner(t, service, "r2", "http://runner-2:8081")

	const tenants = 3
	results := make([]*RunnerInstance, tenants)
	errs := make([]error, tenants)
	var wg sync.WaitGroup
	for i := 0; i < tenants; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, runner, err := service.CreateTenantWithRunner(ctx, &testActor, TenantInput{
				Slug: fmt.Sprintf("org-%d", i), DisplayName: fmt.Sprintf("Org %d", i),
			})
			results[i] = runner
			errs[i] = err
		}(i)
	}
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
	var count int64
	if err := repository.db.Model(&Tenant{}).Count(&count).Error; err != nil || count != 2 {
		t.Fatalf("persisted tenants = %d err=%v", count, err)
	}
}

func TestReplaceTenantRunnersAtomicAndRollback(t *testing.T) {
	service, repository := newRunnerPoolService(t)
	ctx := context.Background()
	first := registerTestRunner(t, service, "r1", "http://runner-1:8081")
	second := registerTestRunner(t, service, "r2", "http://runner-2:8081")
	third := registerTestRunner(t, service, "r3", "http://runner-3:8081")

	alpha, _, err := service.CreateTenantWithRunner(ctx, &testActor, TenantInput{Slug: "alpha", DisplayName: "Alpha"})
	if err != nil {
		t.Fatal(err)
	}
	beta, _, err := service.CreateTenantWithRunner(ctx, &testActor, TenantInput{Slug: "beta", DisplayName: "Beta"})
	if err != nil {
		t.Fatal(err)
	}
	if ids := ownedRunnerIDs(t, repository, alpha.ID); len(ids) != 1 || ids[0] != first.ID {
		t.Fatalf("alpha initial runners = %v", ids)
	}
	if ids := ownedRunnerIDs(t, repository, beta.ID); len(ids) != 1 || ids[0] != second.ID {
		t.Fatalf("beta initial runners = %v", ids)
	}

	if err := service.ReplaceTenantRunners(ctx, &testActor, alpha.ID, []uint{third.ID, first.ID, third.ID}); err != nil {
		t.Fatalf("replace alpha runners: %v", err)
	}
	if ids := ownedRunnerIDs(t, repository, alpha.ID); len(ids) != 2 || ids[0] != first.ID || ids[1] != third.ID {
		t.Fatalf("alpha runners after replace = %v", ids)
	}
	if ids := ownedRunnerIDs(t, repository, beta.ID); len(ids) != 1 || ids[0] != second.ID {
		t.Fatalf("beta runners after alpha replace = %v", ids)
	}

	err = service.ReplaceTenantRunners(ctx, &testActor, alpha.ID, []uint{third.ID, second.ID})
	if !errors.Is(err, ErrRunnerEndpointAssigned) {
		t.Fatalf("replace with occupied runner error = %v, want ErrRunnerEndpointAssigned", err)
	}
	if ids := ownedRunnerIDs(t, repository, alpha.ID); len(ids) != 2 || ids[0] != first.ID || ids[1] != third.ID {
		t.Fatalf("alpha runners after rejected replace = %v", ids)
	}
	if ids := ownedRunnerIDs(t, repository, beta.ID); len(ids) != 1 || ids[0] != second.ID {
		t.Fatalf("beta runners after rejected replace = %v", ids)
	}
	if err := service.ReplaceTenantRunners(ctx, &testActor, alpha.ID, []uint{9999}); !errors.Is(err, ErrRunnerNotFound) {
		t.Fatalf("replace with missing runner error = %v, want ErrRunnerNotFound", err)
	}
	if ids := ownedRunnerIDs(t, repository, alpha.ID); len(ids) != 2 || ids[0] != first.ID || ids[1] != third.ID {
		t.Fatalf("alpha runners after missing runner = %v", ids)
	}
	if err := service.ReplaceTenantRunners(ctx, &testActor, alpha.ID, nil); err != nil {
		t.Fatalf("clear alpha runners: %v", err)
	}
	if ids := ownedRunnerIDs(t, repository, alpha.ID); len(ids) != 0 {
		t.Fatalf("alpha runners after clear = %v", ids)
	}
	free, summary, err := service.ListRunnerInstances(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if summary.AssignedCount != 1 || summary.AvailableCount != 2 {
		t.Fatalf("summary after clear = %+v rows=%+v", summary, free)
	}
	logs := repository.listAuditLogsByAction(ctx, "runner_assignments.updated")
	if len(logs) == 0 {
		t.Fatal("expected runner assignment audit logs")
	}
}

func TestRestoreTenantClaimsRunnerWhenNoneBound(t *testing.T) {
	service, repository := newRunnerPoolService(t)
	ctx := context.Background()
	first := registerTestRunner(t, service, "r1", "http://runner-1:8081")
	registerTestRunner(t, service, "r2", "http://runner-2:8081")

	tenant, _, err := service.CreateTenantWithRunner(ctx, &testActor, TenantInput{Slug: "acme", DisplayName: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.DisableTenant(ctx, &testActor, tenant.ID); err != nil {
		t.Fatal(err)
	}
	disabled, err := service.ListDisabledTenantsWithRunners(ctx)
	if err != nil || len(disabled) != 1 || disabled[0] != tenant.ID {
		t.Fatalf("disabled tenants with runners = %v err=%v", disabled, err)
	}
	if _, err := service.ReleaseDisabledTenantRunners(ctx, tenant.ID); err != nil {
		t.Fatalf("release disabled runners: %v", err)
	}
	if ids := ownedRunnerIDs(t, repository, tenant.ID); len(ids) != 0 {
		t.Fatalf("tenant runners after release = %v", ids)
	}
	if releaseLogs := repository.listAuditLogsByAction(ctx, "runner_instance.auto_released"); len(releaseLogs) != 1 || releaseLogs[0].ActorUserID != nil || releaseLogs[0].TenantID == nil || *releaseLogs[0].TenantID != tenant.ID {
		t.Fatalf("auto release audit = %+v", releaseLogs)
	}

	restored, runner, err := service.RestoreTenantWithRunner(ctx, &testActor, tenant.ID, 0)
	if err != nil || restored.Status != TenantStatusActive {
		t.Fatalf("restore tenant = %+v err=%v", restored, err)
	}
	if runner == nil || runner.ID != first.ID {
		t.Fatalf("restored runner = %+v, want first free runner", runner)
	}
	if ids := ownedRunnerIDs(t, repository, tenant.ID); len(ids) != 1 || ids[0] != first.ID {
		t.Fatalf("restored tenant runners = %v", ids)
	}

	if _, _, err := service.CreateTenantWithRunner(ctx, &testActor, TenantInput{Slug: "beta", DisplayName: "Beta"}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.DisableTenant(ctx, &testActor, tenant.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ReleaseDisabledTenantRunners(ctx, tenant.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.CreateTenantWithRunner(ctx, &testActor, TenantInput{Slug: "gamma", DisplayName: "Gamma"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.RestoreTenantWithRunner(ctx, &testActor, tenant.ID, 0); !errors.Is(err, ErrNoAvailableRunner) {
		t.Fatalf("restore without available runner error = %v, want ErrNoAvailableRunner", err)
	}
	stored, err := repository.GetTenant(ctx, tenant.ID)
	if err != nil || stored.Status != TenantStatusDisabled {
		t.Fatalf("tenant status after failed restore = %+v err=%v", stored, err)
	}
}

func TestRestoreTenantWithBoundRunnerDoesNotNeedFreeRunner(t *testing.T) {
	service, repository := newRunnerPoolService(t)
	ctx := context.Background()
	registerTestRunner(t, service, "r1", "http://runner-1:8081")
	tenant, _, err := service.CreateTenantWithRunner(ctx, &testActor, TenantInput{Slug: "acme", DisplayName: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.DisableTenant(ctx, &testActor, tenant.ID); err != nil {
		t.Fatal(err)
	}
	restored, runner, err := service.RestoreTenantWithRunner(ctx, &testActor, tenant.ID, 0)
	if err != nil || restored.Status != TenantStatusActive {
		t.Fatalf("restore with bound runner = %+v err=%v", restored, err)
	}
	if runner != nil {
		t.Fatalf("restore with existing runner should not claim another: %+v", runner)
	}
	if ids := ownedRunnerIDs(t, repository, tenant.ID); len(ids) != 1 {
		t.Fatalf("restored tenant runners = %v", ids)
	}
}

func TestReleaseDisabledTenantRunnersSkipsActiveTenant(t *testing.T) {
	service, repository := newRunnerPoolService(t)
	ctx := context.Background()
	registerTestRunner(t, service, "r1", "http://runner-1:8081")
	tenant, _, err := service.CreateTenantWithRunner(ctx, &testActor, TenantInput{Slug: "acme", DisplayName: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	released, err := service.ReleaseDisabledTenantRunners(ctx, tenant.ID)
	if err != nil || released != 0 {
		t.Fatalf("release active tenant = %d err=%v", released, err)
	}
	if ids := ownedRunnerIDs(t, repository, tenant.ID); len(ids) != 1 {
		t.Fatalf("active tenant runners = %v", ids)
	}
	if logs := repository.listAuditLogsByAction(ctx, "runner_instance.auto_released"); len(logs) != 0 {
		t.Fatalf("active tenant wrote auto release audit: %+v", logs)
	}
}

func TestClaimRunnerPoolOrdersById(t *testing.T) {
	service, _ := newRunnerPoolService(t)
	ctx := context.Background()
	registerTestRunner(t, service, "z", "http://runner-z:8081")
	registerTestRunner(t, service, "a", "http://runner-a:8081")
	tenant, _, err := service.CreateTenantWithRunner(ctx, &testActor, TenantInput{Slug: "acme", DisplayName: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.ReplaceTenantRunners(ctx, &testActor, tenant.ID, []uint{2, 1}); err != nil {
		t.Fatal(err)
	}
	rows, slot, err := service.ClaimRunnerPool(ctx, tenant.ID)
	if err != nil || slot != 0 || len(rows) != 2 {
		t.Fatalf("claim pool rows=%+v slot=%d err=%v", rows, slot, err)
	}
	if rows[0].ID != 1 || rows[1].ID != 2 {
		t.Fatalf("claim pool order = %+v, want id ascending", rows)
	}
	if _, slot, err := service.ClaimRunnerPool(ctx, tenant.ID); err != nil || slot != 1 {
		t.Fatalf("second slot = %d err=%v", slot, err)
	}
}

type stubRunnerReleaseGuard struct {
	inUse     []string
	err       error
	tenantID  uint
	endpoints []string
	calls     int
}

func (g *stubRunnerReleaseGuard) EndpointsInUse(_ context.Context, tenantID uint, endpoints []string) ([]string, error) {
	g.calls++
	g.tenantID = tenantID
	g.endpoints = append([]string(nil), endpoints...)
	if g.err != nil {
		return nil, g.err
	}
	return append([]string(nil), g.inUse...), nil
}

func TestReplaceTenantRunnersRejectsEndpointsInUse(t *testing.T) {
	service, repository := newRunnerPoolService(t)
	ctx := context.Background()
	first := registerTestRunner(t, service, "r1", "http://runner-1:8081")
	second := registerTestRunner(t, service, "r2", "http://runner-2:8081")
	third := registerTestRunner(t, service, "r3", "http://runner-3:8081")
	alpha, _, err := service.CreateTenantWithRunner(ctx, &testActor, TenantInput{Slug: "alpha", DisplayName: "Alpha"})
	if err != nil {
		t.Fatal(err)
	}
	beta, _, err := service.CreateTenantWithRunner(ctx, &testActor, TenantInput{Slug: "beta", DisplayName: "Beta"})
	if err != nil {
		t.Fatal(err)
	}
	if ids := ownedRunnerIDs(t, repository, alpha.ID); len(ids) != 1 || ids[0] != first.ID {
		t.Fatalf("alpha initial runners = %v", ids)
	}
	if ids := ownedRunnerIDs(t, repository, beta.ID); len(ids) != 1 || ids[0] != second.ID {
		t.Fatalf("beta initial runners = %v", ids)
	}
	if err := service.ReplaceTenantRunners(ctx, &testActor, alpha.ID, []uint{first.ID, third.ID}); err != nil {
		t.Fatalf("assign alpha runners: %v", err)
	}
	guard := &stubRunnerReleaseGuard{inUse: []string{first.EndpointURL}}
	service.SetTenantRunnerReleaseGuard(guard)

	err = service.ReplaceTenantRunners(ctx, &testActor, alpha.ID, []uint{third.ID})
	if !errors.Is(err, ErrRunnerInUse) {
		t.Fatalf("replace with in-use runner error = %v, want ErrRunnerInUse", err)
	}
	if guard.calls != 1 || guard.tenantID != alpha.ID || len(guard.endpoints) != 1 || guard.endpoints[0] != first.EndpointURL {
		t.Fatalf("guard call = calls=%d tenant=%d endpoints=%v", guard.calls, guard.tenantID, guard.endpoints)
	}
	if ids := ownedRunnerIDs(t, repository, alpha.ID); len(ids) != 2 || ids[0] != first.ID || ids[1] != third.ID {
		t.Fatalf("alpha runners after rejected replace = %v", ids)
	}

	guard.inUse = nil
	if err := service.ReplaceTenantRunners(ctx, &testActor, alpha.ID, []uint{third.ID}); err != nil {
		t.Fatalf("release idle runner: %v", err)
	}
	if err := service.ReplaceTenantRunners(ctx, &testActor, beta.ID, []uint{second.ID, first.ID}); err != nil {
		t.Fatalf("reassign released runner: %v", err)
	}
	if ids := ownedRunnerIDs(t, repository, beta.ID); len(ids) != 2 || ids[0] != first.ID || ids[1] != second.ID {
		t.Fatalf("beta runners after reassign = %v", ids)
	}

	guard.err = errors.New("tenant database unavailable")
	err = service.ReplaceTenantRunners(ctx, &testActor, beta.ID, []uint{second.ID})
	if !errors.Is(err, guard.err) {
		t.Fatalf("guard failure error = %v, want wrapped guard error", err)
	}
	if ids := ownedRunnerIDs(t, repository, beta.ID); len(ids) != 2 || ids[0] != first.ID || ids[1] != second.ID {
		t.Fatalf("beta runners after guard error = %v", ids)
	}
}
