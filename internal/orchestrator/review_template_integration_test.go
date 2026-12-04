package orchestrator

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/registeredrepo"
	"sdlc-coordinator/internal/reviewtemplate"
	"sdlc-coordinator/internal/reviewtemplate/skillfile"
	"sdlc-coordinator/internal/store"

	"gorm.io/gorm"
)

func openReviewTemplateIntegrationDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "tenant.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	if err := reviewtemplate.NewStore(db).Migrate(); err != nil {
		t.Fatalf("migrate templates: %v", err)
	}
	if err := registeredrepo.NewStore(db).Migrate(); err != nil {
		t.Fatalf("migrate repositories: %v", err)
	}
	return db
}

func TestTenantReviewTemplateSaveMountDispatchRestore(t *testing.T) {
	db := openReviewTemplateIntegrationDB(t)
	ctx := context.Background()
	service := reviewtemplate.NewService(db)
	created, err := service.Create(ctx, "admin", reviewtemplate.TemplateInput{
		Name:        "Go 中文审查",
		Description: "含中文文件与引用",
		Files: []skillfile.File{
			{Path: "SKILL.md", Content: "# 审查\n\n见 [清单](references/清单.md) 与 [脚本](scripts/run.sh)。\n"},
			{Path: "references/清单.md", Content: "# 中文清单\n"},
			{Path: "scripts/run.sh", Content: "echo ok\n"},
			{Path: "agents/openai.yaml", Content: "interface: {}\n"},
		},
	})
	if err != nil {
		t.Fatalf("save template: %v", err)
	}
	repo := &registeredrepo.RegisteredRepository{
		RepositoryID: "repo_cn", DisplayName: "中文仓库", Provider: "gitlab",
		BaseURL: "https://gitlab.example.com", PathWithNamespace: "group/cn",
		Status: registeredrepo.StatusEnabled, ReviewTemplateID: created.TemplateID,
	}
	if err := registeredrepo.NewStore(db).Create(ctx, repo); err != nil {
		t.Fatalf("mount template: %v", err)
	}

	task := &model.Task{TaskID: "task-cn", Role: "ReviewerWorker", RepositoryID: &repo.RepositoryID}
	planner := NewReviewBundlePlanner(
		&fakeReviewTemplateGate{enabled: true},
		service,
		func(context.Context, *model.Task) (*registeredrepo.RegisteredRepository, error) { return repo, nil },
	)
	bundle, decision, err := planner.PlanReviewBundle(ctx, task, &model.Run{RunID: "run-cn"}, plannerBase())
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if decision.Mode != model.ReviewTemplateModeApplied || decision.TemplateID != created.TemplateID ||
		decision.TemplateName != created.Name || decision.TemplateRevision != 1 {
		t.Fatalf("decision = %+v", decision)
	}
	entry := "review-skills/" + created.Slug + "/SKILL.md"
	if _, ok := bundle.ExtraFiles[entry]; !ok {
		t.Fatalf("extra files = %#v", bundle.ExtraFiles)
	}
	if !strings.Contains(bundle.Prompt, entry) {
		t.Fatalf("prompt misses entry path:\n%s", bundle.Prompt)
	}

	if err := service.Archive(ctx, "admin", created.TemplateID); err != nil {
		t.Fatalf("archive: %v", err)
	}
	fallbackBundle, fallback, err := planner.PlanReviewBundle(ctx, task, &model.Run{RunID: "run-fallback"}, plannerBase())
	if err != nil {
		t.Fatalf("plan while archived: %v", err)
	}
	if fallback.Mode != model.ReviewTemplateModeFallback || fallback.FallbackReason != "模板已归档" {
		t.Fatalf("fallback = %+v", fallback)
	}
	if len(fallbackBundle.ExtraFiles) != 0 || strings.Contains(fallbackBundle.Prompt, "审查方法模板") {
		t.Fatalf("fallback bundle still carries the template")
	}

	if err := service.Restore(ctx, "admin", created.TemplateID); err != nil {
		t.Fatalf("restore: %v", err)
	}
	_, restored, err := planner.PlanReviewBundle(ctx, task, &model.Run{RunID: "run-restored"}, plannerBase())
	if err != nil {
		t.Fatalf("plan after restore: %v", err)
	}
	if restored.Mode != model.ReviewTemplateModeApplied {
		t.Fatalf("restored decision = %+v", restored)
	}
}
