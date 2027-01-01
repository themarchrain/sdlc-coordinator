package model

import "time"

// MergeGateAudit 记录自动合并门禁的每次裁决:放行依据(消费了哪些证据、
// 各自取值)、执行结果、回落人工的逐项原因。每次自动合并尝试都留痕,
// 回落也是;每验证任务至多尝试一次,由 task_id 唯一约束承担防重。
type MergeGateAudit struct {
	ID              uint   `gorm:"primaryKey"`
	AuditID         string `gorm:"uniqueIndex;not null;size:128"`
	TaskID          string `gorm:"index;not null;uniqueIndex:idx_merge_gate_task;size:128"`
	RunID           string `gorm:"index;size:128"`
	RepositoryID    string `gorm:"index;not null;size:128"`
	ProjectPath     string
	MergeRequestIID int
	HeadSHA         string
	// Decision 取值 merged / fallback / conflict_resolution_dispatched:
	// merged=平台接受合并,fallback=任一环缺失或平台拒绝而回落人工,
	// conflict_resolution_dispatched=合并冲突后自动派发解冲突任务,原因逐项
	// 写在 ReasonsJSON。
	Decision        string `gorm:"index;size:32"`
	ReasonsJSON     string `gorm:"type:text"`
	MergedCommitSHA string
	ActorKind       string
	CreatedAt       time.Time
}
