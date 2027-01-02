package agentrunner

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRoutedRemoteWorkspaceDeletesExecutionOnRunEndpoint(t *testing.T) {
	defaultCalls := 0
	singleRunner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defaultCalls++
		w.WriteHeader(http.StatusNoContent)
	}))
	defer singleRunner.Close()
	routedCalls := 0
	routedRunner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		routedCalls++
		if r.Method != http.MethodDelete || r.URL.Path != "/api/v1/executions/execution-1" {
			t.Errorf("unexpected delete request: %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer routedRunner.Close()

	workspace := NewRoutedRemoteWorkspace(singleRunner.URL, "", 1, nil, func(_ context.Context, runID string) (string, error) {
		if runID != "run-1" {
			t.Errorf("unexpected run ID: %s", runID)
		}
		return routedRunner.URL, nil
	})
	if err := workspace.DeleteForRun(context.Background(), "run-1", "execution-1"); err != nil {
		t.Fatalf("delete execution: %v", err)
	}
	if routedCalls != 1 || defaultCalls != 0 {
		t.Fatalf("delete calls: routed=%d default=%d", routedCalls, defaultCalls)
	}
}

func TestRoutedRemoteWorkspaceWithoutBaseRequiresEndpoint(t *testing.T) {
	workspace := NewRoutedRemoteWorkspace("", "token", 1, nil, func(context.Context, string) (string, error) {
		return "", nil
	})
	if err := workspace.Delete(context.Background(), "execution-1"); err == nil {
		t.Fatal("delete without base or run endpoint must fail explicitly")
	}
	if err := workspace.DeleteForRun(context.Background(), "run-1", "execution-1"); err == nil {
		t.Fatal("routed delete with empty endpoint must fail explicitly")
	}
	unrouted := NewRoutedRemoteWorkspace("", "token", 1, nil, nil)
	if err := unrouted.DeleteForRun(context.Background(), "run-1", "execution-1"); err == nil {
		t.Fatal("unrouted delete without base must fail explicitly")
	}
}
