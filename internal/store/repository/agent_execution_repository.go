package repository

import (
	"context"
	"fmt"
	"time"

	"sdlc-coordinator/internal/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type AgentExecutionRepository struct {
	db *gorm.DB
}

func NewAgentExecutionRepository(db *gorm.DB) *AgentExecutionRepository {
	return &AgentExecutionRepository{db: db}
}

func (r *AgentExecutionRepository) Create(ctx context.Context, execution *model.AgentExecution) error {
	if err := r.db.WithContext(ctx).Create(execution).Error; err != nil {
		return fmt.Errorf("create agent execution: %w", err)
	}
	return nil
}

func (r *AgentExecutionRepository) Update(ctx context.Context, execution *model.AgentExecution) error {
	result := r.db.WithContext(ctx).Model(&model.AgentExecution{}).
		Where("run_id = ? AND execution_id = ? AND request_hash = ?", execution.RunID, execution.ExecutionID, execution.RequestHash).
		Where("status NOT IN ? OR status = ?", terminalExecutionStatuses(), execution.Status).
		Select("*").Omit("id", "run_id", "execution_id", "request_hash", "create_spec_json", "created_at").Updates(execution)
	if result.Error != nil {
		return fmt.Errorf("update agent execution: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		stored, err := r.GetByRunID(ctx, execution.RunID)
		if err != nil {
			return err
		}
		*execution = *stored
	}
	return nil
}

func terminalExecutionStatuses() []model.AgentExecutionStatus {
	return []model.AgentExecutionStatus{model.AgentExecutionStatusSucceeded, model.AgentExecutionStatusFailed, model.AgentExecutionStatusCancelled, model.AgentExecutionStatusInterrupted}
}

func (r *AgentExecutionRepository) CreateDispatchIntent(ctx context.Context, execution *model.AgentExecution) error {
	return withLockedCurrentRun(ctx, r.db, execution.RunID, func(tx *gorm.DB, run *model.Run) error {
		if run.Status != model.RunStatusRunning && run.Status != model.RunStatusFinalizing {
			return ErrTaskNotClaimable
		}
		if run.RunnerEndpoint != "" && run.RunnerEndpoint != execution.RunnerEndpoint {
			return ErrTaskNotClaimable
		}
		if err := tx.Model(run).Updates(map[string]any{"external_system": "agent-runner", "external_id": execution.ExecutionID}).Error; err != nil {
			return err
		}
		return tx.Create(execution).Error
	})
}

func (r *AgentExecutionRepository) TouchLastObservedAt(ctx context.Context, runID string, at time.Time) error {
	if err := r.db.WithContext(ctx).Model(&model.AgentExecution{}).
		Where("run_id = ? AND status IN ?", runID, []model.AgentExecutionStatus{
			model.AgentExecutionStatusDispatching, model.AgentExecutionStatusAccepted,
			model.AgentExecutionStatusStarting, model.AgentExecutionStatusRunning,
		}).Update("last_observed_at", at).Error; err != nil {
		return fmt.Errorf("touch agent execution observation for run %s: %w", runID, err)
	}
	return nil
}

func (r *AgentExecutionRepository) SettleUnacceptedIfDispatching(ctx context.Context, runID string, now time.Time) (bool, error) {
	result := r.db.WithContext(ctx).Model(&model.AgentExecution{}).
		Where("run_id = ? AND status = ?", runID, model.AgentExecutionStatusDispatching).
		Updates(map[string]any{
			"status":           model.AgentExecutionStatusInterrupted,
			"error_code":       "dispatch_not_accepted_after_run_terminal",
			"error_message":    "run finalized before runner accepted the execution",
			"finished_at":      now,
			"last_observed_at": now,
		})
	if result.Error != nil {
		return false, fmt.Errorf("settle unaccepted execution for run %s: %w", runID, result.Error)
	}
	return result.RowsAffected == 1, nil
}

// SettleOrphanedDispatchIntents 是 dispatching 意图行的兜底收敛出口：任务
// 已不再对应该 run（租约回收、改派到新 run、任务终态）时，该行等不到对账
// 收敛，只会一直充当在途执行阻塞配置保存。按 run_id 条件结算（status 仍为
// dispatching 才写），与正常对账路径并发安全、重复执行幂等。结算不回读
// runner，也不关心远端是否已接受 Create——取舍是任务不再引用该 run 后停止
// 无界等待，代价是可能放弃一个远端已接受但从未被观测的执行（与
// SettleUnacceptedIfDispatching 同一语义档位）。先查孤儿再按 ID 条件更新，
// 不把同表子查询内嵌进 UPDATE：MySQL 禁止这种写法（ERROR 1093）。
func (r *AgentExecutionRepository) SettleOrphanedDispatchIntents(ctx context.Context, now time.Time) (int64, error) {
	orphaned := r.db.WithContext(ctx).Model(&model.AgentExecution{}).
		Select("agent_executions.run_id").
		Joins("LEFT JOIN runs ON runs.run_id = agent_executions.run_id").
		Joins("LEFT JOIN tasks ON tasks.task_id = runs.task_id").
		Where("agent_executions.status = ?", model.AgentExecutionStatusDispatching).
		Where("runs.run_id IS NULL OR tasks.task_id IS NULL OR tasks.current_run_id IS NULL OR tasks.current_run_id != agent_executions.run_id OR tasks.status NOT IN ?",
			[]model.TaskStatus{model.TaskStatusClaimed, model.TaskStatusRunning, model.TaskStatusFinalizing})
	var orphans []struct{ RunID string }
	if err := orphaned.Scan(&orphans).Error; err != nil {
		return 0, fmt.Errorf("list orphaned dispatch intents: %w", err)
	}
	if len(orphans) == 0 {
		return 0, nil
	}
	runIDs := make([]string, 0, len(orphans))
	for _, orphan := range orphans {
		runIDs = append(runIDs, orphan.RunID)
	}
	result := r.db.WithContext(ctx).Model(&model.AgentExecution{}).
		Where("status = ? AND run_id IN ?", model.AgentExecutionStatusDispatching, runIDs).
		Updates(map[string]any{
			"status":           model.AgentExecutionStatusInterrupted,
			"error_code":       "dispatch_intent_orphaned",
			"error_message":    "task no longer references this run; dispatch intent settled as unaccepted",
			"finished_at":      now,
			"last_observed_at": now,
		})
	if result.Error != nil {
		return 0, fmt.Errorf("settle orphaned dispatch intents: %w", result.Error)
	}
	return result.RowsAffected, nil
}

// UpdateRunnerEndpointIfUnchanged 以旧端点值为条件推进端点列（列级条件写，
// 不整行覆盖）。fallback 轮换在远端 Create 之前调用：新目标必须先落库，
// 接管方才不会按旧端点重发同一 run 造成双执行。0 行且库内已是他方更新时
// 由调用方按不确定语义处理（保持待对账，不换端点）。
func (r *AgentExecutionRepository) UpdateRunnerEndpointIfUnchanged(ctx context.Context, runID, fromEndpoint, toEndpoint string) error {
	return withLockedCurrentRun(ctx, r.db, runID, func(tx *gorm.DB, _ *model.Run) error {
		result := tx.Model(&model.AgentExecution{}).
			Where("run_id = ? AND runner_endpoint = ?", runID, fromEndpoint).
			Update("runner_endpoint", toEndpoint)
		if result.Error != nil {
			return fmt.Errorf("update runner endpoint for run %s: %w", runID, result.Error)
		}
		if result.RowsAffected != 1 {
			return fmt.Errorf("runner endpoint for run %s was changed concurrently (expected %q)", runID, fromEndpoint)
		}
		return nil
	})
}

func (r *AgentExecutionRepository) GetByRunID(ctx context.Context, runID string) (*model.AgentExecution, error) {
	var execution model.AgentExecution
	if err := r.db.WithContext(ctx).Where("run_id = ?", runID).First(&execution).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get agent execution by run id: %w", err)
	}
	return &execution, nil
}

func (r *AgentExecutionRepository) ListActive(ctx context.Context, limit int) ([]model.AgentExecution, error) {
	if limit <= 0 {
		limit = 100
	}
	var executions []model.AgentExecution
	if err := r.db.WithContext(ctx).
		Where("status IN ?", []model.AgentExecutionStatus{
			model.AgentExecutionStatusAccepted,
			model.AgentExecutionStatusStarting,
			model.AgentExecutionStatusRunning,
		}).
		Order("last_observed_at ASC").
		Order("id ASC").
		Limit(limit).
		Find(&executions).Error; err != nil {
		return nil, fmt.Errorf("list active agent executions: %w", err)
	}
	return executions, nil
}

// ListActiveRuns 返回在途执行行（状态 ∈ dispatching/accepted/starting/running），
// 供系统配置保存的在途拦截读取。limit<=0 表示不截断——在途拦截必须覆盖全部
// 在途执行，截断会让保存静默漏拦远端窗口之外的 run。与 ListActive 的区别：
// dispatching 意图行已经写入了钉定的接入快照，同样算在途。
func (r *AgentExecutionRepository) ListActiveRuns(ctx context.Context, limit int) ([]model.AgentExecution, error) {
	query := r.db.WithContext(ctx).
		Where("status IN ?", []model.AgentExecutionStatus{
			model.AgentExecutionStatusDispatching,
			model.AgentExecutionStatusAccepted,
			model.AgentExecutionStatusStarting,
			model.AgentExecutionStatusRunning,
		}).
		Order("last_observed_at ASC").
		Order("id ASC")
	if limit > 0 {
		query = query.Limit(limit)
	}
	var executions []model.AgentExecution
	if err := query.Find(&executions).Error; err != nil {
		return nil, fmt.Errorf("list in-flight agent executions: %w", err)
	}
	return executions, nil
}

func (r *AgentExecutionRepository) UpsertEvents(ctx context.Context, events []model.AgentExecutionEvent) error {
	if len(events) == 0 {
		return nil
	}
	if err := r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "execution_id"}, {Name: "seq"}},
		DoNothing: true,
	}).Create(&events).Error; err != nil {
		return fmt.Errorf("upsert agent execution events: %w", err)
	}
	return nil
}
