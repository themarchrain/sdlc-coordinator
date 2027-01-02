package controlplane

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// GetTenantForUpdate 在事务内锁定并读取组织行；MySQL 使用 FOR UPDATE。
func (repository *Repository) GetTenantForUpdate(ctx context.Context, id uint) (*Tenant, error) {
	var tenant Tenant
	query := repository.db.WithContext(ctx)
	if repository.db.Dialector.Name() == "mysql" {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	if err := query.First(&tenant, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTenantNotFound
		}
		return nil, fmt.Errorf("get tenant for update: %w", err)
	}
	return &tenant, nil
}

// CreateRunnerInstance 插入一条 Runner 实例登记行。
func (repository *Repository) CreateRunnerInstance(ctx context.Context, runner *RunnerInstance) error {
	if err := repository.db.WithContext(ctx).Create(runner).Error; err != nil {
		return fmt.Errorf("create runner instance: %w", err)
	}
	return nil
}

// ListRunnerInstances 返回平台 Runner 池全量行及归属组织信息（id 升序）。
func (repository *Repository) ListRunnerInstances(ctx context.Context) ([]RunnerInstanceView, error) {
	var rows []RunnerInstanceView
	if err := repository.db.WithContext(ctx).
		Table("runner_instances AS ri").
		Select("ri.id AS id, ri.name AS name, ri.endpoint_url AS endpoint_url, ri.tenant_id AS tenant_id, ri.created_at AS created_at, ri.updated_at AS updated_at, COALESCE(t.slug, '') AS tenant_slug, COALESCE(t.display_name, '') AS tenant_display_name, COALESCE(t.status, '') AS tenant_status").
		Joins("LEFT JOIN tenants t ON t.id = ri.tenant_id").
		Order("ri.id ASC").
		Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("list runner instances: %w", err)
	}
	return rows, nil
}

// GetRunnerInstance 按 ID 读取 Runner 实例；不存在返回 ErrRunnerNotFound。
func (repository *Repository) GetRunnerInstance(ctx context.Context, id uint) (*RunnerInstance, error) {
	var runner RunnerInstance
	if err := repository.db.WithContext(ctx).First(&runner, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrRunnerNotFound
		}
		return nil, fmt.Errorf("get runner instance: %w", err)
	}
	return &runner, nil
}

// GetRunnerInstanceForUpdate 在事务内锁定并读取 Runner 实例。
func (repository *Repository) GetRunnerInstanceForUpdate(ctx context.Context, id uint) (*RunnerInstance, error) {
	var runner RunnerInstance
	query := repository.db.WithContext(ctx)
	if repository.db.Dialector.Name() == "mysql" {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	if err := query.First(&runner, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrRunnerNotFound
		}
		return nil, fmt.Errorf("get runner instance for update: %w", err)
	}
	return &runner, nil
}

// UpdateRunnerInstanceName 更新 Runner 名称并返回是否命中行。
func (repository *Repository) UpdateRunnerInstanceName(ctx context.Context, id uint, name string, now time.Time) (bool, error) {
	result := repository.db.WithContext(ctx).Model(&RunnerInstance{}).
		Where("id = ?", id).
		Updates(map[string]any{"name": name, "updated_at": now})
	if result.Error != nil {
		return false, fmt.Errorf("update runner instance: %w", result.Error)
	}
	return result.RowsAffected > 0, nil
}

// DeleteRunnerInstanceIfFree 仅删除空闲（tenant_id 为空）的 Runner 实例。
func (repository *Repository) DeleteRunnerInstanceIfFree(ctx context.Context, id uint) (bool, error) {
	result := repository.db.WithContext(ctx).
		Where("id = ? AND tenant_id IS NULL", id).
		Delete(&RunnerInstance{})
	if result.Error != nil {
		return false, fmt.Errorf("delete runner instance: %w", result.Error)
	}
	return result.RowsAffected == 1, nil
}

// ListTenantRunnerInstances 返回组织绑定的 Runner 实例（id 升序）。
func (repository *Repository) ListTenantRunnerInstances(ctx context.Context, tenantID uint) ([]RunnerInstance, error) {
	var rows []RunnerInstance
	if err := repository.db.WithContext(ctx).
		Where("tenant_id = ?", tenantID).Order("id ASC").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list tenant runner instances: %w", err)
	}
	return rows, nil
}

// ListTenantRunnerInstancesForUpdate 在事务内锁定并返回组织绑定的 Runner 实例。
func (repository *Repository) ListTenantRunnerInstancesForUpdate(ctx context.Context, tenantID uint) ([]RunnerInstance, error) {
	var rows []RunnerInstance
	query := repository.db.WithContext(ctx).Where("tenant_id = ?", tenantID).Order("id ASC")
	if repository.db.Dialector.Name() == "mysql" {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	if err := query.Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list tenant runner instances for update: %w", err)
	}
	return rows, nil
}

// ListAllRunnerInstances 返回全部 Runner 实例（id 升序）。
func (repository *Repository) ListAllRunnerInstances(ctx context.Context) ([]RunnerInstance, error) {
	var rows []RunnerInstance
	if err := repository.db.WithContext(ctx).Order("id ASC").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list all runner instances: %w", err)
	}
	return rows, nil
}

// CountAvailableRunnerInstances 统计空闲 Runner 实例数量。
func (repository *Repository) CountAvailableRunnerInstances(ctx context.Context) (int64, error) {
	var count int64
	if err := repository.db.WithContext(ctx).Model(&RunnerInstance{}).Where("tenant_id IS NULL").Count(&count).Error; err != nil {
		return 0, fmt.Errorf("count available runner instances: %w", err)
	}
	return count, nil
}

// CountTenantRunnerInstances 统计组织绑定的 Runner 实例数量。
func (repository *Repository) CountTenantRunnerInstances(ctx context.Context, tenantID uint) (int64, error) {
	var count int64
	if err := repository.db.WithContext(ctx).Model(&RunnerInstance{}).Where("tenant_id = ?", tenantID).Count(&count).Error; err != nil {
		return 0, fmt.Errorf("count tenant runner instances: %w", err)
	}
	return count, nil
}

// FindFirstAvailableRunnerForUpdate 锁定并返回首个空闲 Runner 实例；无空闲返回 ErrNoAvailableRunner。
func (repository *Repository) FindFirstAvailableRunnerForUpdate(ctx context.Context) (*RunnerInstance, error) {
	var runner RunnerInstance
	query := repository.db.WithContext(ctx).Where("tenant_id IS NULL").Order("id ASC")
	if repository.db.Dialector.Name() == "mysql" {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	if err := query.First(&runner).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNoAvailableRunner
		}
		return nil, fmt.Errorf("find available runner instance: %w", err)
	}
	return &runner, nil
}

// ClaimRunnerInstance 原子认领空闲 Runner 实例并返回是否成功。
func (repository *Repository) ClaimRunnerInstance(ctx context.Context, id, tenantID uint, now time.Time) (bool, error) {
	result := repository.db.WithContext(ctx).Model(&RunnerInstance{}).
		Where("id = ? AND tenant_id IS NULL", id).
		Updates(map[string]any{"tenant_id": tenantID, "updated_at": now})
	if result.Error != nil {
		return false, fmt.Errorf("claim runner instance: %w", result.Error)
	}
	return result.RowsAffected == 1, nil
}

// ClaimRunnerInstanceForTenant 原子认领空闲或已归属该组织的 Runner 实例。
func (repository *Repository) ClaimRunnerInstanceForTenant(ctx context.Context, id, tenantID uint, now time.Time) (bool, error) {
	result := repository.db.WithContext(ctx).Model(&RunnerInstance{}).
		Where("id = ? AND (tenant_id IS NULL OR tenant_id = ?)", id, tenantID).
		Updates(map[string]any{"tenant_id": tenantID, "updated_at": now})
	if result.Error != nil {
		return false, fmt.Errorf("claim runner instance for tenant: %w", result.Error)
	}
	return result.RowsAffected == 1, nil
}

// ReleaseTenantRunnersExcept 释放组织未列在保留集合中的 Runner 实例。
func (repository *Repository) ReleaseTenantRunnersExcept(ctx context.Context, tenantID uint, keepIDs []uint, now time.Time) (int64, error) {
	query := repository.db.WithContext(ctx).Model(&RunnerInstance{}).Where("tenant_id = ?", tenantID)
	if len(keepIDs) > 0 {
		query = query.Where("id NOT IN ?", keepIDs)
	}
	result := query.Updates(map[string]any{"tenant_id": nil, "updated_at": now})
	if result.Error != nil {
		return 0, fmt.Errorf("release tenant runner instances: %w", result.Error)
	}
	return result.RowsAffected, nil
}

// ReleaseAllTenantRunners 释放组织绑定的全部 Runner 实例并返回释放数量。
func (repository *Repository) ReleaseAllTenantRunners(ctx context.Context, tenantID uint, now time.Time) (int64, error) {
	result := repository.db.WithContext(ctx).Model(&RunnerInstance{}).
		Where("tenant_id = ?", tenantID).
		Updates(map[string]any{"tenant_id": nil, "updated_at": now})
	if result.Error != nil {
		return 0, fmt.Errorf("release all tenant runner instances: %w", result.Error)
	}
	return result.RowsAffected, nil
}

// RunnerEndpointOwnedByTenant 报告给定端点当前是否登记在该组织名下：端点
// 在探针选路与钉住之间可能被解绑并改派，复核据此中止已过期的派发。
func (repository *Repository) RunnerEndpointOwnedByTenant(ctx context.Context, tenantID uint, endpoint string) (bool, error) {
	if tenantID == 0 || endpoint == "" {
		return false, nil
	}
	var count int64
	if err := repository.db.WithContext(ctx).Model(&RunnerInstance{}).
		Where("tenant_id = ? AND endpoint_url = ?", tenantID, endpoint).
		Count(&count).Error; err != nil {
		return false, fmt.Errorf("check runner endpoint ownership: %w", err)
	}
	return count > 0, nil
}

// ListDisabledTenantsWithRunners 返回仍持有 Runner 的停用组织 ID。
func (repository *Repository) ListDisabledTenantsWithRunners(ctx context.Context) ([]uint, error) {
	var ids []uint
	if err := repository.db.WithContext(ctx).
		Table("tenants").
		Distinct("tenants.id").
		Joins("JOIN runner_instances ON runner_instances.tenant_id = tenants.id").
		Where("tenants.status = ?", TenantStatusDisabled).
		Order("tenants.id ASC").
		Pluck("tenants.id", &ids).Error; err != nil {
		return nil, fmt.Errorf("list disabled tenants with runners: %w", err)
	}
	return ids, nil
}

// ClaimRunnerPool 在事务内读取组织 Runner 实例快照并推进共享轮询游标。
func (repository *Repository) ClaimRunnerPool(ctx context.Context, tenantID uint) ([]RunnerInstance, uint64, error) {
	var rows []RunnerInstance
	var slot uint64
	err := repository.withLockedRunnerPoolCursor(ctx, tenantID, func(tx *gorm.DB, cursor RunnerPoolCursor) error {
		if err := tx.Where("tenant_id = ?", tenantID).Order("id ASC").Find(&rows).Error; err != nil {
			return fmt.Errorf("list tenant runner instances: %w", err)
		}
		slot = cursor.NextSlot
		if err := tx.Model(&RunnerPoolCursor{}).
			Where("tenant_id = ?", tenantID).
			UpdateColumn("next_slot", gorm.Expr("next_slot + 1")).Error; err != nil {
			return fmt.Errorf("advance runner pool cursor: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("claim runner pool: %w", err)
	}
	return rows, slot, nil
}

func (repository *Repository) withLockedRunnerPoolCursor(ctx context.Context, tenantID uint, fn func(*gorm.DB, RunnerPoolCursor) error) error {
	return repository.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		cursor := RunnerPoolCursor{TenantID: tenantID}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&cursor).Error; err != nil {
			return fmt.Errorf("initialize runner pool cursor: %w", err)
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ?", tenantID).Take(&cursor).Error; err != nil {
			return fmt.Errorf("lock runner pool cursor: %w", err)
		}
		return fn(tx, cursor)
	})
}
