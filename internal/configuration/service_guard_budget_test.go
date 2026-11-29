package configuration

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"sdlc-coordinator/internal/store"
)

// blockingConsumerGuard 模拟挂住的跨租户扫描：只等调用方上下文结束。
type blockingConsumerGuard struct{}

func (blockingConsumerGuard) ListRunnerConsumers(ctx context.Context) ([]ConsumerDependency, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// blockingActiveRunGuard 模拟挂住的在途执行扫描。
type blockingActiveRunGuard struct{}

func (blockingActiveRunGuard) ActiveRuns(ctx context.Context) ([]ActiveRun, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func newGuardBudgetTestService(t *testing.T, budget time.Duration) *Service {
	t.Helper()
	// 文件型临时库：写事务被上下文取消时会关闭连接，共享内存库随之消失，
	// 无法在超时后回读快照。
	db, err := store.Open("file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "configuration.sqlite")) + "?_busy_timeout=5000")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, closeErr := db.DB(); closeErr == nil {
			_ = sqlDB.Close()
		}
	})
	repository := NewRepository(db)
	if err := repository.Migrate(); err != nil {
		t.Fatalf("migrate repository: %v", err)
	}
	initial := validRuntimeConfig()
	saved, err := repository.Save(context.Background(), StatusReady, SourceUI, initial)
	if err != nil {
		t.Fatalf("seed runtime configuration: %v", err)
	}
	service := NewService(repository, Resolution{Mode: ModeReady, Prefill: initial, Snapshot: saved})
	service.guardScanBudget = budget
	return service
}

// TestSaveFailsWhenConsumerGuardExceedsScanBudget 锁定守卫扫描的内部预算：
// 消费者扫描挂住时保存必须按自身预算放弃，而不是依赖调用方上下文超时；
// 超时的保存不得落新 revision。
func TestSaveFailsWhenConsumerGuardExceedsScanBudget(t *testing.T) {
	service := newGuardBudgetTestService(t, 50*time.Millisecond)
	service.SetConsumerGuard(blockingConsumerGuard{})

	input := service.Get().Config
	input.Scheduler.Interval = "60s"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	started := time.Now()
	result, validationErrors, err := service.Update(ctx, UpdateRequest{Config: input, ExpectedRevision: uint64Pointer(1)})
	if err == nil {
		t.Fatalf("a stalled consumer scan must fail the save, got result=%#v validation=%#v", result, validationErrors)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stalled consumer scan must fail with the scan budget, got %v", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("save must abort at the guard scan budget, waited %s", elapsed)
	}
	if result != nil || len(validationErrors) != 0 {
		t.Fatalf("guard timeout is not a field error: result=%#v validation=%#v", result, validationErrors)
	}
	latest, err := service.repository.Latest(context.Background())
	if err != nil {
		t.Fatalf("load latest snapshot: %v", err)
	}
	if latest.Revision != 1 {
		t.Fatalf("a timed-out save must not append a revision, got %d", latest.Revision)
	}
}

// TestSaveFailsWhenActiveRunGuardExceedsScanBudget 锁定写事务内的在途扫描
// 同样受预算约束：挂住时事务回滚、不落新 revision。
func TestSaveFailsWhenActiveRunGuardExceedsScanBudget(t *testing.T) {
	service := newGuardBudgetTestService(t, 50*time.Millisecond)
	service.SetConsumerGuard(stubConsumerGuard{})
	service.SetActiveRunGuard(blockingActiveRunGuard{})

	input := service.Get().Config
	input.Scheduler.Interval = "60s"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	started := time.Now()
	result, validationErrors, err := service.Update(ctx, UpdateRequest{Config: input, ExpectedRevision: uint64Pointer(1)})
	if err == nil {
		t.Fatalf("a stalled active-run scan must fail the save, got result=%#v validation=%#v", result, validationErrors)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stalled active-run scan must fail with the scan budget, got %v", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("save must abort at the guard scan budget, waited %s", elapsed)
	}
	latest, err := service.repository.Latest(context.Background())
	if err != nil {
		t.Fatalf("load latest snapshot: %v", err)
	}
	if latest.Revision != 1 {
		t.Fatalf("a timed-out save must not append a revision, got %d", latest.Revision)
	}
}
