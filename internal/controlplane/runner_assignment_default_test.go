package controlplane

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"

	"sdlc-coordinator/internal/store/storetest"
)

const testDefaultRunnerEndpoint = "http://runner-1:8081"

func openRunnerAssignmentTestRepository(t *testing.T, backend string) *Repository {
	t.Helper()
	var repository *Repository
	if backend == "mysql" {
		admin := storetest.RequireMySQL(t)
		repository = NewRepository(storetest.OpenDatabase(t, admin, "cp_runner_default"))
	} else {
		repository = openTestControlPlane(t)
	}
	if err := repository.Migrate(); err != nil {
		t.Fatalf("migrate control plane: %v", err)
	}
	return repository
}

func seedRunnerAssignmentTenants(t *testing.T, repository *Repository, ids ...uint) {
	t.Helper()
	for _, id := range ids {
		slug := "tenant-" + string(rune('a'+id-1))
		tenant := &Tenant{ID: id, Slug: slug, DisplayName: "Tenant " + slug}
		if err := repository.CreateTenant(context.Background(), tenant); err != nil {
			t.Fatalf("create tenant %d: %v", id, err)
		}
	}
}

func assignedEndpoints(t *testing.T, repository *Repository, tenantID uint) []string {
	t.Helper()
	rows, err := repository.ListRunnerAssignments(context.Background(), tenantID)
	if err != nil {
		t.Fatalf("list assignments for tenant %d: %v", tenantID, err)
	}
	endpoints := make([]string, 0, len(rows))
	for _, row := range rows {
		endpoints = append(endpoints, row.EndpointURL)
	}
	sort.Strings(endpoints)
	return endpoints
}

func newRunnerAssignmentService(repository *Repository, defaultEndpoint string) *Service {
	service := NewService(repository)
	if defaultEndpoint != "" {
		service.SetDefaultRunnerEndpoint(defaultEndpoint)
	}
	return service
}

func TestReplaceRunnerAssignmentsNormalizesEndpointURLs(t *testing.T) {
	for _, backend := range []string{"sqlite", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			repository := openRunnerAssignmentTestRepository(t, backend)
			seedRunnerAssignmentTenants(t, repository, 1, 2)
			ctx := context.Background()
			service := newRunnerAssignmentService(repository, "")
			if err := service.ReplaceRunnerAssignments(ctx, nil, 1, []string{" HTTP://Runner-1:8081/ ", testDefaultRunnerEndpoint}); err != nil {
				t.Fatalf("replace normalized assignments: %v", err)
			}
			got := assignedEndpoints(t, repository, 1)
			if len(got) != 1 || got[0] != testDefaultRunnerEndpoint {
				t.Fatalf("stored endpoints = %#v, want normalized single endpoint", got)
			}
			err := service.ReplaceRunnerAssignments(ctx, nil, 2, []string{"HTTP://RUNNER-1:8081/"})
			if !errors.Is(err, ErrRunnerEndpointAssigned) {
				t.Fatalf("normalized cross-tenant duplicate error = %v, want ErrRunnerEndpointAssigned", err)
			}
			if got := assignedEndpoints(t, repository, 2); len(got) != 0 {
				t.Fatalf("tenant 2 assignments after rejected save = %#v", got)
			}
		})
	}
}

func TestRunnerAssignmentDefaultEndpointGuards(t *testing.T) {
	for _, backend := range []string{"sqlite", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			if backend == "mysql" {
				storetest.RequireMySQL(t)
			}
			t.Run("save default while another tenant has no assignments", func(t *testing.T) {
				repository := openRunnerAssignmentTestRepository(t, backend)
				seedRunnerAssignmentTenants(t, repository, 1, 2)
				ctx := context.Background()
				if err := repository.ReplaceRunnerAssignments(ctx, 1, []string{"http://runner-2:8081"}); err != nil {
					t.Fatal(err)
				}
				service := newRunnerAssignmentService(repository, testDefaultRunnerEndpoint)
				err := service.ReplaceRunnerAssignments(ctx, nil, 1, []string{"HTTP://Runner-1:8081/"})
				if !errors.Is(err, ErrRunnerEndpointAssigned) || !strings.Contains(err.Error(), "default runner endpoint") {
					t.Fatalf("save default error = %v, want ErrRunnerEndpointAssigned naming default runner endpoint", err)
				}
				if got := assignedEndpoints(t, repository, 1); len(got) != 1 || got[0] != "http://runner-2:8081" {
					t.Fatalf("tenant 1 assignments after rejected save = %#v", got)
				}
				if logs := repository.listAuditLogsByAction(ctx, "runner_assignments.updated"); len(logs) != 0 {
					t.Fatalf("rejected save wrote audit log: %#v", logs)
				}
			})
			t.Run("clear another tenant while default is assigned", func(t *testing.T) {
				repository := openRunnerAssignmentTestRepository(t, backend)
				seedRunnerAssignmentTenants(t, repository, 1, 2)
				ctx := context.Background()
				if err := repository.ReplaceRunnerAssignments(ctx, 1, []string{"HTTP://Runner-1:8081/"}); err != nil {
					t.Fatal(err)
				}
				if err := repository.ReplaceRunnerAssignments(ctx, 2, []string{"http://runner-2:8081"}); err != nil {
					t.Fatal(err)
				}
				service := newRunnerAssignmentService(repository, testDefaultRunnerEndpoint)
				err := service.ReplaceRunnerAssignments(ctx, nil, 2, nil)
				if !errors.Is(err, ErrRunnerEndpointAssigned) || !strings.Contains(err.Error(), "default runner endpoint") {
					t.Fatalf("clear assignment error = %v, want ErrRunnerEndpointAssigned naming default runner endpoint", err)
				}
				if got := assignedEndpoints(t, repository, 2); len(got) != 1 || got[0] != "http://runner-2:8081" {
					t.Fatalf("tenant 2 assignments after rejected clear = %#v", got)
				}
				if logs := repository.listAuditLogsByAction(ctx, "runner_assignments.updated"); len(logs) != 0 {
					t.Fatalf("rejected clear wrote audit log: %#v", logs)
				}
			})
			t.Run("create tenant while default is assigned", func(t *testing.T) {
				repository := openRunnerAssignmentTestRepository(t, backend)
				seedRunnerAssignmentTenants(t, repository, 1)
				ctx := context.Background()
				if err := repository.ReplaceRunnerAssignments(ctx, 1, []string{"HTTP://Runner-1:8081/"}); err != nil {
					t.Fatal(err)
				}
				service := newRunnerAssignmentService(repository, testDefaultRunnerEndpoint)
				tenant, err := service.CreateTenant(ctx, &testActor, TenantInput{Slug: "beta", DisplayName: "Beta"})
				if !errors.Is(err, ErrRunnerEndpointAssigned) || !strings.Contains(err.Error(), "default runner endpoint") {
					t.Fatalf("create tenant error = %v, want ErrRunnerEndpointAssigned naming default runner endpoint", err)
				}
				if tenant != nil {
					t.Fatalf("conflicting create returned tenant: %+v", tenant)
				}
				existing, err := repository.GetTenantBySlug(ctx, "beta")
				if err != nil || existing != nil {
					t.Fatalf("conflicting tenant persisted: tenant=%+v err=%v", existing, err)
				}
				if logs := repository.listAuditLogsByAction(ctx, "tenant.created"); len(logs) != 0 {
					t.Fatalf("rejected create wrote tenant audit log: %#v", logs)
				}
			})
			t.Run("allow after default endpoint is removed", func(t *testing.T) {
				repository := openRunnerAssignmentTestRepository(t, backend)
				seedRunnerAssignmentTenants(t, repository, 1, 2)
				ctx := context.Background()
				if err := repository.ReplaceRunnerAssignments(ctx, 1, []string{testDefaultRunnerEndpoint}); err != nil {
					t.Fatal(err)
				}
				if err := repository.ReplaceRunnerAssignments(ctx, 2, []string{"http://runner-2:8081"}); err != nil {
					t.Fatal(err)
				}
				service := newRunnerAssignmentService(repository, testDefaultRunnerEndpoint)
				if err := service.ReplaceRunnerAssignments(ctx, nil, 1, nil); err != nil {
					t.Fatalf("remove default assignment: %v", err)
				}
				if err := service.ReplaceRunnerAssignments(ctx, nil, 2, nil); err != nil {
					t.Fatalf("clear other tenant after release: %v", err)
				}
				tenant, err := service.CreateTenant(ctx, &testActor, TenantInput{Slug: "gamma", DisplayName: "Gamma"})
				if err != nil || tenant == nil {
					t.Fatalf("create tenant after release: tenant=%+v err=%v", tenant, err)
				}
			})
			t.Run("single tenant default plus extra endpoint allowed", func(t *testing.T) {
				repository := openRunnerAssignmentTestRepository(t, backend)
				seedRunnerAssignmentTenants(t, repository, 1)
				ctx := context.Background()
				service := newRunnerAssignmentService(repository, testDefaultRunnerEndpoint)
				if err := service.ReplaceRunnerAssignments(ctx, nil, 1, []string{"http://runner-2:8081", "HTTP://Runner-1:8081/"}); err != nil {
					t.Fatalf("single tenant default pool save: %v", err)
				}
				got := assignedEndpoints(t, repository, 1)
				if len(got) != 2 || got[0] != "http://runner-1:8081" || got[1] != "http://runner-2:8081" {
					t.Fatalf("single tenant stored endpoints = %#v", got)
				}
			})
			t.Run("unconfigured default skips guard", func(t *testing.T) {
				repository := openRunnerAssignmentTestRepository(t, backend)
				seedRunnerAssignmentTenants(t, repository, 1)
				ctx := context.Background()
				service := newRunnerAssignmentService(repository, "")
				if err := service.ReplaceRunnerAssignments(ctx, nil, 1, []string{testDefaultRunnerEndpoint}); err != nil {
					t.Fatalf("save default without configured default endpoint: %v", err)
				}
				if _, err := service.CreateTenant(ctx, &testActor, TenantInput{Slug: "beta", DisplayName: "Beta"}); err != nil {
					t.Fatalf("create second tenant without configured default endpoint: %v", err)
				}
			})
		})
	}
}
