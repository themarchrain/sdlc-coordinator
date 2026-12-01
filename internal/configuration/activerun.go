package configuration

import (
	"context"
	"fmt"
	"strings"
)

// ActiveRun 是一条在途执行的钉定信息：恢复依赖 create_spec_json 里的接入
// 快照（base_url 与 header 名一致是恢复前提），header 值已脱敏只取名。
type ActiveRun struct {
	RunID           string
	Provider        string
	API             string
	BaseURL         string
	HeaderNames     []string
	SpecUnparseable bool
}

// ActiveRunGuard 是在途执行的只读视图，由 app 层注入实现。
type ActiveRunGuard interface {
	ActiveRuns(ctx context.Context) ([]ActiveRun, error)
}

// ActiveRunConflict 是一次保存命中的一条在途执行明细。
type ActiveRunConflict struct {
	RunID    string `json:"run_id"`
	Provider string `json:"provider"`
	API      string `json:"api"`
}

// ActiveRunsConflictError 表示本次编辑命中了在途执行钉定的协议槽位：
// 保存被拒绝，不写新 revision、不触发重启。
type ActiveRunsConflictError struct {
	Runs []ActiveRunConflict
}

func (e *ActiveRunsConflictError) Error() string {
	return fmt.Sprintf("存在在途执行使用该接入槽位（%d 条）", len(e.Runs))
}

// evaluateSlotChanges 比较槽位增删、接入字段和凭据，显式 set/clear 也算变更。
// Runner 地址变化影响所有槽位。
func evaluateSlotChanges(current, candidate RuntimeConfig, request SecretChanges) map[string]bool {
	changed := map[string]bool{}
	keys := map[string]bool{}
	for key := range current.AgentRunner.Connections {
		keys[key] = true
	}
	for key := range candidate.AgentRunner.Connections {
		keys[key] = true
	}
	for key := range keys {
		currentSlot, hasCurrent := current.AgentRunner.Connections[key]
		candidateSlot, hasCandidate := candidate.AgentRunner.Connections[key]
		if hasCurrent != hasCandidate {
			changed[key] = true
			continue
		}
		if strings.TrimSpace(currentSlot.BaseURL) != strings.TrimSpace(candidateSlot.BaseURL) ||
			strings.TrimSpace(currentSlot.Model) != strings.TrimSpace(candidateSlot.Model) ||
			currentSlot.APIKey != candidateSlot.APIKey ||
			strings.TrimSpace(currentSlot.CustomHeadersJSON) != strings.TrimSpace(candidateSlot.CustomHeadersJSON) {
			changed[key] = true
			continue
		}
		if secretChange, ok := request.Connections[key]; ok {
			if secretChange.APIKey != nil || secretChange.ClearAPIKey || secretChange.CustomHeadersJSON != nil || secretChange.ClearCustomHeadersJSON {
				changed[key] = true
			}
		}
	}
	if strings.TrimSpace(current.AgentRunner.ServiceURL) != strings.TrimSpace(candidate.AgentRunner.ServiceURL) {
		for _, format := range []string{APIFormatAnthropicMessages, APIFormatOpenAICompletions, APIFormatOpenAIResponses} {
			changed[format] = true
		}
	}
	return changed
}

// checkActiveRuns 在途拦截：在途执行钉定的协议落在变更集合里即拒绝保存。
// pi-cli 比 create_spec_json 的 provider.api；codex-cli 恒 Responses，
// claude-cli 恒 Anthropic；规格缺失/解析失败或 provider 无法判定时按命中
// 处理（fail closed）。guard 查询失败按内部错误返回，保存放弃。
func (service *Service) checkActiveRuns(ctx context.Context, current, candidate RuntimeConfig, request UpdateRequest) error {
	if service.activeRunGuard == nil {
		return nil
	}
	runs, err := service.activeRunGuard.ActiveRuns(ctx)
	if err != nil {
		return fmt.Errorf("list active runs: %w", err)
	}
	changed := evaluateSlotChanges(current, candidate, request.Secrets)
	conflicts := []ActiveRunConflict{}
	for _, run := range runs {
		// 规格解析失败的在途执行无法证明它没有钉在被编辑的槽位上：
		// 无论本次编辑是否触及连接槽位，一律按命中处理（fail closed）。
		if run.SpecUnparseable {
			conflicts = append(conflicts, ActiveRunConflict{RunID: run.RunID, Provider: run.Provider, API: run.API})
			continue
		}
		if len(changed) == 0 {
			continue
		}
		pinned := pinnedRunnerProtocol(run.Provider, run.API)
		if pinned == "" || changed[pinned] {
			conflicts = append(conflicts, ActiveRunConflict{RunID: run.RunID, Provider: run.Provider, API: pinned})
		}
	}
	if len(conflicts) > 0 {
		return &ActiveRunsConflictError{Runs: conflicts}
	}
	return nil
}

func pinnedRunnerProtocol(provider, api string) string {
	switch strings.TrimSpace(provider) {
	case "codex-cli":
		return APIFormatOpenAIResponses
	case "claude-cli":
		return APIFormatAnthropicMessages
	case "pi-cli":
		switch api {
		case APIFormatOpenAICompletions, APIFormatOpenAIResponses, APIFormatAnthropicMessages:
			return api
		}
	}
	return ""
}
