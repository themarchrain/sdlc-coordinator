package runner_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"sdlc-coordinator/internal/runner"
)

func TestHTTPHandlerCreatesAndQueriesExecution(t *testing.T) {
	t.Parallel()

	provider := &successfulProvider{result: json.RawMessage(`{"task_id":"task-http","run_id":"run-http","verdict":"approved"}`)}
	service, err := runner.NewService(t.TempDir(), map[string]runner.Provider{"fake": provider})
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	server := httptest.NewServer(runner.NewHTTPHandler(service, runner.WithInternalToken("deployment")))
	defer server.Close()

	response, err := http.Get(server.URL + "/healthz")
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("health request: status=%v err=%v", statusCode(response), err)
	}
	_ = response.Body.Close()

	request := sampleRequest()
	request.ExecutionID = "run-http"
	request.TaskID = "task-http"
	raw, _ := json.Marshal(request)
	createRequest := authorizedRunnerRequest(t, http.MethodPost, server.URL+"/api/v1/executions", raw)
	createRequest.Header.Set("Content-Type", "application/json")
	response, err = http.DefaultClient.Do(createRequest)
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", response.StatusCode)
	}
	_ = response.Body.Close()
	waitForStatus(t, service, "run-http", runner.StatusSucceeded)

	for _, path := range []string{
		"/api/v1/executions/run-http",
		"/api/v1/executions/run-http/events?after_seq=0",
		"/api/v1/executions/run-http/result",
	} {
		response, err = http.DefaultClient.Do(authorizedRunnerRequest(t, http.MethodGet, server.URL+path, nil))
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		if response.StatusCode != http.StatusOK {
			t.Fatalf("GET %s returned %d", path, response.StatusCode)
		}
		_ = response.Body.Close()
	}

	missing, err := http.DefaultClient.Do(authorizedRunnerRequest(t, http.MethodGet, server.URL+"/api/v1/executions/missing", nil))
	if err != nil {
		t.Fatalf("missing execution request: %v", err)
	}
	if missing.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", missing.StatusCode)
	}
	_ = missing.Body.Close()
}

func TestHTTPHandlerDeletesSucceededExecution(t *testing.T) {
	t.Parallel()
	service, err := runner.NewService(t.TempDir(), map[string]runner.Provider{"fake": &successfulProvider{result: json.RawMessage(`{"ok":true}`)}})
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	server := httptest.NewServer(runner.NewHTTPHandler(service, runner.WithInternalToken("deployment")))
	defer server.Close()

	request := sampleRequest()
	request.ExecutionID = "run-http-delete"
	request.TaskID = "task-http-delete"
	raw, _ := json.Marshal(request)
	createRequest := authorizedRunnerRequest(t, http.MethodPost, server.URL+"/api/v1/executions", raw)
	createRequest.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(createRequest)
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", response.StatusCode)
	}
	_ = response.Body.Close()
	waitForStatus(t, service, "run-http-delete", runner.StatusSucceeded)

	deleteRequest, err := http.NewRequest(http.MethodDelete, server.URL+"/api/v1/executions/run-http-delete", nil)
	if err != nil {
		t.Fatal(err)
	}
	deleteRequest.Header.Set("Authorization", "Bearer deployment")
	response, err = http.DefaultClient.Do(deleteRequest)
	if err != nil || response.StatusCode != http.StatusNoContent {
		t.Fatalf("delete succeeded execution: status=%v err=%v", statusCode(response), err)
	}
	_ = response.Body.Close()
	response, err = http.DefaultClient.Do(deleteRequest)
	if err != nil || response.StatusCode != http.StatusNoContent {
		t.Fatalf("repeat delete: status=%v err=%v", statusCode(response), err)
	}
	_ = response.Body.Close()
}

func TestHTTPArtifactDeletionRequiresInternalToken(t *testing.T) {
	service, err := runner.NewService(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(runner.NewHTTPHandler(service, runner.WithInternalToken("deployment")))
	defer server.Close()
	for _, token := range []string{"", "wrong", "deployment"} {
		request, _ := http.NewRequest(http.MethodDelete, server.URL+"/api/v1/executions/absent", nil)
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		response, err := server.Client().Do(request)
		if err != nil {
			t.Fatal(err)
		}
		want := http.StatusUnauthorized
		if token == "deployment" {
			want = http.StatusNoContent
		}
		response.Body.Close()
		if response.StatusCode != want {
			t.Fatalf("token=%q status=%v want=%v", token, response.StatusCode, want)
		}
	}
}

func TestHTTPExecutionPlaneRejectsMissingOrWrongToken(t *testing.T) {
	service, err := runner.NewService(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(runner.NewHTTPHandler(service, runner.WithWorkspaceOperations(nil, "deployment")))
	defer server.Close()

	for _, route := range executionPlaneRoutes() {
		for _, authorization := range []string{"", "Bearer wrong"} {
			request, err := http.NewRequest(route.method, server.URL+route.path, bytes.NewReader(route.body))
			if err != nil {
				t.Fatal(err)
			}
			if authorization != "" {
				request.Header.Set("Authorization", authorization)
			}
			response, err := server.Client().Do(request)
			if err != nil {
				t.Fatalf("%s %s authorization=%q: %v", route.method, route.path, authorization, err)
			}
			response.Body.Close()
			if response.StatusCode != http.StatusUnauthorized {
				t.Fatalf("%s %s authorization=%q returned %d, want 401", route.method, route.path, authorization, response.StatusCode)
			}
		}
		request, err := http.NewRequest(route.method, server.URL+route.path, bytes.NewReader(route.body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer deployment")
		response, err := server.Client().Do(request)
		if err != nil {
			t.Fatalf("%s %s with valid token: %v", route.method, route.path, err)
		}
		response.Body.Close()
		if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusServiceUnavailable {
			t.Fatalf("%s %s with valid token returned %d", route.method, route.path, response.StatusCode)
		}
	}
}

func TestHTTPExecutionPlaneFailsClosedWithoutConfiguredToken(t *testing.T) {
	service, err := runner.NewService(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(runner.NewHTTPHandler(service))
	defer server.Close()

	for _, route := range executionPlaneRoutes() {
		request, err := http.NewRequest(route.method, server.URL+route.path, bytes.NewReader(route.body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer anything")
		response, err := server.Client().Do(request)
		if err != nil {
			t.Fatalf("%s %s: %v", route.method, route.path, err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("%s %s returned %d, want 503", route.method, route.path, response.StatusCode)
		}
	}
}

func TestHTTPHandlerRejectsServiceAndWorkspaceOpsWithDifferentSlots(t *testing.T) {
	service, err := runner.NewService(t.TempDir(), nil)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	ops, err := runner.NewWorkspaceOps(runner.WorkspaceOpsConfig{DataRoot: t.TempDir()})
	if err != nil {
		t.Fatalf("new workspace ops: %v", err)
	}
	defer func() {
		if recovered := recover(); recovered == nil {
			t.Fatal("split execution slots must fail fast")
		}
	}()
	runner.NewHTTPHandler(service, runner.WithWorkspaceOperations(ops, "deployment"))
}

func TestHTTPHealthzStaysPublic(t *testing.T) {
	service, err := runner.NewService(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, handler := range map[string]http.Handler{
		"without token": runner.NewHTTPHandler(service),
		"with token":    runner.NewHTTPHandler(service, runner.WithWorkspaceOperations(nil, "deployment")),
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(handler)
			defer server.Close()
			response, err := http.Get(server.URL + "/healthz")
			if err != nil {
				t.Fatal(err)
			}
			response.Body.Close()
			if response.StatusCode != http.StatusOK {
				t.Fatalf("healthz returned %d, want 200", response.StatusCode)
			}
		})
	}
}

type executionPlaneRoute struct {
	method string
	path   string
	body   []byte
}

func executionPlaneRoutes() []executionPlaneRoute {
	return []executionPlaneRoute{
		{method: http.MethodGet, path: "/api/v1/providers"},
		{method: http.MethodPost, path: "/api/v1/executions", body: []byte(`{}`)},
		{method: http.MethodGet, path: "/api/v1/executions/absent"},
		{method: http.MethodGet, path: "/api/v1/executions/absent/events"},
		{method: http.MethodGet, path: "/api/v1/executions/absent/result"},
		{method: http.MethodPost, path: "/api/v1/executions/absent/cancel"},
		{method: http.MethodDelete, path: "/api/v1/executions/absent"},
	}
}

func authorizedRunnerRequest(t *testing.T, method, url string, body []byte) *http.Request {
	t.Helper()
	request, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer deployment")
	return request
}

func statusCode(response *http.Response) int {
	if response == nil {
		return 0
	}
	return response.StatusCode
}
