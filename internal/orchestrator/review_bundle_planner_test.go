package orchestrator

import (
	"context"
	"errors"
	"strings"
	"testing"

	"sdlc-coordinator/internal/agent"
	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/registeredrepo"
	"sdlc-coordinator/internal/reviewtemplate"
	"sdlc-coordinator/internal/reviewtemplate/skillfile"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

type fakeReviewTemplateGate struct {
	enabled bool
	err     error
	calls   int
}

func (g *fakeReviewTemplateGate) ReviewTemplatesEnabled(context.Context) (bool, error) {
	g.calls++
	return g.enabled, g.err
}

type fakeReviewTemplateResolver struct {
	resolved reviewtemplate.ResolvedTemplate
	err      error
	calls    int
}

func (r *fakeReviewTemplateResolver) Resolve(_ context.Context, _ string) (reviewtemplate.ResolvedTemplate, error) {
	r.calls++
	return r.resolved, r.err
}

func plannerTask(templateID string) (*model.Task, *registeredrepo.RegisteredRepository) {
	repoID := "repo_1"
	task := &model.Task{TaskID: "task-1", Role: "ReviewerWorker", RepositoryID: &repoID}
	repo := &registeredrepo.RegisteredRepository{RepositoryID: repoID, ReviewTemplateID: templateID}
	return task, repo
}

func plannerBase() agent.TaskBundle {
	return agent.TaskBundle{
		TaskPackage:  agent.TaskPackage{TaskID: "task-1", RunID: "run-1"},
		ResultSchema: map[string]any{"type": "object"},
		Prompt:       "instruction\n\n执行现场：\n- 只读纪律\n\n结果提交方式（按顺序执行）：\n1. MCP\n任务包如下：\n```json\n{}\n```",
	}
}

func resolvedTemplateFixture() reviewtemplate.ResolvedTemplate {
	return reviewtemplate.ResolvedTemplate{
		TemplateID: "rtpl_1", Name: "Go 代码审查", Slug: "go-code-review",
		Revision: 2, ContentHash: "hash-2", Source: reviewtemplate.SourceTenant,
		Files: []skillfile.File{
			{Path: "SKILL.md", Content: "# Review\n\n见 [清单](reference/checklist.md)。\n"},
			{Path: "reference/checklist.md", Content: "# 清单\n"},
		},
	}
}

func TestReviewBundlePlannerAppliesTemplate(t *testing.T) {
	task, repo := plannerTask("rtpl_1")
	gate := &fakeReviewTemplateGate{enabled: true}
	resolver := &fakeReviewTemplateResolver{resolved: resolvedTemplateFixture()}
	planner := NewReviewBundlePlanner(gate, resolver, func(context.Context, *model.Task) (*registeredrepo.RegisteredRepository, error) {
		return repo, nil
	})

	bundle, decision, err := planner.PlanReviewBundle(context.Background(), task, &model.Run{RunID: "run-1"}, plannerBase())
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if decision.Mode != model.ReviewTemplateModeApplied || decision.TemplateID != "rtpl_1" ||
		decision.TemplateName != "Go 代码审查" || decision.TemplateRevision != 2 || decision.TemplateHash != "hash-2" {
		t.Fatalf("decision = %+v", decision)
	}
	if len(bundle.ExtraFiles) != 2 {
		t.Fatalf("extra files = %d, want 2", len(bundle.ExtraFiles))
	}
	if _, ok := bundle.ExtraFiles["review-skills/go-code-review/SKILL.md"]; !ok {
		t.Fatalf("extra files = %#v", bundle.ExtraFiles)
	}
	pointerIndex := strings.Index(bundle.Prompt, "审查方法模板")
	resultIndex := strings.Index(bundle.Prompt, "结果提交方式")
	fieldIndex := strings.Index(bundle.Prompt, "执行现场")
	if pointerIndex < 0 || resultIndex < 0 || fieldIndex < 0 || !(fieldIndex < pointerIndex && pointerIndex < resultIndex) {
		t.Fatalf("pointer placement is wrong:\n%s", bundle.Prompt)
	}
	if !strings.Contains(bundle.Prompt, "review-skills/go-code-review/SKILL.md") {
		t.Fatalf("pointer misses the entry path:\n%s", bundle.Prompt)
	}
}

func TestReviewBundlePlannerSkipsWithoutSwitchOrMount(t *testing.T) {
	task, repo := plannerTask("rtpl_1")
	resolver := &fakeReviewTemplateResolver{resolved: resolvedTemplateFixture()}

	disabled := &fakeReviewTemplateGate{enabled: false}
	bundle, decision, err := NewReviewBundlePlanner(disabled, resolver, func(context.Context, *model.Task) (*registeredrepo.RegisteredRepository, error) {
		return repo, nil
	}).PlanReviewBundle(context.Background(), task, &model.Run{RunID: "run-1"}, plannerBase())
	if err != nil || decision.Mode != model.ReviewTemplateModeGeneric {
		t.Fatalf("disabled: decision=%+v err=%v", decision, err)
	}
	if resolver.calls != 0 || len(bundle.ExtraFiles) != 0 {
		t.Fatalf("disabled planner touched the template: calls=%d files=%d", resolver.calls, len(bundle.ExtraFiles))
	}

	unmounted, freeRepo := plannerTask("")
	enabled := &fakeReviewTemplateGate{enabled: true}
	_, decision, err = NewReviewBundlePlanner(enabled, resolver, func(context.Context, *model.Task) (*registeredrepo.RegisteredRepository, error) {
		return freeRepo, nil
	}).PlanReviewBundle(context.Background(), task, &model.Run{RunID: "run-1"}, plannerBase())
	if err != nil || decision.Mode != model.ReviewTemplateModeGeneric {
		t.Fatalf("unmounted: decision=%+v err=%v", decision, err)
	}
	_ = unmounted
}

func TestReviewBundlePlannerFallsBackForUnavailableTemplate(t *testing.T) {
	task, repo := plannerTask("rtpl_1")
	gate := &fakeReviewTemplateGate{enabled: true}
	cases := []struct {
		name     string
		err      error
		resolved reviewtemplate.ResolvedTemplate
		reason   string
	}{
		{
			name:     "archived",
			err:      reviewtemplate.ErrTemplateArchived,
			resolved: reviewtemplate.ResolvedTemplate{TemplateID: "rtpl_1", Name: "Go 代码审查", Revision: 2, Source: reviewtemplate.SourceTenant},
			reason:   "模板已归档",
		},
		{
			name:   "not found",
			err:    reviewtemplate.ErrTemplateNotFound,
			reason: "模板不存在",
		},
		{
			name:     "invalid content",
			err:      reviewtemplate.ErrTemplateInvalid,
			resolved: reviewtemplate.ResolvedTemplate{TemplateID: "rtpl_1", Name: "Go 代码审查", Revision: 2, Source: reviewtemplate.SourceTenant},
			reason:   "模板内容不可用",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			resolver := &fakeReviewTemplateResolver{resolved: testCase.resolved, err: testCase.err}
			planner := NewReviewBundlePlanner(gate, resolver, func(context.Context, *model.Task) (*registeredrepo.RegisteredRepository, error) {
				return repo, nil
			})
			bundle, decision, err := planner.PlanReviewBundle(context.Background(), task, &model.Run{RunID: "run-1"}, plannerBase())
			if err != nil {
				t.Fatalf("fallback must not fail: %v", err)
			}
			if decision.Mode != model.ReviewTemplateModeFallback || decision.FallbackReason != testCase.reason {
				t.Fatalf("decision = %+v", decision)
			}
			if decision.TemplateID != "rtpl_1" {
				t.Fatalf("fallback lost the attempted template id: %+v", decision)
			}
			if len(bundle.ExtraFiles) != 0 || strings.Contains(bundle.Prompt, "审查方法模板") {
				t.Fatal("fallback must deliver the generic bundle")
			}
		})
	}
}

func TestReviewBundlePlannerPropagatesSystemFailures(t *testing.T) {
	task, repo := plannerTask("rtpl_1")
	base := plannerBase()
	repositories := func(context.Context, *model.Task) (*registeredrepo.RegisteredRepository, error) {
		return repo, nil
	}

	gateErr := errors.New("control plane down")
	if _, _, err := NewReviewBundlePlanner(&fakeReviewTemplateGate{err: gateErr}, &fakeReviewTemplateResolver{}, repositories).
		PlanReviewBundle(context.Background(), task, &model.Run{RunID: "run-1"}, base); !errors.Is(err, gateErr) {
		t.Fatalf("switch failure err = %v, want %v", err, gateErr)
	}

	resolveErr := errors.New("tenant db down")
	if _, _, err := NewReviewBundlePlanner(&fakeReviewTemplateGate{enabled: true}, &fakeReviewTemplateResolver{err: resolveErr}, repositories).
		PlanReviewBundle(context.Background(), task, &model.Run{RunID: "run-1"}, base); !errors.Is(err, resolveErr) {
		t.Fatalf("resolve failure err = %v, want %v", err, resolveErr)
	}
}

// TestReviewBundlePlannerPreflightMirrorsPlanFailureClasses 锁定预检与规划
// 的失败分类一致：系统级故障（开关、仓行、模板解析）在预检显性失败，让
// 派发层在 run 创建之前延后；业务态回退（归档/缺失/内容非法）不算预检失败。
func TestReviewBundlePlannerPreflightMirrorsPlanFailureClasses(t *testing.T) {
	task, repo := plannerTask("rtpl_1")
	repositories := func(context.Context, *model.Task) (*registeredrepo.RegisteredRepository, error) {
		return repo, nil
	}

	gateErr := errors.New("control plane down")
	gate := &fakeReviewTemplateGate{err: gateErr}
	if err := NewReviewBundlePlanner(gate, &fakeReviewTemplateResolver{}, repositories).
		PreflightReviewBundle(context.Background(), task); !errors.Is(err, gateErr) {
		t.Fatalf("switch failure err = %v, want %v", err, gateErr)
	}
	if gate.calls != 1 {
		t.Fatalf("gate calls = %d, want 1", gate.calls)
	}

	resolver := &fakeReviewTemplateResolver{resolved: resolvedTemplateFixture()}
	if err := NewReviewBundlePlanner(&fakeReviewTemplateGate{}, resolver, repositories).
		PreflightReviewBundle(context.Background(), task); err != nil {
		t.Fatalf("disabled switch preflight: %v", err)
	}
	if resolver.calls != 0 {
		t.Fatalf("disabled preflight resolved the template %d times, want 0", resolver.calls)
	}

	for _, businessErr := range []error{reviewtemplate.ErrTemplateArchived, reviewtemplate.ErrTemplateNotFound, reviewtemplate.ErrTemplateInvalid} {
		fallbackResolver := &fakeReviewTemplateResolver{err: businessErr}
		if err := NewReviewBundlePlanner(&fakeReviewTemplateGate{enabled: true}, fallbackResolver, repositories).
			PreflightReviewBundle(context.Background(), task); err != nil {
			t.Fatalf("business fallback %v must not fail preflight: %v", businessErr, err)
		}
	}

	resolveErr := errors.New("tenant db down")
	if err := NewReviewBundlePlanner(&fakeReviewTemplateGate{enabled: true}, &fakeReviewTemplateResolver{err: resolveErr}, repositories).
		PreflightReviewBundle(context.Background(), task); !errors.Is(err, resolveErr) {
		t.Fatalf("resolve failure err = %v, want %v", err, resolveErr)
	}

	repoErr := errors.New("repository store down")
	if err := NewReviewBundlePlanner(&fakeReviewTemplateGate{enabled: true}, &fakeReviewTemplateResolver{}, func(context.Context, *model.Task) (*registeredrepo.RegisteredRepository, error) {
		return nil, repoErr
	}).PreflightReviewBundle(context.Background(), task); !errors.Is(err, repoErr) {
		t.Fatalf("repository failure err = %v, want %v", err, repoErr)
	}
}

func TestReviewBundlePlannerLogsInvalidTemplateContent(t *testing.T) {
	task, repo := plannerTask("rtpl_1")
	gate := &fakeReviewTemplateGate{enabled: true}
	resolver := &fakeReviewTemplateResolver{
		resolved: reviewtemplate.ResolvedTemplate{TemplateID: "rtpl_1", Name: "Go 代码审查", Revision: 2, Source: reviewtemplate.SourceTenant},
		err:      reviewtemplate.ErrTemplateInvalid,
	}
	core, recorded := observer.New(zapcore.ErrorLevel)
	planner := NewReviewBundlePlanner(gate, resolver, func(context.Context, *model.Task) (*registeredrepo.RegisteredRepository, error) {
		return repo, nil
	}, WithReviewBundleLogger(zap.New(core)))

	_, decision, err := planner.PlanReviewBundle(context.Background(), task, &model.Run{RunID: "run-1"}, plannerBase())
	if err != nil || decision.Mode != model.ReviewTemplateModeFallback {
		t.Fatalf("plan = %+v err=%v", decision, err)
	}
	entries := recorded.All()
	if len(entries) != 1 || entries[0].Message != "review template content is invalid" {
		t.Fatalf("log entries = %+v", entries)
	}
	fields := entries[0].ContextMap()
	if fields["template_id"] != "rtpl_1" || fields["run_id"] != "run-1" || fields["task_id"] != "task-1" {
		t.Fatalf("log fields = %#v", fields)
	}
}
