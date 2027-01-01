package workers

import (
	"strings"
	"testing"

	"sdlc-coordinator/internal/agent"
	"sdlc-coordinator/internal/model"
)

func TestBuildDeveloperRunnerPromptUsesCoordinatorPreparedGit(t *testing.T) {
	pkg := agent.TaskPackage{
		TaskID: "task-dev", RunID: "run-dev", Type: "develop_from_issue", Role: "DeveloperWorker",
		Objective: "implement requested fix", WorkspaceStrategy: agent.WorkspaceStrategyCoordinatorPrepared,
		Repos:    []agent.RepoSpec{{Name: "project", URL: "https://gitlab.example/group/project.git", Branch: "main", Access: "writable"}},
		Delivery: &agent.DeliverySpec{Repo: "project", Branch: "agent/task-dev", BaseBranch: "main"},
	}
	prompt, err := BuildDeveloperRunnerPrompt(pkg)
	if err != nil {
		t.Fatalf("build developer runner prompt: %v", err)
	}
	for _, required := range []string{"Coordinator 已准备", "禁止 clone、fetch、commit、push", "result-schema.json", "只能输出一段 JSON", "submit_developer_result"} {
		if !strings.Contains(prompt, required) {
			t.Fatalf("prompt missing %q: %s", required, prompt)
		}
	}
	// submit_developer_result 自本分支起是结果提交主通道的 MCP 工具名；
	// 仍被禁的是旧回调机制词形。
	for _, forbidden := range []string{"legacy conversation workspace", "RESULT_SUBMITTED_VIA_MCP"} {
		if strings.Contains(prompt, forbidden) {
			t.Fatalf("prompt retained legacy transport %q: %s", forbidden, prompt)
		}
	}
}

func TestBuildDeveloperRunnerPromptPreservesReworkContext(t *testing.T) {
	pkg := agent.TaskPackage{
		TaskID: "task-rework", RunID: "run-rework", Type: model.TaskTypeReworkMergeRequest, Role: "DeveloperWorker",
		Objective: "apply requested MR changes", WorkspaceStrategy: agent.WorkspaceStrategyCoordinatorPrepared,
		Delivery: &agent.DeliverySpec{Repo: "project", Branch: "feature/existing", BaseBranch: "main"},
		Context: map[string]any{
			"merge_request":  map[string]any{"source_branch": "feature/existing", "expected_head_sha": "abc123"},
			"rework_request": map[string]any{"context": "补充边界测试"},
		},
	}
	prompt, err := BuildDeveloperRunnerPrompt(pkg)
	if err != nil {
		t.Fatalf("build rework prompt: %v", err)
	}
	for _, required := range []string{"已有 MR 的接续开发", "feature/existing", "补充边界测试", "不得创建新 MR"} {
		if !strings.Contains(prompt, required) {
			t.Fatalf("rework prompt missing %q: %s", required, prompt)
		}
	}
}

func TestBuildDeveloperRunnerPromptAddsControlledMergeConflictInstructions(t *testing.T) {
	pkg := agent.TaskPackage{
		TaskID: "task-rework-sync", RunID: "run-rework-sync", Type: model.TaskTypeReworkMergeRequest, Role: "DeveloperWorker",
		Objective: "resolve merge conflicts", WorkspaceStrategy: agent.WorkspaceStrategyCoordinatorPrepared,
		Delivery: &agent.DeliverySpec{Repo: "project", Branch: "feature/existing", BaseBranch: "master"},
		Context: map[string]any{
			"merge_request": map[string]any{"source_branch": "feature/existing", "target_branch": "master"},
			"rework_request": map[string]any{
				"context":            "resolve conflicts",
				"sync_target_branch": true,
				"merge_target_sha":   "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
				"conflict_files":     []any{"README.md", "cmd/main.go"},
			},
		},
	}
	prompt, err := BuildDeveloperRunnerPrompt(pkg)
	if err != nil {
		t.Fatalf("build controlled merge prompt: %v", err)
	}
	for _, required := range []string{
		"git merge --no-commit --no-ff origin/master",
		"禁止执行 git pull、git merge、git rebase、git commit、git push",
		"README.md",
		"cmd/main.go",
		"merge_target_sha",
		"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		"<<<<<<<",
		"=======",
		">>>>>>>",
		"rework_ready",
		"insufficient_context",
		"fix_failed",
		"blocker_reason",
	} {
		if !strings.Contains(prompt, required) {
			t.Fatalf("controlled merge prompt missing %q:\n%s", required, prompt)
		}
	}
}

func TestBuildDeveloperRunnerPromptOmitsControlledMergeInstructionsWithoutSync(t *testing.T) {
	pkg := agent.TaskPackage{
		TaskID: "task-rework-plain", RunID: "run-rework-plain", Type: model.TaskTypeReworkMergeRequest, Role: "DeveloperWorker",
		Objective: "apply requested MR changes", WorkspaceStrategy: agent.WorkspaceStrategyCoordinatorPrepared,
		Context: map[string]any{
			"merge_request":  map[string]any{"source_branch": "feature/existing", "target_branch": "master"},
			"rework_request": map[string]any{"context": "plain rework"},
		},
	}
	prompt, err := BuildDeveloperRunnerPrompt(pkg)
	if err != nil {
		t.Fatalf("build plain rework prompt: %v", err)
	}
	if strings.Contains(prompt, "受控合并解冲突现场") || strings.Contains(prompt, "git merge --no-commit --no-ff") {
		t.Fatalf("plain rework prompt must not carry controlled merge instructions: %s", prompt)
	}
}
