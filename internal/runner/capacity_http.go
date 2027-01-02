package runner

import (
	"errors"
	"net/http"
	"strings"
	"time"
)

type capacityReleaseRequest struct {
	RunID string `json:"run_id"`
}

type capacityResponse struct {
	Busy      bool   `json:"busy"`
	State     string `json:"state"`
	ExpiresAt string `json:"expires_at,omitempty"`
}

func registerCapacityRoutes(mux *http.ServeMux, options *httpOptions) {
	mux.HandleFunc("GET /internal/capacity", options.authorizeInternal(func(w http.ResponseWriter, _ *http.Request) {
		if options.executionSlot == nil {
			writeError(w, http.StatusServiceUnavailable, "channel_closed", errors.New("runner execution slot is not configured"))
			return
		}
		snap := options.executionSlot.snapshot()
		response := capacityResponse{Busy: snap.Busy, State: string(snap.State)}
		if snap.State == slotStateReserved && !snap.ExpiresAt.IsZero() {
			response.ExpiresAt = snap.ExpiresAt.UTC().Format(time.RFC3339)
		}
		writeJSON(w, http.StatusOK, response)
	}))
	mux.HandleFunc("POST /internal/capacity/release", options.authorizeInternal(func(w http.ResponseWriter, r *http.Request) {
		var request capacityReleaseRequest
		if !decodeWorkspaceRequest(w, r, &request, workspaceBodyLimit) {
			return
		}
		runID := strings.TrimSpace(request.RunID)
		if runID == "" {
			writeError(w, http.StatusBadRequest, "invalid_request", errors.New("run_id is required"))
			return
		}
		if options.executionSlot == nil {
			writeError(w, http.StatusServiceUnavailable, "channel_closed", errors.New("runner execution slot is not configured"))
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"released": options.executionSlot.releaseReservation(runID)})
	}))
}
