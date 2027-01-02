package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sdlc-coordinator/internal/config"
	"sdlc-coordinator/internal/controlplane"
	"sdlc-coordinator/internal/runnerpool"
	"sdlc-coordinator/internal/store"
)

type fixedPoolLookup struct {
	endpoints []string
}

func (lookup fixedPoolLookup) ClaimRunnerPool(_ context.Context, _ uint) ([]controlplane.RunnerInstance, uint64, error) {
	rows := make([]controlplane.RunnerInstance, 0, len(lookup.endpoints))
	for index, endpoint := range lookup.endpoints {
		rows = append(rows, controlplane.RunnerInstance{ID: uint(index + 1), EndpointURL: endpoint})
	}
	return rows, 0, nil
}

func staticPoolSource(endpoints ...string) *runnerpool.ControlPlanePoolSource {
	return runnerpool.NewControlPlanePoolSource(fixedPoolLookup{endpoints: endpoints})
}

func testControlPlaneSettings(t *testing.T) config.ControlPlaneSettings {
	t.Helper()
	dir, err := os.MkdirTemp("", "cp-test")
	if err != nil {
		t.Fatalf("mkdtemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return config.ControlPlaneSettings{
		DSN:                "file:" + filepath.Join(dir, "control-plane.db") + "?_busy_timeout=1000",
		SuperAdminUsername: "root",
		SuperAdminPassword: "test-super-password",
	}
}

func withTestControlPlane(t *testing.T, cfg config.Config) config.Config {
	t.Helper()
	if strings.TrimSpace(cfg.ControlPlane.DSN) == "" {
		cfg.ControlPlane.DSN = testControlPlaneSettings(t).DSN
	}
	if cfg.ControlPlane.SuperAdminUsername == "" {
		cfg.ControlPlane.SuperAdminUsername = "root"
	}
	if cfg.ControlPlane.SuperAdminPassword == "" {
		cfg.ControlPlane.SuperAdminPassword = "test-super-password"
	}
	// 租户数据根改指临时目录：config.Load() 会预填生产默认（进程相对
	// data/tenants），预填默认值或空值都必须覆盖，否则 Handle 会在源码树里
	// 落 data/tenants 并跨测试运行残留；测试显式指定的目录保持原样。
	if strings.TrimSpace(cfg.TenantDataDir) == "" || cfg.TenantDataDir == config.DefaultTenantDataDir {
		cfg.TenantDataDir = t.TempDir()
	}
	if cfg.AgentRunner.InternalToken == "" {
		cfg.AgentRunner.InternalToken = "app-test-internal-token"
	}
	if cfg.ResultChannelSecret == "" {
		cfg.ResultChannelSecret = strings.Repeat("01", 32)
	}
	seedTestRunnerPool(t, cfg.ControlPlane)
	return cfg
}

// seedTestRunnerPool 为测试控制面预置空闲 Runner，满足新建组织必须原子
// 绑定 1 台空闲 Runner 的约束；显式指定端点的用例仍可自行登记并指定绑定。
func seedTestRunnerPool(t *testing.T, settings config.ControlPlaneSettings) {
	t.Helper()
	db, err := store.Open(settings.DSN)
	if err != nil {
		t.Fatalf("open control plane database for runner pool: %v", err)
	}
	defer func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	}()
	repository := controlplane.NewRepository(db)
	if err := repository.Migrate(); err != nil {
		t.Fatalf("migrate control plane for runner pool: %v", err)
	}
	service := controlplane.NewService(repository)
	for index := 0; index < 12; index++ {
		endpoint := fmt.Sprintf("http://default-test-runner-%d.local:8081", index)
		if _, err := service.RegisterRunnerInstance(context.Background(), nil, "", endpoint); err != nil && !errors.Is(err, controlplane.ErrRunnerEndpointExists) {
			t.Fatalf("seed runner %s: %v", endpoint, err)
		}
	}
}

func withTestBootstrap(t *testing.T, cfg config.BootstrapConfig) config.BootstrapConfig {
	t.Helper()
	filled := withTestControlPlane(t, config.Config{ControlPlane: cfg.ControlPlane})
	cfg.ControlPlane = filled.ControlPlane
	return cfg
}
