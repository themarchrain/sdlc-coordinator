package reviewtemplate

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
)

type Store struct {
	db *gorm.DB
}

func NewStore(db *gorm.DB) *Store {
	return &Store{db: db}
}

func (s *Store) Migrate() error {
	if err := s.db.AutoMigrate(&ReviewTemplate{}, &ReviewTemplateRevision{}); err != nil {
		return fmt.Errorf("migrate review templates: %w", err)
	}
	return nil
}

func (s *Store) Create(ctx context.Context, template *ReviewTemplate, revision *ReviewTemplateRevision) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(template).Error; err != nil {
			return fmt.Errorf("create review template: %w", err)
		}
		if err := tx.Create(revision).Error; err != nil {
			return fmt.Errorf("create review template revision: %w", err)
		}
		return nil
	})
}

func (s *Store) Get(ctx context.Context, templateID string) (*ReviewTemplate, error) {
	var template ReviewTemplate
	err := s.db.WithContext(ctx).Where("template_id = ?", templateID).First(&template).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrTemplateNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get review template: %w", err)
	}
	return &template, nil
}

func (s *Store) List(ctx context.Context) ([]ReviewTemplate, error) {
	var templates []ReviewTemplate
	if err := s.db.WithContext(ctx).Order("updated_at DESC").Order("id DESC").Find(&templates).Error; err != nil {
		return nil, fmt.Errorf("list review templates: %w", err)
	}
	return templates, nil
}

func (s *Store) Revision(ctx context.Context, templateID string, revision int) (*ReviewTemplateRevision, error) {
	var record ReviewTemplateRevision
	err := s.db.WithContext(ctx).Where("template_id = ? AND revision = ?", templateID, revision).First(&record).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("%w: revision %d is missing", ErrTemplateInvalid, revision)
	}
	if err != nil {
		return nil, fmt.Errorf("get review template revision: %w", err)
	}
	return &record, nil
}

// Update advances the current revision with a compare-and-swap on
// current_revision and appends the new revision in the same transaction. A
// stale base_revision loses without writing anything.
func (s *Store) Update(ctx context.Context, templateID string, baseRevision int, updates map[string]any, revision *ReviewTemplateRevision) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&ReviewTemplate{}).
			Where("template_id = ? AND current_revision = ?", templateID, baseRevision).
			Updates(updates)
		if result.Error != nil {
			return fmt.Errorf("update review template: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			var count int64
			if err := tx.Model(&ReviewTemplate{}).Where("template_id = ?", templateID).Count(&count).Error; err != nil {
				return fmt.Errorf("check review template existence: %w", err)
			}
			if count == 0 {
				return ErrTemplateNotFound
			}
			return ErrRevisionConflict
		}
		if err := tx.Create(revision).Error; err != nil {
			return fmt.Errorf("create review template revision: %w", err)
		}
		return nil
	})
}

func (s *Store) SetStatus(ctx context.Context, templateID string, status TemplateStatus, actor string, now time.Time) error {
	result := s.db.WithContext(ctx).Model(&ReviewTemplate{}).
		Where("template_id = ?", templateID).
		Updates(map[string]any{"status": status, "updated_by": actor, "updated_at": now})
	if result.Error != nil {
		return fmt.Errorf("update review template status: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		var count int64
		if err := s.db.WithContext(ctx).Model(&ReviewTemplate{}).Where("template_id = ?", templateID).Count(&count).Error; err != nil {
			return fmt.Errorf("check review template existence: %w", err)
		}
		if count == 0 {
			return ErrTemplateNotFound
		}
	}
	return nil
}
