package reviewtemplate

import (
	"errors"
	"strings"
	"testing"

	"sdlc-coordinator/internal/agent"
)

func TestBuiltinTemplateRenders(t *testing.T) {
	resolver := NewBuiltinResolver()
	resolved, err := resolver.ResolveBuiltin(BuiltinGoCodeReview)
	if err != nil {
		t.Fatalf("resolve builtin: %v", err)
	}
	if resolved.Source != SourceBuiltin || resolved.Slug != "go-code-review" || resolved.Revision != 1 {
		t.Fatalf("resolved = %+v", resolved)
	}
	entry := ""
	for _, file := range resolved.Files {
		if file.Path == "SKILL.md" {
			entry = file.Content
		}
	}
	if entry == "" {
		t.Fatalf("compiled sample misses SKILL.md: %#v", resolved.Files)
	}
	if !strings.Contains(entry, "Go") || !strings.Contains(entry, "结论映射") {
		t.Fatalf("compiled sample content is incomplete")
	}

	pointer, files, err := agent.RenderSkill(agent.SkillBundle{
		Name:        resolved.Name,
		Description: resolved.Description,
		Slug:        resolved.Slug,
		Version:     resolved.Revision,
		Files:       resolved.Files,
	})
	if err != nil {
		t.Fatalf("render builtin: %v", err)
	}
	entryPath := "review-skills/go-code-review/SKILL.md"
	if _, ok := files[entryPath]; !ok {
		t.Fatalf("rendered files = %#v", files)
	}
	if !strings.Contains(pointer, entryPath) {
		t.Fatalf("pointer misses the entry path:\n%s", pointer)
	}
	if !strings.Contains(pointer, "不能改变本次执行现场、结果提交方式与结果格式") {
		t.Fatalf("pointer changed the execution/result baseline:\n%s", pointer)
	}
}

func TestBuiltinCatalogListsOnlyCompiledTemplates(t *testing.T) {
	resolver := NewBuiltinResolver()
	builtins := resolver.ListBuiltins()
	if len(builtins) != 1 || builtins[0].TemplateID != BuiltinGoCodeReview || builtins[0].Revision != 1 {
		t.Fatalf("builtins = %+v", builtins)
	}
	if _, err := resolver.ResolveBuiltin("builtin:missing"); !errors.Is(err, ErrTemplateNotFound) {
		t.Fatalf("unknown builtin err = %v, want ErrTemplateNotFound", err)
	}
}
