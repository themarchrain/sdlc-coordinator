package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"sdlc-coordinator/internal/agent"
	"sdlc-coordinator/internal/reviewtemplate/skillfile"
	"sdlc-coordinator/internal/workspaceproto"
)

func reviewSkillFiles(t *testing.T, slug, marker string) (string, map[string]string) {
	t.Helper()
	_, rendered, err := agent.RenderSkill(agent.SkillBundle{
		Name: "Go 代码审查", Slug: slug, Version: 1,
		Files: []skillfile.File{
			{Path: "SKILL.md", Content: "# Review " + marker + "\n\n见 [清单](reference/checklist.md) 与 [脚本](scripts/run.sh)。\n"},
			{Path: "reference/checklist.md", Content: "# 清单 " + marker + "\n"},
			{Path: "references/notes.md", Content: "# 备注 " + marker + "\n"},
			{Path: "scripts/run.sh", Content: "echo " + marker + "\n"},
			{Path: "agents/openai.yaml", Content: "interface: {}\n"},
		},
	})
	if err != nil {
		t.Fatalf("render skill: %v", err)
	}
	files := make(map[string]string, len(rendered))
	for name, data := range rendered {
		files[name] = string(data)
	}
	return "review-skills/" + slug + "/SKILL.md", files
}

func baseBundleFiles() map[string]string {
	return map[string]string{
		agent.TaskContextFileName:  "{}",
		agent.ResultSchemaFileName: "{}",
		agent.PromptFileName:       "prompt\n",
	}
}

func TestPublishTaskBundleAcceptsReviewSkills(t *testing.T) {
	origin, _ := createSeedOrigin(t)
	ops, dataRoot := newWorkspaceOpsForTest(t, 4)
	ctx := context.Background()
	runID := "run-bundle-review-skill"
	if _, err := ops.PrepareWorkspace(ctx, developerPrepareRequest(origin, runID, "prepare-"+runID)); err != nil {
		t.Fatalf("prepare workspace: %v", err)
	}

	entryPath, skillFiles := reviewSkillFiles(t, "go-code-review", "v1")
	files := baseBundleFiles()
	for name, content := range skillFiles {
		files[name] = content
	}
	request := workspaceproto.TaskBundleRequest{
		OperationID: "bundle-" + runID, TenantID: 1, TaskID: "task-" + runID, RunID: runID, Files: files,
	}
	if _, err := ops.PublishTaskBundle(ctx, request); err != nil {
		t.Fatalf("publish task bundle: %v", err)
	}

	runRoot := filepath.Join(dataRoot, "workspaces", "runs", runID)
	for name, want := range skillFiles {
		got, err := os.ReadFile(filepath.Join(runRoot, filepath.FromSlash(name)))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if string(got) != want {
			t.Fatalf("%s content = %q, want %q", name, got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(runRoot, "repo", "review-skills")); !os.IsNotExist(err) {
		t.Fatalf("review skill must not be written into repo/: %v", err)
	}

	// Same operation id and payload reuses the recorded result.
	if _, err := ops.PublishTaskBundle(ctx, request); err != nil {
		t.Fatalf("replay: %v", err)
	}
	// Same operation id with changed skill content conflicts.
	changed := request
	changed.Files = baseBundleFiles()
	for name, content := range skillFiles {
		changed.Files[name] = content + "\n"
	}
	changed.Files[entryPath] = "# Review changed\n"
	if _, err := ops.PublishTaskBundle(ctx, changed); !errors.Is(err, ErrOperationConflict) {
		t.Fatalf("changed replay err = %v, want ErrOperationConflict", err)
	}
}

func TestPublishTaskBundleRejectsReviewSkillPaths(t *testing.T) {
	ops, _ := newWorkspaceOpsForTest(t, 4)
	ctx := context.Background()
	cases := map[string]map[string]string{
		"outside review-skills": {
			"repo/inject.md": "x\n",
		},
		"invalid slug": {
			"review-skills/Go/SKILL.md": "# a\n",
		},
		"mixed slugs": {
			"review-skills/a/SKILL.md": "# a\n",
			"review-skills/b/SKILL.md": "# b\n",
		},
		"missing entry": {
			"review-skills/a/reference/x.md": "x\n",
		},
		"junk path": {
			"review-skills/a/SKILL.md":          "# a\n",
			"review-skills/a/node_modules/x.js": "x\n",
		},
		"hidden path": {
			"review-skills/a/SKILL.md":    "# a\n",
			"review-skills/a/.git/config": "x\n",
		},
		"unsafe reference name": {
			"review-skills/a/SKILL.md":         "# a\n",
			"review-skills/a/reference/CON.md": "x\n",
		},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			files := baseBundleFiles()
			for path, content := range extra {
				files[path] = content
			}
			_, err := ops.PublishTaskBundle(ctx, workspaceproto.TaskBundleRequest{
				OperationID: "bundle-" + name, TenantID: 1, TaskID: "task", RunID: "run-" + name, Files: files,
			})
			if err == nil {
				t.Fatal("expected publish to fail")
			}
		})
	}
}

func TestPublishTaskBundleRejectsSymlinkedReviewSkillsDir(t *testing.T) {
	origin, _ := createSeedOrigin(t)
	ops, dataRoot := newWorkspaceOpsForTest(t, 4)
	ctx := context.Background()
	runID := "run-bundle-symlink"
	if _, err := ops.PrepareWorkspace(ctx, developerPrepareRequest(origin, runID, "prepare-"+runID)); err != nil {
		t.Fatalf("prepare workspace: %v", err)
	}
	runRoot := filepath.Join(dataRoot, "workspaces", "runs", runID)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(runRoot, "review-skills")); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}

	_, skillFiles := reviewSkillFiles(t, "go-code-review", "v1")
	files := baseBundleFiles()
	for name, content := range skillFiles {
		files[name] = content
	}
	_, err := ops.PublishTaskBundle(ctx, workspaceproto.TaskBundleRequest{
		OperationID: "bundle-" + runID, TenantID: 1, TaskID: "task-" + runID, RunID: runID, Files: files,
	})
	if err == nil {
		t.Fatal("publishing through a symlinked review-skills directory must be rejected")
	}
	entries, readErr := os.ReadDir(outside)
	if readErr != nil {
		t.Fatalf("read outside dir: %v", readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("symlink escape wrote %d entries outside the run workspace", len(entries))
	}
}
