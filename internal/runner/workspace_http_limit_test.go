package runner

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func postWorkspaceRequest(t *testing.T, handler http.Handler, path string, body []byte) int {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer deployment")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder.Code
}

func TestWorkspaceBodyLimitPerRoute(t *testing.T) {
	ops, _ := newWorkspaceOpsForTest(t, 4)
	handler := NewHTTPHandler(nil, WithWorkspaceOperations(ops, "deployment"))

	prepareJSON := func() []byte {
		raw, err := json.Marshal(map[string]any{
			"operation_id": "prepare-limit", "kind": "workspace_prepare", "tenant_id": 1,
			"task_id": "task-limit", "run_id": "run-limit", "role": "DeveloperWorker",
			"repository_url": "https://example.com/repo.git", "credential": map[string]string{"token": "t"},
		})
		if err != nil {
			t.Fatalf("marshal prepare: %v", err)
		}
		return raw
	}
	bundleJSON := func(promptSize int) []byte {
		raw, err := json.Marshal(map[string]any{
			"operation_id": "bundle-limit", "tenant_id": 1, "task_id": "task-limit", "run_id": "run-limit",
			"files": map[string]string{
				"task-context.json":  "{}",
				"result-schema.json": "{}",
				"prompt.md":          strings.Repeat("a", promptSize),
			},
		})
		if err != nil {
			t.Fatalf("marshal bundle: %v", err)
		}
		return raw
	}

	t.Run("prepare rejects over 1 MiB", func(t *testing.T) {
		body := append(prepareJSON(), bytes.Repeat([]byte(" "), 1<<20)...)
		if status := postWorkspaceRequest(t, handler, "/internal/workspace/prepare", body); status != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", status)
		}
	})

	t.Run("prepare rejects trailing content", func(t *testing.T) {
		body := append(prepareJSON(), []byte("garbage")...)
		if status := postWorkspaceRequest(t, handler, "/internal/workspace/prepare", body); status != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", status)
		}
	})

	t.Run("bundle accepts between 1 MiB and 8 MiB", func(t *testing.T) {
		body := bundleJSON(1500 * 1024)
		if status := postWorkspaceRequest(t, handler, "/internal/workspace/bundle", body); status != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 for an unprepared workspace (body accepted)", status)
		}
	})

	t.Run("bundle rejects over 8 MiB", func(t *testing.T) {
		body := bundleJSON(9 << 20)
		if status := postWorkspaceRequest(t, handler, "/internal/workspace/bundle", body); status != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", status)
		}
	})

	t.Run("bundle rejects trailing whitespace over limit", func(t *testing.T) {
		body := append(bundleJSON(16), bytes.Repeat([]byte(" "), 9<<20)...)
		if status := postWorkspaceRequest(t, handler, "/internal/workspace/bundle", body); status != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", status)
		}
	})

	t.Run("bundle rejects trailing content", func(t *testing.T) {
		body := append(bundleJSON(16), []byte("garbage")...)
		if status := postWorkspaceRequest(t, handler, "/internal/workspace/bundle", body); status != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", status)
		}
	})
}
