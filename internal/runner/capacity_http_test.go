package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newCapacityHTTPFixture(t *testing.T, token string, slot *ExecutionSlot) (*WorkspaceOps, *httptest.Server) {
	t.Helper()
	service, err := NewService(t.TempDir(), map[string]Provider{}, WithExecutionSlot(slot))
	if err != nil {
		t.Fatalf("new runner service: %v", err)
	}
	ops, err := NewWorkspaceOps(WorkspaceOpsConfig{DataRoot: t.TempDir(), ExecutionSlot: slot})
	if err != nil {
		t.Fatalf("new workspace ops: %v", err)
	}
	server := httptest.NewServer(NewHTTPHandler(service, WithWorkspaceOperations(ops, token)))
	t.Cleanup(server.Close)
	return ops, server
}

func doCapacityHTTP(t *testing.T, server *httptest.Server, method, path, token, body string) (int, map[string]any, string) {
	t.Helper()
	var bodyReader io.Reader
	if body != "" {
		bodyReader = bytes.NewBufferString(body)
	}
	request, err := http.NewRequest(method, server.URL+path, bodyReader)
	if err != nil {
		t.Fatalf("build %s %s: %v", method, path, err)
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer response.Body.Close()
	var buffer bytes.Buffer
	_, _ = buffer.ReadFrom(response.Body)
	raw := buffer.String()
	var decoded map[string]any
	_ = json.Unmarshal([]byte(raw), &decoded)
	return response.StatusCode, decoded, raw
}

func TestCapacityHTTPAuthFailClosed(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	slot := testExecutionSlot(&now)
	routes := []struct{ method, path, body string }{
		{http.MethodGet, "/internal/capacity", ""},
		{http.MethodPost, "/internal/capacity/release", `{"run_id":"run-a"}`},
		{http.MethodPost, "/internal/capacity/release", `{"run_id":"run-a"}`},
		{http.MethodGet, "/internal/capacity", ""},
	}
	_, closedServer := newCapacityHTTPFixture(t, "", slot)
	for index, route := range routes[:2] {
		status, _, raw := doCapacityHTTP(t, closedServer, route.method, route.path, "any-token", route.body)
		if status != http.StatusServiceUnavailable || !strings.Contains(raw, "channel_closed") {
			t.Fatalf("route %d without configured token: status=%d body=%s", index, status, raw)
		}
	}

	_, server := newCapacityHTTPFixture(t, "deployment-secret-token", slot)
	for index, route := range routes[2:] {
		status, _, _ := doCapacityHTTP(t, server, route.method, route.path, "wrong-token", route.body)
		if status != http.StatusUnauthorized {
			t.Fatalf("route %d with wrong token: status=%d, want 401", index, status)
		}
		status, _, _ = doCapacityHTTP(t, server, route.method, route.path, "", route.body)
		if status != http.StatusUnauthorized {
			t.Fatalf("route %d without token: status=%d, want 401", index, status)
		}
	}
}

func TestCapacityHTTPLifecycleAndReleaseSemantics(t *testing.T) {
	origin, _ := createSeedOrigin(t)
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	slot := testExecutionSlot(&now)
	ops, server := newCapacityHTTPFixture(t, "deployment-secret-token", slot)
	const token = "deployment-secret-token"

	status, body, raw := doCapacityHTTP(t, server, http.MethodGet, "/internal/capacity", token, "")
	if status != http.StatusOK || body["busy"] != false || body["state"] != "idle" {
		t.Fatalf("idle capacity status=%d body=%s", status, raw)
	}
	if _, exists := body["expires_at"]; exists {
		t.Fatalf("idle capacity must not include expires_at: %s", raw)
	}

	if _, err := ops.PrepareWorkspace(context.Background(), developerPrepareRequest(origin, "run-a", "op-prepare-a")); err != nil {
		t.Fatalf("prepare run-a: %v", err)
	}
	status, body, raw = doCapacityHTTP(t, server, http.MethodGet, "/internal/capacity", token, "")
	wantExpiry := now.Add(slotReservationTTL).UTC().Format(time.RFC3339)
	if status != http.StatusOK || body["busy"] != true || body["state"] != "reserved" || body["expires_at"] != wantExpiry {
		t.Fatalf("reserved capacity status=%d body=%s want_expires_at=%s", status, raw, wantExpiry)
	}
	if len(body) != 3 || strings.Contains(raw, "run-a") || strings.Contains(raw, "task-") {
		t.Fatalf("capacity response leaked business identifiers or extra fields: %s", raw)
	}

	status, body, raw = doCapacityHTTP(t, server, http.MethodPost, "/internal/capacity/release", token, `{"run_id":"run-other"}`)
	if status != http.StatusOK || body["released"] != false {
		t.Fatalf("mismatched release status=%d body=%s", status, raw)
	}
	status, body, raw = doCapacityHTTP(t, server, http.MethodPost, "/internal/capacity/release", token, `{"run_id":""}`)
	if status != http.StatusBadRequest {
		t.Fatalf("empty run_id release status=%d body=%s, want 400", status, raw)
	}
	status, _, raw = doCapacityHTTP(t, server, http.MethodPost, "/internal/capacity/release", token, `{"run_id":"run-a","extra":true}`)
	if status != http.StatusBadRequest {
		t.Fatalf("unknown field release status=%d body=%s, want 400", status, raw)
	}
	status, body, raw = doCapacityHTTP(t, server, http.MethodPost, "/internal/capacity/release", token, `{"run_id":"run-a"}`)
	if status != http.StatusOK || body["released"] != true {
		t.Fatalf("matching release status=%d body=%s", status, raw)
	}
	status, body, raw = doCapacityHTTP(t, server, http.MethodPost, "/internal/capacity/release", token, `{"run_id":"run-a"}`)
	if status != http.StatusOK || body["released"] != false {
		t.Fatalf("repeat release status=%d body=%s", status, raw)
	}
	status, body, raw = doCapacityHTTP(t, server, http.MethodGet, "/internal/capacity", token, "")
	if status != http.StatusOK || body["busy"] != false || body["state"] != "idle" {
		t.Fatalf("capacity after release status=%d body=%s", status, raw)
	}

	if err := slot.promote("run-active"); err != nil {
		t.Fatalf("promote run-active: %v", err)
	}
	status, body, raw = doCapacityHTTP(t, server, http.MethodGet, "/internal/capacity", token, "")
	if status != http.StatusOK || body["busy"] != true || body["state"] != "active" {
		t.Fatalf("active capacity status=%d body=%s", status, raw)
	}
	if _, exists := body["expires_at"]; exists {
		t.Fatalf("active capacity must not include expires_at: %s", raw)
	}
	status, body, raw = doCapacityHTTP(t, server, http.MethodPost, "/internal/capacity/release", token, `{"run_id":"run-active"}`)
	if status != http.StatusOK || body["released"] != false {
		t.Fatalf("release of active slot status=%d body=%s", status, raw)
	}
	status, body, _ = doCapacityHTTP(t, server, http.MethodGet, "/internal/capacity", token, "")
	if body["busy"] != true || body["state"] != "active" {
		t.Fatalf("active slot was released: status=%d body=%+v", status, body)
	}
	if !slot.releaseActive("run-active") {
		t.Fatal("release active fixture failed")
	}

	if err := slot.reserve("run-expiring"); err != nil {
		t.Fatalf("reserve run-expiring: %v", err)
	}
	now = now.Add(slotReservationTTL)
	status, body, raw = doCapacityHTTP(t, server, http.MethodGet, "/internal/capacity", token, "")
	if status != http.StatusOK || body["busy"] != false || body["state"] != "idle" {
		t.Fatalf("expired reservation capacity status=%d body=%s", status, raw)
	}
	status, body, raw = doCapacityHTTP(t, server, http.MethodPost, "/internal/capacity/release", token, `{"run_id":"run-expiring"}`)
	if status != http.StatusOK || body["released"] != false {
		t.Fatalf("release expired reservation status=%d body=%s", status, raw)
	}
}
