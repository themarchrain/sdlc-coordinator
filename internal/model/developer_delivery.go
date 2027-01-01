package model

import (
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"
)

// DeveloperDeliveryCheckpoint 是 Developer 交付的 Coordinator 私有检查点。
// prepare 成功后钉住受信基线(每 run 一行,run 唯一),交付提交创建后、push
// 前以条件更新写入提交 SHA。租户库对 Agent 不可写,检查点是"提交由
// Coordinator 创建"的唯一归属凭据;共享工作区里可伪造的尾注、身份与消息
// 形态都不构成证明。仅存交付元数据,不存 token/密钥。
type DeveloperDeliveryCheckpoint struct {
	ID       uint   `gorm:"primaryKey"`
	TaskID   string `gorm:"index;not null;size:128"`
	RunID    string `gorm:"uniqueIndex;not null;size:128"`
	TaskType string `gorm:"column:task_type;not null"`
	// RepositoryURL/DeliveryBranch 与受信任务元数据绑定,防止检查点被复用
	// 到其他仓或分支。
	RepositoryURL  string `gorm:"column:repository_url;type:text;not null"`
	DeliveryBranch string `gorm:"column:delivery_branch;not null"`
	// BaselineSHA 是 prepare 时的初始 HEAD:固定基线,新建交付提交必须是
	// 它的直接子提交,重试推送也以它为远端漂移判据。
	BaselineSHA string `gorm:"column:baseline_sha;not null"`
	// MergeTargetSHA 是受控解冲突合并到的目标分支 SHA;非空表示本 run 的
	// 交付提交必须是 [BaselineSHA, MergeTargetSHA] 双父合并提交。
	MergeTargetSHA string `gorm:"column:merge_target_sha;size:64"`
	// ConflictFiles 是 prepare 阶段由 Coordinator 计算并钉住的本次合并冲突
	// 文件清单,用于交付阶段校验残留冲突标记,不信任工作区 manifest。
	ConflictFiles []string `gorm:"column:conflict_files;type:text;serializer:json"`
	// CommitSHA 为空=基线已钉、交付提交未创建;只允许从空翻转一次,翻转后
	// 本 run 至多一笔由流程认可的交付提交。
	CommitSHA string `gorm:"column:commit_sha;index;size:64"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

// NormalizeDeveloperConflictFiles 校验并规范化冲突文件清单:仅接受仓库相对
// POSIX 路径,拒绝绝对路径、盘符、反斜杠、空值与目录穿越,结果去重并排序。
func NormalizeDeveloperConflictFiles(files []string) ([]string, error) {
	if len(files) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(files))
	normalized := make([]string, 0, len(files))
	for _, raw := range files {
		value := strings.TrimSpace(raw)
		if value == "" {
			return nil, errors.New("developer delivery conflict files must not contain empty paths")
		}
		if strings.ContainsRune(value, '\x00') || strings.Contains(value, `\`) ||
			strings.HasPrefix(value, "/") || (len(value) >= 2 && value[1] == ':') {
			return nil, fmt.Errorf("developer delivery conflict file path %q is not repository-relative", raw)
		}
		clean := path.Clean(value)
		if clean != value || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
			return nil, fmt.Errorf("developer delivery conflict file path %q is not canonical", raw)
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		normalized = append(normalized, value)
	}
	sort.Strings(normalized)
	return normalized, nil
}

func EqualDeveloperConflictFiles(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
