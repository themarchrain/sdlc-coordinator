package gitea

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"sdlc-coordinator/internal/adapters/codehost"
)

func TestClientMergePullRequestConflictBodyMapsToConflictSentinel(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{name: "merge conflict", body: `{"Style":"merge","StdOut":"a.go\n","StdErr":"","Err":null}`},
		{name: "rebase conflict", body: `{"Style":"rebase","CommitSHA":"abc123","StdOut":"","StdErr":"CONFLICT","Err":null}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(server.Close)

			client := NewClient(server.URL, "test-token", WithHTTPClient(server.Client()))
			_, err := client.MergePullRequest(context.Background(), "group/project", 12, codehost.MergePullRequestRequest{
				ExpectedHeadSHA: "abc123",
			})
			if !errors.Is(err, codehost.ErrMergeConflict) {
				t.Fatalf("gitea conflict body must map to conflict sentinel, got %v", err)
			}
			if errors.Is(err, codehost.ErrMergeHeadMismatch) || errors.Is(err, codehost.ErrMergeRejected) {
				t.Fatalf("conflict must not carry a different merge sentinel: %v", err)
			}
		})
	}
}

func TestClientMergePullRequestHeadOutOfDateStaysHeadMismatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"message":"head out of date","url":"https://gitea.example/api/swagger"}`))
	}))
	t.Cleanup(server.Close)

	client := NewClient(server.URL, "test-token", WithHTTPClient(server.Client()))
	_, err := client.MergePullRequest(context.Background(), "group/project", 12, codehost.MergePullRequestRequest{
		ExpectedHeadSHA: "abc123",
	})
	if !errors.Is(err, codehost.ErrMergeHeadMismatch) {
		t.Fatalf("head out of date must stay head mismatch, got %v", err)
	}
	if errors.Is(err, codehost.ErrMergeConflict) {
		t.Fatalf("head out of date must not map to conflict, got %v", err)
	}
}

func TestClientMergePullRequestNonConflictStructuredErrorsStayRejected(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{name: "unrelated histories", body: `{"Style":"merge","StdOut":"","StdErr":"refusing to merge unrelated histories","Err":null}`},
		{name: "empty outputs", body: `{"Style":"merge","StdOut":"","StdErr":"","Err":null}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(server.Close)

			client := NewClient(server.URL, "test-token", WithHTTPClient(server.Client()))
			_, err := client.MergePullRequest(context.Background(), "group/project", 12, codehost.MergePullRequestRequest{
				ExpectedHeadSHA: "abc123",
			})
			if !errors.Is(err, codehost.ErrMergeRejected) {
				t.Fatalf("structured non-conflict 409 must map to rejected, got %v", err)
			}
			if errors.Is(err, codehost.ErrMergeConflict) || errors.Is(err, codehost.ErrMergeHeadMismatch) {
				t.Fatalf("structured non-conflict 409 must not map to conflict or head mismatch: %v", err)
			}
		})
	}
}

func TestClientMergePullRequestLargeStructuredConflictBodyMapsToConflict(t *testing.T) {
	payload, err := json.Marshal(map[string]any{
		"Style": "merge", "StdOut": strings.Repeat("conflicting path\n", 400), "StdErr": "", "Err": nil,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(payload) <= 4096 {
		t.Fatalf("test payload must exceed the legacy error body limit, got %d bytes", len(payload))
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write(payload)
	}))
	t.Cleanup(server.Close)

	client := NewClient(server.URL, "test-token", WithHTTPClient(server.Client()))
	_, err = client.MergePullRequest(context.Background(), "group/project", 12, codehost.MergePullRequestRequest{
		ExpectedHeadSHA: "abc123",
	})
	if !errors.Is(err, codehost.ErrMergeConflict) {
		t.Fatalf("large structured conflict body must map to conflict sentinel, got %v", err)
	}
}

func TestClientMergePullRequestTruncatedStructuredErrorBodyMapsToRejected(t *testing.T) {
	payload, err := json.Marshal(map[string]any{
		"Style": "merge", "StdOut": strings.Repeat("x", 70*1024), "StdErr": "", "Err": nil,
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write(payload)
	}))
	t.Cleanup(server.Close)

	client := NewClient(server.URL, "test-token", WithHTTPClient(server.Client()))
	_, err = client.MergePullRequest(context.Background(), "group/project", 12, codehost.MergePullRequestRequest{
		ExpectedHeadSHA: "abc123",
	})
	if !errors.Is(err, codehost.ErrMergeRejected) {
		t.Fatalf("truncated merge error body must map to rejected, got %v", err)
	}
	if errors.Is(err, codehost.ErrMergeConflict) || errors.Is(err, codehost.ErrMergeHeadMismatch) {
		t.Fatalf("truncated merge error body must not map to conflict or head mismatch: %v", err)
	}
	if !strings.Contains(err.Error(), "truncated") {
		t.Fatalf("truncated merge error message must record the reason: %v", err)
	}
}
