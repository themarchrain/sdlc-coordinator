//go:build linux

package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"go.uber.org/zap"
)

func (o *WorkspaceOps) ensureDeliveryWorkspaceAccess(ctx context.Context, runID string) error {
	launcher := strings.TrimSpace(os.Getenv(cliIsolationEnv))
	if launcher == "" {
		return nil
	}
	command := exec.CommandContext(ctx, launcher, "--share-workspace", o.workspaceRoot, filepath.Join(o.workspaceRoot, "runs", runID))
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("grant Runner delivery workspace access: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

func secureOperationsDirectory(path string) error {
	return secureRunnerOwnedDirectory(path, 0o700)
}

// executionArtifactNames 是执行目录下可能由旧版本以宽松权限写出的已知文件。
var executionArtifactNames = []string{"execution.json", "structured-result.json", "events.jsonl"}

// secureDataDirectory 在启动恢复前收敛 Runner 私有数据面的存量权限：
// executions/、cancellations/ 与每个执行目录为 0700，执行产物与取消记录为
// 0600。只遍历一级执行目录与已知文件名，启动开销与目录数线性相关。
//
// 顶层目录属于安全边界，收敛失败必须拒绝启动；单个执行目录不是边界
// （父目录已是 0700，Agent 无法遍历），收敛失败只告警，交给持久化加载
// 继续处理，避免一次升级让整个 Runner 起不来。
func (s *Service) secureDataDirectory(dataRoot string) error {
	for _, name := range []string{"executions", "cancellations"} {
		path := filepath.Join(dataRoot, name)
		if err := os.MkdirAll(path, 0o700); err != nil {
			return fmt.Errorf("create %s directory: %w", name, err)
		}
		if err := secureRunnerOwnedDirectory(path, 0o700); err != nil {
			return fmt.Errorf("secure %s directory: %w", name, err)
		}
	}
	executionsRoot := filepath.Join(dataRoot, "executions")
	entries, err := os.ReadDir(executionsRoot)
	if err != nil {
		return fmt.Errorf("read executions directory: %w", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		executionRoot := filepath.Join(executionsRoot, entry.Name())
		if err := secureRunnerOwnedDirectory(executionRoot, 0o700); err != nil {
			s.logger.Warn("secure execution directory failed",
				zap.String("entry", entry.Name()), zap.Error(err))
			continue
		}
		for _, artifact := range executionArtifactNames {
			path := filepath.Join(executionRoot, artifact)
			if err := secureRunnerOwnedFile(path, 0o600); err != nil && !errors.Is(err, os.ErrNotExist) {
				s.logger.Warn("secure execution artifact failed",
					zap.String("entry", entry.Name()), zap.String("artifact", artifact), zap.Error(err))
			}
		}
	}
	cancellationsRoot := filepath.Join(dataRoot, "cancellations")
	entries, err = os.ReadDir(cancellationsRoot)
	if err != nil {
		return fmt.Errorf("read cancellations directory: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(cancellationsRoot, entry.Name())
		if err := secureRunnerOwnedFile(path, 0o600); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.logger.Warn("secure cancellation record failed", zap.String("path", path), zap.Error(err))
		}
	}
	return nil
}

func secureWorkspaceRunRoots(workspaceRoot string) error {
	if err := secureRunnerOwnedDirectory(workspaceRoot, 0o755); err != nil {
		return fmt.Errorf("secure workspace root: %w", err)
	}
	runsRoot := filepath.Join(workspaceRoot, "runs")
	if err := os.MkdirAll(runsRoot, 0o755); err != nil {
		return fmt.Errorf("create runs directory: %w", err)
	}
	if err := secureRunnerOwnedDirectory(runsRoot, 0o755); err != nil {
		return fmt.Errorf("secure runs directory: %w", err)
	}
	entries, err := os.ReadDir(runsRoot)
	if err != nil {
		return fmt.Errorf("read runs directory: %w", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			return fmt.Errorf("runs entry %q is not a real directory", entry.Name())
		}
		if err := secureRunnerOwnedDirectory(filepath.Join(runsRoot, entry.Name()), 0o700); err != nil {
			return fmt.Errorf("secure idle run %q: %w", entry.Name(), err)
		}
	}
	return nil
}

func secureRunnerOwnedFile(path string, mode os.FileMode) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("runner data path must be a regular file")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Geteuid() || int(stat.Gid) != os.Getegid() {
		return fmt.Errorf("file must be owned by Runner %d:%d", os.Geteuid(), os.Getegid())
	}
	return os.Chmod(path, mode)
}

func secureRunnerOwnedDirectory(path string, mode os.FileMode) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("operations path must be a real directory")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Geteuid() || int(stat.Gid) != os.Getegid() {
		return fmt.Errorf("directory must be owned by Runner %d:%d", os.Geteuid(), os.Getegid())
	}
	return os.Chmod(path, mode)
}
