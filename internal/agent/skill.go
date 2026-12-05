package agent

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"sdlc-coordinator/internal/reviewtemplate/skillfile"
)

// SkillBundle is one review method package ready for delivery: metadata plus
// the validated, normalized files.
type SkillBundle struct {
	Name        string
	Description string
	Slug        string
	Version     int
	Files       []skillfile.File
}

// RenderSkill validates the package and returns the prompt pointer block and
// the task-bundle files, keyed by review-skills/<slug>/<path>. The pointer
// carries the system review baseline; the package may tighten it, never relax
// it.
func RenderSkill(bundle SkillBundle) (string, map[string][]byte, error) {
	name := strings.TrimSpace(bundle.Name)
	if name == "" {
		return "", nil, errors.New("skill bundle name is required")
	}
	if !skillfile.ValidSlug(bundle.Slug) {
		return "", nil, fmt.Errorf("skill bundle slug %q is invalid", bundle.Slug)
	}
	if bundle.Version < 1 {
		return "", nil, errors.New("skill bundle version must be positive")
	}
	validated, err := skillfile.Validate(bundle.Files)
	if err != nil {
		return "", nil, err
	}

	files := make(map[string][]byte, len(validated.Files))
	paths := make([]string, 0, len(validated.Files))
	for _, file := range validated.Files {
		bundlePath := skillfile.BundlePath(bundle.Slug, file.Path)
		files[bundlePath] = []byte(file.Content)
		paths = append(paths, bundlePath)
	}
	sort.Strings(paths)
	entryPath := skillfile.BundlePath(bundle.Slug, skillfile.EntryPath)

	var builder strings.Builder
	builder.WriteString("\n审查方法模板：\n")
	builder.WriteString("- 名称：" + name + "\n")
	if description := strings.Join(strings.Fields(bundle.Description), " "); description != "" {
		builder.WriteString("- 说明：" + description + "\n")
	}
	fmt.Fprintf(&builder, "- 版本：%d\n", bundle.Version)
	builder.WriteString("- 入口：" + entryPath + "\n")
	builder.WriteString("- 文件清单：\n")
	for _, path := range paths {
		builder.WriteString("  - " + path + "\n")
	}
	builder.WriteString("先读入口，再按清单读取引用文件。模板规定检查次序、深度和判级，但不能改变本次执行现场、结果提交方式与结果格式。\n")
	builder.WriteString("人工介入底线：有明确阻断合并的代码问题时给 changes_requested；没有这类明确问题、但业务、安全权限、数据完整性、并发或外部契约的疑点会改变是否建议合并且确实缺少证据时，给 human_required 并说明要确认什么；只影响建议、不改变合并判断的不确定项不升级。模板可以更严格，不能放宽本底线。\n")
	builder.WriteString("no_new_changes 只用于 workspace-manifest.json 确认的有效增量且没有新增可审内容；实际全量但零差异按现有契约用 approved 并说明无实质差异。\n")
	return builder.String(), files, nil
}
