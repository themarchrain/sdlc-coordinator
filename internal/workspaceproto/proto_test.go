package workspaceproto

import (
	"encoding/json"
	"testing"
)

func TestDeliveryPayloadHashSurvivesLeaseTakeover(t *testing.T) {
	commit := CommitRequest{
		OperationID: "commit-run", TenantID: 1, TaskID: "task", RunID: "run",
		Message: "deliver", RepositoryURL: "https://example.test/repo.git",
		BaselineSHA: "baseline", Owner: "coordinator-a", Generation: 1,
	}
	push := PushRequest{
		OperationID: "push-run", TenantID: 1, TaskID: "task", RunID: "run",
		RepositoryURL: "https://example.test/repo.git", CommitSHA: "commit",
		BaselineSHA: "baseline", Owner: "coordinator-a", Generation: 1,
	}
	for name, pair := range map[string][2]any{
		"commit": {commit, func() CommitRequest { next := commit; next.Owner = "coordinator-b"; next.Generation = 2; return next }()},
		"push":   {push, func() PushRequest { next := push; next.Owner = "coordinator-b"; next.Generation = 2; return next }()},
	} {
		t.Run(name, func(t *testing.T) {
			oldHash, err := PayloadHash(pair[0])
			if err != nil {
				t.Fatal(err)
			}
			newHash, err := PayloadHash(pair[1])
			if err != nil {
				t.Fatal(err)
			}
			if oldHash != newHash {
				t.Fatalf("lease takeover changed the fixed operation payload hash: %s != %s", oldHash, newHash)
			}
		})
	}
}

func TestDeliveryPayloadHashIncludesMergeTargetSHA(t *testing.T) {
	mergeTarget := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	commit := CommitRequest{
		OperationID: "commit-run", TenantID: 1, TaskID: "task", RunID: "run",
		Message: "deliver", RepositoryURL: "https://example.test/repo.git",
		BaselineSHA: "baseline", MergeTargetSHA: mergeTarget,
	}
	commitWithoutTarget := commit
	commitWithoutTarget.MergeTargetSHA = ""
	commitTakeover := commit
	commitTakeover.Owner = "coordinator-b"
	commitTakeover.Generation = 2

	commitHash, err := PayloadHash(commit)
	if err != nil {
		t.Fatal(err)
	}
	withoutTargetHash, err := PayloadHash(commitWithoutTarget)
	if err != nil {
		t.Fatal(err)
	}
	if commitHash == withoutTargetHash {
		t.Fatal("commit payload hash must include merge_target_sha")
	}
	takeoverHash, err := PayloadHash(commitTakeover)
	if err != nil {
		t.Fatal(err)
	}
	if commitHash != takeoverHash {
		t.Fatal("commit lease takeover must not change the merge target payload hash")
	}

	push := PushRequest{
		OperationID: "push-run", TenantID: 1, TaskID: "task", RunID: "run",
		RepositoryURL: "https://example.test/repo.git", CommitSHA: "commit",
		BaselineSHA: "baseline", MergeTargetSHA: mergeTarget,
	}
	pushWithoutTarget := push
	pushWithoutTarget.MergeTargetSHA = ""
	pushTakeover := push
	pushTakeover.Owner = "coordinator-b"
	pushTakeover.Generation = 2

	pushHash, err := PayloadHash(push)
	if err != nil {
		t.Fatal(err)
	}
	pushWithoutTargetHash, err := PayloadHash(pushWithoutTarget)
	if err != nil {
		t.Fatal(err)
	}
	if pushHash == pushWithoutTargetHash {
		t.Fatal("push payload hash must include merge_target_sha")
	}
	pushTakeoverHash, err := PayloadHash(pushTakeover)
	if err != nil {
		t.Fatal(err)
	}
	if pushHash != pushTakeoverHash {
		t.Fatal("push lease takeover must not change the merge target payload hash")
	}
}

func TestWorkspaceProtocolJSONCarriesControlledMergeFields(t *testing.T) {
	prepareRequest := PrepareRequest{OperationID: "prepare", SyncTargetBranch: true}
	raw, err := json.Marshal(prepareRequest)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if fields["sync_target_branch"] != true {
		t.Fatalf("prepare request json missing sync_target_branch: %s", raw)
	}

	prepareResult := PrepareResult{
		OperationID: "prepare", RunID: "run", BaselineSHA: "baseline",
		MergeTargetSHA: "merge-target", MergeState: "conflicted", ConflictFiles: []string{"a.go", "b.go"},
	}
	raw, err = json.Marshal(prepareResult)
	if err != nil {
		t.Fatal(err)
	}
	fields = nil
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if fields["merge_target_sha"] != "merge-target" || fields["merge_state"] != "conflicted" {
		t.Fatalf("prepare result json missing merge fields: %s", raw)
	}
	conflictFiles, _ := fields["conflict_files"].([]any)
	if len(conflictFiles) != 2 || conflictFiles[0] != "a.go" || conflictFiles[1] != "b.go" {
		t.Fatalf("prepare result json missing conflict files: %s", raw)
	}

	for name, request := range map[string]any{
		"commit": CommitRequest{OperationID: "commit", MergeTargetSHA: "merge-target", ConflictFiles: []string{"a.go", "b.go"}},
		"push":   PushRequest{OperationID: "push", MergeTargetSHA: "merge-target", ConflictFiles: []string{"a.go", "b.go"}},
	} {
		raw, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		fields = nil
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		if fields["merge_target_sha"] != "merge-target" {
			t.Fatalf("%s request json missing merge_target_sha: %s", name, raw)
		}
		conflictFiles, _ := fields["conflict_files"].([]any)
		if len(conflictFiles) != 2 || conflictFiles[0] != "a.go" || conflictFiles[1] != "b.go" {
			t.Fatalf("%s request json missing conflict_files: %s", name, raw)
		}
	}
}

func TestDeliveryPayloadHashIncludesConflictFiles(t *testing.T) {
	commit := CommitRequest{
		OperationID: "commit-run", TenantID: 1, TaskID: "task", RunID: "run",
		Message: "deliver", RepositoryURL: "https://example.test/repo.git",
		BaselineSHA: "baseline", MergeTargetSHA: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		ConflictFiles: []string{"README.md"},
	}
	commitWithoutConflicts := commit
	commitWithoutConflicts.ConflictFiles = nil
	commitHash, err := PayloadHash(commit)
	if err != nil {
		t.Fatal(err)
	}
	withoutHash, err := PayloadHash(commitWithoutConflicts)
	if err != nil {
		t.Fatal(err)
	}
	if commitHash == withoutHash {
		t.Fatal("commit payload hash must include conflict_files")
	}

	push := PushRequest{
		OperationID: "push-run", TenantID: 1, TaskID: "task", RunID: "run",
		RepositoryURL: "https://example.test/repo.git", CommitSHA: "commit",
		BaselineSHA: "baseline", MergeTargetSHA: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		ConflictFiles: []string{"README.md"},
	}
	pushWithoutConflicts := push
	pushWithoutConflicts.ConflictFiles = nil
	pushHash, err := PayloadHash(push)
	if err != nil {
		t.Fatal(err)
	}
	pushWithoutHash, err := PayloadHash(pushWithoutConflicts)
	if err != nil {
		t.Fatal(err)
	}
	if pushHash == pushWithoutHash {
		t.Fatal("push payload hash must include conflict_files")
	}
}
