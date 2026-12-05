package reviewtemplate

import (
	"context"
	"errors"
	"testing"

	"gorm.io/gorm"
)

func TestGuardReviewTemplateMount(t *testing.T) {
	service, db := openTestService(t)
	ctx := context.Background()
	created, err := service.Create(ctx, "admin", TemplateInput{Name: "Mounted", Files: sampleFiles("v1")})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	guard := func(templateID, currentMount string) error {
		return db.Transaction(func(tx *gorm.DB) error {
			return service.GuardReviewTemplateMount(ctx, tx, templateID, currentMount)
		})
	}

	if err := guard(created.TemplateID, ""); err != nil {
		t.Fatalf("published mount rejected: %v", err)
	}
	if err := service.Archive(ctx, "admin", created.TemplateID); err != nil {
		t.Fatalf("archive: %v", err)
	}
	if err := guard(created.TemplateID, created.TemplateID); err != nil {
		t.Fatalf("preserving an archived mount must be allowed: %v", err)
	}
	if err := guard(created.TemplateID, "rtpl_other"); !errors.Is(err, ErrTemplateArchived) {
		t.Fatalf("new archived mount err = %v, want ErrTemplateArchived", err)
	}
	if err := guard("rtpl_missing", ""); !errors.Is(err, ErrTemplateNotFound) {
		t.Fatalf("missing template err = %v, want ErrTemplateNotFound", err)
	}
	if err := guard("", created.TemplateID); err != nil {
		t.Fatalf("unbind rejected: %v", err)
	}
}
