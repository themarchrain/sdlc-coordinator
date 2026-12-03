package model

import (
	"time"

	"gorm.io/gorm"
)

type RunStatus string

const (
	RunStatusPending     RunStatus = "pending"
	RunStatusRunning     RunStatus = "running"
	RunStatusFinalizing  RunStatus = "finalizing"
	RunStatusSucceeded   RunStatus = "succeeded"
	RunStatusFailed      RunStatus = "failed"
	RunStatusBlocked     RunStatus = "blocked"
	RunStatusInterrupted RunStatus = "interrupted"
)

// Review template modes on a run. Legacy runs keep the column NULL/empty and
// never bind a template; new reviewer runs start as pending and are fixed to
// exactly one final decision before the first delivery.
const (
	ReviewTemplateModePending  = "pending"
	ReviewTemplateModeGeneric  = "generic"
	ReviewTemplateModeApplied  = "applied"
	ReviewTemplateModeFallback = "fallback"
)

type Run struct {
	ID                 uint      `gorm:"primaryKey"`
	RunID              string    `gorm:"uniqueIndex;not null;size:128"`
	TaskID             string    `gorm:"index;not null;size:128"`
	WorkerRole         string    `gorm:"index;not null;size:32"`
	Status             RunStatus `gorm:"index;not null;size:32"`
	RecoveryGeneration uint64    `gorm:"not null;default:0"`
	ExternalSystem     string    `gorm:"index;size:64"`
	ExternalID         string    `gorm:"index;size:128"`
	ExternalURL        string    `gorm:"type:text"`
	InputJSON          string    `gorm:"type:text"`
	OutputJSON         string    `gorm:"type:text"`
	ErrorMessage       string    `gorm:"type:text"`
	// Provider 钉住本 run 派发时实际使用的执行 CLI：组织段配置热切换后，
	// 恢复/投影重建路径按钉住值重放请求，请求哈希与远端既有执行保持一致。
	// 空串表示派发于钉住机制之前（或系统默认），恢复路径回落现取值。
	Provider string `gorm:"index;size:64"`
	// Effort 钉住本 run 派发时实际生效的推理强度，语义与 Provider 一致：
	// 请求哈希覆盖推理强度，热切换后按钉住值重放才能与远端既有执行对上；
	// 空串表示派发于钉住机制之前，恢复路径回落现取值。
	Effort string `gorm:"index;size:32"`
	// TaskTimeoutSeconds 钉住本 run 派发时实际生效的单任务超时（秒），语义
	// 与 Provider/Effort 一致：请求哈希覆盖超时秒数，热切换后按钉住值重放
	// 才能与远端既有执行对上；0 表示派发于钉住机制之前，恢复路径回落现取值。
	TaskTimeoutSeconds int64 `gorm:"index"`
	// RunnerEndpoint 钉住本 run 归属的 runner 端点（远端工作区形态）：准备、
	// 任务包投递、执行、commit/push、清理必须命中同一端点——独立卷下别的
	// runner 既没有该 run 的仓库也没有 Agent 的修改。空串 = 单端点默认形态。
	RunnerEndpoint string `gorm:"column:runner_endpoint;size:512"`
	// RunnerWorkspacePath 记录 runner 侧 run 工作区路径（prepare 返回值）：
	// 独立文件系统下两侧路径不共享，执行请求必须用 runner 自己的路径。
	RunnerWorkspacePath string `gorm:"column:runner_workspace_path;size:1024"`
	// ReviewTemplateMode 固定本次审查使用的方法来源：pending 表示尚未固定，
	// generic/applied/fallback 为最终决定。它不是 run 的执行状态；旧 run 为
	// NULL，永不补绑模板。
	ReviewTemplateMode           string     `gorm:"column:review_template_mode;index;size:16"`
	ReviewTemplateID             string     `gorm:"column:review_template_id;size:128"`
	ReviewTemplateName           string     `gorm:"column:review_template_name;size:256"`
	ReviewTemplateRevision       int        `gorm:"column:review_template_revision"`
	ReviewTemplateHash           string     `gorm:"column:review_template_hash;size:64"`
	ReviewTemplateFallbackReason string     `gorm:"column:review_template_fallback_reason;type:text"`
	StartedAt                    *time.Time `gorm:"index"`
	CompletedAt                  *time.Time `gorm:"index"`
	ArtifactsPurgedAt            *time.Time `gorm:"index"`
	ArtifactsPurgeStartedAt      *time.Time `gorm:"index"`
	ArtifactsPurgeClaimID        string     `gorm:"size:128"`
	CreatedAt                    time.Time
	UpdatedAt                    time.Time
}

func (r *Run) BeforeCreate(tx *gorm.DB) error {
	if r.RunID == "" {
		r.RunID = NewID("run")
	}
	if r.Status == "" {
		r.Status = RunStatusPending
	}
	return nil
}
