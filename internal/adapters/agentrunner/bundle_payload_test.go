package agentrunner_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"sdlc-coordinator/internal/adapters/agentrunner"
	"sdlc-coordinator/internal/workspaceproto"
)

func TestBundleOmitsFormatForDirect(t *testing.T) {
	var captured map[string]any
	var authorization string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization = r.Header.Get("Authorization")
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		if err := json.Unmarshal(raw, &captured); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"operation_id":"bundle-run-1","workspace_path":"/runner/runs/run-1"}`)
	}))
	defer server.Close()

	client := agentrunner.NewAuthenticatedClient(server.URL, "deployment-token", server.Client())
	result, err := client.PublishTaskBundle(context.Background(), workspaceproto.TaskBundleRequest{
		OperationID: "bundle-run-1", TenantID: 1, TaskID: "task-1", RunID: "run-1",
		Files: map[string]string{
			"task-context.json":                     "{}",
			"result-schema.json":                    "{}",
			"prompt.md":                             "prompt\n",
			"review-skills/go-code-review/SKILL.md": "# Review\n",
		},
	})
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if result.WorkspacePath != "/runner/runs/run-1" {
		t.Fatalf("workspace path = %q", result.WorkspacePath)
	}
	if authorization != "Bearer deployment-token" {
		t.Fatalf("authorization = %q", authorization)
	}
	if _, ok := captured["format"]; ok {
		t.Fatal("task bundle request must not carry a format field")
	}
	files, ok := captured["files"].(map[string]any)
	if !ok {
		t.Fatalf("files = %#v", captured["files"])
	}
	if _, ok := files["review-skills/go-code-review/SKILL.md"]; !ok {
		t.Fatalf("review skill file missing from request: %#v", files)
	}
}
