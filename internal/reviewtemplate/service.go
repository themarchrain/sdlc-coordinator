package reviewtemplate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/registeredrepo"
	"sdlc-coordinator/internal/reviewtemplate/skillfile"
	datastore "sdlc-coordinator/internal/store"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Service struct {
	store    *Store
	repos    *registeredrepo.Store
	builtins BuiltinResolver
}

type ServiceOption func(*Service)

func WithBuiltinResolver(resolver BuiltinResolver) ServiceOption {
	return func(service *Service) {
		service.builtins = resolver
	}
}

func NewService(db *gorm.DB, opts ...ServiceOption) *Service {
	service := &Service{store: NewStore(db), repos: registeredrepo.NewStore(db)}
	for _, opt := range opts {
		if opt != nil {
			opt(service)
		}
	}
	return service
}

func (s *Service) Migrate() error {
	return s.store.Migrate()
}

func (s *Service) Create(ctx context.Context, actor string, input TemplateInput) (*ReviewTemplate, error) {
	name, description, err := validateInput(input)
	if err != nil {
		return nil, err
	}
	bundle, err := skillfile.Validate(input.Files)
	if err != nil {
		return nil, err
	}
	filesJSON, err := json.Marshal(bundle.Files)
	if err != nil {
		return nil, fmt.Errorf("encode review template files: %w", err)
	}

	for attempt := 0; attempt < 3; attempt++ {
		templateID := model.NewID("rtpl")
		template := &ReviewTemplate{
			TemplateID:      templateID,
			Slug:            SlugFor(name, templateID),
			Name:            name,
			Description:     description,
			Status:          StatusPublished,
			CurrentRevision: 1,
			CreatedBy:       actor,
			UpdatedBy:       actor,
		}
		revision := &ReviewTemplateRevision{
			TemplateID:  templateID,
			Revision:    1,
			FilesJSON:   string(filesJSON),
			ContentHash: bundle.ContentHash,
			Note:        input.Note,
			CreatedBy:   actor,
		}
		err := s.store.Create(ctx, template, revision)
		if err == nil {
			return template, nil
		}
		if datastore.IsDuplicateKey(err) && attempt < 2 {
			continue
		}
		if datastore.IsDuplicateKey(err) {
			return nil, ErrNameConflict
		}
		return nil, err
	}
	return nil, ErrNameConflict
}

func (s *Service) Update(ctx context.Context, actor, templateID string, baseRevision int, input TemplateInput) (*ReviewTemplate, error) {
	if strings.HasPrefix(templateID, "builtin:") {
		return nil, ErrBuiltinReadOnly
	}
	existing, err := s.store.Get(ctx, templateID)
	if err != nil {
		return nil, err
	}
	name, description, err := validateInput(input)
	if err != nil {
		return nil, err
	}
	bundle, err := skillfile.Validate(input.Files)
	if err != nil {
		return nil, err
	}
	filesJSON, err := json.Marshal(bundle.Files)
	if err != nil {
		return nil, fmt.Errorf("encode review template files: %w", err)
	}
	nextRevision := baseRevision + 1
	now := time.Now().UTC()
	slug := SlugFor(name, templateID)
	updates := map[string]any{
		"name":             name,
		"description":      description,
		"slug":             slug,
		"current_revision": nextRevision,
		"updated_by":       actor,
		"updated_at":       now,
	}
	revision := &ReviewTemplateRevision{
		TemplateID:  templateID,
		Revision:    nextRevision,
		FilesJSON:   string(filesJSON),
		ContentHash: bundle.ContentHash,
		Note:        input.Note,
		CreatedBy:   actor,
	}
	if err := s.store.Update(ctx, templateID, baseRevision, updates, revision); err != nil {
		if datastore.IsDuplicateKey(err) {
			return nil, ErrNameConflict
		}
		return nil, err
	}
	existing.Name = name
	existing.Description = description
	existing.Slug = slug
	existing.CurrentRevision = nextRevision
	existing.UpdatedBy = actor
	existing.UpdatedAt = now
	return existing, nil
}

func (s *Service) Get(ctx context.Context, templateID string) (*TemplateDetail, error) {
	if strings.HasPrefix(templateID, "builtin:") {
		resolved, err := s.Resolve(ctx, templateID)
		if err != nil {
			return nil, err
		}
		return &TemplateDetail{
			ReviewTemplate: ReviewTemplate{
				TemplateID:      resolved.TemplateID,
				Slug:            resolved.Slug,
				Name:            resolved.Name,
				Description:     resolved.Description,
				Status:          StatusPublished,
				CurrentRevision: resolved.Revision,
			},
			Files: resolved.Files,
		}, nil
	}
	template, err := s.store.Get(ctx, templateID)
	if err != nil {
		return nil, err
	}
	files, err := s.currentFiles(ctx, template)
	if err != nil {
		return nil, err
	}
	return &TemplateDetail{ReviewTemplate: *template, Files: files}, nil
}

func (s *Service) List(ctx context.Context) ([]TemplateSummary, error) {
	templates, err := s.store.List(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := s.repos.CountsByReviewTemplateID(ctx)
	if err != nil {
		return nil, err
	}
	summaries := make([]TemplateSummary, 0, len(templates))
	for _, template := range templates {
		summaries = append(summaries, TemplateSummary{
			TemplateID:          template.TemplateID,
			Name:                template.Name,
			Slug:                template.Slug,
			Source:              SourceTenant,
			Status:              template.Status,
			CurrentRevision:     template.CurrentRevision,
			UpdatedAt:           template.UpdatedAt,
			MountedRepositories: counts[template.TemplateID],
		})
	}
	if s.builtins != nil {
		for _, builtin := range s.builtins.ListBuiltins() {
			summaries = append(summaries, TemplateSummary{
				TemplateID:          builtin.TemplateID,
				Name:                builtin.Name,
				Slug:                builtin.Slug,
				Source:              SourceBuiltin,
				Status:              StatusPublished,
				CurrentRevision:     builtin.Revision,
				MountedRepositories: counts[builtin.TemplateID],
			})
		}
	}
	return summaries, nil
}

func (s *Service) Resolve(ctx context.Context, templateID string) (ResolvedTemplate, error) {
	if strings.HasPrefix(templateID, "builtin:") {
		if s.builtins == nil {
			return ResolvedTemplate{}, ErrTemplateNotFound
		}
		resolved, err := s.builtins.ResolveBuiltin(templateID)
		if err != nil {
			return ResolvedTemplate{}, err
		}
		if resolved.Source == "" {
			resolved.Source = SourceBuiltin
		}
		return resolved, nil
	}
	template, err := s.store.Get(ctx, templateID)
	if err != nil {
		return ResolvedTemplate{}, err
	}
	partial := ResolvedTemplate{
		TemplateID:  template.TemplateID,
		Name:        template.Name,
		Slug:        template.Slug,
		Description: template.Description,
		Revision:    template.CurrentRevision,
		Source:      SourceTenant,
	}
	if template.Status == StatusArchived {
		return partial, ErrTemplateArchived
	}
	revision, err := s.store.Revision(ctx, templateID, template.CurrentRevision)
	if err != nil {
		return partial, err
	}
	files, err := decodeFiles(revision.FilesJSON)
	if err != nil {
		partial.ContentHash = revision.ContentHash
		return partial, err
	}
	return ResolvedTemplate{
		TemplateID:  template.TemplateID,
		Name:        template.Name,
		Slug:        template.Slug,
		Description: template.Description,
		Revision:    revision.Revision,
		ContentHash: revision.ContentHash,
		Source:      SourceTenant,
		Files:       files,
	}, nil
}

func (s *Service) Archive(ctx context.Context, actor, templateID string) error {
	if strings.HasPrefix(templateID, "builtin:") {
		return ErrBuiltinReadOnly
	}
	return s.store.SetStatus(ctx, templateID, StatusArchived, actor, time.Now().UTC())
}

func (s *Service) Restore(ctx context.Context, actor, templateID string) error {
	if strings.HasPrefix(templateID, "builtin:") {
		return ErrBuiltinReadOnly
	}
	return s.store.SetStatus(ctx, templateID, StatusPublished, actor, time.Now().UTC())
}

func (s *Service) Duplicate(ctx context.Context, actor, templateID, newName string) (*ReviewTemplate, error) {
	if strings.HasPrefix(templateID, "builtin:") {
		resolved, err := s.Resolve(ctx, templateID)
		if err != nil {
			return nil, err
		}
		return s.Create(ctx, actor, TemplateInput{
			Name:        newName,
			Description: resolved.Description,
			Note:        "duplicated from " + resolved.TemplateID,
			Files:       resolved.Files,
		})
	}
	source, err := s.store.Get(ctx, templateID)
	if err != nil {
		return nil, err
	}
	files, err := s.currentFiles(ctx, source)
	if err != nil {
		return nil, err
	}
	return s.Create(ctx, actor, TemplateInput{
		Name:        newName,
		Description: source.Description,
		Note:        "duplicated from " + source.TemplateID,
		Files:       files,
	})
}

// GuardReviewTemplateMount 在仓库行写入的同一事务内复验目标模板：
// MySQL 行锁把绑定与归档并发序列化；已归档模板只允许保留旧挂载，
// 新增挂载一律拒绝。空 ID 表示解除挂载，不查模板。
func (s *Service) GuardReviewTemplateMount(ctx context.Context, tx *gorm.DB, templateID, currentMount string) error {
	if templateID == "" {
		return nil
	}
	if strings.HasPrefix(templateID, "builtin:") {
		if s.builtins == nil {
			return ErrTemplateNotFound
		}
		_, err := s.builtins.ResolveBuiltin(templateID)
		return err
	}
	var template ReviewTemplate
	query := tx.WithContext(ctx)
	if tx.Dialector.Name() == "mysql" {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	if err := query.Where("template_id = ?", templateID).Take(&template).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrTemplateNotFound
		}
		return fmt.Errorf("lock review template %s: %w", templateID, err)
	}
	if template.Status == StatusArchived && templateID != currentMount {
		return ErrTemplateArchived
	}
	return nil
}

func (s *Service) MountedRepositories(ctx context.Context, templateID string) ([]MountedRepository, error) {
	repos, err := s.repos.ListByReviewTemplateID(ctx, templateID)
	if err != nil {
		return nil, err
	}
	mounted := make([]MountedRepository, 0, len(repos))
	for _, repo := range repos {
		mounted = append(mounted, MountedRepository{
			RepositoryID:      repo.RepositoryID,
			DisplayName:       repo.DisplayName,
			PathWithNamespace: repo.PathWithNamespace,
		})
	}
	return mounted, nil
}

func (s *Service) currentFiles(ctx context.Context, template *ReviewTemplate) ([]skillfile.File, error) {
	revision, err := s.store.Revision(ctx, template.TemplateID, template.CurrentRevision)
	if err != nil {
		return nil, err
	}
	return decodeFiles(revision.FilesJSON)
}

func decodeFiles(raw string) ([]skillfile.File, error) {
	var files []skillfile.File
	if err := json.Unmarshal([]byte(raw), &files); err != nil {
		return nil, fmt.Errorf("%w: stored files are not readable", ErrTemplateInvalid)
	}
	bundle, err := skillfile.Validate(files)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTemplateInvalid, err)
	}
	return bundle.Files, nil
}

func validateInput(input TemplateInput) (string, string, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" || utf8.RuneCountInString(name) > maxNameRunes {
		return "", "", ErrInvalidName
	}
	description := strings.TrimSpace(input.Description)
	if utf8.RuneCountInString(description) > maxDescriptionRunes {
		return "", "", ErrInvalidDescription
	}
	return name, description, nil
}
