package repository

import (
	"time"

	"gorm.io/gorm"
)

type RepoRetentionCutoff struct {
	RepositoryIDs []string
	Before        time.Time
}

type ArtifactRetentionScope struct {
	GlobalBefore    time.Time
	ExcludedRepoIDs []string
	Overrides       []RepoRetentionCutoff
}

func NewGlobalRetentionScope(before time.Time) ArtifactRetentionScope {
	return ArtifactRetentionScope{GlobalBefore: before}
}

func applyArtifactRetentionFilter(db *gorm.DB, scope ArtifactRetentionScope) *gorm.DB {
	condition := "("
	args := make([]any, 0, 2+2*len(scope.Overrides))
	if len(scope.ExcludedRepoIDs) == 0 {
		condition += "runs.completed_at <= ?"
		args = append(args, scope.GlobalBefore)
	} else {
		condition += "((retention_tasks.repository_id IS NULL OR retention_tasks.repository_id = '' OR retention_tasks.repository_id NOT IN (?)) AND runs.completed_at <= ?)"
		args = append(args, scope.ExcludedRepoIDs, scope.GlobalBefore)
	}
	for _, override := range scope.Overrides {
		if len(override.RepositoryIDs) == 0 {
			continue
		}
		condition += " OR (retention_tasks.repository_id IN (?) AND runs.completed_at <= ?)"
		args = append(args, override.RepositoryIDs, override.Before)
	}
	condition += ")"
	return db.
		Joins("LEFT JOIN tasks AS retention_tasks ON retention_tasks.task_id = runs.task_id").
		Where(condition, args...)
}
