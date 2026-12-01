package configuration

import "errors"

var ErrCLIUnsupported = errors.New("no complete connection slot supports this cli")

// ResolveCLIConnection 按内置映射表解析 CLI 的生效接入槽位。pi-cli 的协议
// 选路是代码里的固定优先级 completions > responses > anthropic，取第一个完整
// 槽位；codex-cli 固定 Responses，claude-cli 固定 Anthropic。槽位不完整不算
// 可用；模型跟随选中槽位，不跨槽校验。
func ResolveCLIConnection(cli string, connections map[string]ConnectionSlot) (ConnectionSlot, string, error) {
	var candidates []string
	switch cli {
	case "pi-cli":
		candidates = []string{APIFormatOpenAICompletions, APIFormatOpenAIResponses, APIFormatAnthropicMessages}
	case "codex-cli":
		candidates = []string{APIFormatOpenAIResponses}
	case "claude-cli":
		candidates = []string{APIFormatAnthropicMessages}
	default:
		return ConnectionSlot{}, "", ErrCLIUnsupported
	}
	for _, format := range candidates {
		if slot, ok := connections[format]; ok && slotComplete(slot) {
			return slot, format, nil
		}
	}
	return ConnectionSlot{}, "", ErrCLIUnsupported
}

// CLISupportedBySlots 是内置映射表的唯一判定入口，Validate、消费者校验与
// 能力端点都从这里取真值。
func CLISupportedBySlots(cli string, connections map[string]ConnectionSlot) bool {
	_, _, err := ResolveCLIConnection(cli, connections)
	return err == nil
}

// SupportedCLIs 按固定顺序 codex-cli、claude-cli、pi-cli 过滤出当前槽位支持的 CLI。
func SupportedCLIs(connections map[string]ConnectionSlot) []string {
	order := []string{"codex-cli", "claude-cli", "pi-cli"}
	supported := make([]string, 0, len(order))
	for _, cli := range order {
		if CLISupportedBySlots(cli, connections) {
			supported = append(supported, cli)
		}
	}
	return supported
}
