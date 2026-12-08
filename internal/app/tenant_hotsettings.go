package app

import (
	"context"
	"time"

	"sdlc-coordinator/internal/controlplane"
)

// artifactRetention 把控制面的产物保留时长交给清理；没有控制面的最小装配
// 不接来源。
func artifactRetention(settings hotSettings) func(context.Context) (time.Duration, error) {
	if settings == nil {
		return nil
	}
	return func(ctx context.Context) (time.Duration, error) {
		return settings.SettingDuration(ctx, controlplane.ArtifactRetentionSetting)
	}
}
