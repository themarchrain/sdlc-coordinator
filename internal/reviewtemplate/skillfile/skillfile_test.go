package skillfile

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestReviewSkillPathValidation(t *testing.T) {
	valid := []string{
		"SKILL.md",
		"reference/guide.md",
		"references/chain-tracing.md",
		"agents/openai.yaml",
		"scripts/run.sh",
		"scripts/lib/util.sh",
		"docs/a.md",
		"reference/中文/说明.md",
		"reference/a/b/c.md",
		"reference/a/b/c/d/e/f/g.md",
		"reference/with space.md",
		"reference/数字123.md",
		"reference/combining-e\u0301.md",
	}
	for _, path := range valid {
		if !ValidPath(path) {
			t.Errorf("ValidPath(%q) = false, want true", path)
		}
	}

	invalid := []string{
		"",
		"/SKILL.md",
		"SKILL.md/",
		"../SKILL.md",
		"reference//a.md",
		"reference/./a.md",
		"reference/a/../b.md",
		"reference\\a.md",
		"reference/a/b/c/d/e/f/g/h.md",
		"reference/" + strings.Repeat("a", 129) + ".md",
		"reference/a\x00.md",
		"reference/a\n.md",
		"reference/CON.md",
		"reference/nul",
		"reference/aux/x.md",
		"reference/com1.txt",
		"reference/LPT9",
		"reference/a.",
		"reference/ a.md",
		"reference/a.md ",
		"reference/😀.md",
		"reference/，.md",
		".git/config",
		".DS_Store",
		"reference/.DS_Store",
		"node_modules/a.js",
		"scripts/node_modules/a.js",
		"__MACOSX/x/SKILL.md",
		"__pycache__/a.pyc",
		"scripts/tool.pyc",
		"scripts/tool.pyo",
		"notes.md~",
		"Thumbs.db",
		"desktop.ini",
		"System Volume Information/x",
		"$RECYCLE.BIN/x",
	}
	for _, path := range invalid {
		if ValidPath(path) {
			t.Errorf("ValidPath(%q) = true, want false", path)
		}
	}
}

func TestValidateSkillBundleStructure(t *testing.T) {
	entry := File{Path: "SKILL.md", Content: "# Review\n"}

	t.Run("missing entry", func(t *testing.T) {
		_, err := Validate([]File{{Path: "reference/a.md", Content: "a\n"}})
		if !errors.Is(err, ErrMissingEntry) {
			t.Fatalf("err = %v, want ErrMissingEntry", err)
		}
	})

	t.Run("allows arbitrary sibling directories", func(t *testing.T) {
		bundle, err := Validate([]File{
			entry,
			{Path: "references/chain-tracing.md", Content: "a\n"},
			{Path: "agents/openai.yaml", Content: "interface: {}\n"},
			{Path: "scripts/run.sh", Content: "echo hi\n"},
		})
		if err != nil {
			t.Fatalf("validate: %v", err)
		}
		if len(bundle.Files) != 4 {
			t.Fatalf("files = %d, want 4", len(bundle.Files))
		}
	})

	t.Run("rejects system junk path", func(t *testing.T) {
		_, err := Validate([]File{entry, {Path: "node_modules/a.js", Content: "a\n"}})
		if !errors.Is(err, ErrForbiddenPath) {
			t.Fatalf("err = %v, want ErrForbiddenPath", err)
		}
	})

	t.Run("duplicate path", func(t *testing.T) {
		_, err := Validate([]File{entry, {Path: "reference/a.md", Content: "a\n"}, {Path: "reference/a.md", Content: "b\n"}})
		if !errors.Is(err, ErrDuplicatePath) {
			t.Fatalf("err = %v, want ErrDuplicatePath", err)
		}
	})

	t.Run("case folded duplicate", func(t *testing.T) {
		_, err := Validate([]File{entry, {Path: "reference/A.md", Content: "a\n"}, {Path: "reference/a.md", Content: "b\n"}})
		if !errors.Is(err, ErrPathConflict) {
			t.Fatalf("err = %v, want ErrPathConflict", err)
		}
	})

	t.Run("file and directory share a name", func(t *testing.T) {
		_, err := Validate([]File{entry, {Path: "reference/a", Content: "a\n"}, {Path: "reference/a/b.md", Content: "b\n"}})
		if !errors.Is(err, ErrPathConflict) {
			t.Fatalf("err = %v, want ErrPathConflict", err)
		}
	})

	t.Run("too many files", func(t *testing.T) {
		files := []File{entry}
		for i := 0; i < MaxFiles; i++ {
			files = append(files, File{Path: fmt.Sprintf("reference/f%02d.md", i), Content: "x\n"})
		}
		_, err := Validate(files)
		if !errors.Is(err, ErrTooManyFiles) {
			t.Fatalf("err = %v, want ErrTooManyFiles", err)
		}
	})
}

func TestNormalizeSkillContent(t *testing.T) {
	t.Run("strips bom crlf and trailing blank lines", func(t *testing.T) {
		got, err := NormalizeContent("\uFEFF# 标题\r\n\r\n正文\r\n\r\n\r\n")
		if err != nil {
			t.Fatalf("normalize: %v", err)
		}
		if want := "# 标题\n\n正文\n"; got != want {
			t.Fatalf("content = %q, want %q", got, want)
		}
	})

	t.Run("rejects invalid utf8", func(t *testing.T) {
		if _, err := NormalizeContent(string([]byte{0xff, 0xfe, 'a'})); !errors.Is(err, ErrInvalidContent) {
			t.Fatalf("err = %v, want ErrInvalidContent", err)
		}
	})

	t.Run("rejects blank content", func(t *testing.T) {
		if _, err := NormalizeContent(" \r\n\t\r\n"); !errors.Is(err, ErrInvalidContent) {
			t.Fatalf("err = %v, want ErrInvalidContent", err)
		}
	})

	t.Run("rejects control characters", func(t *testing.T) {
		if _, err := NormalizeContent("a\x00b\n"); !errors.Is(err, ErrInvalidContent) {
			t.Fatalf("err = %v, want ErrInvalidContent", err)
		}
		if _, err := NormalizeContent("a\rb\n"); !errors.Is(err, ErrInvalidContent) {
			t.Fatalf("lone carriage return err = %v, want ErrInvalidContent", err)
		}
	})
}

func TestValidateSkillBundleLimits(t *testing.T) {
	entry := File{Path: "SKILL.md", Content: "# Review\n"}

	t.Run("file over 1 MiB", func(t *testing.T) {
		big := strings.Repeat("a", MaxFileBytes) + "\n"
		_, err := Validate([]File{entry, {Path: "reference/big.md", Content: big}})
		if !errors.Is(err, ErrFileTooLarge) {
			t.Fatalf("err = %v, want ErrFileTooLarge", err)
		}
	})

	t.Run("bundle over 4 MiB", func(t *testing.T) {
		chunk := strings.Repeat("a", 900*1024) + "\n"
		files := []File{entry}
		for i := 0; i < 5; i++ {
			files = append(files, File{Path: fmt.Sprintf("reference/chunk%d.md", i), Content: chunk})
		}
		_, err := Validate(files)
		if !errors.Is(err, ErrBundleTooLarge) {
			t.Fatalf("err = %v, want ErrBundleTooLarge", err)
		}
	})

	t.Run("bundle over 200k code points", func(t *testing.T) {
		_, err := Validate([]File{{Path: "SKILL.md", Content: strings.Repeat("a", MaxCodePoints+1) + "\n"}})
		if !errors.Is(err, ErrTooManyCodePoints) {
			t.Fatalf("err = %v, want ErrTooManyCodePoints", err)
		}
	})

	t.Run("warns over 100k code points but saves", func(t *testing.T) {
		bundle, err := Validate([]File{{Path: "SKILL.md", Content: strings.Repeat("a", WarnCodePoints+1) + "\n"}})
		if err != nil {
			t.Fatalf("validate: %v", err)
		}
		if !bundle.WarnCodePoints {
			t.Fatal("WarnCodePoints = false, want true")
		}
	})
}

func TestValidateSkillBundleReferences(t *testing.T) {
	validEntry := "# Review\n\n见 [指南](reference/guide.md) 与 [说明](./reference/中文/说明.md#top)。\n\n" +
		"[外部](https://example.com/a.md) [锚点](#section) [标题](reference/guide.md \"title\")\n"

	t.Run("resolves relative reference links", func(t *testing.T) {
		_, err := Validate([]File{
			{Path: "SKILL.md", Content: validEntry + "\n运行 [脚本](scripts/run.sh)。\n"},
			{Path: "reference/guide.md", Content: "# Guide\n"},
			{Path: "reference/中文/说明.md", Content: "# 说明\n"},
			{Path: "scripts/run.sh", Content: "echo hi\n"},
		})
		if err != nil {
			t.Fatalf("validate: %v", err)
		}
	})

	t.Run("accepts dots inside file names", func(t *testing.T) {
		_, err := Validate([]File{
			{Path: "SKILL.md", Content: "见 [清单](reference/a..b.md)\n"},
			{Path: "reference/a..b.md", Content: "# 清单\n"},
		})
		if err != nil {
			t.Fatalf("validate: %v", err)
		}
	})

	t.Run("rejects broken reference link", func(t *testing.T) {
		_, err := Validate([]File{{Path: "SKILL.md", Content: "见 [缺失](reference/missing.md)\n"}})
		if !errors.Is(err, ErrBrokenReference) {
			t.Fatalf("err = %v, want ErrBrokenReference", err)
		}
	})

	t.Run("rejects link escaping the package", func(t *testing.T) {
		_, err := Validate([]File{{Path: "SKILL.md", Content: "见 [越界](../secret.md)\n"}})
		if !errors.Is(err, ErrBrokenReference) {
			t.Fatalf("err = %v, want ErrBrokenReference", err)
		}
	})
}

func TestSkillBundleHashStableAcrossOrder(t *testing.T) {
	a := []File{
		{Path: "SKILL.md", Content: "# Review\n"},
		{Path: "reference/a.md", Content: "a\n"},
		{Path: "reference/b.md", Content: "b\n"},
	}
	shuffled := []File{a[2], a[0], a[1]}

	first, err := Validate(a)
	if err != nil {
		t.Fatalf("validate a: %v", err)
	}
	second, err := Validate(shuffled)
	if err != nil {
		t.Fatalf("validate shuffled: %v", err)
	}
	if first.ContentHash != second.ContentHash {
		t.Fatalf("hash differs: %q vs %q", first.ContentHash, second.ContentHash)
	}
	if first.Files[0].Path != "SKILL.md" {
		t.Fatalf("entry not first: %q", first.Files[0].Path)
	}

	changed, err := Validate([]File{
		{Path: "SKILL.md", Content: "# Review\n"},
		{Path: "reference/a.md", Content: "a\n"},
		{Path: "reference/b.md", Content: "c\n"},
	})
	if err != nil {
		t.Fatalf("validate changed: %v", err)
	}
	if changed.ContentHash == first.ContentHash {
		t.Fatal("hash did not change with content")
	}

	boundary, err := Validate([]File{{Path: "SKILL.md", Content: "# Review\n"}, {Path: "reference/ab", Content: "c\n"}})
	if err != nil {
		t.Fatalf("validate boundary: %v", err)
	}
	other, err := Validate([]File{{Path: "SKILL.md", Content: "# Review\n"}, {Path: "reference/a", Content: "bc\n"}})
	if err != nil {
		t.Fatalf("validate other: %v", err)
	}
	if boundary.ContentHash == other.ContentHash {
		t.Fatal("path/content boundary is ambiguous in hash")
	}
}

func TestReviewSkillBundlePath(t *testing.T) {
	valid := map[string]string{
		"review-skills/go-code-review/SKILL.md":           "go-code-review",
		"review-skills/go-code-review/reference/中文.md":    "go-code-review",
		"review-skills/go-code-review/references/a.md":    "go-code-review",
		"review-skills/go-code-review/scripts/run.sh":     "go-code-review",
		"review-skills/go-code-review/agents/openai.yaml": "go-code-review",
		"review-skills/go-code-review/repo/x.md":          "go-code-review",
	}
	for path, wantSlug := range valid {
		slug, pkgPath, ok := ParseBundlePath(path)
		if !ok || slug != wantSlug || pkgPath == "" {
			t.Errorf("ParseBundlePath(%q) = %q, %q, %v", path, slug, pkgPath, ok)
		}
	}
	invalid := []string{
		"review-skills//SKILL.md",
		"review-skills/Go/SKILL.md",
		"review-skills/go_code/SKILL.md",
		"review-skills/go/SKILL.md/../x",
		"review-skills/go/../../x",
		"review-skills/go/node_modules/a.js",
		"review-skills/go/.git/config",
		"review-skills/go",
		"review-skills/go/",
		"other/go/SKILL.md",
	}
	for _, path := range invalid {
		if _, _, ok := ParseBundlePath(path); ok {
			t.Errorf("ParseBundlePath(%q) accepted", path)
		}
	}
}
