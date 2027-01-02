package app

import (
	"context"
	"fmt"

	"sdlc-coordinator/internal/store/repository"
)

// tenantRunnerReleaseGuard 基于租户引擎库检查 Runner 端点是否仍被在途
// 执行或未清理工作区占用。租户引擎打开失败直接上抛，解绑按 fail closed
// 拒绝。
type tenantRunnerReleaseGuard struct {
	pool *enginePool
}

func (guard tenantRunnerReleaseGuard) EndpointsInUse(ctx context.Context, tenantID uint, endpoints []string) ([]string, error) {
	if len(endpoints) == 0 {
		return nil, nil
	}
	engine, err := guard.pool.engineForTenant(tenantID)
	if err != nil {
		return nil, fmt.Errorf("prepare tenant engine for runner release check: %w", err)
	}
	return repository.NewRunRepository(engine.db).EndpointsInUse(ctx, endpoints)
}
