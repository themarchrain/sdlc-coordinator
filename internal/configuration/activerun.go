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

// evaluateSlotChanges 计算候选配置相对库内最新快照的变更槽位集合：槽位增删、
// base_url/model/custom_headers_json（名集合或值）变化、请求显式 set/clear
// 该槽位 api_key。service_url 变化单独按全命中处理（单端点形态下它就是在
// 途执行恢复时的 Runner 地址）。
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
		var pinned string
		known := true
		switch strings.TrimSpace(run.Provider) {
		case "pi-cli":
			pinned = run.API
		case "codex-cli":
			pinned = APIFormatOpenAIResponses
		case "claude-cli":
			pinned = APIFormatAnthropicMessages
		default:
			known = false
		}
		if !known || pinned == "" || changed[pinned] {
			conflicts = append(conflicts, ActiveRunConflict{RunID: run.RunID, Provider: run.Provider, API: run.API})
		}
	}
	if len(conflicts) > 0 {
		return &ActiveRunsConflictError{Runs: conflicts}
	}
	return nil
}
