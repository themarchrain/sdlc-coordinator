package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"sdlc-coordinator/internal/agent"
	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/registeredrepo"
	"sdlc-coordinator/internal/reviewtemplate"

	"go.uber.org/zap"
)

// ReviewTemplateGate reads the shared, hot review-template switch.
type ReviewTemplateGate interface {
	ReviewTemplatesEnabled(ctx context.Context) (bool, error)
}

// ReviewTemplateResolver resolves one tenant or builtin template package.
type ReviewTemplateResolver interface {
	Resolve(ctx context.Context, templateID string) (reviewtemplate.ResolvedTemplate, error)
}

// ReviewBundlePlanner decides the reviewer bundle for a pending run before the
// first delivery. It never treats system failures as a generic fallback.
type ReviewBundlePlanner interface {
	PlanReviewBundle(ctx context.Context, task *model.Task, run *model.Run, base agent.TaskBundle) (agent.TaskBundle, model.ReviewBundleDecision, error)
	// PreflightReviewBundle 复演规划中的纯读段（开关、仓行、模板解析），在
	// run 创建之前暴露系统级故障。归档/缺失/内容非法是业务态回退，不算
	// 预检失败。
	PreflightReviewBundle(ctx context.Context, task *model.Task) error
}

type templateReviewBundlePlanner struct {
	gate         ReviewTemplateGate
	templates    ReviewTemplateResolver
	repositories func(context.Context, *model.Task) (*registeredrepo.RegisteredRepository, error)
	logger       *zap.Logger
}

type ReviewBundlePlannerOption func(*templateReviewBundlePlanner)

// WithReviewBundleLogger 注入坏模板数据的错误日志出口（装配期调用）。
func WithReviewBundleLogger(logger *zap.Logger) ReviewBundlePlannerOption {
	return func(planner *templateReviewBundlePlanner) {
		planner.logger = logger
	}
}

func NewReviewBundlePlanner(gate ReviewTemplateGate, templates ReviewTemplateResolver, repositories func(context.Context, *model.Task) (*registeredrepo.RegisteredRepository, error), options ...ReviewBundlePlannerOption) ReviewBundlePlanner {
	planner := &templateReviewBundlePlanner{gate: gate, templates: templates, repositories: repositories}
	for _, option := range options {
		option(planner)
	}
	return planner
}

// PreflightReviewBundle 在 run 创建之前复演 PlanReviewBundle 的纯读段：
// 开关读失败、仓行读失败或模板解析的系统错误在这里显性失败，派发层据此
// 把本轮按延后处理，而不是在 run 已创建、工作区已 clone 之后烧掉尝试额度。
// 规划本身仍在 pin 前照常执行，以当时读值为准。
func (p *templateReviewBundlePlanner) PreflightReviewBundle(ctx context.Context, task *model.Task) error {
	enabled, err := p.gate.ReviewTemplatesEnabled(ctx)
	if err != nil {
		return fmt.Errorf("read review template switch: %w", err)
	}
	if !enabled {
		return nil
	}
	repo, err := p.repositories(ctx, task)
	if err != nil {
		return err
	}
	templateID := strings.TrimSpace(repo.ReviewTemplateID)
	if templateID == "" {
		return nil
	}
	if _, err := p.templates.Resolve(ctx, templateID); err != nil {
		switch {
		case errors.Is(err, reviewtemplate.ErrTemplateArchived),
			errors.Is(err, reviewtemplate.ErrTemplateNotFound),
			errors.Is(err, reviewtemplate.ErrTemplateInvalid):
			return nil
		default:
			return fmt.Errorf("resolve review template %s: %w", templateID, err)
		}
	}
	return nil
}

func (p *templateReviewBundlePlanner) PlanReviewBundle(ctx context.Context, task *model.Task, run *model.Run, base agent.TaskBundle) (agent.TaskBundle, model.ReviewBundleDecision, error) {
	decision := model.ReviewBundleDecision{Mode: model.ReviewTemplateModeGeneric}
	enabled, err := p.gate.ReviewTemplatesEnabled(ctx)
	if err != nil {
		return base, decision, fmt.Errorf("read review template switch: %w", err)
	}
	if !enabled {
		return base, decision, nil
	}
	repo, err := p.repositories(ctx, task)
	if err != nil {
		return base, decision, err
	}
	templateID := strings.TrimSpace(repo.ReviewTemplateID)
	if templateID == "" {
		return base, decision, nil
	}

	resolved, err := p.templates.Resolve(ctx, templateID)
	if err != nil {
		switch {
		case errors.Is(err, reviewtemplate.ErrTemplateArchived):
			return base, fallbackDecision(templateID, resolved, "模板已归档"), nil
		case errors.Is(err, reviewtemplate.ErrTemplateNotFound):
			return base, fallbackDecision(templateID, resolved, "模板不存在"), nil
		case errors.Is(err, reviewtemplate.ErrTemplateInvalid):
			p.logInvalidTemplate(task, run, templateID, err)
			return base, fallbackDecision(templateID, resolved, "模板内容不可用"), nil
		default:
			return base, decision, fmt.Errorf("resolve review template %s: %w", templateID, err)
		}
	}

	pointer, files, err := agent.RenderSkill(agent.SkillBundle{
		Name: resolved.Name, Description: resolved.Description, Slug: resolved.Slug,
		Version: resolved.Revision, Files: resolved.Files,
	})
	if err != nil {
		p.logInvalidTemplate(task, run, templateID, err)
		return base, fallbackDecision(templateID, resolved, "模板内容不可用"), nil
	}
	prompt, err := insertReviewSkillPointer(base.Prompt, pointer)
	if err != nil {
		return base, decision, err
	}
	base.Prompt = prompt
	base.ExtraFiles = files
	decision = model.ReviewBundleDecision{
		Mode:             model.ReviewTemplateModeApplied,
		TemplateID:       resolved.TemplateID,
		TemplateName:     resolved.Name,
		TemplateRevision: resolved.Revision,
		TemplateHash:     resolved.ContentHash,
	}
	return base, decision, nil
}

func (p *templateReviewBundlePlanner) logInvalidTemplate(task *model.Task, run *model.Run, templateID string, cause error) {
	if p.logger == nil {
		return
	}
	fields := []zap.Field{
		zap.String("template_id", templateID),
		zap.NamedError("error", cause),
	}
	if task != nil {
		fields = append(fields, zap.String("task_id", task.TaskID))
	}
	if run != nil {
		fields = append(fields, zap.String("run_id", run.RunID))
	}
	p.logger.Error("review template content is invalid", fields...)
}

func fallbackDecision(attemptedID string, resolved reviewtemplate.ResolvedTemplate, reason string) model.ReviewBundleDecision {
	templateID := strings.TrimSpace(resolved.TemplateID)
	if templateID == "" {
		templateID = attemptedID
	}
	return model.ReviewBundleDecision{
		Mode:             model.ReviewTemplateModeFallback,
		TemplateID:       templateID,
		TemplateName:     resolved.Name,
		TemplateRevision: resolved.Revision,
		TemplateHash:     resolved.ContentHash,
		FallbackReason:   reason,
	}
}

// insertReviewSkillPointer places the pointer block between the execution
// scene and the result submission policy, so the template can change how to
// review but never how to run or submit.
func insertReviewSkillPointer(prompt, pointer string) (string, error) {
	const marker = "\n结果提交方式"
	index := strings.Index(prompt, marker)
	if index < 0 {
		return "", errors.New("reviewer prompt has no result submission section")
	}
	return prompt[:index] + pointer + prompt[index:], nil
}
