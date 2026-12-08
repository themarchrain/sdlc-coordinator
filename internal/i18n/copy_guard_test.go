package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

type copyGuardFinding struct {
	file   string
	line   int
	column int
	text   string
}

type copyGuardAllowed struct {
	file   string
	text   string
	reason string
}

var copyGuardSkipHandlers = map[string]bool{
	"event.go":                true,
	"mcp.go":                  true,
	"runner_authorization.go": true,
	"health.go":               true,
}

var copyGuardAllowlist = []copyGuardAllowed{
	{
		file:   "internal/configuration/activerun.go",
		text:   "存在在途执行使用该接入槽位（%d 条）",
		reason: "Internal error string for logs; the HTTP layer returns the localized active-run conflict key.",
	},
	{
		file:   "internal/configuration/resolver.go",
		text:   "runtime configuration validation failed（旧版本配置请按新 schema 重新配置）: %v",
		reason: "Internal schema-expiry diagnostic; the HTTP layer maps it to a localized key.",
	},
	{
		file:   "internal/orchestrator/task_recovery_safety.go",
		text:   "%w: 任务目标状态缺失或无法识别",
		reason: "Internal wrapped object-state error; the recovery read path supplies localized reasons.",
	},
}

func copyGuardHasHan(value string) bool {
	for _, letter := range value {
		if unicode.Is(unicode.Han, letter) {
			return true
		}
	}
	return false
}

func copyGuardRepoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate copy guard test file")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

func copyGuardRelative(root, file string) string {
	relative, err := filepath.Rel(root, file)
	if err != nil {
		return filepath.ToSlash(file)
	}
	return filepath.ToSlash(relative)
}

func copyGuardStringLiterals(expression ast.Expr) []*ast.BasicLit {
	literals := []*ast.BasicLit{}
	ast.Inspect(expression, func(node ast.Node) bool {
		if literal, ok := node.(*ast.BasicLit); ok && literal.Kind == token.STRING {
			literals = append(literals, literal)
		}
		return true
	})
	return literals
}

func copyGuardFindings(root, file string, fset *token.FileSet, literals []*ast.BasicLit) []copyGuardFinding {
	findings := []copyGuardFinding{}
	for _, literal := range literals {
		text, err := strconv.Unquote(literal.Value)
		if err != nil || !copyGuardHasHan(text) {
			continue
		}
		position := fset.Position(literal.Pos())
		findings = append(findings, copyGuardFinding{
			file:   copyGuardRelative(root, file),
			line:   position.Line,
			column: position.Column,
			text:   text,
		})
	}
	return findings
}

func copyGuardHandlerFile(root, file string) ([]copyGuardFinding, error) {
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, file, nil, 0)
	if err != nil {
		return nil, err
	}
	findings := []copyGuardFinding{}
	ast.Inspect(parsed, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch function := call.Fun.(type) {
		case *ast.Ident:
			if function.Name == "writeAdminError" && len(call.Args) >= 4 {
				findings = append(findings, copyGuardFindings(root, file, fset, copyGuardStringLiterals(call.Args[3]))...)
			}
		case *ast.SelectorExpr:
			receiver, ok := function.X.(*ast.Ident)
			if ok && receiver.Name == "c" && (function.Sel.Name == "JSON" || function.Sel.Name == "AbortWithStatusJSON") && len(call.Args) >= 2 {
				findings = append(findings, copyGuardFindings(root, file, fset, copyGuardStringLiterals(call.Args[1]))...)
			}
		}
		return true
	})
	return findings, nil
}

func copyGuardScanHandlerDir(t *testing.T, root, dir string) []copyGuardFinding {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read handler dir: %v", err)
	}
	findings := []copyGuardFinding{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || copyGuardSkipHandlers[name] {
			continue
		}
		found, err := copyGuardHandlerFile(root, filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		findings = append(findings, found...)
	}
	return findings
}

func copyGuardScanGoStrings(t *testing.T, root string, files []string) []copyGuardFinding {
	t.Helper()
	findings := []copyGuardFinding{}
	for _, file := range files {
		fset := token.NewFileSet()
		parsed, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", file, err)
		}
		literals := []*ast.BasicLit{}
		ast.Inspect(parsed, func(node ast.Node) bool {
			if literal, ok := node.(*ast.BasicLit); ok && literal.Kind == token.STRING {
				literals = append(literals, literal)
			}
			return true
		})
		findings = append(findings, copyGuardFindings(root, file, fset, literals)...)
	}
	return findings
}

func copyGuardGoFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	files := []string{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		files = append(files, filepath.Join(dir, name))
	}
	return files
}

func copyGuardFilter(findings []copyGuardFinding, allowed []copyGuardAllowed) []copyGuardFinding {
	exact := map[string]bool{}
	for _, entry := range allowed {
		exact[entry.file+"\x00"+entry.text] = true
	}
	kept := []copyGuardFinding{}
	for _, finding := range findings {
		if !exact[finding.file+"\x00"+finding.text] {
			kept = append(kept, finding)
		}
	}
	sort.SliceStable(kept, func(left, right int) bool {
		if kept[left].file != kept[right].file {
			return kept[left].file < kept[right].file
		}
		if kept[left].line != kept[right].line {
			return kept[left].line < kept[right].line
		}
		return kept[left].column < kept[right].column
	})
	return kept
}

func TestCopyGuard(t *testing.T) {
	root := copyGuardRepoRoot(t)
	findings := copyGuardScanHandlerDir(t, root, filepath.Join(root, "internal", "http", "handlers"))

	files := []string{}
	files = append(files, copyGuardGoFiles(t, filepath.Join(root, "internal", "configuration"))...)
	files = append(files, copyGuardGoFiles(t, filepath.Join(root, "internal", "orgconfig"))...)
	files = append(files,
		filepath.Join(root, "internal", "admin", "timeline.go"),
		filepath.Join(root, "internal", "orchestrator", "task_recovery_policy.go"),
		filepath.Join(root, "internal", "orchestrator", "task_recovery_safety.go"),
	)
	findings = append(findings, copyGuardScanGoStrings(t, root, files)...)

	for _, allowed := range copyGuardAllowlist {
		matched := false
		for _, finding := range findings {
			if finding.file == allowed.file && finding.text == allowed.text {
				matched = true
				break
			}
		}
		if !matched {
			t.Errorf("stale allowlist entry: %s %q (%s)", allowed.file, allowed.text, allowed.reason)
		}
	}
	for _, finding := range copyGuardFilter(findings, copyGuardAllowlist) {
		t.Errorf("%s:%d:%d %s", finding.file, finding.line, finding.column, finding.text)
	}
}

func TestCopyGuardFixtures(t *testing.T) {
	root := t.TempDir()
	handlerDir := filepath.Join(root, "internal", "http", "handlers")
	if err := os.MkdirAll(handlerDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fixture := `package handlers

type context struct{}
type payload map[string]any

func (c *context) JSON(status int, body payload) {}
func (c *context) AbortWithStatusJSON(status int, body payload) {}
func writeAdminError(c *context, status int, code string, message string) {}

func handler(c *context) {
	writeAdminError(c, 400, "bad_request", "第四参数中文")
	c.JSON(500, payload{"error": payload{"message": "嵌套中文"}})
	c.AbortWithStatusJSON(502, payload{"message": "中止中文"})
	// 注释中文不命中
}
`
	handlerFile := filepath.Join(handlerDir, "fixture.go")
	if err := os.WriteFile(handlerFile, []byte(fixture), 0o644); err != nil {
		t.Fatal(err)
	}
	findings := copyGuardScanHandlerDir(t, root, handlerDir)
	texts := map[string]bool{}
	for _, finding := range findings {
		texts[finding.text] = true
	}
	if !texts["第四参数中文"] || !texts["嵌套中文"] || !texts["中止中文"] {
		t.Fatalf("handler scan missed browser copy: %#v", findings)
	}
	for text := range texts {
		if strings.Contains(text, "注释") {
			t.Fatalf("handler scan reported a comment: %q", text)
		}
	}
	if len(copyGuardFilter(findings, []copyGuardAllowed{{file: "internal/http/handlers/fixture.go", text: "嵌套中文"}})) != len(findings)-1 {
		t.Fatalf("exact allowlist did not suppress one finding: %#v", findings)
	}

	configDir := filepath.Join(root, "internal", "configuration")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	configFile := filepath.Join(configDir, "fixture.go")
	if err := os.WriteFile(configFile, []byte("package configuration\n\nconst message = \"配置文案\"\n\n// 注释中文不命中\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stringFindings := copyGuardScanGoStrings(t, root, copyGuardGoFiles(t, configDir))
	if len(stringFindings) != 1 || stringFindings[0].text != "配置文案" {
		t.Fatalf("string scan findings = %#v", stringFindings)
	}
	if len(copyGuardFilter(stringFindings, []copyGuardAllowed{{file: "internal/configuration/fixture.go", text: "配置文案"}})) != 0 {
		t.Fatalf("string allowlist did not suppress the exact literal: %#v", stringFindings)
	}
}
