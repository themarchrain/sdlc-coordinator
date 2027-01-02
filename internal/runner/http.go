package runner

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strconv"
)

func NewHTTPHandler(service *Service, options ...HTTPOption) http.Handler {
	opts := newHTTPOptions(options)
	if service != nil {
		if opts.workspaceOps != nil && opts.workspaceOps.slot != service.slot {
			panic("runner HTTP handler requires service and workspace operations to share the same execution slot")
		}
		opts.executionSlot = service.slot
	} else if opts.workspaceOps != nil {
		opts.executionSlot = opts.workspaceOps.slot
	}
	mux := http.NewServeMux()
	registerWorkspaceRoutes(mux, opts)
	registerCapacityRoutes(mux, opts)
	mux.HandleFunc("POST /internal/executions/{execution_id}/cancel", opts.authorizeInternal(func(w http.ResponseWriter, r *http.Request) {
		var request CancellationRequest
		if !decodeWorkspaceRequest(w, r, &request, workspaceBodyLimit) {
			return
		}
		ack, err := service.CancelDurable(r.PathValue("execution_id"), request)
		if err != nil {
			if errors.Is(err, ErrConflict) {
				writeServiceError(w, err)
			} else {
				writeError(w, http.StatusServiceUnavailable, "cancel_not_persisted", err)
			}
			return
		}
		writeJSON(w, http.StatusAccepted, ack)
	}))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	})
	mux.HandleFunc("GET /api/v1/providers", opts.authorizeInternal(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"items": service.ProviderNames()})
	}))
	mux.HandleFunc("POST /api/v1/executions", opts.authorizeInternal(func(w http.ResponseWriter, r *http.Request) {
		var request CreateExecutionRequest
		decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&request); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", err)
			return
		}
		execution, err := service.Create(r.Context(), request)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, execution)
	}))
	mux.HandleFunc("GET /api/v1/executions/{execution_id}", opts.authorizeInternal(func(w http.ResponseWriter, r *http.Request) {
		execution, err := service.Get(r.PathValue("execution_id"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, execution)
	}))
	mux.HandleFunc("GET /api/v1/executions/{execution_id}/events", opts.authorizeInternal(func(w http.ResponseWriter, r *http.Request) {
		after, err := strconv.ParseInt(r.URL.Query().Get("after_seq"), 10, 64)
		if r.URL.Query().Get("after_seq") == "" {
			after = 0
			err = nil
		}
		if err != nil || after < 0 {
			writeError(w, http.StatusUnprocessableEntity, "invalid_after_seq", errors.New("after_seq must be a non-negative integer"))
			return
		}
		events, err := service.Events(r.PathValue("execution_id"), after)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": events})
	}))
	mux.HandleFunc("GET /api/v1/executions/{execution_id}/result", opts.authorizeInternal(func(w http.ResponseWriter, r *http.Request) {
		result, err := service.Result(r.PathValue("execution_id"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	}))
	mux.HandleFunc("POST /api/v1/executions/{execution_id}/cancel", opts.authorizeInternal(func(w http.ResponseWriter, r *http.Request) {
		execution, err := service.Cancel(r.PathValue("execution_id"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, execution)
	}))
	mux.HandleFunc("DELETE /api/v1/executions/{execution_id}", opts.authorizeInternal(func(w http.ResponseWriter, r *http.Request) {
		if err := service.Delete(r.PathValue("execution_id")); err != nil {
			writeServiceError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	return mux
}

func (s *Service) ProviderNames() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	items := make([]string, 0, len(s.providers))
	for name := range s.providers {
		items = append(items, name)
	}
	sort.Strings(items)
	return items
}

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err)
	case errors.Is(err, ErrConflict):
		writeError(w, http.StatusConflict, "request_conflict", err)
	case errors.Is(err, ErrExecutionCancelled):
		writeError(w, http.StatusConflict, "execution_cancelled", err)
	case errors.Is(err, ErrNotPurgeable):
		writeError(w, http.StatusConflict, "not_purgeable", err)
	case errors.Is(err, ErrNotReady):
		writeError(w, http.StatusConflict, "result_not_ready", err)
	case errors.Is(err, ErrTooManyOperations):
		writeError(w, http.StatusServiceUnavailable, "capacity_exhausted", err)
	default:
		writeError(w, http.StatusUnprocessableEntity, "invalid_request", err)
	}
}

func writeError(w http.ResponseWriter, status int, code string, err error) {
	writeJSON(w, status, map[string]any{"error": map[string]any{"code": code, "message": err.Error()}})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
