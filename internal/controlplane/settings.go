package controlplane

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

type SettingKind string

const (
	SettingKindBool     SettingKind = "bool"
	SettingKindDuration SettingKind = "duration"
)

const (
	SchedulerPausedSetting   = "scheduler.paused"
	ArtifactRetentionSetting = "orchestrator.artifact_retention"
)

const settingAuditAction = "settings.update"

var (
	ErrUnknownSetting      = errors.New("unknown setting")
	ErrInvalidSettingValue = errors.New("invalid setting value")
)

// Definition 登记一个热设置：类型、缺行时的默认值与写入校验。
type Definition struct {
	Key         string
	Kind        SettingKind
	Default     string
	Validate    func(string) error
	Description string
}

var settingDefinitions = []Definition{
	{
		Key:         SchedulerPausedSetting,
		Kind:        SettingKindBool,
		Default:     "false",
		Description: "暂停自动调度：暂停新任务派发、过期恢复、效果执行与产物清理；在途 run 仍会轮询、续租并在完成时落账；手动触发不受影响",
	},
	{
		Key:         ArtifactRetentionSetting,
		Kind:        SettingKindDuration,
		Default:     "168h",
		Validate:    durationSettingRange(24*time.Hour, 90*24*time.Hour),
		Description: "执行产物保留时长，到期后分批清理",
	},
}

func settingDefinition(key string) (Definition, bool) {
	for _, def := range settingDefinitions {
		if def.Key == key {
			return def, true
		}
	}
	return Definition{}, false
}

func durationSettingRange(min, max time.Duration) func(string) error {
	return func(raw string) error {
		value, err := time.ParseDuration(raw)
		if err != nil {
			return err
		}
		if value < min || value > max {
			return fmt.Errorf("value %s out of range [%s,%s]", value, min, max)
		}
		return nil
	}
}

func validateSettingValue(def Definition, raw string) error {
	var err error
	switch def.Kind {
	case SettingKindBool:
		if raw != "true" && raw != "false" {
			err = errors.New("must be true or false")
		}
	case SettingKindDuration:
		_, err = time.ParseDuration(raw)
	}
	if err == nil && def.Validate != nil {
		err = def.Validate(raw)
	}
	if err != nil {
		return fmt.Errorf("%w: %s %q: %v", ErrInvalidSettingValue, def.Key, raw, err)
	}
	return nil
}

// readSetting 读出一个已校验的设置值。缺行返回默认值；读失败、存储值非法
// 或 key 未登记一律返回 error，读失败时用哪个值由调用点决定。
func (s *Service) readSetting(ctx context.Context, key string, kind SettingKind) (string, error) {
	def, ok := settingDefinition(key)
	if !ok || def.Kind != kind {
		return "", fmt.Errorf("%w: %s", ErrUnknownSetting, key)
	}
	raw, found, err := s.repo(ctx).GetSetting(ctx, key)
	if err != nil {
		return "", err
	}
	if !found {
		raw = def.Default
	}
	if err := validateSettingValue(def, raw); err != nil {
		return "", err
	}
	return raw, nil
}

func (s *Service) SettingBool(ctx context.Context, key string) (bool, error) {
	raw, err := s.readSetting(ctx, key, SettingKindBool)
	if err != nil {
		return false, err
	}
	return raw == "true", nil
}

func (s *Service) SettingDuration(ctx context.Context, key string) (time.Duration, error) {
	raw, err := s.readSetting(ctx, key, SettingKindDuration)
	if err != nil {
		return 0, err
	}
	return time.ParseDuration(raw)
}

type SettingView struct {
	Key         string      `json:"key"`
	Kind        SettingKind `json:"kind"`
	Value       string      `json:"value"`
	Default     string      `json:"default"`
	Source      string      `json:"source"`
	Description string      `json:"description"`
	UpdatedBy   string      `json:"updated_by,omitempty"`
	UpdatedAt   *time.Time  `json:"updated_at,omitempty"`
}

func (s *Service) ListSettings(ctx context.Context) ([]SettingView, error) {
	definitions := slices.Clone(settingDefinitions)
	slices.SortFunc(definitions, func(a, b Definition) int { return strings.Compare(a.Key, b.Key) })
	views := make([]SettingView, 0, len(definitions))
	for _, def := range definitions {
		view := SettingView{
			Key: def.Key, Kind: def.Kind, Value: def.Default, Default: def.Default,
			Source: "default", Description: def.Description,
		}
		record, err := s.repo(ctx).GetSettingRecord(ctx, def.Key)
		if err != nil {
			return nil, err
		}
		if record != nil {
			view.Value = record.Value
			view.Source = "stored"
			if validateSettingValue(def, record.Value) != nil {
				view.Source = "invalid"
			}
			view.UpdatedBy = record.UpdatedBy
			updatedAt := record.UpdatedAt
			view.UpdatedAt = &updatedAt
		}
		views = append(views, view)
	}
	return views, nil
}

func (s *Service) SetSetting(ctx context.Context, actor *Actor, key, value string) error {
	if actor == nil {
		return ErrForbidden
	}
	def, ok := settingDefinition(key)
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownSetting, key)
	}
	value = strings.TrimSpace(value)
	if err := validateSettingValue(def, value); err != nil {
		return err
	}
	return s.inTx(ctx, func(ctx context.Context) error {
		oldValue, err := s.currentSetting(ctx, def.Key)
		if err != nil {
			return err
		}
		if err := s.repo(ctx).SetSetting(ctx, def.Key, value, actor.Username); err != nil {
			return fmt.Errorf("write setting %s: %w", def.Key, err)
		}
		return s.writeAudit(ctx, actor, 0, settingAuditAction, fmt.Sprintf("key=%s old=%s new=%s", def.Key, oldValue, value))
	})
}

// ResetSetting 删除设置行，读方回到默认值。
func (s *Service) ResetSetting(ctx context.Context, actor *Actor, key string) error {
	if actor == nil {
		return ErrForbidden
	}
	def, ok := settingDefinition(key)
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownSetting, key)
	}
	return s.inTx(ctx, func(ctx context.Context) error {
		oldValue, err := s.currentSetting(ctx, def.Key)
		if err != nil {
			return err
		}
		if err := s.repo(ctx).DeleteSetting(ctx, def.Key); err != nil {
			return fmt.Errorf("reset setting %s: %w", def.Key, err)
		}
		return s.writeAudit(ctx, actor, 0, settingAuditAction, fmt.Sprintf("key=%s old=%s new=%s reset=true", def.Key, oldValue, def.Default))
	})
}

func (s *Service) currentSetting(ctx context.Context, key string) (string, error) {
	value, found, err := s.repo(ctx).GetSetting(ctx, key)
	if err != nil {
		return "", err
	}
	if !found {
		return "", nil
	}
	return value, nil
}
