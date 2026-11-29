package configuration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/store"

	"gorm.io/gorm"
)

func TestRepositoryReturnsNotFoundWhenNoSnapshotExists(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)

	_, err := repository.Latest(context.Background())

	if !errors.Is(err, ErrSnapshotNotFound) {
		t.Fatalf("expected snapshot not found, got %v", err)
	}
}

func TestRepositoryMarksSavedRevisionAppliedWithoutChangingPayload(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)
	snapshot, err := repository.Save(context.Background(), StatusRestartRequired, SourceUI, validRuntimeConfig())
	if err != nil {
		t.Fatalf("save snapshot: %v", err)
	}
	appliedAt := time.Date(2026, 8, 10, 10, 30, 0, 0, time.UTC)

	if err := repository.MarkApplied(context.Background(), snapshot.Revision, appliedAt); err != nil {
		t.Fatalf("mark applied: %v", err)
	}
	latest, err := repository.Latest(context.Background())
	if err != nil {
		t.Fatalf("load applied snapshot: %v", err)
	}
	if latest.Status != StatusReady || latest.AppliedAt == nil || !latest.AppliedAt.Equal(appliedAt) {
		t.Fatalf("unexpected applied metadata: %#v", latest)
	}
	if latest.Config.AgentRunner.Connections[APIFormatOpenAIResponses] != validRuntimeConfig().AgentRunner.Connections[APIFormatOpenAIResponses] {
		t.Fatal("marking applied changed payload")
	}
}

func TestEnsureLatestRevisionComparesAgainstAppliedSnapshot(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)
	ctx := context.Background()

	if err := repository.EnsureLatestRevision(ctx, 0); err != nil {
		t.Fatalf("revision 0 must pass with no snapshots: %v", err)
	}
	applied, err := repository.Save(ctx, StatusReady, SourceEnvImport, validRuntimeConfig())
	if err != nil {
		t.Fatalf("save applied snapshot: %v", err)
	}
	pending, err := repository.Save(ctx, StatusRestartRequired, SourceUI, validRuntimeConfig())
	if err != nil {
		t.Fatalf("save pending snapshot: %v", err)
	}

	if err := repository.EnsureLatestRevision(ctx, int64(applied.Revision)); err != nil {
		t.Fatalf("dispatch must keep using the applied revision while a restart_required snapshot is pending: %v", err)
	}
	if err := repository.EnsureLatestRevision(ctx, int64(pending.Revision)); !errors.Is(err, ErrDispatchRevisionStale) {
		t.Fatalf("a restart_required revision must fail the dispatch check before it is applied, got %v", err)
	}

	if err := repository.MarkApplied(ctx, pending.Revision, time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("mark applied: %v", err)
	}
	if err := repository.EnsureLatestRevision(ctx, int64(pending.Revision)); err != nil {
		t.Fatalf("dispatch must pass after the revision is applied: %v", err)
	}
	if err := repository.EnsureLatestRevision(ctx, int64(applied.Revision)); !errors.Is(err, ErrDispatchRevisionStale) {
		t.Fatalf("the superseded revision must fail the dispatch check, got %v", err)
	}
	if err := repository.EnsureLatestRevision(ctx, 0); !errors.Is(err, ErrDispatchRevisionStale) {
		t.Fatalf("revision 0 must fail once an applied snapshot exists, got %v", err)
	}
}

func TestRepositorySavesIncreasingCompleteSnapshots(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)
	ctx := context.Background()
	firstConfig := validRuntimeConfig()
	secondConfig := validRuntimeConfig()
	secondSlot := secondConfig.AgentRunner.Connections[APIFormatOpenAIResponses]
	secondSlot.Model = "model-two"
	secondConfig.AgentRunner.Connections[APIFormatOpenAIResponses] = secondSlot

	first, err := repository.Save(ctx, StatusReady, SourceEnvImport, firstConfig)
	if err != nil {
		t.Fatalf("save first snapshot: %v", err)
	}
	second, err := repository.Save(ctx, StatusRestartRequired, SourceUI, secondConfig)
	if err != nil {
		t.Fatalf("save second snapshot: %v", err)
	}

	if first.Revision != 1 || second.Revision != 2 {
		t.Fatalf("unexpected revisions: %d %d", first.Revision, second.Revision)
	}
	latest, err := repository.Latest(ctx)
	if err != nil {
		t.Fatalf("load latest snapshot: %v", err)
	}
	if latest.Revision != 2 || latest.Status != StatusRestartRequired || latest.Source != SourceUI {
		t.Fatalf("unexpected latest metadata: %#v", latest)
	}
	if latest.Config.AgentRunner.Connections[APIFormatOpenAIResponses] != secondConfig.AgentRunner.Connections[APIFormatOpenAIResponses] {
		t.Fatalf("latest snapshot is incomplete: %#v", latest.Config)
	}

	var rows int64
	if err := repository.db.Model(&SnapshotRecord{}).Count(&rows).Error; err != nil {
		t.Fatalf("count snapshot rows: %v", err)
	}
	if rows != 2 {
		t.Fatalf("expected immutable history rows, got %d", rows)
	}
}

func TestRepositoryReportsMalformedLatestPayload(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)
	if err := repository.db.Create(&SnapshotRecord{
		Revision:    1,
		Status:      string(StatusReady),
		Source:      string(SourceUI),
		PayloadJSON: "{not-json",
	}).Error; err != nil {
		t.Fatalf("seed malformed row: %v", err)
	}

	_, err := repository.Latest(context.Background())

	if err == nil || !strings.Contains(err.Error(), "decode runtime configuration snapshot") {
		t.Fatalf("expected decode error, got %v", err)
	}
}

// TestSaveGuardedCheckInsideTransaction 在途拦截与快照写入共享同一写事务：
// check 能读到同事务句柄下的派发意图行；check 返回冲突 → 整体回滚不落 revision。
func TestSaveGuardedCheckInsideTransaction(t *testing.T) {
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := store.Migrate(db, &model.AgentExecution{}); err != nil {
		t.Fatalf("migrate agent executions: %v", err)
	}
	repository := NewRepository(db)
	if err := repository.Migrate(); err != nil {
		t.Fatalf("migrate configuration repository: %v", err)
	}
	ctx := context.Background()
	if _, err := repository.Save(ctx, StatusReady, SourceUI, validRuntimeConfig()); err != nil {
		t.Fatalf("seed revision 1: %v", err)
	}
	// 派发意图先落（同库）：check 在写事务内必须能看到该执行。
	if err := db.Create(&model.AgentExecution{
		RunID: "run-pi", ExecutionID: "run-pi", Provider: "pi-cli",
		ProviderConfigRevision: 1, Status: model.AgentExecutionStatusDispatching,
	}).Error; err != nil {
		t.Fatalf("seed dispatch intent: %v", err)
	}

	conflictCheck := func(checkCtx context.Context) error {
		tx, ok := checkCtx.Value(snapshotWriteTxKey{}).(*gorm.DB)
		if !ok || tx == nil {
			return errors.New("check must run inside the snapshot write transaction")
		}
		var inFlight int64
		if err := tx.Model(&model.AgentExecution{}).Where("status IN ?", []model.AgentExecutionStatus{
			model.AgentExecutionStatusDispatching,
			model.AgentExecutionStatusAccepted,
			model.AgentExecutionStatusStarting,
			model.AgentExecutionStatusRunning,
		}).Count(&inFlight).Error; err != nil {
			return err
		}
		if inFlight > 0 {
			return &ActiveRunsConflictError{Runs: []ActiveRunConflict{{RunID: "run-pi", Provider: "pi-cli", API: APIFormatOpenAICompletions}}}
		}
		return nil
	}
	candidate := validRuntimeConfig()
	_, err = repository.SaveGuardedCheck(ctx, StatusRestartRequired, SourceUI, candidate, 1, conflictCheck)
	var conflict *ActiveRunsConflictError
	if !errors.As(err, &conflict) || len(conflict.Runs) != 1 || conflict.Runs[0].RunID != "run-pi" {
		t.Fatalf("in-flight conflict must abort the save with structured error: %v", err)
	}
	var rows int64
	if err := db.Model(&SnapshotRecord{}).Count(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Fatalf("conflicted save must not append snapshot rows, got %d", rows)
	}

	passingCheck := func(checkCtx context.Context) error {
		tx, ok := checkCtx.Value(snapshotWriteTxKey{}).(*gorm.DB)
		if !ok || tx == nil {
			return errors.New("check must run inside the snapshot write transaction")
		}
		var inFlight int64
		if err := tx.Model(&model.AgentExecution{}).Count(&inFlight).Error; err != nil {
			return err
		}
		if inFlight != 1 {
			t.Fatalf("check inside the transaction must see the pre-landed dispatch intent, got %d", inFlight)
		}
		return nil
	}
	snapshot, err := repository.SaveGuardedCheck(ctx, StatusRestartRequired, SourceUI, candidate, 1, passingCheck)
	if err != nil {
		t.Fatalf("passing check must save: %v", err)
	}
	if snapshot.Revision != 2 {
		t.Fatalf("unexpected saved revision: %d", snapshot.Revision)
	}
}

func TestRepositoryGetRecordReturnsRequestedRevision(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)
	ctx := context.Background()
	firstConfig := validRuntimeConfig()
	secondConfig := validRuntimeConfig()
	secondSlot := secondConfig.AgentRunner.Connections[APIFormatOpenAIResponses]
	secondSlot.Model = "model-two"
	secondConfig.AgentRunner.Connections[APIFormatOpenAIResponses] = secondSlot
	if _, err := repository.Save(ctx, StatusReady, SourceEnvImport, firstConfig); err != nil {
		t.Fatalf("save first snapshot: %v", err)
	}
	if _, err := repository.Save(ctx, StatusRestartRequired, SourceUI, secondConfig); err != nil {
		t.Fatalf("save second snapshot: %v", err)
	}

	record, err := repository.GetRecord(ctx, 1)
	if err != nil {
		t.Fatalf("load revision 1: %v", err)
	}
	if record.Revision != 1 || record.Status != string(StatusReady) || record.Source != string(SourceEnvImport) {
		t.Fatalf("unexpected revision 1 record: %#v", record)
	}
	var decoded RuntimeConfig
	if err := json.Unmarshal([]byte(record.PayloadJSON), &decoded); err != nil {
		t.Fatalf("revision 1 payload is not valid JSON: %v", err)
	}
	if decoded.AgentRunner.Connections[APIFormatOpenAIResponses] != firstConfig.AgentRunner.Connections[APIFormatOpenAIResponses] {
		t.Fatalf("revision 1 payload does not match its config: %#v", decoded)
	}

	latest, err := repository.GetRecord(ctx, 2)
	if err != nil {
		t.Fatalf("load revision 2: %v", err)
	}
	if latest.Revision != 2 || latest.Status != string(StatusRestartRequired) {
		t.Fatalf("unexpected revision 2 record: %#v", latest)
	}
}

func TestRepositoryGetRecordReturnsNotFoundForMissingRevision(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)

	_, err := repository.GetRecord(context.Background(), 42)

	if !errors.Is(err, ErrSnapshotNotFound) {
		t.Fatalf("expected snapshot not found, got %v", err)
	}
}

func TestRepositoryListRecordsOrdersNewestFirstAndPaginates(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)
	ctx := context.Background()
	for index := 0; index < 3; index++ {
		config := validRuntimeConfig()
		slot := config.AgentRunner.Connections[APIFormatOpenAIResponses]
		slot.Model = fmt.Sprintf("model-%d", index)
		config.AgentRunner.Connections[APIFormatOpenAIResponses] = slot
		if _, err := repository.Save(ctx, StatusReady, SourceUI, config); err != nil {
			t.Fatalf("save snapshot %d: %v", index, err)
		}
	}

	records, total, err := repository.ListRecords(ctx, 0, 2)
	if err != nil {
		t.Fatalf("list first page: %v", err)
	}
	if total != 3 {
		t.Fatalf("expected total 3, got %d", total)
	}
	if len(records) != 2 || records[0].Revision != 3 || records[1].Revision != 2 {
		t.Fatalf("expected newest-first page [3 2], got %#v", records)
	}

	records, total, err = repository.ListRecords(ctx, 2, 2)
	if err != nil {
		t.Fatalf("list second page: %v", err)
	}
	if total != 3 {
		t.Fatalf("expected total 3, got %d", total)
	}
	if len(records) != 1 || records[0].Revision != 1 {
		t.Fatalf("expected trailing page [1], got %#v", records)
	}

	records, total, err = repository.ListRecords(ctx, 10, 2)
	if err != nil {
		t.Fatalf("list beyond range: %v", err)
	}
	if total != 3 || len(records) != 0 {
		t.Fatalf("expected empty page beyond range with total 3, got total=%d records=%#v", total, records)
	}
}

func TestRepositoryListRecordsReturnsEmptyHistoryWithoutSnapshots(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)

	records, total, err := repository.ListRecords(context.Background(), 0, 2)

	if err != nil {
		t.Fatalf("list empty repository: %v", err)
	}
	if total != 0 || len(records) != 0 {
		t.Fatalf("expected empty list on empty repository, got total=%d records=%#v", total, records)
	}
}

func newConfigurationRepositoryTestDB(t *testing.T) *Repository {
	t.Helper()
	dsnName := strings.NewReplacer("/", "-", "\\", "-", " ", "-").Replace(t.Name())
	db, err := store.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", dsnName))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	repository := NewRepository(db)
	if err := repository.Migrate(); err != nil {
		t.Fatalf("migrate repository: %v", err)
	}
	return repository
}
