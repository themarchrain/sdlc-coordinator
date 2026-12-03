package reviewtemplate

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"sdlc-coordinator/internal/reviewtemplate/skillfile"
)

// BuiltinGoCodeReview 是编译进二进制的 Go 审查样例模板 ID。
const BuiltinGoCodeReview = "builtin:go-code-review"

//go:embed builtin
var builtinAssets embed.FS

type builtinCatalogEntry struct {
	templateID  string
	slug        string
	name        string
	description string
	revision    int
}

// builtinCatalog 的内置正文变化时必须递增 revision：旧 Run 按自己的快照
// 重放，不会重新读取这里。
var builtinCatalog = []builtinCatalogEntry{
	{
		templateID:  BuiltinGoCodeReview,
		slug:        "go-code-review",
		name:        "Go 语言代码审查样例",
		description: "面向 Go 仓库的审查次序、专项检查与问题分级样例；只适用于 Go 代码。",
		revision:    1,
	},
}

type builtinResolver struct {
	fsys fs.FS
}

// NewBuiltinResolver 返回二进制内置的只读模板目录。
func NewBuiltinResolver() BuiltinResolver {
	return &builtinResolver{fsys: builtinAssets}
}

func (resolver *builtinResolver) ResolveBuiltin(templateID string) (ResolvedTemplate, error) {
	entry, ok := builtinEntry(templateID)
	if !ok {
		return ResolvedTemplate{}, ErrTemplateNotFound
	}
	files, err := readBuiltinFiles(resolver.fsys, entry.slug)
	if err != nil {
		return ResolvedTemplate{}, err
	}
	bundle, err := skillfile.Validate(files)
	if err != nil {
		return ResolvedTemplate{}, fmt.Errorf("%w: compiled builtin template %s is invalid: %v", ErrTemplateInvalid, templateID, err)
	}
	return ResolvedTemplate{
		TemplateID:  entry.templateID,
		Name:        entry.name,
		Slug:        entry.slug,
		Description: entry.description,
		Revision:    entry.revision,
		ContentHash: bundle.ContentHash,
		Source:      SourceBuiltin,
		Files:       bundle.Files,
	}, nil
}

func (resolver *builtinResolver) ListBuiltins() []ResolvedTemplate {
	templates := make([]ResolvedTemplate, 0, len(builtinCatalog))
	for _, entry := range builtinCatalog {
		templates = append(templates, ResolvedTemplate{
			TemplateID:  entry.templateID,
			Name:        entry.name,
			Slug:        entry.slug,
			Description: entry.description,
			Revision:    entry.revision,
			Source:      SourceBuiltin,
		})
	}
	return templates
}

func builtinEntry(templateID string) (builtinCatalogEntry, bool) {
	for _, entry := range builtinCatalog {
		if entry.templateID == templateID {
			return entry, true
		}
	}
	return builtinCatalogEntry{}, false
}

func readBuiltinFiles(fsys fs.FS, slug string) ([]skillfile.File, error) {
	root := path.Join("builtin", slug)
	var files []skillfile.File
	err := fs.WalkDir(fsys, root, func(filePath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		content, err := fs.ReadFile(fsys, filePath)
		if err != nil {
			return err
		}
		files = append(files, skillfile.File{
			Path:    strings.TrimPrefix(filePath, root+"/"),
			Content: string(content),
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read builtin review template %s: %w", slug, err)
	}
	return files, nil
}
