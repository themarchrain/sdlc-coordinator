package configuration

import (
	"context"
	"testing"
	"time"
)

// TestCapabilitySlotsIntersectsAppliedAndLatest 锁定组织能力校验的槽位视图：
// 只有派发当前生效（applied）与重启后生效（latest）两边都完整的槽位才可被
// 组织选择，避免组织保存后出现派发失败窗口。
func TestCapabilitySlotsIntersectsAppliedAndLatest(t *testing.T) {
	ctx := context.Background()
	repository := newConfigurationRepositoryTestDB(t)

	applied := twoSlotRuntimeConfig()
	ready, err := repository.Save(ctx, StatusReady, SourceUI, applied)
	if err != nil {
		t.Fatalf("seed applied snapshot: %v", err)
	}
	pending := twoSlotRuntimeConfig()
	delete(pending.AgentRunner.Connections, APIFormatOpenAICompletions)
	pending.AgentRunner.Connections[APIFormatAnthropicMessages] = slotFixture(APIFormatAnthropicMessages, "m-anthropic")
	pendingSnapshot, err := repository.Save(ctx, StatusRestartRequired, SourceUI, pending)
	if err != nil {
		t.Fatalf("seed pending snapshot: %v", err)
	}

	service := NewService(repository, Resolution{Mode: ModeReady, Prefill: applied, Snapshot: ready})
	slots, err := service.CapabilitySlots(ctx)
	if err != nil {
		t.Fatalf("capability slots: %v", err)
	}
	if _, ok := slots[APIFormatOpenAICompletions]; ok {
		t.Fatalf("a slot applied but absent from the pending snapshot must not be selectable")
	}
	if _, ok := slots[APIFormatAnthropicMessages]; ok {
		t.Fatalf("a slot pending but absent from the applied snapshot must not be selectable")
	}
	responses, ok := slots[APIFormatOpenAIResponses]
	if !ok || responses.Model != "m-responses" {
		t.Fatalf("slot present in both snapshots must remain selectable: %#v", slots)
	}
	if !CLISupportedBySlots("codex-cli", slots) || !CLISupportedBySlots("pi-cli", slots) {
		t.Fatalf("responses-only intersection must support codex-cli and pi-cli: %#v", slots)
	}
	if CLISupportedBySlots("claude-cli", slots) {
		t.Fatalf("claude-cli must stay unsupported until the anthropic slot is applied: %#v", slots)
	}

	if err := repository.MarkApplied(ctx, pendingSnapshot.Revision, time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("mark pending snapshot applied: %v", err)
	}
	slots, err = service.CapabilitySlots(ctx)
	if err != nil {
		t.Fatalf("capability slots after apply: %v", err)
	}
	if _, ok := slots[APIFormatOpenAICompletions]; ok {
		t.Fatalf("the superseded slot must not survive the apply: %#v", slots)
	}
	if _, ok := slots[APIFormatAnthropicMessages]; !ok {
		t.Fatalf("the applied anthropic slot must become selectable: %#v", slots)
	}
}

// TestCapabilitySlotsFallsBackToLatestWithoutAppliedSnapshot 无已生效快照时
// （首次配置尚未重启）回落到最新快照：此时没有引擎派发，按待生效配置校验不
// 产生派发失败窗口。
func TestCapabilitySlotsFallsBackToLatestWithoutAppliedSnapshot(t *testing.T) {
	ctx := context.Background()
	repository := newConfigurationRepositoryTestDB(t)
	pending := twoSlotRuntimeConfig()
	saved, err := repository.Save(ctx, StatusRestartRequired, SourceUI, pending)
	if err != nil {
		t.Fatalf("seed pending snapshot: %v", err)
	}

	service := NewService(repository, Resolution{Mode: ModeSetupPending, Prefill: pending, Snapshot: saved})
	slots, err := service.CapabilitySlots(ctx)
	if err != nil {
		t.Fatalf("capability slots: %v", err)
	}
	if len(slots) != len(pending.AgentRunner.Connections) {
		t.Fatalf("without an applied snapshot the latest slots must be returned: %#v", slots)
	}
}

// TestCapabilitySlotsEmptyWithoutSnapshots 未保存过任何快照时返回空集。
func TestCapabilitySlotsEmptyWithoutSnapshots(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)
	service := NewService(repository, Resolution{})
	slots, err := service.CapabilitySlots(context.Background())
	if err != nil {
		t.Fatalf("capability slots: %v", err)
	}
	if len(slots) != 0 {
		t.Fatalf("no snapshots must yield no selectable slots: %#v", slots)
	}
}
