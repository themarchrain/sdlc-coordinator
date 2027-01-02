package runner

import (
	"errors"
	"testing"
	"time"
)

func testExecutionSlot(now *time.Time) *ExecutionSlot {
	slot := NewExecutionSlot()
	slot.now = func() time.Time { return *now }
	return slot
}

func TestExecutionSlotLifecycle(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	slot := testExecutionSlot(&now)

	if snap := slot.snapshot(); snap.Busy || snap.State != slotStateIdle || !snap.ExpiresAt.IsZero() {
		t.Fatalf("initial snapshot = %+v", snap)
	}
	if err := slot.reserve("run-a"); err != nil {
		t.Fatalf("reserve run-a: %v", err)
	}
	snap := slot.snapshot()
	if !snap.Busy || snap.State != slotStateReserved || !snap.ExpiresAt.Equal(now.Add(slotReservationTTL)) {
		t.Fatalf("reserved snapshot = %+v", snap)
	}
	if err := slot.reserve("run-b"); !errors.Is(err, ErrTooManyOperations) {
		t.Fatalf("reserve other run err = %v, want ErrTooManyOperations", err)
	}
	if err := slot.promote("run-b"); !errors.Is(err, ErrTooManyOperations) {
		t.Fatalf("promote other run err = %v, want ErrTooManyOperations", err)
	}

	now = now.Add(2 * time.Minute)
	if err := slot.reserve("run-a"); err != nil {
		t.Fatalf("renew reservation: %v", err)
	}
	if snap := slot.snapshot(); !snap.ExpiresAt.Equal(now.Add(slotReservationTTL)) {
		t.Fatalf("renewed snapshot = %+v", snap)
	}

	if err := slot.promote("run-a"); err != nil {
		t.Fatalf("promote run-a: %v", err)
	}
	snap = slot.snapshot()
	if !snap.Busy || snap.State != slotStateActive || !snap.ExpiresAt.IsZero() {
		t.Fatalf("active snapshot = %+v", snap)
	}
	if slot.releaseReservation("run-a") {
		t.Fatal("release reservation must not release an active slot")
	}
	if snap := slot.snapshot(); snap.State != slotStateActive {
		t.Fatalf("active slot changed after release reservation: %+v", snap)
	}
	if err := slot.reserve("run-b"); !errors.Is(err, ErrTooManyOperations) {
		t.Fatalf("reserve while active err = %v, want ErrTooManyOperations", err)
	}
	if !slot.releaseActive("run-a") {
		t.Fatal("release active slot failed")
	}
	if slot.releaseActive("run-a") {
		t.Fatal("second release active must be idempotent false")
	}
	if snap := slot.snapshot(); snap.Busy || snap.State != slotStateIdle {
		t.Fatalf("released snapshot = %+v", snap)
	}
	if err := slot.reserve("run-b"); err != nil {
		t.Fatalf("reserve after release: %v", err)
	}
}

func TestExecutionSlotReservationExpiry(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	slot := testExecutionSlot(&now)
	if err := slot.reserve("run-a"); err != nil {
		t.Fatal(err)
	}

	now = now.Add(slotReservationTTL - time.Nanosecond)
	if snap := slot.snapshot(); !snap.Busy || snap.State != slotStateReserved {
		t.Fatalf("snapshot before expiry = %+v", snap)
	}
	now = now.Add(time.Nanosecond)
	if snap := slot.snapshot(); snap.Busy || snap.State != slotStateIdle || !snap.ExpiresAt.IsZero() {
		t.Fatalf("snapshot at expiry = %+v", snap)
	}
	if slot.releaseReservation("run-a") {
		t.Fatal("expired reservation is already idle and must not report released")
	}
	if err := slot.reserve("run-b"); err != nil {
		t.Fatalf("reserve after expiry: %v", err)
	}

	now = now.Add(slotReservationTTL)
	if err := slot.promote("run-c"); err != nil {
		t.Fatalf("promote after reserved expiry: %v", err)
	}
	if snap := slot.snapshot(); snap.State != slotStateActive {
		t.Fatalf("active after expiry takeover = %+v", snap)
	}
}

func TestExecutionSlotReleaseReservationMatchesRunID(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	slot := testExecutionSlot(&now)
	if err := slot.reserve("run-a"); err != nil {
		t.Fatal(err)
	}
	if slot.releaseReservation("run-b") {
		t.Fatal("release reservation with another run id must not release")
	}
	if snap := slot.snapshot(); snap.State != slotStateReserved {
		t.Fatalf("reservation changed after mismatched release: %+v", snap)
	}
	if !slot.releaseReservation("run-a") {
		t.Fatal("matching release reservation failed")
	}
	if snap := slot.snapshot(); snap.Busy || snap.State != slotStateIdle {
		t.Fatalf("snapshot after release = %+v", snap)
	}
	if slot.releaseReservation("run-a") {
		t.Fatal("releasing an idle slot must report false")
	}
}
