package reviewtemplate

import (
	"errors"
	"strings"
	"time"

	"sdlc-coordinator/internal/reviewtemplate/skillfile"
)

type TemplateStatus string

const (
	StatusPublished TemplateStatus = "published"
	StatusArchived  TemplateStatus = "archived"
)

const (
	SourceBuiltin = "builtin"
	SourceTenant  = "tenant"
)

const (
	maxNameRunes        = 256
	maxDescriptionRunes = 2000
	maxSlugLen          = 64
)

var (
	ErrTemplateNotFound   = errors.New("review template not found")
	ErrTemplateArchived   = errors.New("review template is archived")
	ErrTemplateInvalid    = errors.New("review template content is invalid")
	ErrRevisionConflict   = errors.New("review template revision conflict")
	ErrInvalidName        = errors.New("invalid review template name")
	ErrInvalidDescription = errors.New("invalid review template description")
	ErrNameConflict       = errors.New("review template name conflict")
	ErrBuiltinReadOnly    = errors.New("builtin review template is read-only")
)

type ReviewTemplate struct {
	ID              uint           `gorm:"primaryKey"`
	TemplateID      string         `gorm:"column:template_id;uniqueIndex;not null;size:64"`
	Slug            string         `gorm:"column:slug;uniqueIndex;not null;size:64"`
	Name            string         `gorm:"column:name;not null;size:256"`
	Description     string         `gorm:"column:description;type:text"`
	Status          TemplateStatus `gorm:"column:status;index;not null;size:32"`
	CurrentRevision int            `gorm:"column:current_revision;not null;default:1"`
	CreatedBy       string         `gorm:"column:created_by;size:128"`
	UpdatedBy       string         `gorm:"column:updated_by;size:128"`
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

type ReviewTemplateRevision struct {
	ID          uint   `gorm:"primaryKey"`
	TemplateID  string `gorm:"column:template_id;not null;size:64;uniqueIndex:uidx_review_template_revision"`
	Revision    int    `gorm:"column:revision;not null;uniqueIndex:uidx_review_template_revision"`
	FilesJSON   string `gorm:"column:files;type:longtext;not null"`
	ContentHash string `gorm:"column:content_hash;not null;size:64"`
	Note        string `gorm:"column:note;type:text"`
	CreatedBy   string `gorm:"column:created_by;size:128"`
	CreatedAt   time.Time
}

type TemplateInput struct {
	Name        string
	Description string
	Note        string
	Files       []skillfile.File
}

type TemplateDetail struct {
	ReviewTemplate
	Files []skillfile.File
}

type TemplateSummary struct {
	TemplateID          string
	Name                string
	Slug                string
	Source              string
	Status              TemplateStatus
	CurrentRevision     int
	UpdatedAt           time.Time
	MountedRepositories int64
}

type ResolvedTemplate struct {
	TemplateID  string
	Name        string
	Slug        string
	Description string
	Revision    int
	ContentHash string
	Source      string
	Files       []skillfile.File
}

type MountedRepository struct {
	RepositoryID      string
	DisplayName       string
	PathWithNamespace string
}

// BuiltinResolver serves the read-only templates compiled into the binary.
type BuiltinResolver interface {
	ResolveBuiltin(templateID string) (ResolvedTemplate, error)
	ListBuiltins() []ResolvedTemplate
}

// SlugFor derives the runner directory name for a tenant template: ASCII
// lowercase, non [a-z0-9] folded to '-', suffixed with the last six ID
// characters so renames keep the template identity and names stay unique.
func SlugFor(name, templateID string) string {
	suffix := "-" + lastSix(templateID)
	var builder strings.Builder
	pendingDash := false
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			builder.WriteRune(r)
			pendingDash = false
			continue
		}
		if !pendingDash {
			builder.WriteByte('-')
			pendingDash = true
		}
	}
	base := strings.Trim(builder.String(), "-")
	if base == "" {
		base = "tpl"
	}
	limit := maxSlugLen - len(suffix)
	if limit < 1 {
		limit = 1
	}
	if len(base) > limit {
		base = strings.TrimRight(base[:limit], "-")
	}
	if base == "" {
		base = "tpl"
	}
	return base + suffix
}

func lastSix(id string) string {
	if len(id) <= 6 {
		return id
	}
	return id[len(id)-6:]
}
