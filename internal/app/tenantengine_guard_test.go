package app

import (
	"context"
	"testing"

	"go.uber.org/zap"

	"sdlc-coordinator/internal/controlplane"
	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/store"
)

// TestRunnerGuardsFailClosedWhenTenantEnumerationFails 锁定系统配置保存守卫的
// fail-closed 契约：控制面租户清单读取失败时，守卫必须返回错误让保存放弃，
// 不能把失败降级成"没有消费者/没有在途执行"的空集放行。
func TestRunnerGuardsFailClosedWhenTenantEnumerationFails(t *testing.T) {
	ctx := context.Background()
	controlDB, err := store.Open("file:" + model.NewID("guard_control") + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open control db: %v", err)
	}
	repository := controlplane.NewRepository(controlDB)
	if err := repository.Migrate(); err != nil {
		t.Fatalf("migrate control plane: %v", err)
	}
	control := controlplane.NewService(repository)
	pool := newEnginePool(nil, control, engineShared{}, zap.NewNop())

	sqlDB, err := controlDB.DB()
	if err != nil {
		t.Fatalf("control db handle: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close control db: %v", err)
	}

	if _, err := (runnerConsumerGuard{pool: pool}).ListRunnerConsumers(ctx); err == nil {
		t.Fatal("consumer guard must fail closed when the tenant list cannot be read")
	}
	if _, err := (runnerActiveRunGuard{pool: pool}).ActiveRuns(ctx); err == nil {
		t.Fatal("active-run guard must fail closed when the tenant list cannot be read")
	}
}
