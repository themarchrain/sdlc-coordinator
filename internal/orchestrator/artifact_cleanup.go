package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/registeredrepo"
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

type disabledTenantStatusCheck func(context.Context) (bool, error)

func disabledTenantCheckFrom(checks []func(context.Context) (bool, error)) disabledTenantStatusCheck {
	if len(checks) == 0 {
		return nil
	}
	return disabledTenantStatusCheck(checks[0])
}

func tenantStillDisabled(ctx context.Context, check disabledTenantStatusCheck) (bool, error) {
	if check == nil {
		return true, nil
	}
	return check(ctx)
}

func (o *Orchestrator) cleanupExpiredArtifacts(ctx context.Context) []ArtifactCleanupResult {
	results, _ := o.cleanupExpiredArtifactsGuarded(ctx, nil)
	return results
}

func (o *Orchestrator) cleanupExpiredArtifactsGuarded(ctx context.Context, check disabledTenantStatusCheck) ([]ArtifactCleanupResult, bool) {
	if o.agentExecutions == nil || o.runnerArtifacts == nil || o.resultSubmissions == nil {
		return nil, false
	}
	if o.runWorkspaceCleaner == nil {
		return nil, false
	}
	// 保留期读失败时本轮不清理：删除不可逆，猜一个天数可能误删在保期内
	// 的产物。
	retention, err := o.readArtifactRetention(ctx)
	if err != nil {
		return []ArtifactCleanupResult{{Error: err.Error()}}, false
	}
	repoRetentions, err := o.readRepoArtifactRetentions(ctx)
	if err != nil {
		return []ArtifactCleanupResult{{Error: err.Error()}}, false
	}
	now := o.now().UTC()
	scope, warnings := buildArtifactRetentionScope(now, retention, repoRetentions)
	results := append([]ArtifactCleanupResult(nil), warnings...)
	stop := func() bool {
		allowed, verifyErr := tenantStillDisabled(ctx, check)
		if verifyErr != nil {
			results = append(results, ArtifactCleanupResult{Error: fmt.Sprintf("verify tenant disabled status: %v", verifyErr)})
			return true
		}
		return !allowed
	}
	if stop() {
		return results, true
	}
	runs, err := o.runs.ListSucceededForArtifactCleanup(ctx, scope, now.Add(-artifactPurgeLeaseWindow), artifactCleanupBatchSize)
	if err != nil {
		return append(results, ArtifactCleanupResult{Error: err.Error()}), false
	}
	for _, run := range runs {
		if stop() {
			return results, true
		}
		result := o.purgeSucceededRunArtifacts(ctx, run)
		results = append(results, result)
	}
	if stops, ok := o.stops.(stoppedArtifactCleanupPort); ok {
		if stop() {
			return results, true
		}
		stopped, err := stops.ListCleanupReady(ctx, scope, now.Add(-artifactPurgeLeaseWindow), artifactCleanupBatchSize)
		if err != nil {
			return append(results, ArtifactCleanupResult{Error: err.Error()}), false
		}
		for _, run := range stopped {
			if stop() {
				return results, true
			}
			results = append(results, o.purgeStoppedRunArtifacts(ctx, stops, run))
		}
	}
	if capacityRuns, ok := o.runs.(capacityDeferredArtifactCleanupPort); ok {
		if stop() {
			return results, true
		}
		capacityDeferred, err := capacityRuns.ListCapacityDeferredForArtifactCleanup(ctx, scope, now.Add(-artifactPurgeLeaseWindow), now, artifactCleanupBatchSize)
		if err != nil {
			results = append(results, ArtifactCleanupResult{Error: err.Error()})
		} else {
			for _, run := range capacityDeferred {
				if stop() {
					return results, true
				}
				results = append(results, o.purgeCapacityDeferredRunArtifacts(ctx, run))
			}
		}
	}
	if stop() {
		return results, true
	}
	if err := o.pruneExpiredReviewSnapshots(ctx, scope); err != nil {
		results = append(results, ArtifactCleanupResult{Error: err.Error()})
	}
	return results, false
}

// CleanupDisabledTenantArtifacts 对停用组织执行在途收敛与工作区过期清理：
// 先停止仍在途的 run 并推进停止对账，再跑标准清理与过期终态清理；仅当
// 清理过程无报错且无残留工作区时返回 false。传入的 stillDisabled 在停止
// 在途 run、删除产物前复核组织仍为停用；复核返回 false 时立即中止，不
// 停止活跃 run、不清理产物。
func (o *Orchestrator) CleanupDisabledTenantArtifacts(ctx context.Context, stillDisabled ...func(context.Context) (bool, error)) ([]ArtifactCleanupResult, bool, error) {
	check := disabledTenantCheckFrom(stillDisabled)
	allowed, err := tenantStillDisabled(ctx, check)
	if err != nil {
		return []ArtifactCleanupResult{{Error: fmt.Sprintf("verify tenant disabled status: %v", err)}}, true, nil
	}
	if !allowed {
		return nil, true, nil
	}
	results, aborted, err := o.convergeDisabledTenantInFlight(ctx, check)
	if err != nil {
		return results, true, err
	}
	if aborted {
		return results, true, nil
	}
	cleanupResults, stopped := o.cleanupExpiredArtifactsGuarded(ctx, check)
	results = append(results, cleanupResults...)
	if stopped {
		return results, true, nil
	}
	terminal, aborted, err := o.cleanupExpiredTerminalArtifacts(ctx, check)
	if err != nil {
		results = append(results, ArtifactCleanupResult{Error: err.Error()})
		return results, true, nil
	}
	results = append(results, terminal...)
	if aborted {
		return results, true, nil
	}
	residual, err := o.HasResidualWorkspaces(ctx)
	if err != nil {
		return results, true, err
	}
	if artifactCleanupHasErrors(results) {
		return results, true, nil
	}
	return results, residual, nil
}

const disabledTenantConvergenceLimit = 100

type disabledTenantInFlightRunLister interface {
	ListInFlightForDisabledTenantCleanup(context.Context, int) ([]model.Run, error)
}

type taskStopRequestLookup interface {
	GetForTask(context.Context, string) (*model.StopRequest, error)
}

// convergeDisabledTenantInFlight 复用既有停止入口收敛停用组织在途执行：
// 对尚无停止请求的 run 幂等下发 StopRun，推进远端取消对账，再结算孤儿
// dispatching 意图。无在途 run 时仍结算孤儿意图，保证重复调用幂等。
func (o *Orchestrator) convergeDisabledTenantInFlight(ctx context.Context, check disabledTenantStatusCheck) ([]ArtifactCleanupResult, bool, error) {
	results := []ArtifactCleanupResult{}
	verify := func() (bool, error) {
		allowed, err := tenantStillDisabled(ctx, check)
		if err != nil {
			return false, fmt.Errorf("verify tenant disabled status: %w", err)
		}
		return allowed, nil
	}
	if o.stops != nil {
		if lister, ok := o.runs.(disabledTenantInFlightRunLister); ok {
			runs, err := lister.ListInFlightForDisabledTenantCleanup(ctx, disabledTenantConvergenceLimit)
			if err != nil {
				results = append(results, ArtifactCleanupResult{Error: err.Error()})
			} else {
				lookup, hasLookup := o.stops.(taskStopRequestLookup)
				for _, run := range runs {
					if ctx.Err() != nil {
						results = append(results, ArtifactCleanupResult{Error: ctx.Err().Error()})
						break
					}
					allowed, verifyErr := verify()
					if verifyErr != nil {
						results = append(results, ArtifactCleanupResult{Error: verifyErr.Error()})
						return results, false, verifyErr
					}
					if !allowed {
						return results, true, nil
					}
					if hasLookup {
						if _, lookupErr := lookup.GetForTask(ctx, run.TaskID); lookupErr == nil {
							continue
						} else if !errors.Is(lookupErr, repository.ErrNotFound) {
							results = append(results, ArtifactCleanupResult{RunID: run.RunID, Error: fmt.Sprintf("lookup stop request: %v", lookupErr)})
							continue
						}
					}
					if _, stopErr := o.StopRun(ctx, run.RunID, StopActor{UserID: "system:tenant-disabled"}, "tenant disabled"); stopErr != nil {
						if errors.Is(stopErr, repository.ErrStopNotCurrentRun) || errors.Is(stopErr, repository.ErrStopAlreadyTerminal) || errors.Is(stopErr, repository.ErrNotFound) {
							continue
						}
						results = append(results, ArtifactCleanupResult{RunID: run.RunID, Error: fmt.Sprintf("stop in-flight run: %v", stopErr)})
					}
				}
			}
		}
		allowed, verifyErr := verify()
		if verifyErr != nil {
			results = append(results, ArtifactCleanupResult{Error: verifyErr.Error()})
			return results, false, verifyErr
		}
		if !allowed {
			return results, true, nil
		}
		if o.workItemLeases != nil {
			if reconcileErr := o.ReconcileStops(ctx, 20); reconcileErr != nil {
				results = append(results, ArtifactCleanupResult{Error: fmt.Sprintf("reconcile stops: %v", reconcileErr)})
			}
		}
	}
	allowed, verifyErr := verify()
	if verifyErr != nil {
		results = append(results, ArtifactCleanupResult{Error: verifyErr.Error()})
		return results, false, verifyErr
	}
	if !allowed {
		return results, true, nil
	}
	if o.dispatchIntentSettler != nil {
		if _, settleErr := o.dispatchIntentSettler.SettleOrphanedDispatchIntents(ctx, o.now()); settleErr != nil {
			results = append(results, ArtifactCleanupResult{Error: fmt.Sprintf("settle orphaned dispatch intents: %v", settleErr)})
		}
	}
	return results, false, nil
}

// HasResidualWorkspaces 检查是否仍有未清理的 Runner 工作区残留。
func (o *Orchestrator) HasResidualWorkspaces(ctx context.Context) (bool, error) {
	if o == nil || o.runs == nil {
		return false, errors.New("orchestrator run repository is required")
	}
	return o.runs.HasResidualWorkspaces(ctx)
}

func artifactCleanupHasErrors(results []ArtifactCleanupResult) bool {
	for _, result := range results {
		if strings.TrimSpace(result.Error) != "" {
			return true
		}
	}
	return false
}

func (o *Orchestrator) cleanupExpiredTerminalArtifacts(ctx context.Context, check disabledTenantStatusCheck) ([]ArtifactCleanupResult, bool, error) {
	if o.agentExecutions == nil || o.runnerArtifacts == nil || o.runWorkspaceCleaner == nil {
		return nil, false, nil
	}
	retention, err := o.readArtifactRetention(ctx)
	if err != nil {
		return nil, false, err
	}
	repoRetentions, err := o.readRepoArtifactRetentions(ctx)
	if err != nil {
		return nil, false, err
	}
	now := o.now().UTC()
	scope, warnings := buildArtifactRetentionScope(now, retention, repoRetentions)
	results := append([]ArtifactCleanupResult(nil), warnings...)
	runs, err := o.runs.ListExpiredTerminalForDisabledTenantCleanup(ctx, scope, now.Add(-artifactPurgeLeaseWindow), now, artifactCleanupBatchSize)
	if err != nil {
		return results, false, err
	}
	for _, run := range runs {
		allowed, verifyErr := tenantStillDisabled(ctx, check)
		if verifyErr != nil {
			return results, false, fmt.Errorf("verify tenant disabled status: %w", verifyErr)
		}
		if !allowed {
			return results, true, nil
		}
		results = append(results, o.purgeTerminalRunArtifacts(ctx, run))
	}
	return results, false, nil
}

func (o *Orchestrator) purgeCapacityDeferredRunArtifacts(ctx context.Context, run model.Run) ArtifactCleanupResult {
	result := ArtifactCleanupResult{RunID: run.RunID}
	now := o.now().UTC()
	claimID := model.NewID("purge")
	applied, err := o.runs.MarkArtifactsPurgingIfUnclean(ctx, run.RunID, claimID, now, now.Add(-artifactPurgeLeaseWindow))
	if err != nil {
		result.Error = err.Error()
		return result
	}
	if !applied {
		return result
	}
	return o.deleteRunArtifacts(ctx, run, result, claimID)
}

func (o *Orchestrator) purgeTerminalRunArtifacts(ctx context.Context, run model.Run) ArtifactCleanupResult {
	result := ArtifactCleanupResult{RunID: run.RunID, ExecutionID: run.ExternalID}
	execution, err := o.agentExecutions.GetByRunID(ctx, run.RunID)
	if err != nil && !errors.Is(err, repository.ErrNotFound) {
		result.Error = err.Error()
		return result
	}
	if execution != nil {
		result.ExecutionID = execution.ExecutionID
		switch execution.Status {
		case model.AgentExecutionStatusDispatching, model.AgentExecutionStatusAccepted,
			model.AgentExecutionStatusStarting, model.AgentExecutionStatusRunning:
			return result
		}
	}
	now := o.now().UTC()
	claimID := model.NewID("purge")
	applied, err := o.runs.MarkArtifactsPurgingIfUnclean(ctx, run.RunID, claimID, now, now.Add(-artifactPurgeLeaseWindow))
	if err != nil {
		result.Error = err.Error()
		return result
	}
	if !applied {
		return result
	}
	return o.deleteRunArtifacts(ctx, run, result, claimID)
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

func (o *Orchestrator) readRepoArtifactRetentions(ctx context.Context) ([]registeredrepo.RepoArtifactRetention, error) {
	if o.repoArtifactRetentions == nil {
		return nil, nil
	}
	items, err := o.repoArtifactRetentions(ctx)
	if err != nil {
		return nil, fmt.Errorf("read repository artifact retentions: %w", err)
	}
	return items, nil
}

func buildArtifactRetentionScope(now time.Time, globalRetention time.Duration, overrides []registeredrepo.RepoArtifactRetention) (repository.ArtifactRetentionScope, []ArtifactCleanupResult) {
	scope := repository.NewGlobalRetentionScope(now.Add(-globalRetention))
	buckets := make(map[int][]string)
	warnings := make([]ArtifactCleanupResult, 0)
	for _, item := range overrides {
		repositoryID := strings.TrimSpace(item.RepositoryID)
		if repositoryID == "" {
			continue
		}
		scope.ExcludedRepoIDs = append(scope.ExcludedRepoIDs, repositoryID)
		if item.Hours < registeredrepo.MinArtifactRetentionHours || item.Hours > registeredrepo.MaxArtifactRetentionHours {
			warnings = append(warnings, ArtifactCleanupResult{
				Error: fmt.Sprintf("repository %s artifact retention hours %d out of range [%d, %d]",
					repositoryID, item.Hours, registeredrepo.MinArtifactRetentionHours, registeredrepo.MaxArtifactRetentionHours),
			})
			continue
		}
		buckets[item.Hours] = append(buckets[item.Hours], repositoryID)
	}
	sort.Strings(scope.ExcludedRepoIDs)
	hours := make([]int, 0, len(buckets))
	for value := range buckets {
		hours = append(hours, value)
	}
	sort.Ints(hours)
	scope.Overrides = make([]repository.RepoRetentionCutoff, 0, len(hours))
	for _, value := range hours {
		ids := buckets[value]
		sort.Strings(ids)
		scope.Overrides = append(scope.Overrides, repository.RepoRetentionCutoff{
			RepositoryIDs: ids,
			Before:        now.Add(-time.Duration(value) * time.Hour),
		})
	}
	return scope, warnings
}

// pruneExpiredReviewSnapshots 按保留期回收失败终态 run 的模板快照。这类 run
// 不进任何产物清理候选，快照无人消费却按模板体量常驻；run 行与决定列保留，
// 审计仍能看出该 run 用过哪个模板。快照是纯 DB 行删除且幂等，不需要清理归属
// 哨兵，双实例同时执行最多各自删到同一批行。
func (o *Orchestrator) pruneExpiredReviewSnapshots(ctx context.Context, scope repository.ArtifactRetentionScope) error {
	runIDs, err := o.runs.ListReviewSkillSnapshotsForRetention(ctx, scope, artifactCleanupBatchSize)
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

type capacityDeferredArtifactCleanupPort interface {
	ListCapacityDeferredForArtifactCleanup(context.Context, repository.ArtifactRetentionScope, time.Time, time.Time, int) ([]model.Run, error)
}

type stoppedArtifactCleanupPort interface {
	ListCleanupReady(context.Context, repository.ArtifactRetentionScope, time.Time, int) ([]model.Run, error)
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
