package agentrunner_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"sdlc-coordinator/internal/adapters/agentrunner"
	"sdlc-coordinator/internal/runner"
)

func TestClientCheckCapacityParsesBusyState(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/internal/capacity" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer deployment" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"busy": true, "state": "reserved", "expires_at": "2027-01-01T12:05:00Z",
		})
	}))
	defer server.Close()

	client := agentrunner.NewAuthenticatedClient(server.URL, "deployment", server.Client())
	busy, err := client.CheckCapacity(context.Background())
	if err != nil || !busy {
		t.Fatalf("check capacity busy = %v, err=%v", busy, err)
	}

	idleServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"busy": false, "state": "idle"})
	}))
	defer idleServer.Close()
	idleClient := agentrunner.NewAuthenticatedClient(idleServer.URL, "deployment", idleServer.Client())
	busy, err = idleClient.CheckCapacity(context.Background())
	if err != nil || busy {
		t.Fatalf("check capacity idle = %v, err=%v", busy, err)
	}
}

func TestClientCheckCapacityErrors(t *testing.T) {
	t.Run("non 2xx is typed HTTP error", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("capacity probe failed"))
		}))
		defer server.Close()
		client := agentrunner.NewAuthenticatedClient(server.URL, "deployment", server.Client())
		_, err := client.CheckCapacity(context.Background())
		var httpErr *runner.HTTPError
		if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusInternalServerError {
			t.Fatalf("err = %v, want HTTPError 500", err)
		}
	})

	t.Run("malformed JSON is rejected", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("not-json"))
		}))
		defer server.Close()
		client := agentrunner.NewAuthenticatedClient(server.URL, "deployment", server.Client())
		if _, err := client.CheckCapacity(context.Background()); err == nil {
			t.Fatal("malformed capacity response must fail")
		}
	})

	t.Run("missing busy field is rejected", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"state":"idle"}`))
		}))
		defer server.Close()
		client := agentrunner.NewAuthenticatedClient(server.URL, "deployment", server.Client())
		if _, err := client.CheckCapacity(context.Background()); err == nil {
			t.Fatal("capacity response without busy field must fail")
		}
	})
}

func TestClientReleaseCapacityPostsRunID(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != http.MethodPost || r.URL.Path != "/internal/capacity/release" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer deployment" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("unexpected headers: %v", r.Header)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var payload map[string]string
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode release payload: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if len(payload) != 1 || payload["run_id"] != "run-release" {
			t.Errorf("release payload = %#v", payload)
		}
		_ = json.NewEncoder(w).Encode(map[string]bool{"released": true})
	}))
	defer server.Close()

	client := agentrunner.NewAuthenticatedClient(server.URL, "deployment", server.Client())
	released, err := client.ReleaseCapacity(context.Background(), "run-release")
	if err != nil || !released {
		t.Fatalf("release capacity released=%v err=%v", released, err)
	}
	if calls != 1 {
		t.Fatalf("release calls = %d, want 1", calls)
	}

	notReleasedServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]bool{"released": false})
	}))
	defer notReleasedServer.Close()
	notReleasedClient := agentrunner.NewAuthenticatedClient(notReleasedServer.URL, "deployment", notReleasedServer.Client())
	released, err = notReleasedClient.ReleaseCapacity(context.Background(), "run-release")
	if err != nil || released {
		t.Fatalf("release false response released=%v err=%v", released, err)
	}

	missingFieldServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	defer missingFieldServer.Close()
	missingClient := agentrunner.NewAuthenticatedClient(missingFieldServer.URL, "deployment", missingFieldServer.Client())
	if _, err := missingClient.ReleaseCapacity(context.Background(), "run-release"); err == nil {
		t.Fatal("release response without released field must fail")
	}

	errorServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"code":"channel_closed"}}`))
	}))
	defer errorServer.Close()
	errorClient := agentrunner.NewAuthenticatedClient(errorServer.URL, "deployment", errorServer.Client())
	if _, err := errorClient.ReleaseCapacity(context.Background(), "run-release"); err == nil {
		t.Fatal("release failure must surface an error")
	}
}

func TestClientCapacityProbeRespectsShortTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer server.Close()

	client := agentrunner.NewAuthenticatedClient(server.URL, "deployment", &http.Client{Timeout: 50 * time.Millisecond})
	started := time.Now()
	if _, err := client.CheckCapacity(context.Background()); err == nil {
		t.Fatal("slow capacity probe must time out")
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("capacity probe did not use the short timeout: %v", elapsed)
	}
}
