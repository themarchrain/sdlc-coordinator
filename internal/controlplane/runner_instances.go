package controlplane

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	runnerendpoint "sdlc-coordinator/internal/runnerpool/endpoint"
	"sdlc-coordinator/internal/store"
)

const maxRunnerInstanceNameLength = 128

// RunnerPoolSummary 是平台 Runner 登记池的计数概览。
type RunnerPoolSummary struct {
	Total          int64
	AvailableCount int64
	AssignedCount  int64
}

// RegisterRunnerInstance 登记一台运维已部署的 Runner 实例：端点严格归一化
// 并全局唯一，写 runner_instance.created 审计。
func (service *Service) RegisterRunnerInstance(ctx context.Context, actor *Actor, name, rawEndpoint string) (*RunnerInstance, error) {
	normalized, err := runnerendpoint.Normalize(rawEndpoint)
	if err != nil {
		return nil, ErrInvalidInput
	}
	name = strings.TrimSpace(name)
	if utf8.RuneCountInString(name) > maxRunnerInstanceNameLength {
		return nil, ErrInvalidInput
	}
	runner := &RunnerInstance{Name: name, EndpointURL: normalized}
	err = service.inTx(ctx, func(ctx context.Context) error {
		if err := service.repo(ctx).CreateRunnerInstance(ctx, runner); err != nil {
			return err
		}
		return service.writeAudit(ctx, actor, 0, "runner_instance.created",
			fmt.Sprintf("runner_id=%d name=%s endpoint=%s", runner.ID, runner.Name, runner.EndpointURL))
	})
	if store.IsDuplicateKey(err) {
		return nil, fmt.Errorf("%w: %w", ErrRunnerEndpointExists, err)
	}
	if err != nil {
		return nil, err
	}
	return runner, nil
}

// ListRunnerInstances 返回平台 Runner 池全量行（id 升序）与总量/空闲/已分配汇总。
func (service *Service) ListRunnerInstances(ctx context.Context) ([]RunnerInstanceView, RunnerPoolSummary, error) {
	rows, err := service.repo(ctx).ListRunnerInstances(ctx)
	if err != nil {
		return nil, RunnerPoolSummary{}, err
	}
	summary := RunnerPoolSummary{Total: int64(len(rows))}
	for _, row := range rows {
		if row.TenantID == nil {
			summary.AvailableCount++
		} else {
			summary.AssignedCount++
		}
	}
	return rows, summary, nil
}

// UpdateRunnerInstance 修改 Runner 名称，端点地址保持不变。
func (service *Service) UpdateRunnerInstance(ctx context.Context, actor *Actor, runnerID uint, name string) (*RunnerInstance, error) {
	name = strings.TrimSpace(name)
	if utf8.RuneCountInString(name) > maxRunnerInstanceNameLength {
		return nil, ErrInvalidInput
	}
	var updated *RunnerInstance
	err := service.inTx(ctx, func(ctx context.Context) error {
		runner, err := service.repo(ctx).GetRunnerInstanceForUpdate(ctx, runnerID)
		if err != nil {
			return err
		}
		now := service.now().UTC()
		changed, err := service.repo(ctx).UpdateRunnerInstanceName(ctx, runnerID, name, now)
		if err != nil {
			return err
		}
		if !changed {
			return ErrRunnerNotFound
		}
		runner.Name = name
		runner.UpdatedAt = now
		updated = runner
		return service.writeAudit(ctx, actor, 0, "runner_instance.updated",
			fmt.Sprintf("runner_id=%d name=%s endpoint=%s", runner.ID, runner.Name, runner.EndpointURL))
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// DeleteRunnerInstance 原子删除一台空闲 Runner；已归属组织时拒绝。
func (service *Service) DeleteRunnerInstance(ctx context.Context, actor *Actor, runnerID uint) error {
	return service.inTx(ctx, func(ctx context.Context) error {
		runner, err := service.repo(ctx).GetRunnerInstanceForUpdate(ctx, runnerID)
		if err != nil {
			return err
		}
		if runner.TenantID != nil {
			return ErrRunnerAssigned
		}
		deleted, err := service.repo(ctx).DeleteRunnerInstanceIfFree(ctx, runnerID)
		if err != nil {
			return err
		}
		if !deleted {
			current, getErr := service.repo(ctx).GetRunnerInstanceForUpdate(ctx, runnerID)
			if getErr != nil {
				return getErr
			}
			if current.TenantID != nil {
				return ErrRunnerAssigned
			}
			return ErrRunnerNotFound
		}
		return service.writeAudit(ctx, actor, 0, "runner_instance.deleted",
			fmt.Sprintf("runner_id=%d name=%s endpoint=%s", runner.ID, runner.Name, runner.EndpointURL))
	})
}

// ListTenantRunnerInstances 返回组织当前绑定的 Runner 列表（id 升序）。
func (service *Service) ListTenantRunnerInstances(ctx context.Context, tenantID uint) ([]RunnerInstance, error) {
	if _, err := service.repo(ctx).GetTenant(ctx, tenantID); err != nil {
		return nil, err
	}
	return service.repo(ctx).ListTenantRunnerInstances(ctx, tenantID)
}

// ReplaceTenantRunners 原子替换组织绑定集合：先释放未选中的绑定，再按 id
// 升序认领目标 Runner；任一失败整笔事务回滚。
func (service *Service) ReplaceTenantRunners(ctx context.Context, actor *Actor, tenantID uint, runnerIDs []uint) error {
	cleaned := make([]uint, 0, len(runnerIDs))
	seen := make(map[uint]struct{}, len(runnerIDs))
	for _, id := range runnerIDs {
		if id == 0 {
			return ErrInvalidInput
		}
		if _, duplicate := seen[id]; duplicate {
			continue
		}
		seen[id] = struct{}{}
		cleaned = append(cleaned, id)
	}
	if len(cleaned) > maxRunnerAssignments {
		return ErrInvalidInput
	}
	sort.Slice(cleaned, func(i, j int) bool { return cleaned[i] < cleaned[j] })
	return service.inTx(ctx, func(ctx context.Context) error {
		if _, err := service.repo(ctx).GetTenantForUpdate(ctx, tenantID); err != nil {
			return err
		}
		if service.runnerReleaseGuard != nil {
			current, err := service.repo(ctx).ListTenantRunnerInstances(ctx, tenantID)
			if err != nil {
				return err
			}
			removedEndpoints := make([]string, 0, len(current))
			for _, runner := range current {
				if _, keep := seen[runner.ID]; !keep {
					removedEndpoints = append(removedEndpoints, runner.EndpointURL)
				}
			}
			if len(removedEndpoints) > 0 {
				inUse, err := service.runnerReleaseGuard.EndpointsInUse(ctx, tenantID, removedEndpoints)
				if err != nil {
					return fmt.Errorf("check runner endpoints in use: %w", err)
				}
				if len(inUse) > 0 {
					return fmt.Errorf("%w: %s", ErrRunnerInUse, strings.Join(inUse, ","))
				}
			}
		}
		now := service.now().UTC()
		if _, err := service.repo(ctx).ReleaseTenantRunnersExcept(ctx, tenantID, cleaned, now); err != nil {
			return err
		}
		for _, runnerID := range cleaned {
			claimed, err := service.repo(ctx).ClaimRunnerInstanceForTenant(ctx, runnerID, tenantID, now)
			if err != nil {
				return err
			}
			if claimed {
				continue
			}
			current, err := service.repo(ctx).GetRunnerInstanceForUpdate(ctx, runnerID)
			if err != nil {
				return err
			}
			if current.TenantID != nil {
				if *current.TenantID == tenantID {
					continue
				}
				return fmt.Errorf("%w: runner %d is assigned to tenant %d", ErrRunnerEndpointAssigned, runnerID, *current.TenantID)
			}
			claimed, err = service.repo(ctx).ClaimRunnerInstanceForTenant(ctx, runnerID, tenantID, now)
			if err != nil {
				return err
			}
			if !claimed {
				return fmt.Errorf("%w: runner %d is not available", ErrRunnerEndpointAssigned, runnerID)
			}
		}
		bound, err := service.repo(ctx).ListTenantRunnerInstances(ctx, tenantID)
		if err != nil {
			return err
		}
		runnerIDText := make([]string, 0, len(bound))
		endpointText := make([]string, 0, len(bound))
		for _, runner := range bound {
			runnerIDText = append(runnerIDText, strconv.FormatUint(uint64(runner.ID), 10))
			endpointText = append(endpointText, runner.EndpointURL)
		}
		detail := fmt.Sprintf("count=%d runner_ids=%s endpoints=%s", len(bound), strings.Join(runnerIDText, ","), strings.Join(endpointText, ","))
		return service.writeAudit(ctx, actor, tenantID, "runner_assignments.updated", detail)
	})
}

func (service *Service) claimRunnerInTx(ctx context.Context, tenantID, preferredRunnerID uint, now time.Time) (*RunnerInstance, error) {
	if preferredRunnerID != 0 {
		runner, err := service.repo(ctx).GetRunnerInstanceForUpdate(ctx, preferredRunnerID)
		if err != nil {
			return nil, err
		}
		if runner.TenantID != nil {
			if *runner.TenantID == tenantID {
				return runner, nil
			}
			return nil, fmt.Errorf("%w: runner %d is assigned to tenant %d", ErrRunnerEndpointAssigned, runner.ID, *runner.TenantID)
		}
		claimed, err := service.repo(ctx).ClaimRunnerInstance(ctx, runner.ID, tenantID, now)
		if err != nil {
			return nil, err
		}
		if !claimed {
			return nil, fmt.Errorf("%w: runner %d is no longer available", ErrRunnerEndpointAssigned, runner.ID)
		}
		runner.TenantID = &tenantID
		runner.UpdatedAt = now
		return runner, nil
	}
	for attempt := 0; attempt < 5; attempt++ {
		runner, err := service.repo(ctx).FindFirstAvailableRunnerForUpdate(ctx)
		if err != nil {
			return nil, err
		}
		claimed, err := service.repo(ctx).ClaimRunnerInstance(ctx, runner.ID, tenantID, now)
		if err != nil {
			return nil, err
		}
		if claimed {
			runner.TenantID = &tenantID
			runner.UpdatedAt = now
			return runner, nil
		}
	}
	return nil, ErrNoAvailableRunner
}

// CreateTenantWithRunner 建组织并在同一事务内原子绑定 1 台空闲 Runner：
// 先插入登记行并完成 Runner 认领，认领失败直接回滚且不触碰数据面；认领
// 成功后才开通数据面，其后任一步失败都在事务内清理半成品目录再回滚。
func (service *Service) CreateTenantWithRunner(ctx context.Context, actor *Actor, input TenantInput) (*Tenant, *RunnerInstance, error) {
	slug, displayName, ok := validTenantInput(input.Slug, input.DisplayName)
	if !ok {
		return nil, nil, ErrInvalidInput
	}
	var tenant *Tenant
	var assigned *RunnerInstance
	err := service.inTx(ctx, func(ctx context.Context) error {
		existing, err := service.repo(ctx).GetTenantBySlug(ctx, slug)
		if err != nil {
			return err
		}
		if existing != nil {
			return ErrSlugTaken
		}
		tenant = &Tenant{
			Slug: slug, DisplayName: displayName,
			Status: TenantStatusActive, DMLocator: tenantDMLocator(slug),
		}
		if err := service.repo(ctx).CreateTenant(ctx, tenant); err != nil {
			return err
		}
		assigned, err = service.claimRunnerInTx(ctx, tenant.ID, input.PreferredRunnerID, service.now().UTC())
		if err != nil {
			return err
		}
		if service.tenantProvisioner != nil {
			if err := service.tenantProvisioner.ProvisionTenant(ctx, tenant); err != nil {
				service.discardFailedProvision(ctx, tenant.ID)
				return err
			}
			if err := service.repo(ctx).SaveTenant(ctx, tenant); err != nil {
				service.discardFailedProvision(ctx, tenant.ID)
				return err
			}
		}
		detail := fmt.Sprintf("slug=%s display_name=%s runner_id=%d runner_endpoint=%s",
			slug, displayName, assigned.ID, assigned.EndpointURL)
		if err := service.writeAudit(ctx, actor, tenant.ID, "tenant.created", detail); err != nil {
			if service.tenantProvisioner != nil {
				service.discardFailedProvision(ctx, tenant.ID)
			}
			return err
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return tenant, assigned, nil
}

// CreateTenant 建组织并原子绑定 1 台空闲 Runner。
func (service *Service) CreateTenant(ctx context.Context, actor *Actor, input TenantInput) (*Tenant, error) {
	tenant, _, err := service.CreateTenantWithRunner(ctx, actor, input)
	return tenant, err
}

// RestoreTenantWithRunner 恢复停用组织：若组织已无绑定 Runner，则按创建组织
// 相同的原子逻辑认领 1 台空闲 Runner；无空闲时保持停用并返回 ErrNoAvailableRunner。
func (service *Service) RestoreTenantWithRunner(ctx context.Context, actor *Actor, tenantID uint, preferredRunnerID uint) (*Tenant, *RunnerInstance, error) {
	var tenant *Tenant
	var assigned *RunnerInstance
	err := service.inTx(ctx, func(ctx context.Context) error {
		current, err := service.repo(ctx).GetTenantForUpdate(ctx, tenantID)
		if err != nil {
			return err
		}
		if current.Status != TenantStatusDisabled {
			return ErrTenantNotDisabled
		}
		count, err := service.repo(ctx).CountTenantRunnerInstances(ctx, tenantID)
		if err != nil {
			return err
		}
		if count == 0 {
			assigned, err = service.claimRunnerInTx(ctx, tenantID, preferredRunnerID, service.now().UTC())
			if err != nil {
				return err
			}
		}
		current.Status = TenantStatusActive
		if err := service.repo(ctx).SaveTenant(ctx, current); err != nil {
			return err
		}
		detail := "slug=" + current.Slug
		if assigned != nil {
			detail += fmt.Sprintf(" runner_id=%d runner_endpoint=%s", assigned.ID, assigned.EndpointURL)
		}
		tenant = current
		return service.writeAudit(ctx, actor, current.ID, "tenant.restored", detail)
	})
	if err != nil {
		return nil, nil, err
	}
	return tenant, assigned, nil
}

// RestoreTenant 恢复停用组织；无绑定时原子认领 1 台空闲 Runner。
func (service *Service) RestoreTenant(ctx context.Context, actor *Actor, tenantID uint) (*Tenant, error) {
	tenant, _, err := service.RestoreTenantWithRunner(ctx, actor, tenantID, 0)
	return tenant, err
}

// ListDisabledTenantsWithRunners 返回仍持有 Runner 的停用组织 ID（id 升序）。
func (service *Service) ListDisabledTenantsWithRunners(ctx context.Context) ([]uint, error) {
	return service.repo(ctx).ListDisabledTenantsWithRunners(ctx)
}

// ReleaseDisabledTenantRunners 在事务内锁定并复核组织仍为停用后，将其持有的
// 全部 Runner 释放回空闲池并写自动释放审计；已恢复为活跃的组织不受影响。
func (service *Service) ReleaseDisabledTenantRunners(ctx context.Context, tenantID uint) (int64, error) {
	var released int64
	err := service.inTx(ctx, func(ctx context.Context) error {
		tenant, err := service.repo(ctx).GetTenantForUpdate(ctx, tenantID)
		if err != nil {
			return err
		}
		if tenant.Status != TenantStatusDisabled {
			return nil
		}
		rows, err := service.repo(ctx).ListTenantRunnerInstancesForUpdate(ctx, tenantID)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		released, err = service.repo(ctx).ReleaseAllTenantRunners(ctx, tenantID, service.now().UTC())
		if err != nil {
			return err
		}
		if released == 0 {
			return nil
		}
		runnerIDText := make([]string, 0, len(rows))
		endpointText := make([]string, 0, len(rows))
		for _, runner := range rows {
			runnerIDText = append(runnerIDText, strconv.FormatUint(uint64(runner.ID), 10))
			endpointText = append(endpointText, runner.EndpointURL)
		}
		detail := fmt.Sprintf("count=%d runner_ids=%s endpoints=%s", released, strings.Join(runnerIDText, ","), strings.Join(endpointText, ","))
		return service.writeAudit(ctx, nil, tenantID, "runner_instance.auto_released", detail)
	})
	if err != nil {
		return 0, err
	}
	return released, nil
}

// ClaimRunnerPool 返回组织绑定的 Runner 实例快照（id 升序）与共享游标位。
func (service *Service) ClaimRunnerPool(ctx context.Context, tenantID uint) ([]RunnerInstance, uint64, error) {
	return service.repo(ctx).ClaimRunnerPool(ctx, tenantID)
}
