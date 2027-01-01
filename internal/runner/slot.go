package runner

import (
	"sync"
	"time"
)

const slotReservationTTL = 5 * time.Minute

type slotState string

const (
	slotStateIdle     slotState = "idle"
	slotStateReserved slotState = "reserved"
	slotStateActive   slotState = "active"
)

type executionSlotSnapshot struct {
	Busy      bool
	State     slotState
	ExpiresAt time.Time
}

type ExecutionSlot struct {
	mu        sync.Mutex
	state     slotState
	runID     string
	expiresAt time.Time
	now       func() time.Time
}

func NewExecutionSlot() *ExecutionSlot {
	return &ExecutionSlot{state: slotStateIdle, now: time.Now}
}

func (s *ExecutionSlot) expireLocked(now time.Time) {
	if s.state == slotStateReserved && !now.Before(s.expiresAt) {
		s.state = slotStateIdle
		s.runID = ""
		s.expiresAt = time.Time{}
	}
}

func (s *ExecutionSlot) snapshot() executionSlotSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(s.now())
	result := executionSlotSnapshot{Busy: s.state != slotStateIdle, State: s.state}
	if s.state == slotStateReserved {
		result.ExpiresAt = s.expiresAt
	}
	return result
}

func (s *ExecutionSlot) reserve(runID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.expireLocked(now)
	switch s.state {
	case slotStateIdle:
	case slotStateReserved:
		if s.runID != runID {
			return ErrTooManyOperations
		}
	default:
		return ErrTooManyOperations
	}
	s.state = slotStateReserved
	s.runID = runID
	s.expiresAt = now.Add(slotReservationTTL)
	return nil
}

func (s *ExecutionSlot) renewReservation(runID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.expireLocked(now)
	if s.state != slotStateReserved || s.runID != runID {
		return false
	}
	s.expiresAt = now.Add(slotReservationTTL)
	return true
}

func (s *ExecutionSlot) promote(runID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(s.now())
	switch s.state {
	case slotStateIdle:
	case slotStateReserved:
		if s.runID != runID {
			return ErrTooManyOperations
		}
	case slotStateActive:
		if s.runID != runID {
			return ErrTooManyOperations
		}
		return nil
	}
	s.state = slotStateActive
	s.runID = runID
	s.expiresAt = time.Time{}
	return nil
}

func (s *ExecutionSlot) releaseReservation(runID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(s.now())
	if s.state != slotStateReserved || s.runID != runID {
		return false
	}
	s.state = slotStateIdle
	s.runID = ""
	s.expiresAt = time.Time{}
	return true
}

func (s *ExecutionSlot) releaseActive(runID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != slotStateActive || s.runID != runID {
		return false
	}
	s.state = slotStateIdle
	s.runID = ""
	s.expiresAt = time.Time{}
	return true
}
