package runnerpool

import (
	"errors"
	"strings"
	"testing"
)

// 启动校验（头条）：三类形态任一命中即拒绝启动（fail-fast）；
// 空表=合法放行，三类校验仅对已存在的行生效。
func TestValidateAssignments(t *testing.T) {
	t.Run("empty assignment table is legal", func(t *testing.T) {
		if err := ValidateAssignments(nil, map[uint]bool{}); err != nil {
			t.Fatalf("empty table must pass (A2): %v", err)
		}
	})

	t.Run("valid single-tenant multi-endpoint pool passes", func(t *testing.T) {
		assignments := []AssignmentShape{
			{TenantID: 7, EndpointURL: "http://runner-a:8081"},
			{TenantID: 7, EndpointURL: "https://runner-b:8081"},
		}
		if err := ValidateAssignments(assignments, map[uint]bool{7: true}); err != nil {
			t.Fatalf("valid assignments must pass: %v", err)
		}
	})

	t.Run("endpoint shared across tenants is rejected", func(t *testing.T) {
		assignments := []AssignmentShape{
			{TenantID: 7, EndpointURL: "http://shared-runner:8081"},
			{TenantID: 8, EndpointURL: "http://shared-runner:8081"},
		}
		err := ValidateAssignments(assignments, map[uint]bool{7: true, 8: true})
		if err == nil || !strings.Contains(err.Error(), "multiple tenants") {
			t.Fatalf("cross-tenant endpoint must be rejected, got %v", err)
		}
	})

	t.Run("assignment to missing tenant is rejected", func(t *testing.T) {
		assignments := []AssignmentShape{{TenantID: 99, EndpointURL: "http://runner-a:8081"}}
		err := ValidateAssignments(assignments, map[uint]bool{7: true})
		if err == nil || !strings.Contains(err.Error(), "missing tenant") {
			t.Fatalf("orphan assignment must be rejected, got %v", err)
		}
	})

	t.Run("endpoint without scheme is rejected", func(t *testing.T) {
		assignments := []AssignmentShape{{TenantID: 7, EndpointURL: "runner-a:8081"}}
		err := ValidateAssignments(assignments, map[uint]bool{7: true})
		if err == nil || !strings.Contains(err.Error(), "http") {
			t.Fatalf("scheme-less endpoint must be rejected, got %v", err)
		}
	})

	t.Run("endpoint without host is rejected", func(t *testing.T) {
		assignments := []AssignmentShape{{TenantID: 7, EndpointURL: "http://"}}
		err := ValidateAssignments(assignments, map[uint]bool{7: true})
		if err == nil || !strings.Contains(err.Error(), "host") {
			t.Fatalf("host-less endpoint must be rejected, got %v", err)
		}
	})
}

func TestNormalizeEndpointURL(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want string
	}{
		{name: "uppercase scheme host and trailing slash", raw: " HTTP://Runner-1:8081/ ", want: "http://runner-1:8081"},
		{name: "path trailing slashes trimmed", raw: "HTTPS://Runner.Example:8443/api///", want: "https://runner.example:8443/api"},
		{name: "plain endpoint unchanged", raw: "http://runner-1:8081", want: "http://runner-1:8081"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeEndpointURL(tc.raw)
			if err != nil {
				t.Fatalf("normalize %q: %v", tc.raw, err)
			}
			if got != tc.want {
				t.Fatalf("normalize %q = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
	for _, raw := range []string{"", "runner-1:8081", "ftp://runner-1:8081", "http://", "http:///path"} {
		if _, err := NormalizeEndpointURL(raw); !errors.Is(err, ErrInvalidEndpointURL) {
			t.Fatalf("normalize %q error = %v, want ErrInvalidEndpointURL", raw, err)
		}
	}
}

func TestValidateAssignmentsNormalizesDuplicates(t *testing.T) {
	assignments := []AssignmentShape{
		{TenantID: 7, EndpointURL: "HTTP://Shared-Runner:8081/"},
		{TenantID: 8, EndpointURL: "http://shared-runner:8081"},
	}
	err := ValidateAssignments(assignments, map[uint]bool{7: true, 8: true})
	if !errors.Is(err, ErrSharedEndpoint) {
		t.Fatalf("normalized duplicate endpoint error = %v, want ErrSharedEndpoint", err)
	}
}

func TestValidateAssignmentsWithDefault(t *testing.T) {
	const defaultEndpoint = "http://runner-1:8081"
	tenants := map[uint]bool{7: true, 8: true}
	t.Run("empty table with multiple tenants passes", func(t *testing.T) {
		if err := ValidateAssignmentsWithDefault(nil, tenants, defaultEndpoint); err != nil {
			t.Fatalf("empty table must pass: %v", err)
		}
	})
	t.Run("single tenant default plus extra endpoint passes", func(t *testing.T) {
		assignments := []AssignmentShape{
			{TenantID: 7, EndpointURL: defaultEndpoint},
			{TenantID: 7, EndpointURL: "http://runner-2:8081"},
		}
		if err := ValidateAssignmentsWithDefault(assignments, map[uint]bool{7: true}, defaultEndpoint); err != nil {
			t.Fatalf("single tenant default pool must pass: %v", err)
		}
	})
	t.Run("explicit duplicate across tenants rejected", func(t *testing.T) {
		assignments := []AssignmentShape{
			{TenantID: 7, EndpointURL: "HTTP://Runner-1:8081/"},
			{TenantID: 8, EndpointURL: defaultEndpoint},
		}
		if err := ValidateAssignmentsWithDefault(assignments, tenants, defaultEndpoint); !errors.Is(err, ErrSharedEndpoint) {
			t.Fatalf("explicit duplicate error = %v, want ErrSharedEndpoint", err)
		}
	})
	t.Run("default owned by one tenant with another empty tenant rejected", func(t *testing.T) {
		assignments := []AssignmentShape{{TenantID: 7, EndpointURL: "HTTP://Runner-1:8081/"}}
		err := ValidateAssignmentsWithDefault(assignments, tenants, defaultEndpoint)
		if !errors.Is(err, ErrSharedEndpoint) || !strings.Contains(err.Error(), "default runner endpoint") {
			t.Fatalf("default collision error = %v, want ErrSharedEndpoint naming default runner endpoint", err)
		}
	})
	t.Run("default owned and other tenant assigned passes", func(t *testing.T) {
		assignments := []AssignmentShape{
			{TenantID: 7, EndpointURL: defaultEndpoint},
			{TenantID: 8, EndpointURL: "http://runner-2:8081"},
		}
		if err := ValidateAssignmentsWithDefault(assignments, tenants, defaultEndpoint); err != nil {
			t.Fatalf("all tenants explicitly assigned must pass: %v", err)
		}
	})
	t.Run("empty default skips default collision check", func(t *testing.T) {
		assignments := []AssignmentShape{{TenantID: 7, EndpointURL: defaultEndpoint}}
		if err := ValidateAssignmentsWithDefault(assignments, tenants, ""); err != nil {
			t.Fatalf("unconfigured default endpoint must skip check: %v", err)
		}
	})
	t.Run("normalized default collision rejected", func(t *testing.T) {
		assignments := []AssignmentShape{{TenantID: 7, EndpointURL: defaultEndpoint}}
		if err := ValidateAssignmentsWithDefault(assignments, tenants, "HTTP://Runner-1:8081/"); !errors.Is(err, ErrSharedEndpoint) {
			t.Fatalf("normalized default collision error = %v, want ErrSharedEndpoint", err)
		}
	})
}
