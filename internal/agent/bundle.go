package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"sdlc-coordinator/internal/reviewtemplate/skillfile"
)

const (
	TaskContextFileName  = "task-context.json"
	ResultSchemaFileName = "result-schema.json"
	PromptFileName       = "prompt.md"
)

type TaskBundle struct {
	TaskPackage  TaskPackage
	ResultSchema map[string]any
	Prompt       string
	// ExtraFiles 是模板技能文件（review-skills/<slug>/...），由 RenderSkill
	// 生成；不得覆盖三个保留文件。
	ExtraFiles map[string][]byte
}

func RenderTaskBundle(bundle TaskBundle) (map[string][]byte, error) {
	if strings.TrimSpace(bundle.TaskPackage.TaskID) == "" || strings.TrimSpace(bundle.TaskPackage.RunID) == "" {
		return nil, errors.New("task bundle task_id and run_id are required")
	}
	if len(bundle.ResultSchema) == 0 {
		return nil, errors.New("task bundle result schema is required")
	}
	if strings.TrimSpace(bundle.Prompt) == "" {
		return nil, errors.New("task bundle prompt is required")
	}
	taskRaw, err := json.MarshalIndent(bundle.TaskPackage, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal task context: %w", err)
	}
	schemaRaw, err := json.MarshalIndent(bundle.ResultSchema, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal result schema: %w", err)
	}
	files := map[string][]byte{
		TaskContextFileName:  append(taskRaw, '\n'),
		ResultSchemaFileName: append(schemaRaw, '\n'),
		PromptFileName:       []byte(strings.TrimRight(bundle.Prompt, "\r\n") + "\n"),
	}
	if err := mergeExtraFiles(files, bundle.ExtraFiles); err != nil {
		return nil, err
	}
	return files, nil
}

// ValidateRenderedTaskBundle checks a rendered bundle map: the three reserved
// files must exist and extra files must form one valid review skill package.
func ValidateRenderedTaskBundle(files map[string][]byte) error {
	for _, name := range []string{TaskContextFileName, ResultSchemaFileName, PromptFileName} {
		if _, ok := files[name]; !ok {
			return fmt.Errorf("task bundle is missing %s", name)
		}
	}
	extra := map[string][]byte{}
	for name, content := range files {
		switch name {
		case TaskContextFileName, ResultSchemaFileName, PromptFileName:
			continue
		}
		extra[name] = content
	}
	return mergeExtraFiles(map[string][]byte{}, extra)
}

func mergeExtraFiles(files map[string][]byte, extra map[string][]byte) error {
	if len(extra) == 0 {
		return nil
	}
	reserved := map[string]bool{
		TaskContextFileName:  true,
		ResultSchemaFileName: true,
		PromptFileName:       true,
	}
	slugs := map[string]bool{}
	entries := map[string]bool{}
	packages := map[string][]skillfile.File{}
	for path, content := range extra {
		if reserved[path] {
			return fmt.Errorf("task bundle extra file %q is reserved", path)
		}
		slug, pkgPath, ok := skillfile.ParseBundlePath(path)
		if !ok {
			return fmt.Errorf("task bundle extra file %q is not allowed", path)
		}
		slugs[slug] = true
		if pkgPath == skillfile.EntryPath {
			entries[slug] = true
		}
		packages[slug] = append(packages[slug], skillfile.File{Path: pkgPath, Content: string(content)})
	}
	if len(slugs) != 1 {
		return errors.New("task bundle extra files must belong to one review skill")
	}
	for slug := range slugs {
		if !entries[slug] {
			return fmt.Errorf("review skill %q is missing %s", slug, skillfile.EntryPath)
		}
		if _, err := skillfile.Validate(packages[slug]); err != nil {
			return err
		}
	}
	for path, content := range extra {
		files[path] = content
	}
	return nil
}
