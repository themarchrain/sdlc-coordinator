package agent_test

import (
	"reflect"
	"strings"
	"testing"

	"sdlc-coordinator/internal/agent"
	"sdlc-coordinator/internal/reviewtemplate/skillfile"
)

func skillFixture(marker string) []skillfile.File {
	return []skillfile.File{
		{Path: "SKILL.md", Content: "# Review " + marker + "\n\n见 [检查清单](reference/checklist.md)。\n"},
		{Path: "reference/checklist.md", Content: "# 清单 " + marker + "\n"},
	}
}

func TestRenderSkillDeterministic(t *testing.T) {
	bundle := agent.SkillBundle{
		Name:        "Go 代码审查",
		Description: "面向 Go 仓库的样例",
		Slug:        "go-code-review",
		Version:     3,
		Files:       skillFixture("v3"),
	}
	pointer, files, err := agent.RenderSkill(bundle)
	if err != nil {
		t.Fatalf("render skill: %v", err)
	}

	shuffled := bundle
	shuffled.Files = []skillfile.File{bundle.Files[1], bundle.Files[0]}
	pointerAgain, filesAgain, err := agent.RenderSkill(shuffled)
	if err != nil {
		t.Fatalf("render shuffled: %v", err)
	}
	if pointer != pointerAgain {
		t.Fatalf("pointer is not deterministic:\n%s\n---\n%s", pointer, pointerAgain)
	}
	if !reflect.DeepEqual(files, filesAgain) {
		t.Fatal("files are not deterministic across input order")
	}

	entryPath := "review-skills/go-code-review/SKILL.md"
	referencePath := "review-skills/go-code-review/reference/checklist.md"
	if string(files[entryPath]) != bundle.Files[0].Content {
		t.Fatalf("entry content = %q", files[entryPath])
	}
	if string(files[referencePath]) != bundle.Files[1].Content {
		t.Fatalf("reference content = %q", files[referencePath])
	}
	for _, want := range []string{
		"Go 代码审查", "版本：3", entryPath, referencePath,
		"先读入口", "human_required", "changes_requested", "no_new_changes",
	} {
		if !strings.Contains(pointer, want) {
			t.Fatalf("pointer is missing %q:\n%s", want, pointer)
		}
	}
}

func TestRenderSkillRejectsInvalidInput(t *testing.T) {
	base := agent.SkillBundle{Name: "Review", Slug: "go-code-review", Version: 1, Files: skillFixture("v1")}
	cases := []struct {
		name   string
		mutate func(*agent.SkillBundle)
	}{
		{"blank name", func(bundle *agent.SkillBundle) { bundle.Name = " " }},
		{"zero version", func(bundle *agent.SkillBundle) { bundle.Version = 0 }},
		{"uppercase slug", func(bundle *agent.SkillBundle) { bundle.Slug = "Go_Review" }},
		{"path traversal slug", func(bundle *agent.SkillBundle) { bundle.Slug = "../escape" }},
		{"missing entry", func(bundle *agent.SkillBundle) { bundle.Files = bundle.Files[1:] }},
		{"broken reference", func(bundle *agent.SkillBundle) {
			bundle.Files = []skillfile.File{{Path: "SKILL.md", Content: "见 [缺失](reference/missing.md)\n"}}
		}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			bundle := base
			testCase.mutate(&bundle)
			if _, _, err := agent.RenderSkill(bundle); err == nil {
				t.Fatal("expected render to fail")
			}
		})
	}
}

func TestTaskBundleRejectsReservedNames(t *testing.T) {
	base := agent.TaskBundle{
		TaskPackage:  agent.TaskPackage{TaskID: "task-1", RunID: "run-1"},
		ResultSchema: map[string]any{"type": "object"},
		Prompt:       "prompt\n",
	}
	cases := map[string]map[string][]byte{
		"reserved prompt":  {"prompt.md": []byte("x")},
		"reserved context": {"task-context.json": []byte("{}")},
		"reserved schema":  {"result-schema.json": []byte("{}")},
		"outside prefix":   {"repo/inject.md": []byte("x")},
		"missing entry":    {"review-skills/go-code-review/reference/a.md": []byte("x\n")},
		"mixed slugs": {
			"review-skills/a/SKILL.md": []byte("# a\n"),
			"review-skills/b/SKILL.md": []byte("# b\n"),
		},
		"invalid slug":   {"review-skills/Go/SKILL.md": []byte("# a\n")},
		"traversal path": {"review-skills/go-code-review/../escape.md": []byte("x\n")},
		"blank body":     {"review-skills/go-code-review/SKILL.md": []byte("  \n")},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			bundle := base
			bundle.ExtraFiles = extra
			if _, err := agent.RenderTaskBundle(bundle); err == nil {
				t.Fatal("expected task bundle render to fail")
			}
		})
	}
}

func TestRenderTaskBundleMergesExtraFiles(t *testing.T) {
	base := agent.TaskBundle{
		TaskPackage:  agent.TaskPackage{TaskID: "task-1", RunID: "run-1"},
		ResultSchema: map[string]any{"type": "object"},
		Prompt:       "prompt\n",
	}
	plain, err := agent.RenderTaskBundle(base)
	if err != nil {
		t.Fatalf("render plain bundle: %v", err)
	}

	_, skillFiles, err := agent.RenderSkill(agent.SkillBundle{
		Name: "Go 代码审查", Slug: "go-code-review", Version: 1, Files: skillFixture("v1"),
	})
	if err != nil {
		t.Fatalf("render skill: %v", err)
	}
	withSkill := base
	withSkill.ExtraFiles = skillFiles
	merged, err := agent.RenderTaskBundle(withSkill)
	if err != nil {
		t.Fatalf("render merged bundle: %v", err)
	}
	if len(merged) != len(plain)+len(skillFiles) {
		t.Fatalf("merged files = %d, want %d", len(merged), len(plain)+len(skillFiles))
	}
	for name, want := range plain {
		if string(merged[name]) != string(want) {
			t.Fatalf("reserved file %s changed", name)
		}
	}
	for name, want := range skillFiles {
		if string(merged[name]) != string(want) {
			t.Fatalf("extra file %s changed", name)
		}
	}
}
