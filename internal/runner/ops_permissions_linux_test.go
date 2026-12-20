//go:build linux

package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const testCLILauncherPath = "/usr/local/bin/agent-runner-cli-launcher"

func TestWorkspaceDeliveryRequiresLauncherAccessBeforeGit(t *testing.T) {
	for _, kind := range []string{"commit", "push"} {
		t.Run(kind, func(t *testing.T) {
			t.Setenv(cliIsolationEnv, "")
			origin, baseline := createSeedOrigin(t)
			ops, dataRoot := newWorkspaceOpsForTest(t, 0)
			if _, err := ops.PrepareWorkspace(context.Background(), developerPrepareRequest(origin, "run-access", "prepare-access")); err != nil {
				t.Fatal(err)
			}
			repo := filepath.Join(dataRoot, "workspaces", "runs", "run-access", "repo")
			if err := os.WriteFile(filepath.Join(repo, "change.txt"), []byte("change"), 0o600); err != nil {
				t.Fatal(err)
			}
			commit := developerCommitRequest(origin, "run-access", "commit-access", "fix: access fixture", baseline)
			var commitSHA string
			if kind == "push" {
				result, err := ops.CommitWorkspace(context.Background(), commit)
				if err != nil {
					t.Fatal(err)
				}
				commitSHA = result.CommitSHA
			}
			launcher := filepath.Join(t.TempDir(), "launcher")
			if err := os.WriteFile(launcher, []byte("#!/bin/sh\nprintf delivery-access-blocked >&2\nexit 23\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv(cliIsolationEnv, launcher)
			var err error
			if kind == "commit" {
				_, err = ops.CommitWorkspace(context.Background(), commit)
			} else {
				_, err = ops.PushWorkspace(context.Background(), developerPushRequest(origin, "run-access", "push-access", commitSHA, baseline))
			}
			if err == nil || !strings.Contains(err.Error(), "delivery-access-blocked") {
				t.Fatalf("%s must stop before Git when workspace access fails: %v", kind, err)
			}
			if kind == "commit" && strings.TrimSpace(runGitIn(t, repo, "rev-parse", "HEAD")) != baseline {
				t.Fatal("commit ran despite the access failure")
			}
		})
	}
}

func TestNewServiceTightensExistingExecutionsDirectory(t *testing.T) {
	dataRoot := t.TempDir()
	executionsRoot := filepath.Join(dataRoot, "executions")
	if err := os.Mkdir(executionsRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(executionsRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := NewService(dataRoot, nil); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(executionsRoot)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o700 {
		t.Fatalf("executions directory mode = %04o, want 0700", got)
	}
}

func TestNewServiceTightensExistingExecutionData(t *testing.T) {
	dataRoot := t.TempDir()
	executionRoot := filepath.Join(dataRoot, "executions", "run-legacy")
	quarantineRoot := filepath.Join(dataRoot, "executions", "quarantine")
	cancellationsRoot := filepath.Join(dataRoot, "cancellations")
	for _, path := range []string{executionRoot, quarantineRoot, cancellationsRoot} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	createdAt := time.Now().Add(-time.Minute).UTC()
	structured := json.RawMessage(`{"ok":true}`)
	files := map[string]any{
		filepath.Join(executionRoot, "execution.json"): Execution{
			ExecutionID: "run-legacy", TaskID: "task-legacy", Role: "ReviewerWorker", Provider: "fake",
			Status: StatusFailed, RequestHash: strings.Repeat("a", 64), CreatedAt: createdAt,
		},
		filepath.Join(executionRoot, "structured-result.json"): Result{
			ExecutionID: "run-legacy", ResultHash: hashStructuredOutput(structured),
			StructuredOutput: structured, CompletedAt: createdAt,
		},
		filepath.Join(cancellationsRoot, "run-legacy.json"): cancellationRecord{
			CancellationRequest: CancellationRequest{StopID: "stop-legacy", TaskID: "task-legacy"},
			ExecutionID:         "run-legacy", RequestedAt: createdAt,
		},
	}
	for path, value := range files {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	eventsPath := filepath.Join(executionRoot, "events.jsonl")
	events := `{"execution_id":"run-legacy","seq":1,"type":"failed","at":"` + createdAt.Format(time.RFC3339Nano) + `"}` + "\n"
	if err := os.WriteFile(eventsPath, []byte(events), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(eventsPath, 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := NewService(dataRoot, nil); err != nil {
		t.Fatalf("new service: %v", err)
	}

	for _, directory := range []string{filepath.Join(dataRoot, "executions"), executionRoot, quarantineRoot, cancellationsRoot} {
		info, err := os.Stat(directory)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o700 {
			t.Fatalf("%s mode = %04o, want 0700", directory, got)
		}
	}
	files[eventsPath] = nil
	for path := range files {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Fatalf("%s mode = %04o, want 0600", path, got)
		}
	}
}

func TestNewServiceToleratesForeignOwnedExecutionDirectory(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("changing directory ownership requires root")
	}
	dataRoot := t.TempDir()
	executionsRoot := filepath.Join(dataRoot, "executions")
	executionRoot := filepath.Join(executionsRoot, "run-foreign")
	if err := os.MkdirAll(executionRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	execution := Execution{
		ExecutionID: "run-foreign", TaskID: "task-foreign", Role: "ReviewerWorker", Provider: "fake",
		Status: StatusFailed, RequestHash: strings.Repeat("b", 64), CreatedAt: time.Now().Add(-time.Minute).UTC(),
	}
	raw, err := json.Marshal(execution)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(executionRoot, "execution.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(executionRoot, 10002, 10002); err != nil {
		t.Fatal(err)
	}

	service, err := NewService(dataRoot, nil)
	if err != nil {
		t.Fatalf("a foreign-owned per-execution directory must not block startup: %v", err)
	}
	if _, err := service.Get("run-foreign"); err != nil {
		t.Fatalf("valid execution was not loaded: %v", err)
	}
	info, err := os.Stat(executionsRoot)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o700 {
		t.Fatalf("executions directory mode = %04o, want 0700", got)
	}
}

func TestNewServiceCreatesExecutionArtifactsPrivate(t *testing.T) {
	dataRoot := t.TempDir()
	service, err := NewService(dataRoot, map[string]Provider{"fake": privateArtifactProvider{}})
	if err != nil {
		t.Fatal(err)
	}
	request := CreateExecutionRequest{
		ExecutionID: "run-private-artifacts", TaskID: "task-private-artifacts", Role: "ReviewerWorker",
		WorkspacePath: "/app/workspaces/runs/run-private-artifacts", PromptFile: "prompt.md", SchemaFile: "result-schema.json",
		Provider: ProviderConfig{Name: "fake", Revision: 1, APIKey: "secret"},
	}
	if _, err := service.Create(context.Background(), request); err != nil {
		t.Fatalf("create execution: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		execution, err := service.Get(request.ExecutionID)
		if err == nil && execution.Status == StatusSucceeded {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("execution %s did not succeed before cleanup", request.ExecutionID)
		}
		time.Sleep(10 * time.Millisecond)
	}
	executionRoot := filepath.Join(dataRoot, "executions", request.ExecutionID)
	dirInfo, err := os.Stat(executionRoot)
	if err != nil {
		t.Fatal(err)
	}
	if got := dirInfo.Mode().Perm(); got != 0o700 {
		t.Fatalf("execution directory mode = %04o, want 0700", got)
	}
	eventsPath := filepath.Join(executionRoot, "events.jsonl")
	info, err := os.Stat(eventsPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("events.jsonl mode = %04o, want 0600", got)
	}
}

type privateArtifactProvider struct{}

func (privateArtifactProvider) Execute(context.Context, ProviderRequest, EmitFunc) (json.RawMessage, error) {
	return json.RawMessage(`{"ok":true}`), nil
}

func TestNewWorkspaceOpsTightensRunnerOwnedOperationsDirectory(t *testing.T) {
	ops, _ := newWorkspaceOpsForTest(t, 0)
	info, err := os.Stat(ops.opsRoot)
	if err != nil {
		t.Fatal(err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Geteuid() || int(stat.Gid) != os.Getegid() {
		t.Fatalf("operations directory owner = %v, want Runner %d:%d", info.Sys(), os.Geteuid(), os.Getegid())
	}
	if got := info.Mode().Perm(); got != 0o700 {
		t.Fatalf("operations directory mode = %04o, want 0700", got)
	}
}

func TestNewWorkspaceOpsRejectsOperationsDirectoryOwnedByAgent(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("changing directory ownership requires root")
	}
	dataRoot := t.TempDir()
	opsRoot := filepath.Join(dataRoot, "operations")
	if err := os.Mkdir(opsRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(opsRoot, 10002, 10002); err != nil {
		t.Fatal(err)
	}
	if _, err := NewWorkspaceOps(WorkspaceOpsConfig{DataRoot: dataRoot}); err == nil {
		t.Fatal("NewWorkspaceOps accepted an operations directory owned by Agent")
	}
}

func TestWorkspaceOpsPublishesRunnerOwnedPrivateRunRoot(t *testing.T) {
	t.Setenv(cliIsolationEnv, testCLILauncherPath)
	origin, _ := createSeedOrigin(t)
	ops, dataRoot := newWorkspaceOpsForTest(t, 0)
	if _, err := ops.PrepareWorkspace(context.Background(), developerPrepareRequest(origin, "run-private", "op-private")); err != nil {
		t.Fatal(err)
	}
	runRoot := filepath.Join(dataRoot, "workspaces", "runs", "run-private")
	info, err := os.Stat(runRoot)
	if err != nil {
		t.Fatal(err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Geteuid() || int(stat.Gid) != os.Getegid() {
		t.Fatalf("run root owner = %v, want Runner %d:%d", info.Sys(), os.Geteuid(), os.Getegid())
	}
	if got := info.Mode().Perm(); got != 0o700 {
		t.Fatalf("run root mode = %04o, want 0700", got)
	}
}

func TestNewWorkspaceOpsHardensExistingIdleRunRootsOnly(t *testing.T) {
	t.Setenv(cliIsolationEnv, testCLILauncherPath)
	dataRoot := t.TempDir()
	workspaceRoot := filepath.Join(dataRoot, "workspaces")
	runRoot := filepath.Join(workspaceRoot, "runs", "legacy-run")
	if err := os.MkdirAll(runRoot, 0o777); err != nil {
		t.Fatal(err)
	}
	privateFile := filepath.Join(runRoot, "manifest.json")
	if err := os.WriteFile(privateFile, []byte("{}"), 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(privateFile, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(runRoot, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := NewWorkspaceOps(WorkspaceOpsConfig{DataRoot: dataRoot, WorkspaceRoot: workspaceRoot}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(runRoot)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o700 {
		t.Fatalf("legacy idle run root mode = %04o, want 0700", got)
	}
	fileInfo, err := os.Stat(privateFile)
	if err != nil {
		t.Fatal(err)
	}
	if got := fileInfo.Mode().Perm(); got != 0o666 {
		t.Fatalf("legacy run file mode changed to %04o, want unchanged 0666", got)
	}
}

func TestNewWorkspaceOpsRejectsUnsafeExistingRunRoots(t *testing.T) {
	t.Setenv(cliIsolationEnv, testCLILauncherPath)
	if os.Geteuid() != 0 {
		t.Skip("changing directory ownership requires root")
	}
	t.Run("symlink", func(t *testing.T) {
		dataRoot := t.TempDir()
		workspaceRoot := filepath.Join(dataRoot, "workspaces")
		runsRoot := filepath.Join(workspaceRoot, "runs")
		if err := os.MkdirAll(runsRoot, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(t.TempDir(), filepath.Join(runsRoot, "linked-run")); err != nil {
			t.Skipf("create symlink: %v", err)
		}
		if _, err := NewWorkspaceOps(WorkspaceOpsConfig{DataRoot: dataRoot, WorkspaceRoot: workspaceRoot}); err == nil {
			t.Fatal("NewWorkspaceOps accepted a symlinked run root")
		}
	})
	t.Run("foreign owner", func(t *testing.T) {
		dataRoot := t.TempDir()
		workspaceRoot := filepath.Join(dataRoot, "workspaces")
		runRoot := filepath.Join(workspaceRoot, "runs", "foreign-run")
		if err := os.MkdirAll(runRoot, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(runRoot, 10002, 10002); err != nil {
			t.Fatal(err)
		}
		if _, err := NewWorkspaceOps(WorkspaceOpsConfig{DataRoot: dataRoot, WorkspaceRoot: workspaceRoot}); err == nil {
			t.Fatal("NewWorkspaceOps accepted a run root not owned by Runner")
		}
	})
}

func TestNewWorkspaceOpsIgnoresQuarantineEntries(t *testing.T) {
	t.Setenv(cliIsolationEnv, testCLILauncherPath)
	dataRoot := t.TempDir()
	workspaceRoot := filepath.Join(dataRoot, "workspaces")
	quarantineRoot := filepath.Join(workspaceRoot, "quarantine")
	unsafeRun := filepath.Join(quarantineRoot, "unsafe-run")
	if err := os.MkdirAll(unsafeRun, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(quarantineRoot, "loose-file"), []byte("quarantined"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{quarantineRoot, unsafeRun} {
		if err := os.Chmod(path, 0o777); err != nil {
			t.Fatal(err)
		}
	}
	if os.Geteuid() == 0 {
		if err := os.Chown(unsafeRun, 10002, 10002); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := NewWorkspaceOps(WorkspaceOpsConfig{DataRoot: dataRoot, WorkspaceRoot: workspaceRoot}); err != nil {
		t.Fatalf("quarantined entries must not block startup: %v", err)
	}
	for path, want := range map[string]os.FileMode{quarantineRoot: 0o777, unsafeRun: 0o777} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Fatalf("%s mode = %04o, want unchanged %04o", path, got, want)
		}
	}
}

func TestNewWorkspaceOpsPreservesLegacySharedRunRoots(t *testing.T) {
	t.Setenv(cliIsolationEnv, "")
	dataRoot := t.TempDir()
	workspaceRoot := filepath.Join(dataRoot, "workspaces")
	runRoot := filepath.Join(workspaceRoot, "runs", "shared-run")
	if err := os.MkdirAll(runRoot, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(runRoot, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := NewWorkspaceOps(WorkspaceOpsConfig{DataRoot: dataRoot, WorkspaceRoot: workspaceRoot}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(runRoot)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o777 {
		t.Fatalf("legacy shared run root mode = %04o, want unchanged 0777", got)
	}
}
