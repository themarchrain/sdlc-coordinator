package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"sdlc-coordinator/internal/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	// ErrReviewBundleNotPinnable 表示 run 不是当前可派发且仍为 pending 的
	// reviewer run：决定一旦固定即只读，首次固定只能由有效接手者完成。
	ErrReviewBundleNotPinnable = errors.New("review bundle cannot be pinned")
	// ErrReviewBundleSnapshotMissing 表示应有快照却缺失或损坏：恢复路径必须
	// 报错，不得重新渲染。
	ErrReviewBundleSnapshotMissing = errors.New("review bundle snapshot is missing or corrupt")
)

// requiredBundleFiles 是任务包三个保留文件名（与 internal/agent 的渲染器
// 常量一致）；快照缺任一文件即视为不可重放。
var requiredBundleFiles = []string{"task-context.json", "result-schema.json", "prompt.md"}

type RunRepository struct {
	db *gorm.DB
}

func NewRunRepository(db *gorm.DB) *RunRepository {
	return &RunRepository{db: db}
}

func (r *RunRepository) Create(ctx context.Context, run *model.Run) error {
	if err := r.db.WithContext(ctx).Create(run).Error; err != nil {
		return fmt.Errorf("create run: %w", err)
	}
	return nil
}

func (r *RunRepository) Update(ctx context.Context, run *model.Run) error {
	result := r.db.WithContext(ctx).Model(&model.Run{}).Where("run_id = ? AND status <> ?", run.RunID, model.RunStatusInterrupted).Select("*").Omit("id", "run_id", "task_id", "created_at").Updates(run)
	if result.Error != nil {
		return fmt.Errorf("update run: %w", result.Error)
	}
	if result.RowsAffected != 1 {
		return ErrTaskInterrupted
	}
	return nil
}

// UpdateProviderIfEmpty 仅在 run 尚未钉住 CLI 时写入 provider 列。列级
// 条件更新不整行覆盖：钉住发生在分钟级的工作区准备之后，整行保存会把
// 并发终态化的状态字段回滚成旧值。
func (r *RunRepository) UpdateProviderIfEmpty(ctx context.Context, runID, provider string) error {
	if err := r.db.WithContext(ctx).Model(&model.Run{}).
		Where("run_id = ? AND (provider = '' OR provider IS NULL)", runID).
		Update("provider", provider).Error; err != nil {
		return fmt.Errorf("update run provider: %w", err)
	}
	return nil
}

// UpdateEffortIfEmpty 仅在 run 尚未钉住推理强度时写入 effort 列；动机与
// UpdateProviderIfEmpty 相同：列级条件更新不整行覆盖，避免把并发终态化
// 的状态字段回滚成旧值。
func (r *RunRepository) UpdateEffortIfEmpty(ctx context.Context, runID, effort string) error {
	if err := r.db.WithContext(ctx).Model(&model.Run{}).
		Where("run_id = ? AND (effort = '' OR effort IS NULL)", runID).
		Update("effort", effort).Error; err != nil {
		return fmt.Errorf("update run effort: %w", err)
	}
	return nil
}

// UpdateTaskTimeoutIfEmpty 仅在 run 尚未钉住单任务超时时写入
// task_timeout_seconds 列；动机与 UpdateProviderIfEmpty 相同：列级条件
// 更新不整行覆盖，避免把并发终态化的状态字段回滚成旧值。
func (r *RunRepository) UpdateTaskTimeoutIfEmpty(ctx context.Context, runID string, seconds int64) error {
	if err := r.db.WithContext(ctx).Model(&model.Run{}).
		Where("run_id = ? AND (task_timeout_seconds = 0 OR task_timeout_seconds IS NULL)", runID).
		Update("task_timeout_seconds", seconds).Error; err != nil {
		return fmt.Errorf("update run task timeout: %w", err)
	}
	return nil
}

// UpdateDispatchProjection 只写派发投影列（external_system/external_id/
// input_json）：不整行覆盖，避免把并发推进的状态字段回滚成旧快照。
func (r *RunRepository) UpdateDispatchProjection(ctx context.Context, runID, externalSystem, externalID, inputJSON string) error {
	if err := r.db.WithContext(ctx).Model(&model.Run{}).
		Where("run_id = ?", runID).
		Updates(map[string]any{
			"external_system": externalSystem,
			"external_id":     externalID,
			"input_json":      inputJSON,
		}).Error; err != nil {
		return fmt.Errorf("update run dispatch projection: %w", err)
	}
	return nil
}

// PinRunnerEndpointIfEmpty 仅在 run 尚未钉住 runner 端点时写入端点列（列级
// 条件更新，动机同 UpdateProviderIfEmpty）。端点必须在工作区准备之前钉住：
// 准备、任务包投递、执行、commit/push、清理全链按同一端点寻址，崩溃恢复
// 路径按钉住值重放，不换 runner。
func (r *RunRepository) PinRunnerEndpointIfEmpty(ctx context.Context, runID, endpoint string) error {
	return withLockedCurrentRun(ctx, r.db, runID, func(tx *gorm.DB, _ *model.Run) error {
		if err := tx.Model(&model.Run{}).
			Where("run_id = ? AND (runner_endpoint = '' OR runner_endpoint IS NULL)", runID).
			Update("runner_endpoint", endpoint).Error; err != nil {
			return fmt.Errorf("pin run runner endpoint: %w", err)
		}
		return nil
	})
}

// ClearRunnerEndpointIfMatch 仅在 run 当前钉住的端点仍等于给定值时清除该列：
// 端点归属复核发现改派时回滚本次钉住，条件匹配不覆盖并发方写入的新值。
func (r *RunRepository) ClearRunnerEndpointIfMatch(ctx context.Context, runID, endpoint string) error {
	return withLockedCurrentRun(ctx, r.db, runID, func(tx *gorm.DB, _ *model.Run) error {
		if err := tx.Model(&model.Run{}).
			Where("run_id = ? AND runner_endpoint = ?", runID, endpoint).
			Update("runner_endpoint", "").Error; err != nil {
			return fmt.Errorf("clear run runner endpoint: %w", err)
		}
		return nil
	})
}

// PinRunnerWorkspacePathIfEmpty 仅在 run 尚未记录 runner 工作区路径时写入
// （prepare 返回值）。恢复路径按该路径重建执行请求，两侧路径不共享时这是
// 唯一权威来源。
func (r *RunRepository) PinRunnerWorkspacePathIfEmpty(ctx context.Context, runID, path string) error {
	if err := r.db.WithContext(ctx).Model(&model.Run{}).
		Where("run_id = ? AND (runner_workspace_path = '' OR runner_workspace_path IS NULL)", runID).
		Update("runner_workspace_path", path).Error; err != nil {
		return fmt.Errorf("pin run runner workspace path: %w", err)
	}
	return nil
}

// UpdateFailedIfInFlight 仅在 run 仍处于在途状态时把状态置为 failed 并写
// error_message、completed_at，返回是否实际生效。在途集合取 pending、
// running、finalizing，是既有终态写路径界定终态集合（succeeded、failed、
// blocked）的补集：迟到失败回写持有派发前的旧快照，分钟级工作区准备窗口
// 内 run 可能已被结果回传通道终态化，条件不满足时不落任何列、不整行覆盖，
// 避免把并发终态回滚成旧值。
func (r *RunRepository) UpdateFailedIfInFlight(ctx context.Context, runID, message string, completedAt time.Time) (bool, error) {
	result := r.db.WithContext(ctx).Model(&model.Run{}).
		Where("run_id = ? AND status IN ?", runID, []model.RunStatus{
			model.RunStatusPending, model.RunStatusRunning, model.RunStatusFinalizing,
		}).
		Updates(map[string]any{
			"status":        model.RunStatusFailed,
			"error_message": message,
			"completed_at":  completedAt,
		})
	if result.Error != nil {
		return false, fmt.Errorf("update run failure if in flight: %w", result.Error)
	}
	return result.RowsAffected > 0, nil
}

func (r *RunRepository) GetByRunID(ctx context.Context, runID string) (*model.Run, error) {
	var run model.Run
	if err := r.db.WithContext(ctx).Where("run_id = ?", runID).First(&run).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get run by id: %w", err)
	}
	return &run, nil
}

// ListTerminalWithActiveExecution 列出 run 行已终态、但 AgentExecution 投影
// 仍未闭合的 run：MCP 主通道首提即终态化 run 行，执行投影要等 CLI 进程退出
// 后的最终观察才能收尾；tick 用它补一次观察，防止投影滞留 running 令
// artifact 清理永久跳过。
func (r *RunRepository) ListTerminalWithActiveExecution(ctx context.Context, limit int) ([]model.Run, error) {
	if limit <= 0 {
		limit = 100
	}
	var runs []model.Run
	if err := r.db.WithContext(ctx).
		Joins("JOIN agent_executions ae ON ae.run_id = runs.run_id").
		Where("runs.status IN ?", []model.RunStatus{model.RunStatusSucceeded, model.RunStatusFailed, model.RunStatusBlocked}).
		Where("runs.external_system = ?", "agent-runner").
		Where("ae.status IN ?", []model.AgentExecutionStatus{model.AgentExecutionStatusDispatching, model.AgentExecutionStatusAccepted, model.AgentExecutionStatusStarting, model.AgentExecutionStatusRunning}).
		Order("ae.last_observed_at ASC").
		Order("ae.id ASC").
		Limit(limit).
		Select("runs.*").
		Find(&runs).Error; err != nil {
		return nil, fmt.Errorf("list terminal runs with active execution: %w", err)
	}
	return runs, nil
}

// ListInFlightForDisabledTenantCleanup 列出停用组织仍需收敛的在途 run：
// run 自身仍为 running，或关联的 AgentExecution 仍处活跃状态。按更新时间
// 与主键升序返回，供停用清理批量下发停止请求。
func (r *RunRepository) ListInFlightForDisabledTenantCleanup(ctx context.Context, limit int) ([]model.Run, error) {
	if limit <= 0 {
		limit = 100
	}
	var runs []model.Run
	if err := r.db.WithContext(ctx).
		Where("runs.status = ? OR EXISTS (SELECT 1 FROM agent_executions ae WHERE ae.run_id = runs.run_id AND ae.status IN ?)",
			model.RunStatusRunning,
			[]model.AgentExecutionStatus{
				model.AgentExecutionStatusDispatching, model.AgentExecutionStatusAccepted,
				model.AgentExecutionStatusStarting, model.AgentExecutionStatusRunning,
			}).
		Order("runs.updated_at ASC").
		Order("runs.id ASC").
		Limit(limit).
		Find(&runs).Error; err != nil {
		return nil, fmt.Errorf("list in-flight runs for disabled tenant cleanup: %w", err)
	}
	return runs, nil
}

func (r *RunRepository) ListRunning(ctx context.Context, limit int) ([]model.Run, error) {
	if limit <= 0 {
		limit = 100
	}

	var runs []model.Run
	if err := r.db.WithContext(ctx).
		Where("status = ?", model.RunStatusRunning).
		Order("updated_at ASC").
		Order("id ASC").
		Limit(limit).
		Find(&runs).Error; err != nil {
		return nil, fmt.Errorf("list running runs: %w", err)
	}
	return runs, nil
}

func (r *RunRepository) ListRunningAfter(ctx context.Context, afterID uint, limit int) ([]model.Run, error) {
	if limit <= 0 {
		limit = 100
	}

	var runs []model.Run
	if err := r.db.WithContext(ctx).
		Where("status = ? AND id > ?", model.RunStatusRunning, afterID).
		Order("id ASC").
		Limit(limit).
		Find(&runs).Error; err != nil {
		return nil, fmt.Errorf("list running runs after %d: %w", afterID, err)
	}
	return runs, nil
}

func (r *RunRepository) ListSucceededForArtifactCleanup(ctx context.Context, scope ArtifactRetentionScope, staleBefore time.Time, limit int) ([]model.Run, error) {
	if limit <= 0 {
		limit = 10
	}
	var runs []model.Run
	query := applyArtifactRetentionFilter(r.db.WithContext(ctx).Model(&model.Run{}), scope)
	if err := query.
		Where("runs.status = ? AND runs.error_message = ? AND runs.completed_at IS NOT NULL AND runs.artifacts_purged_at IS NULL AND (runs.artifacts_purge_started_at IS NULL OR runs.artifacts_purge_started_at <= ?)",
			model.RunStatusSucceeded, "", staleBefore).
		Where(`((runs.external_system = ? AND EXISTS (SELECT 1 FROM agent_executions ae WHERE ae.run_id = runs.run_id AND ae.status = ? AND TRIM(COALESCE(ae.result_hash, '')) <> '' AND TRIM(COALESCE(ae.error_code, '')) = '' AND TRIM(COALESCE(ae.error_message, '')) = '') AND EXISTS (SELECT 1 FROM result_submissions rs WHERE rs.run_id = runs.run_id AND rs.status = ? AND TRIM(COALESCE(rs.error_message, '')) = '')) OR (runs.external_system = '' AND runs.worker_role = ? AND NOT EXISTS (SELECT 1 FROM agent_executions ae WHERE ae.run_id = runs.run_id) AND NOT EXISTS (SELECT 1 FROM result_submissions rs WHERE rs.run_id = runs.run_id) AND EXISTS (SELECT 1 FROM developer_delivery_checkpoints c WHERE c.run_id = runs.run_id AND TRIM(COALESCE(c.merge_target_sha, '')) <> '')))`,
			"agent-runner", model.AgentExecutionStatusSucceeded, model.ResultSubmissionStatusSucceeded, "DeveloperWorker").
		Where("NOT EXISTS (SELECT 1 FROM stop_requests s WHERE s.run_id = runs.run_id)").
		Where("NOT EXISTS (SELECT 1 FROM writebacks wb WHERE wb.run_id = runs.run_id AND (wb.status IS NULL OR wb.status <> ?))", model.WritebackStatusSucceeded).
		Where("NOT EXISTS (SELECT 1 FROM effects e WHERE e.run_id = runs.run_id AND (e.status IS NULL OR e.status NOT IN ?))", []model.EffectStatus{model.EffectStatusSucceeded, model.EffectStatusSkipped, model.EffectStatusDeliveryUnverified}).
		Order("runs.artifacts_purge_started_at ASC").
		Order("runs.completed_at ASC").
		Order("runs.id ASC").
		Select("runs.*").
		Limit(limit).
		Find(&runs).Error; err != nil {
		return nil, fmt.Errorf("list succeeded runs for artifact cleanup: %w", err)
	}
	return runs, nil
}

// ListCapacityDeferredForArtifactCleanup 列出容量回滚遗留的 interrupted run：
// 无 stop 请求、无执行投影、非当前 run、无活跃交付租约、无未终态
// writeback/effect，且已到保留期、尚未完成产物清理。
func (r *RunRepository) ListCapacityDeferredForArtifactCleanup(ctx context.Context, scope ArtifactRetentionScope, staleBefore, now time.Time, limit int) ([]model.Run, error) {
	if limit <= 0 {
		limit = 10
	}
	var runs []model.Run
	query := applyCapacityRollbackCleanupEligibility(applyArtifactRetentionFilter(r.db.WithContext(ctx).Model(&model.Run{}), scope), r.db, now)
	if err := query.
		Where("runs.completed_at IS NOT NULL AND runs.artifacts_purged_at IS NULL AND (runs.artifacts_purge_started_at IS NULL OR runs.artifacts_purge_started_at <= ?)", staleBefore).
		Order("runs.completed_at ASC").
		Order("runs.id ASC").
		Select("runs.*").
		Limit(limit).
		Find(&runs).Error; err != nil {
		return nil, fmt.Errorf("list capacity-rejected runs for artifact cleanup: %w", err)
	}
	return runs, nil
}

// CapacityRollbackCleanupReady 报告容量回滚遗留的 interrupted run 是否满足
// 立即清理条件：不是任务当前 run、无执行投影、无活跃交付租约、无未终态
// writeback/effect。
func (r *RunRepository) CapacityRollbackCleanupReady(ctx context.Context, runID string, now time.Time) (bool, error) {
	if strings.TrimSpace(runID) == "" {
		return false, nil
	}
	var run model.Run
	err := r.db.WithContext(ctx).Select("run_id", "status").Where("run_id = ?", runID).Take(&run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("load run for capacity rollback cleanup readiness: %w", err)
	}
	if run.Status != model.RunStatusInterrupted {
		return false, nil
	}
	query := applyCapacityRollbackCleanupEligibility(r.db.WithContext(ctx).Model(&model.Run{}), r.db, now)
	var count int64
	if err := query.Where("runs.run_id = ?", runID).Count(&count).Error; err != nil {
		return false, fmt.Errorf("check capacity rollback cleanup readiness: %w", err)
	}
	return count > 0, nil
}

// ListExpiredTerminalForDisabledTenantCleanup 列出停用组织已过保留期的终态
// run：无在途执行、无活跃交付租约、尚未完成产物清理。
func (r *RunRepository) ListExpiredTerminalForDisabledTenantCleanup(ctx context.Context, scope ArtifactRetentionScope, staleBefore, now time.Time, limit int) ([]model.Run, error) {
	if limit <= 0 {
		limit = 10
	}
	var runs []model.Run
	query := withoutActiveDeveloperDeliveryLease(applyArtifactRetentionFilter(r.db.WithContext(ctx).Model(&model.Run{}), scope), r.db, now)
	if err := query.
		Where("runs.status IN ?", []model.RunStatus{model.RunStatusSucceeded, model.RunStatusFailed, model.RunStatusBlocked, model.RunStatusInterrupted}).
		Where("runs.completed_at IS NOT NULL AND runs.artifacts_purged_at IS NULL AND (runs.artifacts_purge_started_at IS NULL OR runs.artifacts_purge_started_at <= ?)", staleBefore).
		Where("NOT EXISTS (SELECT 1 FROM agent_executions ae WHERE ae.run_id = runs.run_id AND ae.status IN ?)",
			[]model.AgentExecutionStatus{model.AgentExecutionStatusDispatching, model.AgentExecutionStatusAccepted, model.AgentExecutionStatusStarting, model.AgentExecutionStatusRunning}).
		Order("runs.completed_at ASC").
		Order("runs.id ASC").
		Select("runs.*").
		Limit(limit).
		Find(&runs).Error; err != nil {
		return nil, fmt.Errorf("list expired terminal runs for disabled tenant cleanup: %w", err)
	}
	return runs, nil
}

// HasResidualWorkspaces 检查是否仍有未清理的 Runner 工作区残留：在途 run、
// 未闭合执行投影，或尚未打标清理且产生过工作区的 run。
func (r *RunRepository) HasResidualWorkspaces(ctx context.Context) (bool, error) {
	found, err := r.anyRowExist(ctx, r.db.WithContext(ctx).Model(&model.Run{}).
		Where("status = ?", model.RunStatusRunning))
	if err != nil {
		return false, fmt.Errorf("check running runs for residual workspaces: %w", err)
	}
	if found {
		return true, nil
	}
	found, err = r.anyRowExist(ctx, r.db.WithContext(ctx).Model(&model.AgentExecution{}).
		Where("status IN ?", []model.AgentExecutionStatus{
			model.AgentExecutionStatusDispatching, model.AgentExecutionStatusAccepted,
			model.AgentExecutionStatusStarting, model.AgentExecutionStatusRunning,
		}))
	if err != nil {
		return false, fmt.Errorf("check active executions for residual workspaces: %w", err)
	}
	if found {
		return true, nil
	}
	found, err = r.anyRowExist(ctx, r.db.WithContext(ctx).Model(&model.Run{}).
		Where("artifacts_purged_at IS NULL AND (TRIM(COALESCE(runner_workspace_path, '')) <> '' OR external_system = ?)", "agent-runner"))
	if err != nil {
		return false, fmt.Errorf("check unpurged workspaces: %w", err)
	}
	return found, nil
}

func (r *RunRepository) anyRowExist(_ context.Context, query *gorm.DB) (bool, error) {
	var row struct{ ID uint }
	err := query.Select("id").Limit(1).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// MarkArtifactsPurgingIfUnclean 抢占未完成清理的 run；超期归属可被接管。
func (r *RunRepository) MarkArtifactsPurgingIfUnclean(ctx context.Context, runID, claimID string, now, staleBefore time.Time) (bool, error) {
	result := r.db.WithContext(ctx).
		Model(&model.Run{}).
		Where("run_id = ? AND artifacts_purged_at IS NULL AND (artifacts_purge_started_at IS NULL OR artifacts_purge_started_at <= ?)", runID, staleBefore).
		Updates(map[string]any{"artifacts_purge_started_at": now, "artifacts_purge_claim_id": claimID})
	if result.Error != nil {
		return false, fmt.Errorf("mark artifacts purging: %w", result.Error)
	}
	return result.RowsAffected == 1, nil
}

func (r *RunRepository) CompleteArtifactsPurging(ctx context.Context, runID, claimID string, now time.Time) (bool, error) {
	completed := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&model.Run{}).
			Where("run_id = ? AND artifacts_purge_claim_id = ? AND artifacts_purged_at IS NULL", runID, claimID).
			Updates(map[string]any{"artifacts_purged_at": now, "artifacts_purge_started_at": nil, "artifacts_purge_claim_id": ""})
		if result.Error != nil {
			return fmt.Errorf("complete artifacts purging: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			return nil
		}
		// 快照与清理标记同事务：标记成功而快照残留，或快照已删而标记未落，
		// 都会让重放/重试看到不一致的状态。
		if err := tx.Where("run_id = ?", runID).Delete(&model.RunReviewSkill{}).Error; err != nil {
			return fmt.Errorf("delete review bundle snapshot: %w", err)
		}
		completed = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return completed, nil
}

// ListReviewSkillSnapshotsForRetention 列出失败终态 run 的过期快照：这些
// run 不满足任何产物清理候选口径（成功全绿或已确认停止），快照会永久残留。
// 只返回 run_id，删除范围由 DeleteReviewSkillSnapshots 承接。
func (r *RunRepository) ListReviewSkillSnapshotsForRetention(ctx context.Context, scope ArtifactRetentionScope, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 10
	}
	var runIDs []string
	query := applyArtifactRetentionFilter(r.db.WithContext(ctx).Model(&model.Run{}), scope)
	if err := query.
		Where("runs.status IN ?", []model.RunStatus{model.RunStatusFailed, model.RunStatusBlocked, model.RunStatusInterrupted}).
		Where("runs.completed_at IS NOT NULL").
		Where("EXISTS (SELECT 1 FROM run_review_skills rs WHERE rs.run_id = runs.run_id)").
		Order("runs.completed_at ASC").
		Order("runs.id ASC").
		Limit(limit).
		Pluck("runs.run_id", &runIDs).Error; err != nil {
		return nil, fmt.Errorf("list review snapshots for retention: %w", err)
	}
	return runIDs, nil
}

// DeleteReviewSkillSnapshots 删除指定 run 的模板快照行。run 行与其
// review_template_* 决定列保留，作为该 run 用过哪个模板的审计证据。
func (r *RunRepository) DeleteReviewSkillSnapshots(ctx context.Context, runIDs []string) (int64, error) {
	if len(runIDs) == 0 {
		return 0, nil
	}
	result := r.db.WithContext(ctx).Where("run_id IN ?", runIDs).Delete(&model.RunReviewSkill{})
	if result.Error != nil {
		return 0, fmt.Errorf("delete review skill snapshots: %w", result.Error)
	}
	return result.RowsAffected, nil
}

// PinReviewerBundle 原子固定 reviewer run 的模板决定与重放快照：只有仍为
// pending、仍在途且仍是任务当前 run 的 run 才能首次固定；决定固定后只读。
func (r *RunRepository) PinReviewerBundle(ctx context.Context, runID string, decision model.ReviewBundleDecision) error {
	switch decision.Mode {
	case model.ReviewTemplateModeGeneric, model.ReviewTemplateModeApplied, model.ReviewTemplateModeFallback:
	default:
		return fmt.Errorf("%w: mode %q is not a final decision", ErrReviewBundleNotPinnable, decision.Mode)
	}
	filesJSON := ""
	if decision.Mode == model.ReviewTemplateModeApplied || decision.Mode == model.ReviewTemplateModeFallback {
		for _, name := range requiredBundleFiles {
			if _, ok := decision.Files[name]; !ok {
				return fmt.Errorf("%w: %s is missing", ErrReviewBundleSnapshotMissing, name)
			}
		}
		raw, err := json.Marshal(decision.Files)
		if err != nil {
			return fmt.Errorf("encode review bundle snapshot: %w", err)
		}
		filesJSON = string(raw)
	}

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&model.Run{}).
			Where("run_id = ? AND review_template_mode = ?", runID, model.ReviewTemplateModePending).
			Where("status IN ?", []model.RunStatus{model.RunStatusPending, model.RunStatusRunning}).
			Where("EXISTS (SELECT 1 FROM tasks WHERE tasks.task_id = runs.task_id AND tasks.current_run_id = runs.run_id)").
			Updates(map[string]any{
				"review_template_mode":            decision.Mode,
				"review_template_id":              decision.TemplateID,
				"review_template_name":            decision.TemplateName,
				"review_template_revision":        decision.TemplateRevision,
				"review_template_hash":            decision.TemplateHash,
				"review_template_fallback_reason": decision.FallbackReason,
			})
		if result.Error != nil {
			return fmt.Errorf("pin review bundle: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			var count int64
			if err := tx.Model(&model.Run{}).Where("run_id = ?", runID).Count(&count).Error; err != nil {
				return fmt.Errorf("check reviewer run: %w", err)
			}
			if count == 0 {
				return ErrNotFound
			}
			return ErrReviewBundleNotPinnable
		}
		if filesJSON == "" {
			return nil
		}
		return tx.Clauses(clause.OnConflict{UpdateAll: true}).
			Create(&model.RunReviewSkill{RunID: runID, FilesJSON: filesJSON}).Error
	})
}

// LoadReviewerBundle 读取已固定的决定；applied/fallback 必须带完整快照，
// 缺失或损坏即恢复错误，绝不回退到重新渲染。
func (r *RunRepository) LoadReviewerBundle(ctx context.Context, runID string) (model.ReviewBundleDecision, error) {
	var run model.Run
	err := r.db.WithContext(ctx).Where("run_id = ?", runID).First(&run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.ReviewBundleDecision{}, ErrNotFound
	}
	if err != nil {
		return model.ReviewBundleDecision{}, fmt.Errorf("load reviewer run: %w", err)
	}
	decision := model.ReviewBundleDecision{
		Mode:             run.ReviewTemplateMode,
		TemplateID:       run.ReviewTemplateID,
		TemplateName:     run.ReviewTemplateName,
		TemplateRevision: run.ReviewTemplateRevision,
		TemplateHash:     run.ReviewTemplateHash,
		FallbackReason:   run.ReviewTemplateFallbackReason,
	}
	if decision.Mode != model.ReviewTemplateModeApplied && decision.Mode != model.ReviewTemplateModeFallback {
		return decision, nil
	}
	var snapshot model.RunReviewSkill
	err = r.db.WithContext(ctx).Where("run_id = ?", runID).First(&snapshot).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.ReviewBundleDecision{}, ErrReviewBundleSnapshotMissing
	}
	if err != nil {
		return model.ReviewBundleDecision{}, fmt.Errorf("load review bundle snapshot: %w", err)
	}
	var files map[string]string
	if err := json.Unmarshal([]byte(snapshot.FilesJSON), &files); err != nil {
		return model.ReviewBundleDecision{}, ErrReviewBundleSnapshotMissing
	}
	for _, name := range requiredBundleFiles {
		if _, ok := files[name]; !ok {
			return model.ReviewBundleDecision{}, ErrReviewBundleSnapshotMissing
		}
	}
	decision.Files = files
	return decision, nil
}

// EndpointsInUse 返回给定端点集合中仍被占用的端点：存在 running run、
// 活跃 AgentExecution，或尚未完成产物清理标记的 run。仅供 Runner 解绑
// 前检查使用；输入端点按原样匹配，输出去重并排序。
func (r *RunRepository) EndpointsInUse(ctx context.Context, endpoints []string) ([]string, error) {
	candidates := make([]string, 0, len(endpoints))
	seen := make(map[string]struct{}, len(endpoints))
	for _, endpoint := range endpoints {
		trimmed := strings.TrimSpace(endpoint)
		if trimmed == "" {
			continue
		}
		if _, duplicate := seen[trimmed]; duplicate {
			continue
		}
		seen[trimmed] = struct{}{}
		candidates = append(candidates, trimmed)
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	used := make(map[string]struct{})
	var runningEndpoints []string
	if err := r.db.WithContext(ctx).Model(&model.Run{}).
		Where("status = ? AND runner_endpoint IN ?", model.RunStatusRunning, candidates).
		Distinct().Pluck("runner_endpoint", &runningEndpoints).Error; err != nil {
		return nil, fmt.Errorf("list running run endpoints for release check: %w", err)
	}
	for _, endpoint := range runningEndpoints {
		used[endpoint] = struct{}{}
	}
	active := []model.AgentExecutionStatus{
		model.AgentExecutionStatusDispatching, model.AgentExecutionStatusAccepted,
		model.AgentExecutionStatusStarting, model.AgentExecutionStatusRunning,
	}
	var executionEndpoints []string
	if err := r.db.WithContext(ctx).Model(&model.AgentExecution{}).
		Where("status IN ? AND runner_endpoint IN ?", active, candidates).
		Distinct().Pluck("runner_endpoint", &executionEndpoints).Error; err != nil {
		return nil, fmt.Errorf("list active execution endpoints for release check: %w", err)
	}
	for _, endpoint := range executionEndpoints {
		used[endpoint] = struct{}{}
	}
	var legacyExecutionEndpoints []string
	if err := r.db.WithContext(ctx).
		Table("agent_executions AS ae").
		Joins("JOIN runs ON runs.run_id = ae.run_id").
		Where("ae.status IN ? AND (ae.runner_endpoint IS NULL OR TRIM(ae.runner_endpoint) = '')", active).
		Where("runs.runner_endpoint IN ?", candidates).
		Distinct().Pluck("runs.runner_endpoint", &legacyExecutionEndpoints).Error; err != nil {
		return nil, fmt.Errorf("list legacy active execution endpoints for release check: %w", err)
	}
	for _, endpoint := range legacyExecutionEndpoints {
		used[endpoint] = struct{}{}
	}
	var unpurgedEndpoints []string
	if err := r.db.WithContext(ctx).Model(&model.Run{}).
		Where("artifacts_purged_at IS NULL AND runner_endpoint IN ?", candidates).
		Distinct().Pluck("runner_endpoint", &unpurgedEndpoints).Error; err != nil {
		return nil, fmt.Errorf("list unpurged run endpoints for release check: %w", err)
	}
	for _, endpoint := range unpurgedEndpoints {
		used[endpoint] = struct{}{}
	}
	result := make([]string, 0, len(used))
	for endpoint := range used {
		result = append(result, endpoint)
	}
	sort.Strings(result)
	return result, nil
}
