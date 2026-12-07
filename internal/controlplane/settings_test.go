package controlplane

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestSettingReadUsesDefaultWhenRowMissing(t *testing.T) {
	service := newTestService(t)

	paused, err := service.SettingBool(context.Background(), SchedulerPausedSetting)
	if err != nil || paused {
		t.Fatalf("scheduler.paused = %v, %v; want false, nil", paused, err)
	}
}

func TestSettingReadReturnsStoredValue(t *testing.T) {
	service := newTestService(t)
	ctx := context.Background()
	if err := service.SetSetting(ctx, &testActor, SchedulerPausedSetting, "true"); err != nil {
		t.Fatalf("set scheduler.paused: %v", err)
	}

	paused, err := service.SettingBool(ctx, SchedulerPausedSetting)
	if err != nil || !paused {
		t.Fatalf("scheduler.paused = %v, %v; want true, nil", paused, err)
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
		t.Fatalf("seed invalid setting: %v", err)
	}

	paused, err := service.SettingBool(ctx, SchedulerPausedSetting)
	if !errors.Is(err, ErrInvalidSettingValue) || paused {
		t.Fatalf("scheduler.paused = %v, %v; want false, ErrInvalidSettingValue", paused, err)
	}
}

func TestSettingReadRejectsUnregisteredKey(t *testing.T) {
	service := newTestService(t)

	if _, err := service.SettingBool(context.Background(), "nope"); !errors.Is(err, ErrUnknownSetting) {
		t.Fatalf("unknown key err = %v, want ErrUnknownSetting", err)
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
	if len(items) != 1 || items[0].Key != SchedulerPausedSetting {
		t.Fatalf("items = %+v, want the scheduler pause only", items)
	}
	if items[0].Source != "default" || items[0].Value != "false" || items[0].Default != "false" || items[0].UpdatedBy != "" || items[0].UpdatedAt != nil {
		t.Fatalf("unset setting must report its default: %+v", items[0])
	}
	if items[0].Description == "" {
		t.Fatalf("setting %s has no description", items[0].Key)
	}

	if err := service.SetSetting(ctx, &testActor, SchedulerPausedSetting, "true"); err != nil {
		t.Fatalf("set setting: %v", err)
	}
	items, err = service.ListSettings(ctx)
	if err != nil {
		t.Fatalf("list settings after write: %v", err)
	}
	if items[0].Source != "stored" || items[0].Value != "true" || items[0].UpdatedBy != testActor.Username || items[0].UpdatedAt == nil {
		t.Fatalf("stored setting = %+v", items[0])
	}

	if err := service.repository.SetSetting(ctx, SchedulerPausedSetting, "maybe", "root"); err != nil {
		t.Fatalf("seed invalid setting: %v", err)
	}
	items, err = service.ListSettings(ctx)
	if err != nil {
		t.Fatalf("list settings after invalid write: %v", err)
	}
	if items[0].Source != "invalid" || items[0].Value != "maybe" {
		t.Fatalf("invalid stored row = %+v, want source invalid with the raw value", items[0])
	}
}
