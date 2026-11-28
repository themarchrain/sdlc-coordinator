package configuration

import (
	"sdlc-coordinator/internal/config"
)

// FromLegacyConfig 只搬运系统段（Agent Runner 与调度）；历史环境变量中的
// 组织段键（代码仓库、IM）已随配置双层化作废，不再导入。接入槽位不属于
// env 导入范围：Connections 置空，启动校验不通过时需在 UI 重新配置。
func FromLegacyConfig(legacy config.Config) (RuntimeConfig, error) {
	runtimeConfig := RuntimeConfig{
		AgentRunner: AgentRunnerConfig{
			ServiceURL: legacy.AgentRunner.ServiceURL,
			Provider:   legacy.AgentRunner.Provider,
			Effort:     legacy.AgentRunner.Effort, TaskTimeout: durationString(legacy.AgentRunner.TaskTimeout),
		},
		Scheduler: SchedulerConfig{
			Enabled:             legacy.Scheduler.Enabled,
			Interval:            durationString(legacy.Scheduler.Interval),
			CallbackBaseURL:     legacy.Scheduler.TickRequest.CallbackBaseURL,
			DispatchLimit:       legacy.Scheduler.TickRequest.DispatchLimit,
			PollLimit:           legacy.Scheduler.TickRequest.PollLimit,
			ReconciliationLimit: legacy.Scheduler.TickRequest.ReconciliationLimit,
			FinalizationLimit:   legacy.Scheduler.TickRequest.FinalizationLimit,
			RecoveryLimit:       legacy.Scheduler.TickRequest.RecoveryLimit,
			EffectLimit:         legacy.Scheduler.TickRequest.EffectLimit,
		},
	}
	return ApplyDefaults(runtimeConfig), nil
}

func durationString(value interface{ String() string }) string {
	return value.String()
}
