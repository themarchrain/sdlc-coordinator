package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/store/repository"

	"go.uber.org/zap"
)

const (
	defaultArtifactRetention = 7 * 24 * time.Hour
	artifactCleanupBatchSize = 10
	// artifactPurgeLeaseWindow 是清理归属哨兵的有效期；失败或持有者退出后，到期才允许重试。
	artifactPurgeLeaseWindow = 30 * time.Minute
)

type ArtifactCleanupResult struct {
	RunID       string `json:"run_id"`
	ExecutionID string `json:"execution_id,omitempty"`
	Purged      bool   `json:"purged"`
	Error       string `json:"error,omitempty"`
}

func (o *Orchestrator) cleanupExpiredArtifacts(ctx context.Context) []ArtifactCleanupResult {
	if o.agentExecutions == nil || o.runnerArtifacts == nil || o.resultSubmissions == nil {
		return nil
	}
	if o.runWorkspaceCleaner == nil {
		return nil
	}
	// 保留期读失败时本轮不清理：删除不可逆，猜一个天数可能误删在保期内
	// 的产物。
	retention, err := o.readArtifactRetention(ctx)
	if err != nil {
		return []ArtifactCleanupResult{{Error: err.Error()}}
	}
	now := o.now().UTC()
	runs, err := o.runs.ListSucceededForArtifactCleanup(ctx, now.Add(-retention), now.Add(-artifactPurgeLeaseWindow), artifactCleanupBatchSize)
	if err != nil {
		return []ArtifactCleanupResult{{Error: err.Error()}}
	}
	results := make([]ArtifactCleanupResult, 0, len(runs))
	for _, run := range runs {
		result := o.purgeSucceededRunArtifacts(ctx, run)
		results = append(results, result)
	}
	if stops, ok := o.stops.(stoppedArtifactCleanupPort); ok {
		stopped, err := stops.ListCleanupReady(ctx, now.Add(-retention), now.Add(-artifactPurgeLeaseWindow), artifactCleanupBatchSize)
		if err != nil {
			return append(results, ArtifactCleanupResult{Error: err.Error()})
		}
		for _, run := range stopped {
			results = append(results, o.purgeStoppedRunArtifacts(ctx, stops, run))
		}
	}
	if err := o.pruneExpiredReviewSnapshots(ctx, now, retention); err != nil {
		results = append(results, ArtifactCleanupResult{Error: err.Error()})
	}
	return results
}

// readArtifactRetention 读产物保留时长；未装配来源时用内置默认。
func (o *Orchestrator) readArtifactRetention(ctx context.Context) (time.Duration, error) {
	if o.artifactRetention == nil {
		return defaultArtifactRetention, nil
	}
	retention, err := o.artifactRetention(ctx)
	if err != nil {
		return 0, fmt.Errorf("read artifact retention: %w", err)
	}
	return retention, nil
}

// pruneExpiredReviewSnapshots 按保留期回收失败终态 run 的模板快照。这类 run
// 不进任何产物清理候选，快照无人消费却按模板体量常驻；run 行与决定列保留，
// 审计仍能看出该 run 用过哪个模板。快照是纯 DB 行删除且幂等，不需要清理归属
// 哨兵，双实例同时执行最多各自删到同一批行。
func (o *Orchestrator) pruneExpiredReviewSnapshots(ctx context.Context, now time.Time, retention time.Duration) error {
	runIDs, err := o.runs.ListReviewSkillSnapshotsForRetention(ctx, now.Add(-retention), artifactCleanupBatchSize)
	if err != nil {
		return err
	}
	if len(runIDs) == 0 {
		return nil
	}
	deleted, err := o.runs.DeleteReviewSkillSnapshots(ctx, runIDs)
	if err != nil {
		return err
	}
	if o.logger != nil && deleted > 0 {
		o.logger.Info("pruned expired review skill snapshots", zap.Int64("snapshots", deleted), zap.Int("runs", len(runIDs)))
	}
	return nil
}

func (o *Orchestrator) purgeSucceededRunArtifacts(ctx context.Context, run model.Run) ArtifactCleanupResult {
	result := ArtifactCleanupResult{RunID: run.RunID}
	execution, err := o.agentExecutions.GetByRunID(ctx, run.RunID)
	if err != nil && !errors.Is(err, repository.ErrNotFound) {
		result.Error = err.Error()
		return result
	}
	if execution != nil {
		result.ExecutionID = execution.ExecutionID
		if !fullySucceededExecution(execution) {
			return result
		}
	}
	submission, err := o.resultSubmissions.GetByRunID(ctx, run.RunID)
	if err != nil && !errors.Is(err, repository.ErrNotFound) {
		result.Error = err.Error()
		return result
	}
	if execution != nil {
		if submission == nil || submission.Status != model.ResultSubmissionStatusSucceeded || strings.TrimSpace(submission.ErrorMessage) != "" {
			return result
		}
	} else if submission != nil {
		return result
	}
	if o.writebacks != nil {
		writebacks, listErr := o.writebacks.ListByRunID(ctx, run.RunID)
		if listErr != nil {
			result.Error = listErr.Error()
			return result
		}
		for _, writeback := range writebacks {
			if writeback.Status != model.WritebackStatusSucceeded {
				return result
			}
		}
	}
	if o.effects != nil {
		effects, listErr := o.effects.ListByRunID(ctx, run.RunID)
		if listErr != nil {
			result.Error = listErr.Error()
			return result
		}
		for _, effect := range effects {
			// 投递未核验与 succeeded/skipped 一样放行:它是无人工出路的终态,
			// 挡着会让 run 产物永久滞留清理候选并占满批次;送达凭据与原因
			// 元数据都在效果记录中,不依赖产物。
			if effect.Status != model.EffectStatusSucceeded && effect.Status != model.EffectStatusSkipped && effect.Status != model.EffectStatusDeliveryUnverified {
				return result
			}
		}
	}
	claimedAt := o.now().UTC()
	claimID := model.NewID("purge")
	applied, err := o.runs.MarkArtifactsPurgingIfUnclean(ctx, run.RunID, claimID, claimedAt, claimedAt.Add(-artifactPurgeLeaseWindow))
	if err != nil {
		result.Error = err.Error()
		return result
	}
	if !applied {
		return result
	}
	return o.deleteRunArtifacts(ctx, run, result, claimID)
}

type stoppedArtifactCleanupPort interface {
	ListCleanupReady(context.Context, time.Time, time.Time, int) ([]model.Run, error)
	ClaimCleanup(context.Context, string, string, time.Time, time.Time) (bool, error)
}

func (o *Orchestrator) purgeStoppedRunArtifacts(ctx context.Context, stops stoppedArtifactCleanupPort, run model.Run) ArtifactCleanupResult {
	result := ArtifactCleanupResult{RunID: run.RunID, ExecutionID: run.ExternalID}
	execution, err := o.agentExecutions.GetByRunID(ctx, run.RunID)
	if err != nil && !errors.Is(err, repository.ErrNotFound) {
		result.Error = err.Error()
		return result
	}
	if execution != nil {
		result.ExecutionID = execution.ExecutionID
	}
	now := o.now().UTC()
	claimID := model.NewID("purge")
	claimed, err := stops.ClaimCleanup(ctx, run.RunID, claimID, now, now.Add(-artifactPurgeLeaseWindow))
	if err != nil {
		result.Error = err.Error()
		return result
	}
	if !claimed {
		return result
	}
	return o.deleteRunArtifacts(ctx, run, result, claimID)
}

func (o *Orchestrator) deleteRunArtifacts(ctx context.Context, run model.Run, result ArtifactCleanupResult, claimID string) ArtifactCleanupResult {
	if err := o.runWorkspaceCleaner.RemoveRunWorkspace(ctx, run.TaskID, run.RunID); err != nil {
		result.Error = err.Error()
		return result
	}
	var deleteErr error
	if result.ExecutionID != "" {
		if routed, ok := o.runnerArtifacts.(interface {
			DeleteForRun(context.Context, string, string) error
		}); ok {
			deleteErr = routed.DeleteForRun(ctx, run.RunID, result.ExecutionID)
		} else {
			deleteErr = o.runnerArtifacts.Delete(ctx, result.ExecutionID)
		}
	}
	if deleteErr != nil {
		result.Error = deleteErr.Error()
		return result
	}
	completed, err := o.runs.CompleteArtifactsPurging(ctx, run.RunID, claimID, o.now().UTC())
	if err != nil {
		result.Error = err.Error()
		return result
	}
	result.Purged = completed
	return result
}

func fullySucceededExecution(execution *model.AgentExecution) bool {
	if execution == nil {
		return false
	}
	return execution.Status == model.AgentExecutionStatusSucceeded &&
		strings.TrimSpace(execution.ResultHash) != "" &&
		strings.TrimSpace(execution.ErrorCode) == "" &&
		strings.TrimSpace(execution.ErrorMessage) == ""
}
