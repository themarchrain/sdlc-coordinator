package agentrunner

import (
	"testing"
	"time"
)

func TestClientDerivesCapacityTimeoutsWithoutChangingOperationTimeout(t *testing.T) {
	client := NewClient("http://agent-runner:8090", nil)
	if client.http.Timeout != defaultHTTPTimeout || defaultHTTPTimeout != 30*time.Second {
		t.Fatalf("execution client timeout = %v, want 30s", client.http.Timeout)
	}
	if client.capacityCheckHTTP.Timeout != 3*time.Second {
		t.Fatalf("capacity check timeout = %v, want 3s", client.capacityCheckHTTP.Timeout)
	}
	if client.capacityReleaseHTTP.Timeout != 5*time.Second {
		t.Fatalf("capacity release timeout = %v, want 5s", client.capacityReleaseHTTP.Timeout)
	}

	workspace := NewWorkspaceClient("http://agent-runner:8090", "token", nil)
	if workspace.http.Timeout != workspaceOperationTimeout || workspaceOperationTimeout != 3*time.Minute {
		t.Fatalf("workspace client timeout = %v, want 3m", workspace.http.Timeout)
	}
	if workspace.capacityCheckHTTP.Timeout != 3*time.Second || workspace.capacityReleaseHTTP.Timeout != 5*time.Second {
		t.Fatalf("workspace client capacity timeouts = %v / %v", workspace.capacityCheckHTTP.Timeout, workspace.capacityReleaseHTTP.Timeout)
	}
}
