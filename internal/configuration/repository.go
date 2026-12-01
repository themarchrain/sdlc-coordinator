package configuration

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"sdlc-coordinator/internal/orchestrator"
	"sdlc-coordinator/internal/store"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrSnapshotNotFound = errors.New("runtime configuration snapshot not found")
	// ErrRevisionConflict 表示保存所基于的 revision 已过期：保存窗口内其他
	// 实例已写入新快照（或首次保存被并发抢先），本提交被拒绝，调用方刷新
	// 后重试；绝不基于旧快照发新 revision 覆盖他人字段。
	ErrRevisionConflict = errors.New("runtime configuration revision conflict")
)

type Repository struct {
	db *gorm.DB
}

func NewRepository(db *gorm.DB) *Repository {
	return &Repository{db: db}
}

func (repository *Repository) Migrate() error {
	if err := repository.db.AutoMigrate(&SnapshotRecord{}); err != nil {
		return fmt.Errorf("migrate runtime configuration snapshots: %w", err)
	}
	return nil
}

func (repository *Repository) Latest(ctx context.Context) (*Snapshot, error) {
	var record SnapshotRecord
	if err := repository.db.WithContext(ctx).Order("revision DESC").First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrSnapshotNotFound
		}
		return nil, fmt.Errorf("load latest runtime configuration snapshot: %w", err)
	}
	return decodeSnapshotRecord(record)
}

// GetRecord 按 revision 取历史快照原始行，payload 解码交由调用方处理：旧
// schema 行即使无法解码也要原样返回，供历史视图标注"不可恢复"。
func (repository *Repository) GetRecord(ctx context.Context, revision uint64) (*SnapshotRecord, error) {
	var record SnapshotRecord
	if err := repository.db.WithContext(ctx).Where("revision = ?", revision).First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrSnapshotNotFound
		}
		return nil, fmt.Errorf("load runtime configuration snapshot revision %d: %w", revision, err)
	}
	return &record, nil
}

// ListRecords 按 revision 倒序分页返回历史快照原始行，total 为链上总条数。
func (repository *Repository) ListRecords(ctx context.Context, offset, limit int) ([]SnapshotRecord, int64, error) {
	var total int64
	if err := repository.db.WithContext(ctx).Model(&SnapshotRecord{}).Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("count runtime configuration snapshots: %w", err)
	}
	var records []SnapshotRecord
	if err := repository.db.WithContext(ctx).Order("revision DESC").Offset(offset).Limit(limit).Find(&records).Error; err != nil {
		return nil, 0, fmt.Errorf("list runtime configuration snapshots: %w", err)
	}
	return records, total, nil
}

// Save 追加一个新快照（读取库内最新 revision 后受保护写入）。多实例下由
// Latest+SaveGuarded 两步构成：期间若有并发写入，返回 ErrRevisionConflict。
func (repository *Repository) Save(ctx context.Context, status SnapshotStatus, source SnapshotSource, cfg RuntimeConfig) (*Snapshot, error) {
	expected := uint64(0)
	latest, err := repository.Latest(ctx)
	switch {
	case err == nil:
		expected = latest.Revision
	case errors.Is(err, ErrSnapshotNotFound):
	default:
		return nil, err
	}
	return repository.SaveGuarded(ctx, status, source, cfg, expected)
}

// SaveGuarded 只在库内最新 revision 仍是合并基线时追加新快照。
func (repository *Repository) SaveGuarded(ctx context.Context, status SnapshotStatus, source SnapshotSource, cfg RuntimeConfig, expectedRevision uint64) (*Snapshot, error) {
	return repository.SaveGuardedCheck(ctx, status, source, cfg, expectedRevision, nil)
}

type snapshotWriteTxKey struct{}

// SaveGuardedCheck 持锁复核版本、检查在途执行并追加快照。
func (repository *Repository) SaveGuardedCheck(ctx context.Context, status SnapshotStatus, source SnapshotSource, cfg RuntimeConfig, expectedRevision uint64, check func(context.Context) error) (*Snapshot, error) {
	payload, err := json.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("encode runtime configuration snapshot: %w", err)
	}
	var saved SnapshotRecord
	err = repository.withSnapshotLock(ctx, func(tx *gorm.DB) error {
		var latest SnapshotRecord
		findErr := tx.Select("revision").Order("revision DESC").Take(&latest).Error
		switch {
		case errors.Is(findErr, gorm.ErrRecordNotFound):
			if expectedRevision != 0 {
				return ErrRevisionConflict
			}
		case findErr != nil:
			return fmt.Errorf("load latest runtime configuration revision: %w", findErr)
		default:
			if latest.Revision != expectedRevision {
				return ErrRevisionConflict
			}
		}
		if check != nil {
			if err := check(context.WithValue(ctx, snapshotWriteTxKey{}, tx)); err != nil {
				return err
			}
		}
		saved = SnapshotRecord{
			Revision:    expectedRevision + 1,
			Status:      string(status),
			Source:      string(source),
			PayloadJSON: string(payload),
		}
		if status == StatusReady {
			now := time.Now().UTC()
			saved.AppliedAt = &now
		}
		if err := tx.Create(&saved).Error; err != nil {
			if store.IsDuplicateKey(err) {
				return ErrRevisionConflict
			}
			return fmt.Errorf("create runtime configuration snapshot: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return decodeSnapshotRecord(saved)
}

// withSnapshotLock 用首条历史快照串行化 MySQL 上的操作，追加版本不会改变锁行。
// SQLite 在读快照前先取得数据库写锁。租户库仍有自己的事务。
func (repository *Repository) withSnapshotLock(ctx context.Context, apply func(*gorm.DB) error) error {
	mysql := repository.db.Dialector.Name() == "mysql"
	options := &sql.TxOptions{}
	if mysql {
		options.Isolation = sql.LevelReadCommitted
	}
	return repository.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if mysql {
			var anchor SnapshotRecord
			err := tx.Select("revision").Order("revision ASC").Clauses(clause.Locking{Strength: "UPDATE"}).Take(&anchor).Error
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("lock runtime configuration snapshot: %w", err)
			}
		} else if err := tx.Exec("UPDATE runtime_config_snapshots SET revision = revision WHERE revision = 1").Error; err != nil {
			return fmt.Errorf("lock runtime configuration snapshot: %w", err)
		}
		return apply(tx)
	}, options)
}

// CheckDispatchRevision 只读预检，避免为已经受配置变更影响的任务创建 run。
func (repository *Repository) CheckDispatchRevision(ctx context.Context, revision int64, provider, api string) error {
	latest, err := repository.Latest(ctx)
	if errors.Is(err, ErrSnapshotNotFound) {
		return orchestrator.ErrDispatchRevisionStale
	}
	if err != nil {
		return err
	}
	switch latest.Status {
	case StatusReady:
		if int64(latest.Revision) != revision {
			return orchestrator.ErrDispatchRevisionStale
		}
	case StatusRestartRequired:
		applied, err := repository.latestApplied(ctx)
		if errors.Is(err, ErrSnapshotNotFound) {
			return orchestrator.ErrDispatchRevisionStale
		}
		if err != nil {
			return err
		}
		if int64(applied.Revision) != revision {
			return orchestrator.ErrDispatchRevisionStale
		}
		changed := evaluateSlotChanges(applied.Config, latest.Config, SecretChanges{})
		protocol := pinnedRunnerProtocol(provider, api)
		if len(changed) > 0 && (protocol == "" || changed[protocol]) {
			return orchestrator.ErrDispatchRevisionStale
		}
	default:
		return fmt.Errorf("unsupported runtime configuration status %q", latest.Status)
	}
	return nil
}

// WithDispatchIntent 持锁复核生效版本和待生效的接入变更，直到租户库意图提交。
func (repository *Repository) WithDispatchIntent(ctx context.Context, revision int64, provider, api string, persist func(context.Context) error) error {
	lockCtx, cancelLock := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelLock()
	cancelOnRequest := context.AfterFunc(ctx, cancelLock)
	defer cancelOnRequest()
	return repository.withSnapshotLock(lockCtx, func(tx *gorm.DB) error {
		if err := NewRepository(tx).CheckDispatchRevision(ctx, revision, provider, api); err != nil {
			return err
		}
		// 租户事务开始后，即使调用取消，也等它返回再释放平台库锁。
		cancelOnRequest()
		if err := ctx.Err(); err != nil {
			return err
		}
		return persist(ctx)
	})
}

func (repository *Repository) latestApplied(ctx context.Context) (*Snapshot, error) {
	var record SnapshotRecord
	if err := repository.db.WithContext(ctx).
		Where("status = ?", string(StatusReady)).
		Order("revision DESC").First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrSnapshotNotFound
		}
		return nil, fmt.Errorf("load latest applied runtime configuration snapshot: %w", err)
	}
	return decodeSnapshotRecord(record)
}

func (repository *Repository) MarkApplied(ctx context.Context, revision uint64, appliedAt time.Time) error {
	return repository.withSnapshotLock(ctx, func(tx *gorm.DB) error {
		var latest SnapshotRecord
		if err := tx.Select("id", "revision", "status").Order("revision DESC").Take(&latest).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrSnapshotNotFound
			}
			return fmt.Errorf("load runtime configuration to apply: %w", err)
		}
		if latest.Revision != revision {
			return ErrRevisionConflict
		}
		if latest.Status == string(StatusReady) {
			return nil
		}
		if latest.Status != string(StatusRestartRequired) {
			return fmt.Errorf("unsupported runtime configuration status %q", latest.Status)
		}
		if err := tx.Model(&latest).Updates(map[string]any{"status": string(StatusReady), "applied_at": appliedAt.UTC()}).Error; err != nil {
			return fmt.Errorf("mark runtime configuration applied: %w", err)
		}
		return nil
	})
}

func decodeSnapshotRecord(record SnapshotRecord) (*Snapshot, error) {
	var cfg RuntimeConfig
	if err := json.Unmarshal([]byte(record.PayloadJSON), &cfg); err != nil {
		return nil, fmt.Errorf("decode runtime configuration snapshot revision %d: %w", record.Revision, err)
	}
	return &Snapshot{
		Revision:  record.Revision,
		Status:    SnapshotStatus(record.Status),
		Source:    SnapshotSource(record.Source),
		Config:    cfg,
		AppliedAt: record.AppliedAt,
		CreatedAt: record.CreatedAt,
		UpdatedAt: record.UpdatedAt,
	}, nil
}
