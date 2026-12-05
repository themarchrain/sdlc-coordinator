package reviewtemplate

import (
	"context"
	"errors"
	"strings"
	"testing"

	"sdlc-coordinator/internal/registeredrepo"
	"sdlc-coordinator/internal/reviewtemplate/skillfile"
	"sdlc-coordinator/internal/store"

	"gorm.io/gorm"
)

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	name := strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())
	db, err := store.Open("file:" + name + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	return db
}

func openTestService(t *testing.T, opts ...ServiceOption) (*Service, *gorm.DB) {
	t.Helper()
	db := openTestDB(t)
	if err := registeredrepo.NewStore(db).Migrate(); err != nil {
		t.Fatalf("migrate repositories: %v", err)
	}
	service := NewService(db, opts...)
	if err := service.Migrate(); err != nil {
		t.Fatalf("migrate review templates: %v", err)
	}
	return service, db
}

func sampleFiles(marker string) []skillfile.File {
	return []skillfile.File{
		{Path: "SKILL.md", Content: "# Review " + marker + "\n\n见 [检查清单](reference/checklist.md)。\n"},
		{Path: "reference/checklist.md", Content: "# 清单 " + marker + "\n"},
	}
}

func TestReviewTemplateRevisionConflict(t *testing.T) {
	service, db := openTestService(t)
	ctx := context.Background()

	created, err := service.Create(ctx, "admin@example.com", TemplateInput{Name: "Go 代码审查", Files: sampleFiles("v1")})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.CurrentRevision != 1 {
		t.Fatalf("revision = %d, want 1", created.CurrentRevision)
	}

	updated, err := service.Update(ctx, "admin@example.com", created.TemplateID, 1, TemplateInput{Name: "Go 代码审查", Files: sampleFiles("v2")})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.CurrentRevision != 2 {
		t.Fatalf("revision = %d, want 2", updated.CurrentRevision)
	}

	other := NewService(db)
	if _, err := other.Update(ctx, "second@example.com", created.TemplateID, 1, TemplateInput{Name: "Go 代码审查", Files: sampleFiles("v3")}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale update err = %v, want ErrRevisionConflict", err)
	}

	detail, err := service.Get(ctx, created.TemplateID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if detail.CurrentRevision != 2 {
		t.Fatalf("revision after conflict = %d, want 2", detail.CurrentRevision)
	}
	if !strings.Contains(detail.Files[0].Content, "v2") {
		t.Fatalf("revision content = %q, want v2", detail.Files[0].Content)
	}
}

func TestReviewTemplateResolve(t *testing.T) {
	service, db := openTestService(t)
	ctx := context.Background()

	created, err := service.Create(ctx, "admin@example.com", TemplateInput{Name: "Go 代码审查", Files: sampleFiles("v1")})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	resolved, err := service.Resolve(ctx, created.TemplateID)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if resolved.TemplateID != created.TemplateID || resolved.Name != "Go 代码审查" || resolved.Revision != 1 || resolved.Source != SourceTenant {
		t.Fatalf("resolved = %+v", resolved)
	}
	wantHash, err := skillfile.Validate(sampleFiles("v1"))
	if err != nil {
		t.Fatalf("validate fixture: %v", err)
	}
	if resolved.ContentHash != wantHash.ContentHash {
		t.Fatalf("hash = %q, want %q", resolved.ContentHash, wantHash.ContentHash)
	}
	if resolved.Files[0].Path != skillfile.EntryPath {
		t.Fatalf("first file = %q, want entry", resolved.Files[0].Path)
	}

	if _, err := service.Resolve(ctx, "rtpl_missing"); !errors.Is(err, ErrTemplateNotFound) {
		t.Fatalf("missing err = %v, want ErrTemplateNotFound", err)
	}

	if err := service.Archive(ctx, "admin@example.com", created.TemplateID); err != nil {
		t.Fatalf("archive: %v", err)
	}
	if _, err := service.Resolve(ctx, created.TemplateID); !errors.Is(err, ErrTemplateArchived) {
		t.Fatalf("archived resolve err = %v, want ErrTemplateArchived", err)
	}
	if _, err := service.Get(ctx, created.TemplateID); err != nil {
		t.Fatalf("archived get: %v", err)
	}
	if err := service.Restore(ctx, "admin@example.com", created.TemplateID); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, err := service.Resolve(ctx, created.TemplateID); err != nil {
		t.Fatalf("resolve after restore: %v", err)
	}

	if err := db.Exec("UPDATE review_template_revisions SET files = ? WHERE template_id = ?", "not-json", created.TemplateID).Error; err != nil {
		t.Fatalf("corrupt revision: %v", err)
	}
	if _, err := service.Resolve(ctx, created.TemplateID); !errors.Is(err, ErrTemplateInvalid) {
		t.Fatalf("corrupt resolve err = %v, want ErrTemplateInvalid", err)
	}
}

func TestReviewTemplateListMounts(t *testing.T) {
	service, db := openTestService(t)
	ctx := context.Background()
	repoStore := registeredrepo.NewStore(db)

	first, err := service.Create(ctx, "admin", TemplateInput{Name: "First", Files: sampleFiles("first")})
	if err != nil {
		t.Fatalf("create first: %v", err)
	}
	second, err := service.Create(ctx, "admin", TemplateInput{Name: "Second", Files: sampleFiles("second")})
	if err != nil {
		t.Fatalf("create second: %v", err)
	}

	repos := []*registeredrepo.RegisteredRepository{
		testRepo("repo_a1", "group/a1", first.TemplateID),
		testRepo("repo_a2", "group/a2", first.TemplateID),
		testRepo("repo_b1", "group/b1", second.TemplateID),
		testRepo("repo_free", "group/free", ""),
	}
	for _, repo := range repos {
		if err := repoStore.Create(ctx, repo); err != nil {
			t.Fatalf("create repo %s: %v", repo.RepositoryID, err)
		}
	}

	summaries, err := service.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	counts := map[string]int64{}
	for _, summary := range summaries {
		counts[summary.TemplateID] = summary.MountedRepositories
	}
	if counts[first.TemplateID] != 2 || counts[second.TemplateID] != 1 {
		t.Fatalf("mount counts = %+v, want first=2 second=1", counts)
	}

	mounted, err := service.MountedRepositories(ctx, first.TemplateID)
	if err != nil {
		t.Fatalf("mounted repositories: %v", err)
	}
	if len(mounted) != 2 || mounted[0].RepositoryID != "repo_a1" || mounted[1].RepositoryID != "repo_a2" {
		t.Fatalf("mounted = %+v", mounted)
	}
	if mounted[0].DisplayName == "" || mounted[0].PathWithNamespace == "" {
		t.Fatalf("mounted row missing display fields: %+v", mounted[0])
	}
}

func TestReviewTemplateDuplicate(t *testing.T) {
	service, _ := openTestService(t)
	ctx := context.Background()

	created, err := service.Create(ctx, "admin", TemplateInput{Name: "Original", Files: sampleFiles("v1")})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := service.Update(ctx, "admin", created.TemplateID, 1, TemplateInput{Name: "Original", Files: sampleFiles("v2")}); err != nil {
		t.Fatalf("update: %v", err)
	}

	copied, err := service.Duplicate(ctx, "admin", created.TemplateID, "Copy")
	if err != nil {
		t.Fatalf("duplicate: %v", err)
	}
	if copied.TemplateID == created.TemplateID {
		t.Fatal("duplicate reused the template id")
	}
	if copied.CurrentRevision != 1 {
		t.Fatalf("copy revision = %d, want 1", copied.CurrentRevision)
	}
	original, err := service.Resolve(ctx, created.TemplateID)
	if err != nil {
		t.Fatalf("resolve original: %v", err)
	}
	copyResolved, err := service.Resolve(ctx, copied.TemplateID)
	if err != nil {
		t.Fatalf("resolve copy: %v", err)
	}
	if copyResolved.ContentHash != original.ContentHash {
		t.Fatalf("copy hash = %q, want current revision hash %q", copyResolved.ContentHash, original.ContentHash)
	}
	if !strings.Contains(copyResolved.Files[0].Content, "v2") {
		t.Fatalf("copy content = %q, want current revision v2", copyResolved.Files[0].Content)
	}

	if _, err := service.Duplicate(ctx, "admin", created.TemplateID, "  "); !errors.Is(err, ErrInvalidName) {
		t.Fatalf("blank duplicate name err = %v, want ErrInvalidName", err)
	}
}

func TestReviewTemplateSlug(t *testing.T) {
	service, _ := openTestService(t)
	ctx := context.Background()

	goTemplate, err := service.Create(ctx, "admin", TemplateInput{Name: "Go 代码审查", Files: sampleFiles("go")})
	if err != nil {
		t.Fatalf("create go template: %v", err)
	}
	if !strings.HasPrefix(goTemplate.Slug, "go-") || !strings.HasSuffix(goTemplate.Slug, "-"+lastSix(goTemplate.TemplateID)) {
		t.Fatalf("slug = %q", goTemplate.Slug)
	}

	chinese, err := service.Create(ctx, "admin", TemplateInput{Name: "审查", Files: sampleFiles("cn")})
	if err != nil {
		t.Fatalf("create chinese template: %v", err)
	}
	if want := "tpl-" + lastSix(chinese.TemplateID); chinese.Slug != want {
		t.Fatalf("slug = %q, want %q", chinese.Slug, want)
	}

	longName := strings.Repeat("a", 200)
	longTemplate, err := service.Create(ctx, "admin", TemplateInput{Name: longName, Files: sampleFiles("long")})
	if err != nil {
		t.Fatalf("create long template: %v", err)
	}
	if len(longTemplate.Slug) > 64 {
		t.Fatalf("slug length = %d, want <= 64", len(longTemplate.Slug))
	}

	renamed, err := service.Update(ctx, "admin", chinese.TemplateID, 1, TemplateInput{Name: "安全审查", Files: sampleFiles("cn2")})
	if err != nil {
		t.Fatalf("rename: %v", err)
	}
	if renamed.TemplateID != chinese.TemplateID {
		t.Fatal("rename changed the template id")
	}
	if want := "tpl-" + lastSix(chinese.TemplateID); renamed.Slug != want {
		t.Fatalf("renamed slug = %q, want %q", renamed.Slug, want)
	}
}

type fakeBuiltinResolver struct {
	templates []ResolvedTemplate
}

func (f fakeBuiltinResolver) ResolveBuiltin(templateID string) (ResolvedTemplate, error) {
	for _, template := range f.templates {
		if template.TemplateID == templateID {
			return template, nil
		}
	}
	return ResolvedTemplate{}, ErrTemplateNotFound
}

func (f fakeBuiltinResolver) ListBuiltins() []ResolvedTemplate {
	return f.templates
}

func TestBuiltinTemplateResolveAndList(t *testing.T) {
	builtin := ResolvedTemplate{
		TemplateID:  "builtin:go-code-review",
		Name:        "Go 语言样例",
		Slug:        "go-code-review",
		Revision:    1,
		ContentHash: "hash",
		Source:      SourceBuiltin,
		Files:       []skillfile.File{{Path: skillfile.EntryPath, Content: "# Go\n"}},
	}
	service, db := openTestService(t, WithBuiltinResolver(fakeBuiltinResolver{templates: []ResolvedTemplate{builtin}}))
	ctx := context.Background()

	resolved, err := service.Resolve(ctx, builtin.TemplateID)
	if err != nil {
		t.Fatalf("resolve builtin: %v", err)
	}
	if resolved.Source != SourceBuiltin || resolved.Revision != 1 {
		t.Fatalf("resolved = %+v", resolved)
	}
	if _, err := service.Resolve(ctx, "builtin:missing"); !errors.Is(err, ErrTemplateNotFound) {
		t.Fatalf("unknown builtin err = %v, want ErrTemplateNotFound", err)
	}

	if err := registeredrepo.NewStore(db).Create(ctx, testRepo("repo_builtin", "group/builtin", builtin.TemplateID)); err != nil {
		t.Fatalf("create repo: %v", err)
	}
	summaries, err := service.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(summaries) != 1 || summaries[0].Source != SourceBuiltin || summaries[0].MountedRepositories != 1 {
		t.Fatalf("summaries = %+v", summaries)
	}
}

func testRepo(repositoryID, path, templateID string) *registeredrepo.RegisteredRepository {
	return &registeredrepo.RegisteredRepository{
		RepositoryID:      repositoryID,
		DisplayName:       path,
		Provider:          "gitlab",
		BaseURL:           "https://gitlab.example.com",
		CodeHostProjectID: "pid-" + repositoryID,
		PathWithNamespace: path,
		Status:            registeredrepo.StatusEnabled,
		ReviewTemplateID:  templateID,
	}
}

func TestSchemaVersionCoversReviewTemplates(t *testing.T) {
	if store.SchemaVersion < 15 {
		t.Fatalf("schema version = %d, want at least 15 for review templates", store.SchemaVersion)
	}
}

func TestReviewTemplateLargeRevisionRoundTrip(t *testing.T) {
	service, _ := openTestService(t)
	ctx := context.Background()
	big := strings.Repeat("审查说明\n", 20000)
	created, err := service.Create(ctx, "admin", TemplateInput{Name: "Large", Files: []skillfile.File{{Path: skillfile.EntryPath, Content: big}}})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	resolved, err := service.Resolve(ctx, created.TemplateID)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if resolved.Files[0].Content != big {
		t.Fatalf("content length = %d, want %d", len(resolved.Files[0].Content), len(big))
	}
}
