package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"sdlc-coordinator/internal/workspaceproto"
)

func newWorkspaceOpsWithSlotForTest(t *testing.T, slot *ExecutionSlot) (*WorkspaceOps, string) {
	t.Helper()
	dataRoot := t.TempDir()
	ops, err := NewWorkspaceOps(WorkspaceOpsConfig{
		DataRoot: dataRoot, Authorize: allowAllAuthorizer, ExecutionSlot: slot,
	})
	if err != nil {
		t.Fatalf("new workspace ops: %v", err)
	}
	return ops, dataRoot
}

func TestWorkspaceOpsPrepareReservesSlotAndRejectsOtherRun(t *testing.T) {
	origin, _ := createSeedOrigin(t)
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	slot := testExecutionSlot(&now)
	ops, dataRoot := newWorkspaceOpsWithSlotForTest(t, slot)
	ctx := context.Background()

	if _, err := ops.PrepareWorkspace(ctx, developerPrepareRequest(origin, "run-a", "op-a-1")); err != nil {
		t.Fatalf("prepare run-a: %v", err)
	}
	snap := slot.snapshot()
	if !snap.Busy || snap.State != slotStateReserved || !snap.ExpiresAt.Equal(now.Add(slotReservationTTL)) {
		t.Fatalf("snapshot after prepare = %+v", snap)
	}

	_, err := ops.PrepareWorkspace(ctx, developerPrepareRequest(origin, "run-b", "op-b-1"))
	if !errors.Is(err, ErrTooManyOperations) {
		t.Fatalf("prepare other run err = %v, want ErrTooManyOperations", err)
	}
	if _, statErr := os.Stat(filepath.Join(ops.opsRoot, "op-b-1.json")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("rejected prepare wrote operation record: %v", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(dataRoot, "workspaces", "runs", "run-b")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("rejected prepare created workspace directory: %v", statErr)
	}
	if ops.InFlight() != 0 {
		t.Fatalf("rejected prepare changed in-flight count: %d", ops.InFlight())
	}

	now = now.Add(2 * time.Minute)
	if _, err := ops.PrepareWorkspace(ctx, developerPrepareRequest(origin, "run-a", "op-a-2")); err != nil {
		t.Fatalf("prepare same run renew: %v", err)
	}
	if snap := slot.snapshot(); !snap.ExpiresAt.Equal(now.Add(slotReservationTTL)) {
		t.Fatalf("same-run prepare did not renew reservation: %+v", snap)
	}
}

func TestWorkspaceOpsPrepareCompletedReplaySkipsSlotCheck(t *testing.T) {
	origin, _ := createSeedOrigin(t)
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	slot := testExecutionSlot(&now)
	ops, _ := newWorkspaceOpsWithSlotForTest(t, slot)
	ctx := context.Background()
	request := developerPrepareRequest(origin, "run-a", "op-a-replay")
	first, err := ops.PrepareWorkspace(ctx, request)
	if err != nil {
		t.Fatalf("prepare run-a: %v", err)
	}

	now = now.Add(slotReservationTTL + time.Minute)
	if err := slot.reserve("run-b"); err != nil {
		t.Fatalf("reserve run-b after expiry: %v", err)
	}
	replayed, err := ops.PrepareWorkspace(ctx, request)
	if err != nil || replayed.BaselineSHA != first.BaselineSHA {
		t.Fatalf("completed prepare replay err = %v, result = %+v", err, replayed)
	}
	if slot.releaseReservation("run-a") {
		t.Fatal("completed prepare replay replaced run-b reservation")
	}
	if !slot.releaseReservation("run-b") {
		t.Fatal("completed prepare replay changed run-b reservation")
	}
}

func TestWorkspaceOpsPrepareFailureReleasesReservation(t *testing.T) {
	origin, _ := createSeedOrigin(t)
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	slot := testExecutionSlot(&now)
	ops, _ := newWorkspaceOpsWithSlotForTest(t, slot)
	ctx := context.Background()

	invalid := developerPrepareRequest(origin, "run-fail", "op-fail")
	invalid.RepositoryURL = ""
	if _, err := ops.PrepareWorkspace(ctx, invalid); err == nil || errors.Is(err, ErrTooManyOperations) {
		t.Fatalf("prepare invalid request err = %v, want validation failure", err)
	}
	if snap := slot.snapshot(); snap.Busy || snap.State != slotStateIdle {
		t.Fatalf("failed prepare leaked reservation: %+v", snap)
	}
	if _, err := ops.PrepareWorkspace(ctx, developerPrepareRequest(origin, "run-after-fail", "op-after-fail")); err != nil {
		t.Fatalf("prepare after failure: %v", err)
	}
}

func TestWorkspaceOpsTaskBundleRenewsAndFailureReleasesReservation(t *testing.T) {
	origin, _ := createSeedOrigin(t)
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	slot := testExecutionSlot(&now)
	ops, _ := newWorkspaceOpsWithSlotForTest(t, slot)
	ctx := context.Background()

	if _, err := ops.PrepareWorkspace(ctx, developerPrepareRequest(origin, "run-a", "op-prepare")); err != nil {
		t.Fatalf("prepare run-a: %v", err)
	}
	now = now.Add(4 * time.Minute)
	bundle := workspaceproto.TaskBundleRequest{
		OperationID: "op-bundle", TenantID: 1, TaskID: "task-run-a", RunID: "run-a",
		Files: map[string]string{"task-context.json": "{}", "result-schema.json": "{}", "prompt.md": "prompt"},
	}
	if _, err := ops.PublishTaskBundle(ctx, bundle); err != nil {
		t.Fatalf("publish bundle: %v", err)
	}
	if snap := slot.snapshot(); !snap.ExpiresAt.Equal(now.Add(slotReservationTTL)) {
		t.Fatalf("bundle did not renew reservation: %+v", snap)
	}

	if err := os.RemoveAll(filepath.Join(ops.WorkspaceRoot(), "runs", "run-a")); err != nil {
		t.Fatalf("remove prepared workspace: %v", err)
	}
	failing := bundle
	failing.OperationID = "op-bundle-failing"
	if _, err := ops.PublishTaskBundle(ctx, failing); err == nil || errors.Is(err, ErrTooManyOperations) {
		t.Fatalf("bundle for missing workspace err = %v, want execution failure", err)
	}
	if snap := slot.snapshot(); snap.Busy || snap.State != slotStateIdle {
		t.Fatalf("failed bundle did not release reservation: %+v", snap)
	}
}

func TestWorkspaceOpsTaskBundleReReservesExpiredReservation(t *testing.T) {
	origin, _ := createSeedOrigin(t)
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	slot := testExecutionSlot(&now)
	ops, _ := newWorkspaceOpsWithSlotForTest(t, slot)
	ctx := context.Background()

	if _, err := ops.PrepareWorkspace(ctx, developerPrepareRequest(origin, "run-a", "op-prepare")); err != nil {
		t.Fatalf("prepare run-a: %v", err)
	}
	now = now.Add(slotReservationTTL)
	if snap := slot.snapshot(); snap.Busy || snap.State != slotStateIdle {
		t.Fatalf("reservation must expire at the TTL boundary: %+v", snap)
	}
	bundle := workspaceproto.TaskBundleRequest{
		OperationID: "op-bundle-after-expiry", TenantID: 1, TaskID: "task-run-a", RunID: "run-a",
		Files: map[string]string{"task-context.json": "{}", "result-schema.json": "{}", "prompt.md": "prompt"},
	}
	if _, err := ops.PublishTaskBundle(ctx, bundle); err != nil {
		t.Fatalf("publish bundle after expiry: %v", err)
	}
	if snap := slot.snapshot(); !snap.Busy || snap.State != slotStateReserved || !snap.ExpiresAt.Equal(now.Add(slotReservationTTL)) {
		t.Fatalf("expired reservation was not re-reserved: %+v", snap)
	}
}

func TestWorkspaceOpsTaskBundleRejectsWhenExpiredReservationIsOccupied(t *testing.T) {
	origin, _ := createSeedOrigin(t)
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	slot := testExecutionSlot(&now)
	ops, _ := newWorkspaceOpsWithSlotForTest(t, slot)
	ctx := context.Background()

	if _, err := ops.PrepareWorkspace(ctx, developerPrepareRequest(origin, "run-a", "op-prepare")); err != nil {
		t.Fatalf("prepare run-a: %v", err)
	}
	now = now.Add(slotReservationTTL + time.Minute)
	if err := slot.reserve("run-b"); err != nil {
		t.Fatalf("reserve run-b after expiry: %v", err)
	}
	bundle := workspaceproto.TaskBundleRequest{
		OperationID: "op-bundle-rejected", TenantID: 1, TaskID: "task-run-a", RunID: "run-a",
		Files: map[string]string{"task-context.json": "{}", "result-schema.json": "{}", "prompt.md": "prompt"},
	}
	if _, err := ops.PublishTaskBundle(ctx, bundle); !errors.Is(err, ErrTooManyOperations) {
		t.Fatalf("bundle err = %v, want ErrTooManyOperations", err)
	}
	if _, statErr := os.Stat(filepath.Join(ops.opsRoot, "op-bundle-rejected.json")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("rejected bundle wrote operation record: %v", statErr)
	}
	if ops.InFlight() != 0 {
		t.Fatalf("rejected bundle changed in-flight count: %d", ops.InFlight())
	}
	if !slot.releaseReservation("run-b") {
		t.Fatal("rejected bundle changed the foreign reservation")
	}
}

func TestWorkspaceOpsCleanupDoesNotRequireReservation(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	slot := testExecutionSlot(&now)
	if err := slot.reserve("run-holder"); err != nil {
		t.Fatal(err)
	}
	ops, _ := newWorkspaceOpsWithSlotForTest(t, slot)
	ctx := context.Background()
	if _, err := ops.CleanupWorkspace(ctx, workspaceproto.CleanupRequest{OperationID: "op-clean-other", TenantID: 1, TaskID: "task-other", RunID: "run-other"}); err != nil {
		t.Fatalf("cleanup must not be blocked by another run reservation: %v", err)
	}
	if slot.releaseReservation("run-holder") != true {
		t.Fatal("cleanup changed the foreign reservation")
	}

	if err := slot.promote("run-active"); err != nil {
		t.Fatal(err)
	}
	if _, err := ops.PrepareWorkspace(ctx, developerPrepareRequest("", "run-prepare-while-active", "op-prepare-active")); !errors.Is(err, ErrTooManyOperations) {
		t.Fatalf("prepare while active err = %v, want ErrTooManyOperations", err)
	}
}
