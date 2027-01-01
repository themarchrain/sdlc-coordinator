package agentrunner

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/workspace"
	"sdlc-coordinator/internal/workspaceproto"
)

func TestRemoteDeveloperWorkspaceTransportsControlledMergeFields(t *testing.T) {
	const (
		baselineSHA    = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		mergeTargetSHA = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		deliverySHA    = "cccccccccccccccccccccccccccccccccccccccc"
	)
	var prepareRequest workspaceproto.PrepareRequest
	var commitRequest workspaceproto.CommitRequest
	var pushRequest workspaceproto.PushRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/internal/workspace/prepare":
			if err := json.NewDecoder(r.Body).Decode(&prepareRequest); err != nil {
				t.Errorf("decode prepare request: %v", err)
			}
			_ = json.NewEncoder(w).Encode(workspaceproto.PrepareResult{
				OperationID: prepareRequest.OperationID, RunID: prepareRequest.RunID,
				WorkspacePath: "/runner/workspaces/runs/" + prepareRequest.RunID,
				BaselineSHA:   baselineSHA, DeliveryBranch: prepareRequest.DeliveryBranch,
				MergeTargetSHA: mergeTargetSHA, MergeState: workspace.MergeStateConflicted,
				ConflictFiles: []string{"service.go", "service_test.go"},
			})
		case "/internal/workspace/commit":
			if err := json.NewDecoder(r.Body).Decode(&commitRequest); err != nil {
				t.Errorf("decode commit request: %v", err)
			}
			_ = json.NewEncoder(w).Encode(workspaceproto.CommitResult{
				OperationID: commitRequest.OperationID, CommitSHA: deliverySHA,
			})
		case "/internal/workspace/push":
			if err := json.NewDecoder(r.Body).Decode(&pushRequest); err != nil {
				t.Errorf("decode push request: %v", err)
			}
			_ = json.NewEncoder(w).Encode(workspaceproto.PushResult{
				OperationID: pushRequest.OperationID, CommitSHA: pushRequest.CommitSHA,
				RemoteHeadSHA: pushRequest.CommitSHA, ChangedFiles: []string{"service.go"}, DiffSummary: "1 file changed",
			})
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	remote := NewRemoteWorkspace(server.URL, "internal-token", 7, server.Client())
	ctx := context.Background()
	manifest, err := NewRemoteDeveloperPreparer(remote).Prepare(ctx, workspace.DeveloperRequest{
		TaskID: "task-merge", RunID: "run-merge", TaskType: model.TaskTypeReworkMergeRequest,
		Project: "group/project", RepositoryURL: "https://example.test/repo.git",
		SourceBranch: "feature/review", TargetBranch: "main", DeliveryBranch: "feature/review",
		ExpectedHeadSHA: baselineSHA, SyncTargetBranch: true,
		GitAuthorName: "Dev", GitAuthorEmail: "dev@example.test",
	})
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if !prepareRequest.SyncTargetBranch {
		t.Fatalf("prepare request did not transport sync_target_branch: %#v", prepareRequest)
	}
	if manifest.Repository.MergeTargetSHA != mergeTargetSHA ||
		manifest.Repository.MergeState != workspace.MergeStateConflicted ||
		len(manifest.Repository.ConflictFiles) != 2 ||
		manifest.Repository.ConflictFiles[0] != "service.go" ||
		manifest.Repository.ConflictFiles[1] != "service_test.go" {
		t.Fatalf("manifest did not reflect prepare merge result: %#v", manifest.Repository)
	}
	if manifest.RunnerWorkspacePath != "/runner/workspaces/runs/run-merge" {
		t.Fatalf("runner workspace path = %q", manifest.RunnerWorkspacePath)
	}

	if _, err := remote.CommitDelivery(ctx, workspace.DeveloperCommitRequest{
		TaskID: "task-merge", RunID: "run-merge", TaskType: model.TaskTypeReworkMergeRequest,
		CommitMessage: "fix: resolve conflicts", RepositoryURL: "https://example.test/repo.git",
		TargetBranch: "main", DeliveryBranch: "feature/review",
		BaselineSHA: baselineSHA, MergeTargetSHA: mergeTargetSHA,
		ConflictFiles: []string{"service.go", "service_test.go"},
	}); err != nil {
		t.Fatalf("commit delivery: %v", err)
	}
	if commitRequest.MergeTargetSHA != mergeTargetSHA ||
		len(commitRequest.ConflictFiles) != 2 ||
		commitRequest.ConflictFiles[0] != "service.go" ||
		commitRequest.ConflictFiles[1] != "service_test.go" {
		t.Fatalf("commit request did not transport merge fields: %#v", commitRequest)
	}

	if _, err := remote.PushDelivery(ctx, workspace.DeveloperPushRequest{
		TaskID: "task-merge", RunID: "run-merge", TaskType: model.TaskTypeReworkMergeRequest,
		RepositoryURL: "https://example.test/repo.git", TargetBranch: "main",
		DeliveryBranch: "feature/review", CommitSHA: deliverySHA,
		BaselineSHA: baselineSHA, MergeTargetSHA: mergeTargetSHA,
		ConflictFiles: []string{"service.go", "service_test.go"},
	}); err != nil {
		t.Fatalf("push delivery: %v", err)
	}
	if pushRequest.MergeTargetSHA != mergeTargetSHA ||
		len(pushRequest.ConflictFiles) != 2 ||
		pushRequest.ConflictFiles[0] != "service.go" ||
		pushRequest.ConflictFiles[1] != "service_test.go" {
		t.Fatalf("push request did not transport merge fields: %#v", pushRequest)
	}
}
