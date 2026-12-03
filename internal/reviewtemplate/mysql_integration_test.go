package reviewtemplate

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"sdlc-coordinator/internal/reviewtemplate/skillfile"
	"sdlc-coordinator/internal/store/storetest"
)

func TestMySQLReviewTemplateStorageAndRevisionConflict(t *testing.T) {
	db := storetest.OpenDatabase(t, storetest.RequireMySQL(t), "reviewtemplate")
	service := NewService(db)
	if err := service.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var columnType string
	if err := db.Raw("SELECT DATA_TYPE FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'review_template_revisions' AND COLUMN_NAME = 'files'").Scan(&columnType).Error; err != nil {
		t.Fatalf("inspect files column: %v", err)
	}
	if columnType != "longtext" {
		t.Fatalf("files column type = %q, want longtext", columnType)
	}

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

	results := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(marker string) {
			defer wg.Done()
			_, err := service.Update(ctx, "admin", created.TemplateID, 1, TemplateInput{
				Name:  "Large",
				Files: []skillfile.File{{Path: skillfile.EntryPath, Content: "# " + marker + "\n"}},
			})
			results <- err
		}([]string{"a", "b"}[i])
	}
	wg.Wait()
	close(results)

	successes, conflicts := 0, 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, ErrRevisionConflict):
			conflicts++
		default:
			t.Fatalf("unexpected update error: %v", err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("successes=%d conflicts=%d, want 1/1", successes, conflicts)
	}
}
