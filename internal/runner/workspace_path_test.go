package runner_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"sdlc-coordinator/internal/runner"
)

func TestServiceCreateRejectsWorkspacePathsOutsideRunsRoot(t *testing.T) {
	dataRoot := t.TempDir()
	workspaceRoot := filepath.Join(t.TempDir(), "workspaces")
	runsRoot := filepath.Join(workspaceRoot, "runs")
	validRun := filepath.Join(runsRoot, "run-valid")
	nested := filepath.Join(validRun, "sub")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(runsRoot, "run-file")
	if err := os.WriteFile(filePath, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideRoot := filepath.Join(t.TempDir(), "outside")
	if err := os.Mkdir(outsideRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	parentTraversal := filepath.Join(workspaceRoot, "..", "runner-data")
	if err := os.MkdirAll(parentTraversal, 0o700); err != nil {
		t.Fatal(err)
	}

	provider := &recordingProvider{}
	service, err := runner.NewService(dataRoot, map[string]runner.Provider{"fake": provider}, runner.WithWorkspaceRoot(workspaceRoot))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}

	cases := []struct {
		name string
		path string
	}{
		{name: "outside root", path: outsideRoot},
		{name: "data root", path: filepath.Join(dataRoot, "executions")},
		{name: "parent traversal", path: parentTraversal},
		{name: "root itself", path: workspaceRoot},
		{name: "runs root only", path: runsRoot},
		{name: "nested below one segment", path: nested},
		{name: "plain file", path: filePath},
		{name: "missing directory", path: filepath.Join(runsRoot, "run-missing")},
		{name: "unclean path", path: validRun + string(os.PathSeparator) + ".." + string(os.PathSeparator) + "run-valid"},
		{name: "dot dot segment", path: filepath.Join(workspaceRoot, "runs", "run-valid", "..")},
	}
	for index, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			request := sampleRequest()
			request.ExecutionID = fmt.Sprintf("run-reject-%d", index)
			request.TaskID = fmt.Sprintf("task-reject-%d", index)
			request.WorkspacePath = test.path
			if _, err := service.Create(context.Background(), request); err == nil {
				t.Fatalf("Create accepted workspace path %q", test.path)
			}
			if calls := provider.calls.Load(); calls != 0 {
				t.Fatalf("provider was called %d times for rejected workspace", calls)
			}
			if _, err := service.Get(request.ExecutionID); !errors.Is(err, runner.ErrNotFound) {
				t.Fatalf("rejected execution is observable: %v", err)
			}
			if _, err := os.Stat(filepath.Join(dataRoot, "executions", request.ExecutionID)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("rejected execution directory exists: %v", err)
			}
		})
	}
}

func TestServiceCreateRejectsSymlinkedRunsDirectory(t *testing.T) {
	dataRoot := t.TempDir()
	workspaceRoot := filepath.Join(t.TempDir(), "workspaces")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	runRoot := filepath.Join(outside, "run-target")
	if err := os.MkdirAll(runRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(workspaceRoot, "runs")); err != nil {
		t.Skipf("create symlink: %v", err)
	}

	provider := &recordingProvider{}
	service, err := runner.NewService(dataRoot, map[string]runner.Provider{"fake": provider}, runner.WithWorkspaceRoot(workspaceRoot))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	request := sampleRequest()
	request.ExecutionID = "run-reject-runs-symlink"
	request.TaskID = "task-reject-runs-symlink"
	request.WorkspacePath = filepath.Join(workspaceRoot, "runs", "run-target")
	if _, err := service.Create(context.Background(), request); err == nil {
		t.Fatalf("Create accepted workspace path %q through a symlinked runs directory", request.WorkspacePath)
	}
	if calls := provider.calls.Load(); calls != 0 {
		t.Fatalf("provider was called %d times for a symlinked runs directory", calls)
	}
	if _, err := os.Stat(filepath.Join(dataRoot, "executions", request.ExecutionID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rejected execution directory exists: %v", err)
	}
}

func TestServiceCreateRejectsSymlinkedWorkspacePath(t *testing.T) {
	dataRoot := t.TempDir()
	workspaceRoot := filepath.Join(t.TempDir(), "workspaces")
	runsRoot := filepath.Join(workspaceRoot, "runs")
	if err := os.MkdirAll(runsRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	link := filepath.Join(runsRoot, "run-link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("create symlink: %v", err)
	}

	provider := &recordingProvider{}
	service, err := runner.NewService(dataRoot, map[string]runner.Provider{"fake": provider}, runner.WithWorkspaceRoot(workspaceRoot))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	request := sampleRequest()
	request.ExecutionID = "run-reject-symlink"
	request.TaskID = "task-reject-symlink"
	request.WorkspacePath = link
	if _, err := service.Create(context.Background(), request); err == nil {
		t.Fatalf("Create accepted symlinked workspace path %q", link)
	}
	if calls := provider.calls.Load(); calls != 0 {
		t.Fatalf("provider was called %d times for symlinked workspace", calls)
	}
}

func TestServiceCreateAcceptsRealWorkspaceUnderRunsRootAndKeepsRequestHash(t *testing.T) {
	dataRoot := t.TempDir()
	workspaceRoot := filepath.Join(t.TempDir(), "workspaces")
	runRoot := filepath.Join(workspaceRoot, "runs", "run-accepted")
	if err := os.MkdirAll(runRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	provider := &recordingProvider{}
	service, err := runner.NewService(dataRoot, map[string]runner.Provider{"fake": provider}, runner.WithWorkspaceRoot(workspaceRoot))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	request := sampleRequest()
	request.ExecutionID = "run-accepted"
	request.TaskID = "task-accepted"
	request.WorkspacePath = runRoot
	expectedHash, err := runner.RequestHash(request)
	if err != nil {
		t.Fatal(err)
	}
	created, err := service.Create(context.Background(), request)
	if err != nil {
		t.Fatalf("Create rejected a valid workspace: %v", err)
	}
	if created.RequestHash != expectedHash {
		t.Fatalf("workspace validation changed request hash: %s != %s", created.RequestHash, expectedHash)
	}
	waitForStatus(t, service, request.ExecutionID, runner.StatusSucceeded)
	if calls := provider.calls.Load(); calls != 1 {
		t.Fatalf("provider calls = %d, want 1", calls)
	}
}

func TestHTTPCreateRejectsWorkspacePathOutsideRunsRoot(t *testing.T) {
	dataRoot := t.TempDir()
	workspaceRoot := filepath.Join(t.TempDir(), "workspaces")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, "runs"), 0o700); err != nil {
		t.Fatal(err)
	}
	service, err := runner.NewService(dataRoot, map[string]runner.Provider{"fake": &recordingProvider{}}, runner.WithWorkspaceRoot(workspaceRoot))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(runner.NewHTTPHandler(service, runner.WithInternalToken("deployment")))
	defer server.Close()

	request := sampleRequest()
	request.ExecutionID = "run-http-reject"
	request.TaskID = "task-http-reject"
	request.WorkspacePath = t.TempDir()
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	httpRequest := authorizedRunnerRequest(t, http.MethodPost, server.URL+"/api/v1/executions", raw)
	httpRequest.Header.Set("Content-Type", "application/json")
	response, err := server.Client().Do(httpRequest)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("Create with out-of-root workspace returned %d, want 422", response.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(dataRoot, "executions", request.ExecutionID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rejected execution directory exists: %v", err)
	}
}

type recordingProvider struct {
	calls atomic.Int32
}

func (p *recordingProvider) Execute(context.Context, runner.ProviderRequest, runner.EmitFunc) (json.RawMessage, error) {
	p.calls.Add(1)
	return json.RawMessage(`{"ok":true}`), nil
}
