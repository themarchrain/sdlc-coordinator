package runner

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ErrInvalidWorkspacePath marks a Create request whose workspace_path is not
// the real <workspaceRoot>/runs/<single-segment> directory. The HTTP layer maps
// it to 422 invalid_request through the default branch; tests and embedders can
// match it with errors.Is.
var ErrInvalidWorkspacePath = errors.New("workspace path is outside the allowed runs root")

// validateWorkspacePath never rewrites the request path: it only decides
// whether the execution may start there, so RequestHash stays byte-identical
// for valid requests and no directory is created for rejected ones.
func (s *Service) validateWorkspacePath(path string) error {
	if s.workspaceRoot == "" {
		return nil
	}
	if !filepath.IsAbs(path) {
		return fmt.Errorf("%w: workspace_path must be absolute", ErrInvalidWorkspacePath)
	}
	if filepath.Clean(path) != path {
		return fmt.Errorf("%w: workspace_path must not contain traversal or redundant separators", ErrInvalidWorkspacePath)
	}
	root, err := filepath.Abs(s.workspaceRoot)
	if err != nil {
		return fmt.Errorf("%w: resolve workspace root: %v", ErrInvalidWorkspacePath, err)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return fmt.Errorf("%w: resolve workspace root: %v", ErrInvalidWorkspacePath, err)
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || rel == ".." || filepath.IsAbs(rel) || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%w: must stay under %s", ErrInvalidWorkspacePath, root)
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) != 2 || parts[0] != "runs" || parts[1] == "" || parts[1] == "." || parts[1] == ".." {
		return fmt.Errorf("%w: must be <workspaceRoot>/runs/<single-segment>", ErrInvalidWorkspacePath)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidWorkspacePath, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: workspace_path is not a real directory", ErrInvalidWorkspacePath)
	}
	realPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("%w: resolve workspace_path: %v", ErrInvalidWorkspacePath, err)
	}
	expected := filepath.Join(realRoot, rel)
	if filepath.Clean(realPath) != filepath.Clean(expected) {
		return fmt.Errorf("%w: workspace_path resolves through a symlink", ErrInvalidWorkspacePath)
	}
	return nil
}
