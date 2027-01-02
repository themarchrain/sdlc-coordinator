package controlplane

import (
	"context"
	"errors"
	"testing"

	runnerendpoint "sdlc-coordinator/internal/runnerpool/endpoint"
)

func TestReplaceRunnerAssignmentsRejectsNormalizedCrossTenantDuplicate(t *testing.T) {
	for _, backend := range []string{"sqlite", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			for _, tc := range []struct {
				name            string
				defaultEndpoint string
			}{
				{name: "without default endpoint"},
				{name: "with different default endpoint", defaultEndpoint: "http://runner-default:8081"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					repository := openRunnerAssignmentTestRepository(t, backend)
					seedRunnerAssignmentTenants(t, repository, 1, 2)
					ctx := context.Background()
					if err := repository.ReplaceRunnerAssignments(ctx, 1, []string{"http://Runner-1:8081/"}); err != nil {
						t.Fatalf("seed tenant 1 assignment: %v", err)
					}
					if err := repository.ReplaceRunnerAssignments(ctx, 2, []string{"http://runner-2:8081"}); err != nil {
						t.Fatalf("seed tenant 2 assignment: %v", err)
					}
					service := newRunnerAssignmentService(repository, tc.defaultEndpoint)
					err := service.ReplaceRunnerAssignments(ctx, nil, 2, []string{"http://runner-1:8081"})
					if !errors.Is(err, ErrRunnerEndpointAssigned) {
						t.Fatalf("normalized cross-tenant duplicate error = %v, want ErrRunnerEndpointAssigned", err)
					}
					if got := assignedEndpoints(t, repository, 2); len(got) != 1 || got[0] != "http://runner-2:8081" {
						t.Fatalf("tenant 2 assignments after rejected save = %#v", got)
					}
					if logs := repository.listAuditLogsByAction(ctx, "runner_assignments.updated"); len(logs) != 0 {
						t.Fatalf("rejected save wrote audit log: %#v", logs)
					}
				})
			}
		})
	}
}

func TestReplaceRunnerAssignmentsAllowsRenormalizingOwnEndpoint(t *testing.T) {
	for _, backend := range []string{"sqlite", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			repository := openRunnerAssignmentTestRepository(t, backend)
			seedRunnerAssignmentTenants(t, repository, 1)
			ctx := context.Background()
			if err := repository.ReplaceRunnerAssignments(ctx, 1, []string{"http://Runner-1:8081/"}); err != nil {
				t.Fatalf("seed tenant 1 assignment: %v", err)
			}
			service := newRunnerAssignmentService(repository, "")
			if err := service.ReplaceRunnerAssignments(ctx, nil, 1, []string{"http://runner-1:8081"}); err != nil {
				t.Fatalf("self renormalization save: %v", err)
			}
			if got := assignedEndpoints(t, repository, 1); len(got) != 1 || got[0] != "http://runner-1:8081" {
				t.Fatalf("tenant 1 assignments after self renormalization = %#v", got)
			}
		})
	}
}

func TestReplaceRunnerAssignmentsFailsClosedOnInvalidOtherTenantEndpoint(t *testing.T) {
	for _, backend := range []string{"sqlite", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			repository := openRunnerAssignmentTestRepository(t, backend)
			seedRunnerAssignmentTenants(t, repository, 1, 2)
			ctx := context.Background()
			if err := repository.ReplaceRunnerAssignments(ctx, 1, []string{"not-a-url"}); err != nil {
				t.Fatalf("seed invalid tenant 1 assignment: %v", err)
			}
			if err := repository.ReplaceRunnerAssignments(ctx, 2, []string{"http://runner-2:8081"}); err != nil {
				t.Fatalf("seed tenant 2 assignment: %v", err)
			}
			service := newRunnerAssignmentService(repository, "")
			err := service.ReplaceRunnerAssignments(ctx, nil, 2, []string{"http://runner-3:8081"})
			if err == nil {
				t.Fatal("save succeeded despite invalid other-tenant assignment")
			}
			if !errors.Is(err, runnerendpoint.ErrInvalidEndpointURL) {
				t.Fatalf("invalid other-tenant assignment error = %v, want ErrInvalidEndpointURL", err)
			}
			if got := assignedEndpoints(t, repository, 2); len(got) != 1 || got[0] != "http://runner-2:8081" {
				t.Fatalf("tenant 2 assignments after rejected save = %#v", got)
			}
			if logs := repository.listAuditLogsByAction(ctx, "runner_assignments.updated"); len(logs) != 0 {
				t.Fatalf("rejected save wrote audit log: %#v", logs)
			}
		})
	}
}
