package app

import (
	"context"
	"time"

	"sdlc-coordinator/internal/controlplane"
	"sdlc-coordinator/internal/orchestrator"
	"sdlc-coordinator/internal/scheduler"

	"go.uber.org/zap"
)

// hotSettings 是自动调度入口与租户引擎读取热设置的控制面端口。
type hotSettings interface {
	SettingBool(ctx context.Context, key string) (bool, error)
	SettingDuration(ctx context.Context, key string) (time.Duration, error)
}

// scheduledTick 是自动调度的入口，每轮读一次 scheduler.paused。暂停时只轮询
// 在途 run 并续租；读失败按未暂停继续，控制面库抖动不应停掉调度。
func scheduledTick(settings hotSettings, tick scheduler.TickFunc, logger *zap.Logger) scheduler.TickFunc {
	if logger == nil {
		logger = zap.NewNop()
	}
	return func(ctx context.Context, request orchestrator.TickRequest) (*orchestrator.TickResult, error) {
		paused, err := settings.SettingBool(ctx, controlplane.SchedulerPausedSetting)
		if err != nil {
			logger.Warn("read scheduler.paused failed", zap.Error(err))
		}
		if paused {
			logger.Debug("automatic tick paused; polling running runs only")
			request.PollOnly = true
			return tick(ctx, request)
		}
		return tick(ctx, request)
	}
}
