package repository

import (
	"time"

	"sdlc-coordinator/internal/model"

	"gorm.io/gorm"
)

func activeDeveloperDeliveryLeaseSubquery(db *gorm.DB, now time.Time) (string, []any) {
	if db.Dialector.Name() == "mysql" {
		return "SELECT 1 FROM work_item_leases l WHERE l.scope = CONCAT(?, runs.run_id) AND l.lease_until > NOW(6)", []any{DeveloperDeliveryLeaseScopePrefix}
	}
	return "SELECT 1 FROM work_item_leases l WHERE l.scope = ? || runs.run_id AND l.lease_until > ?", []any{DeveloperDeliveryLeaseScopePrefix, now}
}

func withoutActiveDeveloperDeliveryLease(query *gorm.DB, db *gorm.DB, now time.Time) *gorm.DB {
	subquery, args := activeDeveloperDeliveryLeaseSubquery(db, now)
	return query.Where("NOT EXISTS ("+subquery+")", args...)
}

func applyCapacityRollbackCleanupEligibility(query *gorm.DB, db *gorm.DB, now time.Time) *gorm.DB {
	query = query.
		Where("runs.status = ?", model.RunStatusInterrupted).
		Where("NOT EXISTS (SELECT 1 FROM stop_requests s WHERE s.run_id = runs.run_id)").
		Where("NOT EXISTS (SELECT 1 FROM agent_executions ae WHERE ae.run_id = runs.run_id)").
		Where("NOT EXISTS (SELECT 1 FROM tasks current_tasks WHERE current_tasks.task_id = runs.task_id AND current_tasks.current_run_id = runs.run_id)").
		Where("NOT EXISTS (SELECT 1 FROM writebacks wb WHERE wb.run_id = runs.run_id AND (wb.status IS NULL OR wb.status NOT IN ?))", []model.WritebackStatus{model.WritebackStatusSucceeded, model.WritebackStatusFailed, model.WritebackStatusSkipped}).
		Where("NOT EXISTS (SELECT 1 FROM effects e WHERE e.run_id = runs.run_id AND (e.status IS NULL OR e.status NOT IN ?))", []model.EffectStatus{model.EffectStatusSucceeded, model.EffectStatusFailed, model.EffectStatusSkipped, model.EffectStatusDeliveryUnverified})
	return withoutActiveDeveloperDeliveryLease(query, db, now)
}
