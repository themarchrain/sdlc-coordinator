package events

import "strings"

const defaultConflictResolutionContext = "Resolve merge conflicts with the target branch and verify relevant tests."

var conflictResolutionCommands = map[string]struct{}{
	"/fix-conflict":      {},
	"/fix-conflicts":     {},
	"/resolve-conflict":  {},
	"/resolve-conflicts": {},
}

// commentStartsWithIgnore 只检查正文第一条非空行的首个 token，避免正文中提到
// /ignore 误吞正常评论。
func commentStartsWithIgnore(note string) bool {
	line, ok := firstNonEmptyCommentLine(note)
	if !ok {
		return false
	}
	fields := strings.Fields(line)
	return len(fields) > 0 && strings.EqualFold(fields[0], "/ignore")
}

func firstNonEmptyCommentLine(note string) (string, bool) {
	normalized := strings.ReplaceAll(note, "\r\n", "\n")
	for _, line := range strings.Split(normalized, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed, true
		}
	}
	return "", false
}

func splitFirstCommentToken(line string) (string, string) {
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return "", ""
	}
	token := fields[0]
	remainder := strings.TrimLeft(line[len(token):], " \t\r\n\f\v")
	return token, remainder
}

// parseConflictResolutionCommand 匹配首行首个 token 的解冲突命令别名；其余文本
// （同行剩余内容与后续行）作为 resume_context，空上下文回落默认说明。
func parseConflictResolutionCommand(note string) (resumeContext, slashCommand string, ok bool) {
	normalized := strings.ReplaceAll(note, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	for index, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		token, remainder := splitFirstCommentToken(line)
		canonical := strings.ToLower(token)
		if _, matched := conflictResolutionCommands[canonical]; !matched {
			return "", "", false
		}
		rest := remainder
		if index+1 < len(lines) {
			tail := strings.Join(lines[index+1:], "\n")
			if strings.TrimSpace(rest) == "" {
				rest = tail
			} else if strings.TrimSpace(tail) != "" {
				rest = rest + "\n" + tail
			}
		}
		context := strings.TrimSpace(rest)
		if context == "" {
			context = defaultConflictResolutionContext
		}
		return context, canonical, true
	}
	return "", "", false
}

func parseMergeRequestComment(note string) (resumeContext, slashCommand string, conflict bool, ok bool) {
	if context, command, matched := parseConflictResolutionCommand(note); matched {
		return context, command, true, true
	}
	context, ok := parseGitLabComment(note)
	return context, "", false, ok
}

// parseGitLabComment 把整条评论作为 resume/rework 上下文。正文首个非空行
// 恰为 "Developer Agent: resume" 时剥离该行，仅剩标记的评论
// 由上层按空上下文拒绝。
func parseGitLabComment(note string) (string, bool) {
	note = strings.TrimSpace(strings.ReplaceAll(note, "\r\n", "\n"))
	if note == "" {
		return "", false
	}
	lines := strings.Split(note, "\n")
	for index, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if strings.TrimSpace(line) == "Developer Agent: resume" {
			return strings.TrimSpace(strings.Join(lines[index+1:], "\n")), true
		}
		break
	}
	return note, true
}
