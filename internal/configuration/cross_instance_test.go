package configuration

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// TestCrossInstanceRevisionConvergence 双实例共享同一快照表（模拟 MySQL 主库）：
// 实例 A 保存 revision 2 后,实例 B 启动解析必读到 revision 2 的配置——
// 后启动成员按定义收敛到最新生效版本,不出现副本永久保留旧授权。
func TestCrossInstanceRevisionConvergence(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)

	if _, err := repository.Save(context.Background(), StatusReady, SourceUI, validRuntimeConfig()); err != nil {
		t.Fatalf("seed initial configuration: %v", err)
	}

	// 实例 A：读到 revision 1,随后 UI 更新（revision 2）。
	serviceA := NewService(repository, NewResolver(repository).Resolve(context.Background(), testBootstrapConfig(), completeLegacyConfig()))
	updated := EditableFromRuntime(serviceA.Runtime())
	updatedSlot := updated.AgentRunner.Connections[APIFormatOpenAIResponses]
	updatedSlot.Model = "model-from-instance-a"
	updated.AgentRunner.Connections[APIFormatOpenAIResponses] = updatedSlot
	result, _, err := serviceA.Update(context.Background(), UpdateRequest{Config: updated, ExpectedRevision: uint64Pointer(1)})
	if err != nil {
		t.Fatalf("instance A update: %v", err)
	}
	if result.Revision != 2 {
		t.Fatalf("instance A revision = %d, want 2", result.Revision)
	}

	// 实例 B：晚于 A 启动,解析同一张表。
	resolutionB := NewResolver(repository).Resolve(context.Background(), testBootstrapConfig(), completeLegacyConfig())
	if resolutionB.Mode != ModeReady || resolutionB.Snapshot == nil {
		t.Fatalf("instance B resolution: %#v", resolutionB)
	}
	if resolutionB.Snapshot.Revision != 2 {
		t.Fatalf("instance B revision = %d, want 2 (latest wins)", resolutionB.Snapshot.Revision)
	}
	if resolutionB.Prefill.AgentRunner.Connections[APIFormatOpenAIResponses].Model != "model-from-instance-a" {
		t.Fatalf("instance B config = %q, want the value saved by instance A", resolutionB.Prefill.AgentRunner.Connections[APIFormatOpenAIResponses].Model)
	}
}

func TestConfigurationViewRevisionProtectsAnOlderInstanceView(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)
	initial := validRuntimeConfig()
	snapshot, err := repository.Save(context.Background(), StatusReady, SourceUI, initial)
	if err != nil {
		t.Fatalf("seed configuration: %v", err)
	}
	serviceA := NewService(repository, Resolution{Mode: ModeReady, Prefill: initial, Snapshot: snapshot})
	serviceB := NewService(repository, Resolution{Mode: ModeReady, Prefill: initial, Snapshot: snapshot})
	staleView := serviceB.Get()

	var response struct {
		Revision uint64 `json:"revision"`
	}
	payload, err := json.Marshal(staleView)
	if err != nil {
		t.Fatalf("marshal configuration view: %v", err)
	}
	if err := json.Unmarshal(payload, &response); err != nil {
		t.Fatalf("unmarshal configuration revision: %v", err)
	}
	if response.Revision != 1 {
		t.Fatalf("configuration view revision = %d, want 1", response.Revision)
	}

	newer := EditableFromRuntime(initial)
	newerSlot := newer.AgentRunner.Connections[APIFormatOpenAIResponses]
	newerSlot.Model = "model-from-instance-a"
	newer.AgentRunner.Connections[APIFormatOpenAIResponses] = newerSlot
	if _, validationErrors, err := serviceA.Update(context.Background(), UpdateRequest{Config: newer, ExpectedRevision: uint64Pointer(1)}); err != nil || len(validationErrors) > 0 {
		t.Fatalf("instance A update: validation=%#v error=%v", validationErrors, err)
	}

	stale := staleView.Config
	staleSlot := stale.AgentRunner.Connections[APIFormatOpenAIResponses]
	staleSlot.Model = "model-from-stale-instance-b"
	stale.AgentRunner.Connections[APIFormatOpenAIResponses] = staleSlot
	_, _, err = serviceB.Update(context.Background(), UpdateRequest{Config: stale, ExpectedRevision: uint64Pointer(response.Revision)})
	if !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale instance update error = %v, want revision conflict", err)
	}

	latest, err := repository.Latest(context.Background())
	if err != nil {
		t.Fatalf("load latest configuration: %v", err)
	}
	if latest.Config.AgentRunner.Connections[APIFormatOpenAIResponses].Model != "model-from-instance-a" {
		t.Fatalf("stale instance overwrote newer configuration: got %q", latest.Config.AgentRunner.Connections[APIFormatOpenAIResponses].Model)
	}
}

func TestConfigurationViewRevisionIsZeroBeforeInitialization(t *testing.T) {
	service := NewService(newConfigurationRepositoryTestDB(t), Resolution{Mode: ModeSetupPending, Prefill: validRuntimeConfig()})
	payload, err := json.Marshal(service.Get())
	if err != nil {
		t.Fatalf("marshal initial configuration view: %v", err)
	}
	var response struct {
		Revision *uint64 `json:"revision"`
	}
	if err := json.Unmarshal(payload, &response); err != nil {
		t.Fatalf("unmarshal initial configuration revision: %v", err)
	}
	if response.Revision == nil || *response.Revision != 0 {
		t.Fatalf("initial configuration view revision = %v, want 0", response.Revision)
	}
}

func TestWatchForNewerRevisionRequestsShutdown(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)
	first, err := repository.Save(context.Background(), StatusReady, SourceUI, validRuntimeConfig())
	if err != nil {
		t.Fatalf("seed configuration: %v", err)
	}
	shutdown := NewShutdownSignal()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go WatchForNewerRevision(ctx, repository, first.Revision, shutdown, 10*time.Millisecond, nil)

	updated := validRuntimeConfig()
	updatedSlot := updated.AgentRunner.Connections[APIFormatOpenAIResponses]
	updatedSlot.Model = "newer-model"
	updated.AgentRunner.Connections[APIFormatOpenAIResponses] = updatedSlot
	if _, err := repository.Save(context.Background(), StatusRestartRequired, SourceUI, updated); err != nil {
		t.Fatalf("save newer configuration: %v", err)
	}
	select {
	case <-shutdown.Done():
	case <-time.After(time.Second):
		t.Fatal("watcher did not request shutdown for a newer revision")
	}
}

func TestWatchForNewerRevisionKeepsSameRevisionRunning(t *testing.T) {
	repository := newConfigurationRepositoryTestDB(t)
	first, err := repository.Save(context.Background(), StatusReady, SourceUI, validRuntimeConfig())
	if err != nil {
		t.Fatalf("seed configuration: %v", err)
	}
	shutdown := NewShutdownSignal()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go WatchForNewerRevision(ctx, repository, first.Revision, shutdown, 10*time.Millisecond, nil)
	time.Sleep(50 * time.Millisecond)
	select {
	case <-shutdown.Done():
		t.Fatal("watcher requested shutdown without a newer revision")
	default:
	}
}
