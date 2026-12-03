package runner

import "testing"

func TestNewServiceRequiresWorkspaceRootUnderCLIIdentityIsolation(t *testing.T) {
	t.Setenv(cliIsolationEnv, "/usr/local/bin/agent-runner-cli-launcher")
	if _, err := NewService(t.TempDir(), nil); err == nil {
		t.Fatal("NewService accepted an empty workspace root while CLI identity isolation is enabled")
	}
}

func TestNewServiceAllowsEmptyWorkspaceRootWithoutCLIIdentityIsolation(t *testing.T) {
	t.Setenv(cliIsolationEnv, "")
	if _, err := NewService(t.TempDir(), nil); err != nil {
		t.Fatalf("NewService without CLI identity isolation: %v", err)
	}
}
