package runnerpool

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateAssignments(t *testing.T) {
	t.Run("empty assignment table is legal", func(t *testing.T) {
		if err := ValidateAssignments(nil, map[uint]bool{}); err != nil {
			t.Fatalf("empty table must pass: %v", err)
		}
	})

	t.Run("unassigned runner instance passes", func(t *testing.T) {
		assignments := []AssignmentShape{{TenantID: 0, EndpointURL: "http://runner-a:8081"}}
		if err := ValidateAssignments(assignments, map[uint]bool{7: true}); err != nil {
			t.Fatalf("unassigned runner instance must pass: %v", err)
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
		{name: "http default port stripped", raw: "HTTP://Runner-1:80/", want: "http://runner-1"},
		{name: "https default port stripped", raw: "HTTPS://Runner-1:443/", want: "https://runner-1"},
		{name: "http non-default port kept", raw: "http://runner-1:8081/", want: "http://runner-1:8081"},
		{name: "https ipv6 default port stripped", raw: "https://[::1]:443/", want: "https://[::1]"},
		{name: "http ipv6 non-default port kept", raw: "http://[::1]:8081/", want: "http://[::1]:8081"},
		{name: "http leading zero default port stripped", raw: "HTTP://Runner-1:080/", want: "http://runner-1"},
		{name: "http zero padded default port stripped", raw: "http://runner-1:00080", want: "http://runner-1"},
		{name: "https leading zero default port stripped", raw: "https://runner-1:0443/", want: "https://runner-1"},
		{name: "http leading zero non-default port canonicalized", raw: "http://runner-1:08081/", want: "http://runner-1:8081"},
		{name: "expanded ipv6 literal canonicalized", raw: "http://[0:0:0:0:0:0:0:1]:8081/", want: "http://[::1]:8081"},
		{name: "ipv4 mapped ipv6 literal canonicalized", raw: "http://[::ffff:127.0.0.1]:8081/", want: "http://127.0.0.1:8081"},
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
	for _, raw := range []string{
		"", "runner-1:8081", "ftp://runner-1:8081", "http://", "http:///path",
		"http://runner-1:0", "http://runner-1:99999",
		"http://ops@runner-1:8081", "http://ops:secret@runner-1:8081",
		"http://runner-1:8081?debug=1", "http://runner-1:8081?", "http://runner-1:8081#fragment",
		"http:runner-1", "http://runner-1.:8081", "https://runner-1.:443",
	} {
		if _, err := NormalizeEndpointURL(raw); !errors.Is(err, ErrInvalidEndpointURL) {
			t.Fatalf("normalize %q error = %v, want ErrInvalidEndpointURL", raw, err)
		}
	}
}

func TestValidateAssignmentsNormalizesDuplicates(t *testing.T) {
	for _, tc := range []struct {
		name   string
		first  string
		second string
	}{
		{name: "case and trailing slash", first: "HTTP://Shared-Runner:8081/", second: "http://shared-runner:8081"},
		{name: "http default port", first: "http://runner-1", second: "http://runner-1:80"},
		{name: "https default port", first: "https://runner-1", second: "https://runner-1:443"},
		{name: "http leading zero default port", first: "http://runner-1", second: "http://runner-1:080"},
		{name: "expanded ipv6 literal", first: "http://[::1]:8081", second: "http://[0:0:0:0:0:0:0:1]:8081"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assignments := []AssignmentShape{
				{TenantID: 7, EndpointURL: tc.first},
				{TenantID: 8, EndpointURL: tc.second},
			}
			err := ValidateAssignments(assignments, map[uint]bool{7: true, 8: true})
			if !errors.Is(err, ErrSharedEndpoint) {
				t.Fatalf("normalized duplicate endpoint error = %v, want ErrSharedEndpoint", err)
			}
		})
	}
}
