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
}

type templateReviewBundlePlanner struct {
	gate         ReviewTemplateGate
	templates    ReviewTemplateResolver
	repositories func(context.Context, *model.Task) (*registeredrepo.RegisteredRepository, error)
}

func NewReviewBundlePlanner(gate ReviewTemplateGate, templates ReviewTemplateResolver, repositories func(context.Context, *model.Task) (*registeredrepo.RegisteredRepository, error)) ReviewBundlePlanner {
	return &templateReviewBundlePlanner{gate: gate, templates: templates, repositories: repositories}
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
