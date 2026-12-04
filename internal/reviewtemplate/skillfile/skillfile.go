// Package skillfile holds the review-template file contract shared by the
// coordinator and the runner: path rules, content normalization, bundle
// limits, reference-link integrity and the canonical content hash. It has no
// database dependency so both binaries can use the same rules.
package skillfile

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	EntryPath      = "SKILL.md"
	BundlePrefix   = "review-skills/"
	MaxFiles       = 64
	MaxFileBytes   = 1 << 20
	MaxBundleBytes = 4 << 20
	MaxCodePoints  = 200_000
	WarnCodePoints = 100_000
	MaxSegments    = 8
	MaxSegmentRune = 128
	MaxSlugLen     = 64
)

var (
	ErrInvalidPath       = errors.New("invalid skill file path")
	ErrInvalidContent    = errors.New("invalid skill file content")
	ErrMissingEntry      = errors.New("skill bundle requires SKILL.md")
	ErrForbiddenPath     = errors.New("skill bundle contains system junk files")
	ErrTooManyFiles      = errors.New("too many skill files")
	ErrFileTooLarge      = errors.New("skill file exceeds size limit")
	ErrBundleTooLarge    = errors.New("skill bundle exceeds size limit")
	ErrTooManyCodePoints = errors.New("skill bundle exceeds code point limit")
	ErrBrokenReference   = errors.New("skill bundle has broken reference links")
	ErrDuplicatePath     = errors.New("skill bundle has duplicate paths")
	ErrPathConflict      = errors.New("skill bundle paths conflict")
)

// File is one normalized file of a review template package.
type File struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// Bundle is a validated package: files sorted with the entry first, plus the
// content accounting the callers persist and surface.
type Bundle struct {
	Files          []File
	CodePoints     int
	WarnCodePoints bool
	ContentHash    string
}

var reservedNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true,
	"COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true,
	"LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

// ValidPath reports whether path is an allowed package-relative file path:
// the entry at the root, or any file under an allowed directory. Directory
// names are unrestricted apart from segment rules and the system junk
// blacklist.
func ValidPath(p string) bool {
	if p == EntryPath {
		return true
	}
	segments := strings.Split(p, "/")
	if len(segments) > MaxSegments {
		return false
	}
	for _, segment := range segments {
		if !validSegment(segment) || junkSegment(segment) {
			return false
		}
	}
	return true
}

func hasParentSegment(value string) bool {
	for _, segment := range strings.Split(value, "/") {
		if segment == ".." {
			return true
		}
	}
	return false
}

func validSegment(segment string) bool {
	if segment == "" || segment == "." || segment == ".." {
		return false
	}
	if utf8.RuneCountInString(segment) > MaxSegmentRune {
		return false
	}
	if strings.HasPrefix(segment, " ") || strings.HasSuffix(segment, " ") || strings.HasSuffix(segment, ".") {
		return false
	}
	stem := segment
	if dot := strings.IndexByte(stem, '.'); dot >= 0 {
		stem = stem[:dot]
	}
	if reservedNames[strings.ToUpper(stem)] {
		return false
	}
	for _, r := range segment {
		if !validSegmentRune(r) {
			return false
		}
	}
	return true
}

func validSegmentRune(r rune) bool {
	if r < utf8.RuneSelf {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			return true
		case r == '-', r == '_', r == '.', r == ' ':
			return true
		default:
			return false
		}
	}
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r)
}

// junkSegmentNames lists cross-platform system junk; any match rejects the
// path. The admin import keeps the same skip list.
var junkSegmentNames = map[string]bool{
	"__macosx":                  true,
	"node_modules":              true,
	"__pycache__":               true,
	"thumbs.db":                 true,
	"ehthumbs.db":               true,
	"desktop.ini":               true,
	"$recycle.bin":              true,
	"system volume information": true,
}

func junkSegment(segment string) bool {
	lowered := strings.ToLower(segment)
	if strings.HasPrefix(lowered, ".") {
		return true
	}
	if junkSegmentNames[lowered] {
		return true
	}
	return strings.HasSuffix(lowered, "~") ||
		strings.HasSuffix(lowered, ".pyc") ||
		strings.HasSuffix(lowered, ".pyo")
}

func forbiddenPath(p string) bool {
	for _, segment := range strings.Split(p, "/") {
		if junkSegment(segment) {
			return true
		}
	}
	return false
}

// ValidSlug reports whether slug is safe as the single runner directory
// component under review-skills/.
func ValidSlug(slug string) bool {
	if slug == "" || len(slug) > MaxSlugLen {
		return false
	}
	for i, r := range slug {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case r == '-' && i != 0 && i != len(slug)-1:
		default:
			return false
		}
	}
	return true
}

// BundlePath maps a package-relative file path to its task-bundle path.
func BundlePath(slug, pkgPath string) string {
	return BundlePrefix + slug + "/" + pkgPath
}

// ParseBundlePath splits a task-bundle path into slug and package-relative
// path, rejecting anything outside review-skills/<valid slug>/.
func ParseBundlePath(bundlePath string) (slug, pkgPath string, ok bool) {
	rest, found := strings.CutPrefix(bundlePath, BundlePrefix)
	if !found {
		return "", "", false
	}
	slug, pkgPath, found = strings.Cut(rest, "/")
	if !found || !ValidSlug(slug) || !ValidPath(pkgPath) {
		return "", "", false
	}
	return slug, pkgPath, true
}

// NormalizeContent validates a file body as text and applies the canonical
// form: leading BOM removed, CRLF folded to LF, trailing blank lines removed,
// exactly one final newline.
func NormalizeContent(raw string) (string, error) {
	if !utf8.ValidString(raw) {
		return "", fmt.Errorf("%w: body is not valid UTF-8", ErrInvalidContent)
	}
	content := strings.TrimPrefix(raw, "\uFEFF")
	content = strings.ReplaceAll(content, "\r\n", "\n")
	for _, r := range content {
		if (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f {
			return "", fmt.Errorf("%w: body contains control characters", ErrInvalidContent)
		}
	}
	content = strings.TrimRight(content, " \t\n")
	if content == "" {
		return "", fmt.Errorf("%w: body is blank", ErrInvalidContent)
	}
	return content + "\n", nil
}

// Validate checks the package structure, limits and reference links, and
// returns the normalized files in canonical order.
func Validate(files []File) (Bundle, error) {
	if len(files) == 0 {
		return Bundle{}, ErrMissingEntry
	}
	if len(files) > MaxFiles {
		return Bundle{}, fmt.Errorf("%w: %d files, limit %d", ErrTooManyFiles, len(files), MaxFiles)
	}

	paths := make(map[string]bool, len(files))
	folded := make(map[string]string, len(files))
	hasEntry := false
	for _, file := range files {
		if forbiddenPath(file.Path) {
			return Bundle{}, fmt.Errorf("%w: %q", ErrForbiddenPath, file.Path)
		}
		if !ValidPath(file.Path) {
			return Bundle{}, fmt.Errorf("%w: %q", ErrInvalidPath, file.Path)
		}
		if file.Path == EntryPath {
			hasEntry = true
		}
		if paths[file.Path] {
			return Bundle{}, fmt.Errorf("%w: %q", ErrDuplicatePath, file.Path)
		}
		paths[file.Path] = true
		key := strings.ToLower(file.Path)
		if existing, ok := folded[key]; ok {
			return Bundle{}, fmt.Errorf("%w: %q conflicts with %q", ErrPathConflict, file.Path, existing)
		}
		folded[key] = file.Path
	}
	if !hasEntry {
		return Bundle{}, ErrMissingEntry
	}
	for file := range paths {
		for ancestor := path.Dir(file); ancestor != "." && ancestor != "/"; ancestor = path.Dir(ancestor) {
			if paths[ancestor] {
				return Bundle{}, fmt.Errorf("%w: %q is both a file and a directory", ErrPathConflict, ancestor)
			}
		}
	}

	normalized := make([]File, 0, len(files))
	codePoints := 0
	totalBytes := 0
	for _, file := range files {
		content, err := NormalizeContent(file.Content)
		if err != nil {
			return Bundle{}, fmt.Errorf("%s: %w", file.Path, err)
		}
		if len(content) > MaxFileBytes {
			return Bundle{}, fmt.Errorf("%w: %q is %d bytes, limit %d", ErrFileTooLarge, file.Path, len(content), MaxFileBytes)
		}
		totalBytes += len(content)
		codePoints += utf8.RuneCountInString(content)
		normalized = append(normalized, File{Path: file.Path, Content: content})
	}
	if totalBytes > MaxBundleBytes {
		return Bundle{}, fmt.Errorf("%w: %d bytes, limit %d", ErrBundleTooLarge, totalBytes, MaxBundleBytes)
	}
	if codePoints > MaxCodePoints {
		return Bundle{}, fmt.Errorf("%w: %d code points, limit %d", ErrTooManyCodePoints, codePoints, MaxCodePoints)
	}

	sortBundle(normalized)
	if err := validateReferences(normalized); err != nil {
		return Bundle{}, err
	}
	return Bundle{
		Files:          normalized,
		CodePoints:     codePoints,
		WarnCodePoints: codePoints > WarnCodePoints,
		ContentHash:    Hash(normalized),
	}, nil
}

func sortBundle(files []File) {
	sort.Slice(files, func(i, j int) bool {
		if files[i].Path == EntryPath {
			return files[j].Path != EntryPath
		}
		if files[j].Path == EntryPath {
			return false
		}
		return files[i].Path < files[j].Path
	})
}

var markdownLink = regexp.MustCompile(`!?\[[^\]]*\]\(\s*<?([^)\s>]+)>?(?:\s+"[^"]*")?\s*\)`)
var schemePrefix = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)

// validateReferences checks that static relative Markdown links in the entry
// file resolve to files inside the same package.
func validateReferences(files []File) error {
	known := make(map[string]bool, len(files))
	for _, file := range files {
		known[file.Path] = true
	}
	for _, file := range files {
		if file.Path != EntryPath {
			continue
		}
		for _, match := range markdownLink.FindAllStringSubmatch(file.Content, -1) {
			target := match[1]
			if strings.HasPrefix(target, "#") || schemePrefix.MatchString(target) {
				continue
			}
			if cut := strings.IndexAny(target, "?#"); cut >= 0 {
				target = target[:cut]
			}
			unescaped, err := url.PathUnescape(target)
			if err != nil {
				return fmt.Errorf("%w: %q is not a valid link target", ErrBrokenReference, target)
			}
			if unescaped == "" {
				continue
			}
			if strings.HasPrefix(unescaped, "/") || hasParentSegment(unescaped) {
				return fmt.Errorf("%w: %q escapes the package", ErrBrokenReference, unescaped)
			}
			cleaned := path.Clean(unescaped)
			if !known[cleaned] {
				return fmt.Errorf("%w: %q does not exist", ErrBrokenReference, unescaped)
			}
		}
	}
	return nil
}

// Hash returns the canonical SHA-256 over the ordered path/content pairs.
// Each path and body is length-prefixed so different splits cannot collide.
func Hash(files []File) string {
	h := sha256.New()
	for _, file := range files {
		fmt.Fprintf(h, "%d:%s:%d:", len(file.Path), file.Path, len(file.Content))
		io.WriteString(h, file.Content)
	}
	return hex.EncodeToString(h.Sum(nil))
}
