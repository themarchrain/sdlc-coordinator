package controlplane

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSettingReadUsesDefaultWhenRowMissing(t *testing.T) {
	service := newTestService(t)
	ctx := context.Background()

	paused, err := service.SettingBool(ctx, SchedulerPausedSetting)
	if err != nil || paused {
		t.Fatalf("scheduler.paused = %v, %v; want false, nil", paused, err)
	}
	retention, err := service.SettingDuration(ctx, ArtifactRetentionSetting)
	if err != nil || retention != 7*24*time.Hour {
		t.Fatalf("orchestrator.artifact_retention = %v, %v; want 168h, nil", retention, err)
	}
}

func TestSettingReadReturnsStoredValue(t *testing.T) {
	service := newTestService(t)
	ctx := context.Background()
	if err := service.SetSetting(ctx, &testActor, SchedulerPausedSetting, "true"); err != nil {
		t.Fatalf("set scheduler.paused: %v", err)
	}
	if err := service.SetSetting(ctx, &testActor, ArtifactRetentionSetting, "72h"); err != nil {
		t.Fatalf("set orchestrator.artifact_retention: %v", err)
	}

	paused, err := service.SettingBool(ctx, SchedulerPausedSetting)
	if err != nil || !paused {
		t.Fatalf("scheduler.paused = %v, %v; want true, nil", paused, err)
	}
	retention, err := service.SettingDuration(ctx, ArtifactRetentionSetting)
	if err != nil || retention != 72*time.Hour {
		t.Fatalf("orchestrator.artifact_retention = %v, %v; want 72h, nil", retention, err)
	}
}

func TestSettingReadFailsWhenDatabaseIsUnavailable(t *testing.T) {
	service := newTestService(t)
	sqlDB, err := service.repository.db.DB()
	if err != nil {
		t.Fatalf("obtain sql db: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close sql db: %v", err)
	}

	paused, err := service.SettingBool(context.Background(), SchedulerPausedSetting)
	if err == nil || paused {
		t.Fatalf("scheduler.paused = %v, %v; want false, error", paused, err)
	}
}

func TestSettingReadFailsWhenStoredValueIsInvalid(t *testing.T) {
	service := newTestService(t)
	ctx := context.Background()
	if err := service.repository.SetSetting(ctx, SchedulerPausedSetting, "maybe", "root"); err != nil {
		t.Fatalf("seed invalid pause: %v", err)
	}
	if err := service.repository.SetSetting(ctx, ArtifactRetentionSetting, "1h", "root"); err != nil {
		t.Fatalf("seed invalid retention: %v", err)
	}

	paused, err := service.SettingBool(ctx, SchedulerPausedSetting)
	if !errors.Is(err, ErrInvalidSettingValue) || paused {
		t.Fatalf("scheduler.paused = %v, %v; want false, ErrInvalidSettingValue", paused, err)
	}
	retention, err := service.SettingDuration(ctx, ArtifactRetentionSetting)
	if !errors.Is(err, ErrInvalidSettingValue) || retention != 0 {
		t.Fatalf("orchestrator.artifact_retention = %v, %v; want 0, ErrInvalidSettingValue", retention, err)
	}
}

func TestSettingReadRejectsUnregisteredKey(t *testing.T) {
	service := newTestService(t)
	ctx := context.Background()

	if _, err := service.SettingBool(ctx, "nope"); !errors.Is(err, ErrUnknownSetting) {
		t.Fatalf("unknown key err = %v, want ErrUnknownSetting", err)
	}
	if _, err := service.SettingDuration(ctx, SchedulerPausedSetting); !errors.Is(err, ErrUnknownSetting) {
		t.Fatalf("bool key read as duration err = %v, want ErrUnknownSetting", err)
	}
}

func TestSetSettingRejectsBadInput(t *testing.T) {
	cases := []struct {
		name, key, value string
		want             error
	}{
		{"unknown key", "nope", "true", ErrUnknownSetting},
		{"bool not canonical", SchedulerPausedSetting, "maybe", ErrInvalidSettingValue},
		{"empty value", SchedulerPausedSetting, "   ", ErrInvalidSettingValue},
		{"retention below range", ArtifactRetentionSetting, "23h", ErrInvalidSettingValue},
		{"retention above range", ArtifactRetentionSetting, "2161h", ErrInvalidSettingValue},
		{"retention not a duration", ArtifactRetentionSetting, "week", ErrInvalidSettingValue},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			service := newTestService(t)
			ctx := context.Background()

			err := service.SetSetting(ctx, &testActor, tc.key, tc.value)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if logs := service.repository.listAuditLogsByAction(ctx, "settings.update"); len(logs) != 0 {
				t.Fatalf("rejected write must not audit, got %d rows", len(logs))
			}
		})
	}
}

func TestSetSettingRejectsNilActor(t *testing.T) {
	service := newTestService(t)
	ctx := context.Background()

	if err := service.SetSetting(ctx, nil, SchedulerPausedSetting, "true"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("set err = %v, want ErrForbidden", err)
	}
	if err := service.ResetSetting(ctx, nil, SchedulerPausedSetting); !errors.Is(err, ErrForbidden) {
		t.Fatalf("reset err = %v, want ErrForbidden", err)
	}
	if err := service.ResetSetting(ctx, &testActor, "nope"); !errors.Is(err, ErrUnknownSetting) {
		t.Fatalf("reset unknown key err = %v, want ErrUnknownSetting", err)
	}
}

func TestSetSettingStoresTrimmedValueAndAudits(t *testing.T) {
	service := newTestService(t)
	ctx := context.Background()

	if err := service.SetSetting(ctx, &testActor, SchedulerPausedSetting, " true "); err != nil {
		t.Fatalf("set setting: %v", err)
	}
	if paused, err := service.SettingBool(ctx, SchedulerPausedSetting); err != nil || !paused {
		t.Fatalf("scheduler.paused = %v, %v; want true, nil", paused, err)
	}
	logs := service.repository.listAuditLogsByAction(ctx, "settings.update")
	if len(logs) != 1 {
		t.Fatalf("audit rows = %d, want 1", len(logs))
	}
	if logs[0].ActorUsername != testActor.Username || logs[0].Detail != "key=scheduler.paused old= new=true" {
		t.Fatalf("unexpected audit row %+v", logs[0])
	}
}

func TestSetSettingRollsBackWhenAuditFails(t *testing.T) {
	service := newTestService(t)
	ctx := context.Background()
	if err := service.repository.db.Migrator().DropTable(&AuditLog{}); err != nil {
		t.Fatalf("drop audit_logs: %v", err)
	}

	if err := service.SetSetting(ctx, &testActor, SchedulerPausedSetting, "true"); err == nil {
		t.Fatal("want an error when the audit row cannot be written")
	}
	if _, found, err := service.repository.GetSetting(ctx, SchedulerPausedSetting); err != nil || found {
		t.Fatalf("setting write must roll back with its audit: found=%v err=%v", found, err)
	}
}

func TestResetSettingRestoresDefaultAndAudits(t *testing.T) {
	service := newTestService(t)
	ctx := context.Background()
	if err := service.SetSetting(ctx, &testActor, SchedulerPausedSetting, "true"); err != nil {
		t.Fatalf("set setting: %v", err)
	}

	if err := service.ResetSetting(ctx, &testActor, SchedulerPausedSetting); err != nil {
		t.Fatalf("reset setting: %v", err)
	}
	if paused, err := service.SettingBool(ctx, SchedulerPausedSetting); err != nil || paused {
		t.Fatalf("scheduler.paused = %v, %v; want default false, nil", paused, err)
	}
	logs := service.repository.listAuditLogsByAction(ctx, "settings.update")
	if len(logs) != 2 {
		t.Fatalf("audit rows = %d, want 2", len(logs))
	}
	if logs[1].Detail != "key=scheduler.paused old=true new=false reset=true" {
		t.Fatalf("unexpected reset audit row %+v", logs[1])
	}
}

func TestConcurrentSetSettingNeverWritesWithoutAudit(t *testing.T) {
	service := newTestService(t)
	ctx := context.Background()
	values := []string{"true", "false", "true", "false", "true", "false"}
	var successes atomic.Int32
	var wg sync.WaitGroup
	for _, value := range values {
		wg.Add(1)
		go func(value string) {
			defer wg.Done()
			if err := service.SetSetting(ctx, &testActor, SchedulerPausedSetting, value); err == nil {
				successes.Add(1)
			}
		}(value)
	}
	wg.Wait()

	logs := service.repository.listAuditLogsByAction(ctx, "settings.update")
	if int32(len(logs)) != successes.Load() {
		t.Fatalf("audit rows = %d, successful writes = %d", len(logs), successes.Load())
	}
	raw, found, err := service.repository.GetSetting(ctx, SchedulerPausedSetting)
	if err != nil || !found {
		t.Fatalf("read setting after concurrent writes: found=%v err=%v", found, err)
	}
	audited := false
	for _, log := range logs {
		if strings.HasSuffix(log.Detail, "new="+raw) {
			audited = true
		}
	}
	if !audited {
		t.Fatalf("stored value %s has no matching audit row: %+v", raw, logs)
	}
}

func TestListSettingsReportsDefaultStoredAndInvalidRows(t *testing.T) {
	service := newTestService(t)
	ctx := context.Background()

	items, err := service.ListSettings(ctx)
	if err != nil {
		t.Fatalf("list settings: %v", err)
	}
	wantKeys := []string{ArtifactRetentionSetting, SchedulerPausedSetting}
	if len(items) != len(wantKeys) {
		t.Fatalf("items = %d, want %d", len(items), len(wantKeys))
	}
	for index, item := range items {
		if item.Key != wantKeys[index] {
			t.Fatalf("items[%d].Key = %q, want %q", index, item.Key, wantKeys[index])
		}
		if item.Source != "default" || item.Value != item.Default || item.UpdatedBy != "" || item.UpdatedAt != nil {
			t.Fatalf("unset setting must report its default: %+v", item)
		}
		if item.Description == "" {
			t.Fatalf("setting %s has no description", item.Key)
		}
	}

	if err := service.SetSetting(ctx, &testActor, SchedulerPausedSetting, "true"); err != nil {
		t.Fatalf("set setting: %v", err)
	}
	if err := service.repository.SetSetting(ctx, ArtifactRetentionSetting, "1h", "root"); err != nil {
		t.Fatalf("seed invalid setting: %v", err)
	}
	items, err = service.ListSettings(ctx)
	if err != nil {
		t.Fatalf("list settings after writes: %v", err)
	}
	if item := items[0]; item.Source != "invalid" || item.Value != "1h" {
		t.Fatalf("invalid stored row = %+v, want source invalid with the raw value", item)
	}
	if item := items[1]; item.Source != "stored" || item.Value != "true" || item.UpdatedBy != testActor.Username || item.UpdatedAt == nil {
		t.Fatalf("stored setting = %+v", item)
	}
}

func TestSchedulerPausedDescriptionKeepsInFlightSettlementVisible(t *testing.T) {
	service := newTestService(t)
	items, err := service.ListSettings(context.Background())
	if err != nil {
		t.Fatalf("list settings: %v", err)
	}
	for _, item := range items {
		if item.Key != SchedulerPausedSetting {
			continue
		}
		if !strings.Contains(item.Description, "在途 run 仍会轮询") || !strings.Contains(item.Description, "落账") {
			t.Fatalf("paused description must state in-flight polling and settlement: %q", item.Description)
		}
		if strings.Contains(item.Description, "自动副作用") {
			t.Fatalf("paused description must not claim all automatic side effects stop: %q", item.Description)
		}
		return
	}
	t.Fatalf("missing %s", SchedulerPausedSetting)
}
