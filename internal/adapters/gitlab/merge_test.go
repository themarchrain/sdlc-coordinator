package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"sdlc-coordinator/internal/adapters/codehost"
)

var _ codehost.MergeRequestMerger = (*Client)(nil)

func TestGetMergeRequestReportsMergedStateAndCommitSHA(t *testing.T) {
	cases := []struct {
		name          string
		body          string
		wantState     codehost.MergeRequestState
		wantMerged    bool
		wantCommitSHA string
	}{
		{
			name:          "merged state without merged flag uses merge commit sha",
			body:          `{"iid":21,"state":"merged","merge_commit_sha":"1111111111111111111111111111111111111111","squash_commit_sha":"2222222222222222222222222222222222222222"}`,
			wantState:     codehost.MergeRequestStateMerged,
			wantMerged:    true,
			wantCommitSHA: "1111111111111111111111111111111111111111",
		},
		{
			name:          "merged state falls back to squash commit sha",
			body:          `{"iid":21,"state":"merged","merge_commit_sha":"","squash_commit_sha":"2222222222222222222222222222222222222222"}`,
			wantState:     codehost.MergeRequestStateMerged,
			wantMerged:    true,
			wantCommitSHA: "2222222222222222222222222222222222222222",
		},
		{
			name:       "opened state is not merged",
			body:       `{"iid":21,"state":"opened"}`,
			wantState:  codehost.MergeRequestStateOpen,
			wantMerged: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(server.Close)
			client := NewClient(server.URL, "test-token", WithHTTPClient(server.Client()))
			mergeRequest, err := client.GetMergeRequest(context.Background(), "group/framework", 21)
			if err != nil {
				t.Fatalf("get merge request: %v", err)
			}
			if mergeRequest.State != tc.wantState {
				t.Fatalf("state = %q, want %q", mergeRequest.State, tc.wantState)
			}
			if mergeRequest.Merged != tc.wantMerged {
				t.Fatalf("merged = %v, want %v", mergeRequest.Merged, tc.wantMerged)
			}
			if mergeRequest.MergeCommitSHA != tc.wantCommitSHA {
				t.Fatalf("merge commit sha = %q, want %q", mergeRequest.MergeCommitSHA, tc.wantCommitSHA)
			}
		})
	}
}

func TestGetMergeRequestClassifiesErrors(t *testing.T) {
	cases := []struct {
		name          string
		status        int
		wantHead      bool
		wantRejected  bool
		wantTransient bool
		wantAmbiguous bool
	}{
		{name: "conflict maps to head mismatch", status: http.StatusConflict, wantHead: true},
		{name: "not found maps to rejected", status: http.StatusNotFound, wantRejected: true},
		{name: "unauthorized maps to rejected", status: http.StatusUnauthorized, wantRejected: true},
		{name: "too many requests stays transient", status: http.StatusTooManyRequests, wantTransient: true},
		{name: "request timeout stays transient", status: http.StatusRequestTimeout, wantTransient: true},
		{name: "server error stays ambiguous", status: http.StatusInternalServerError, wantAmbiguous: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"message":"request failed"}`))
			}))
			t.Cleanup(server.Close)
			client := NewClient(server.URL, "test-token", WithHTTPClient(server.Client()))
			_, err := client.GetMergeRequest(context.Background(), "group/framework", 21)
			if err == nil {
				t.Fatal("expected request error")
			}
			if got := errors.Is(err, codehost.ErrMergeHeadMismatch); got != tc.wantHead {
				t.Fatalf("head mismatch = %v, want %v: %v", got, tc.wantHead, err)
			}
			if got := errors.Is(err, codehost.ErrMergeRejected); got != tc.wantRejected {
				t.Fatalf("rejected = %v, want %v: %v", got, tc.wantRejected, err)
			}
			if got := codehost.IsTransientRejection(err); got != tc.wantTransient {
				t.Fatalf("transient = %v, want %v: %v", got, tc.wantTransient, err)
			}
			if got := codehost.IsAmbiguousError(err); got != tc.wantAmbiguous {
				t.Fatalf("ambiguous = %v, want %v: %v", got, tc.wantAmbiguous, err)
			}
		})
	}
}

func TestMergePullRequestSendsHeadAssertionAndDecodesMergedResult(t *testing.T) {
	var seenMethod string
	var seenPath string
	var seenToken string
	var seenPayload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenMethod = r.Method
		seenPath = r.URL.EscapedPath()
		seenToken = r.Header.Get("PRIVATE-TOKEN")
		if err := json.NewDecoder(r.Body).Decode(&seenPayload); err != nil {
			t.Errorf("decode request body: %v", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"iid":7,"state":"merged","merge_commit_sha":"abc123","squash_commit_sha":"def456"}`))
	}))
	t.Cleanup(server.Close)

	client := NewClient(server.URL, "test-token", WithHTTPClient(server.Client()))
	result, err := client.MergePullRequest(context.Background(), "group/framework", 7, codehost.MergePullRequestRequest{
		ExpectedHeadSHA: "abc123",
	})
	if err != nil {
		t.Fatalf("merge pull request: %v", err)
	}
	if seenMethod != http.MethodPut {
		t.Fatalf("method = %s, want PUT", seenMethod)
	}
	if seenPath != "/api/v4/projects/group%2Fframework/merge_requests/7/merge" {
		t.Fatalf("path = %s", seenPath)
	}
	if seenToken != "test-token" {
		t.Fatalf("PRIVATE-TOKEN = %q", seenToken)
	}
	if seenPayload["sha"] != "abc123" {
		t.Fatalf("sha = %#v, want abc123", seenPayload["sha"])
	}
	if value, ok := seenPayload["should_remove_source_branch"]; !ok || value != false {
		t.Fatalf("should_remove_source_branch = %#v, present %v", value, ok)
	}
	if _, ok := seenPayload["merge_when_pipeline_succeeds"]; ok {
		t.Fatalf("unexpected merge_when_pipeline_succeeds in payload: %#v", seenPayload)
	}
	if _, ok := seenPayload["squash"]; ok {
		t.Fatalf("unexpected squash in default payload: %#v", seenPayload)
	}
	if !result.Merged || result.MergedCommitSHA != "abc123" {
		t.Fatalf("unexpected merge result: %#v", result)
	}
}

func TestMergePullRequestSupportsOnlyMergeAndSquashMethods(t *testing.T) {
	cases := []struct {
		name       string
		method     string
		wantSquash bool
	}{
		{name: "empty method", method: ""},
		{name: "merge method", method: "merge"},
		{name: "squash method", method: "squash", wantSquash: true},
		{name: "squash method ignores case and whitespace", method: " SQUASH ", wantSquash: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var payload map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Errorf("decode request body: %v", err)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"state":"merged","merge_commit_sha":"abc123"}`))
			}))
			t.Cleanup(server.Close)
			client := NewClient(server.URL, "test-token", WithHTTPClient(server.Client()))
			if _, err := client.MergePullRequest(context.Background(), "group/framework", 7, codehost.MergePullRequestRequest{
				ExpectedHeadSHA: "abc123",
				MergeMethod:     tc.method,
			}); err != nil {
				t.Fatalf("merge pull request: %v", err)
			}
			value, ok := payload["squash"]
			if ok != tc.wantSquash {
				t.Fatalf("squash present = %v, want %v: %#v", ok, tc.wantSquash, payload)
			}
			if tc.wantSquash && value != true {
				t.Fatalf("squash = %#v, want true", value)
			}
		})
	}

	t.Run("unsupported method", func(t *testing.T) {
		var requests atomic.Int64
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"state":"merged","merge_commit_sha":"abc123"}`))
		}))
		t.Cleanup(server.Close)
		client := NewClient(server.URL, "test-token", WithHTTPClient(server.Client()))
		_, err := client.MergePullRequest(context.Background(), "group/framework", 7, codehost.MergePullRequestRequest{
			ExpectedHeadSHA: "abc123",
			MergeMethod:     "rebase",
		})
		if err == nil {
			t.Fatal("expected unsupported merge method error")
		}
		if got := requests.Load(); got != 0 {
			t.Fatalf("requests = %d, want 0", got)
		}
	})
}

func TestMergePullRequestRejectsBlankExpectedHeadSHA(t *testing.T) {
	cases := []struct {
		name string
		sha  string
	}{
		{name: "empty", sha: ""},
		{name: "whitespace", sha: "   "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"state":"merged","merge_commit_sha":"abc123"}`))
			}))
			t.Cleanup(server.Close)
			client := NewClient(server.URL, "test-token", WithHTTPClient(server.Client()))
			_, err := client.MergePullRequest(context.Background(), "group/framework", 7, codehost.MergePullRequestRequest{
				ExpectedHeadSHA: tc.sha,
			})
			if err == nil {
				t.Fatal("expected blank expected head sha error")
			}
			if got := requests.Load(); got != 0 {
				t.Fatalf("requests = %d, want 0", got)
			}
		})
	}
}

func TestMergePullRequestBuildsCommitMessagePayload(t *testing.T) {
	cases := []struct {
		name     string
		method   string
		title    string
		message  string
		wantKey  string
		wantText string
	}{
		{name: "no commit message fields", method: "merge"},
		{name: "title only", method: "merge", title: "Merge title", wantKey: "merge_commit_message", wantText: "Merge title"},
		{name: "message only", method: "merge", message: "Merge body", wantKey: "merge_commit_message", wantText: "Merge body"},
		{name: "title and message", method: "merge", title: "Merge title", message: "Merge body", wantKey: "merge_commit_message", wantText: "Merge title\n\nMerge body"},
		{name: "squash title and message", method: "squash", title: "Merge title", message: "Merge body", wantKey: "squash_commit_message", wantText: "Merge title\n\nMerge body"},
		{name: "squash title only", method: "squash", title: "Merge title", wantKey: "squash_commit_message", wantText: "Merge title"},
		{name: "squash message only", method: "squash", message: "Merge body", wantKey: "squash_commit_message", wantText: "Merge body"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var payload map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Errorf("decode request body: %v", err)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"state":"merged","merge_commit_sha":"abc123"}`))
			}))
			t.Cleanup(server.Close)
			client := NewClient(server.URL, "test-token", WithHTTPClient(server.Client()))
			if _, err := client.MergePullRequest(context.Background(), "group/framework", 7, codehost.MergePullRequestRequest{
				ExpectedHeadSHA: "abc123",
				MergeMethod:     tc.method,
				CommitTitle:     tc.title,
				CommitMessage:   tc.message,
			}); err != nil {
				t.Fatalf("merge pull request: %v", err)
			}
			if tc.wantKey == "" {
				if _, ok := payload["merge_commit_message"]; ok {
					t.Fatalf("unexpected merge_commit_message in payload: %#v", payload)
				}
				if _, ok := payload["squash_commit_message"]; ok {
					t.Fatalf("unexpected squash_commit_message in payload: %#v", payload)
				}
				return
			}
			if payload[tc.wantKey] != tc.wantText {
				t.Fatalf("%s = %#v, want %q", tc.wantKey, payload[tc.wantKey], tc.wantText)
			}
			otherKey := "merge_commit_message"
			if tc.wantKey == "merge_commit_message" {
				otherKey = "squash_commit_message"
			}
			if _, ok := payload[otherKey]; ok {
				t.Fatalf("unexpected %s in payload: %#v", otherKey, payload)
			}
		})
	}
}

func TestMergePullRequestResultUsesMergedStateAndCommitSHAFallback(t *testing.T) {
	cases := []struct {
		name       string
		body       string
		wantMerged bool
		wantSHA    string
	}{
		{
			name:       "merge commit sha preferred",
			body:       `{"state":"merged","merge_commit_sha":"aaa","squash_commit_sha":"bbb"}`,
			wantMerged: true,
			wantSHA:    "aaa",
		},
		{
			name:       "squash commit sha fallback",
			body:       `{"state":"merged","merge_commit_sha":"","squash_commit_sha":"bbb"}`,
			wantMerged: true,
			wantSHA:    "bbb",
		},
		{
			name:       "non merged response",
			body:       `{"state":"opened"}`,
			wantMerged: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(server.Close)
			client := NewClient(server.URL, "test-token", WithHTTPClient(server.Client()))
			result, err := client.MergePullRequest(context.Background(), "group/framework", 7, codehost.MergePullRequestRequest{
				ExpectedHeadSHA: "abc123",
			})
			if err != nil {
				t.Fatalf("merge pull request: %v", err)
			}
			if result.Merged != tc.wantMerged || result.MergedCommitSHA != tc.wantSHA {
				t.Fatalf("result = %#v, want merged=%v sha=%q", result, tc.wantMerged, tc.wantSHA)
			}
		})
	}
}

func TestMergePullRequestClassifiesErrors(t *testing.T) {
	cases := []struct {
		name          string
		status        int
		wantHead      bool
		wantRejected  bool
		wantTransient bool
		wantAmbiguous bool
	}{
		{name: "conflict maps to head mismatch", status: http.StatusConflict, wantHead: true},
		{name: "not found maps to rejected", status: http.StatusNotFound, wantRejected: true},
		{name: "too many requests stays transient", status: http.StatusTooManyRequests, wantTransient: true},
		{name: "request timeout stays transient", status: http.StatusRequestTimeout, wantTransient: true},
		{name: "server error stays ambiguous", status: http.StatusInternalServerError, wantAmbiguous: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"message":"merge failed"}`))
			}))
			t.Cleanup(server.Close)
			client := NewClient(server.URL, "test-token", WithHTTPClient(server.Client()))
			_, err := client.MergePullRequest(context.Background(), "group/framework", 7, codehost.MergePullRequestRequest{
				ExpectedHeadSHA: "abc123",
			})
			if err == nil {
				t.Fatal("expected merge error")
			}
			if got := errors.Is(err, codehost.ErrMergeHeadMismatch); got != tc.wantHead {
				t.Fatalf("head mismatch = %v, want %v: %v", got, tc.wantHead, err)
			}
			if got := errors.Is(err, codehost.ErrMergeRejected); got != tc.wantRejected {
				t.Fatalf("rejected = %v, want %v: %v", got, tc.wantRejected, err)
			}
			if got := codehost.IsTransientRejection(err); got != tc.wantTransient {
				t.Fatalf("transient = %v, want %v: %v", got, tc.wantTransient, err)
			}
			if got := codehost.IsAmbiguousError(err); got != tc.wantAmbiguous {
				t.Fatalf("ambiguous = %v, want %v: %v", got, tc.wantAmbiguous, err)
			}
		})
	}
}

func TestMergePullRequestConflictClassification(t *testing.T) {
	statuses := []int{http.StatusMethodNotAllowed, http.StatusNotAcceptable, http.StatusUnprocessableEntity}
	cases := []struct {
		name           string
		readbackStatus int
		readbackBody   string
		readbackFail   string
		wantConflict   bool
	}{
		{
			name:           "opened with has conflicts",
			readbackStatus: http.StatusOK,
			readbackBody:   `{"state":"opened","has_conflicts":true}`,
			wantConflict:   true,
		},
		{
			name:           "opened with detailed merge status conflict",
			readbackStatus: http.StatusOK,
			readbackBody:   `{"state":"opened","has_conflicts":false,"detailed_merge_status":"  Conflict  "}`,
			wantConflict:   true,
		},
		{
			name:           "opened without conflicts",
			readbackStatus: http.StatusOK,
			readbackBody:   `{"state":"opened","has_conflicts":false}`,
		},
		{
			name:           "opened with mergeable detailed status",
			readbackStatus: http.StatusOK,
			readbackBody:   `{"state":"opened","has_conflicts":false,"detailed_merge_status":"mergeable"}`,
		},
		{
			name:           "merged state stays rejected",
			readbackStatus: http.StatusOK,
			readbackBody:   `{"state":"merged","has_conflicts":true}`,
		},
		{
			name:           "closed state stays rejected",
			readbackStatus: http.StatusOK,
			readbackBody:   `{"state":"closed","has_conflicts":true}`,
		},
		{
			name:           "draft status stays rejected",
			readbackStatus: http.StatusOK,
			readbackBody:   `{"state":"opened","has_conflicts":false,"detailed_merge_status":"draft_status"}`,
		},
		{
			name:           "ci must pass stays rejected",
			readbackStatus: http.StatusOK,
			readbackBody:   `{"state":"opened","has_conflicts":false,"detailed_merge_status":"ci_must_pass"}`,
		},
		{
			name:           "ci still running stays rejected",
			readbackStatus: http.StatusOK,
			readbackBody:   `{"state":"opened","has_conflicts":false,"detailed_merge_status":"ci_still_running"}`,
		},
		{
			name:           "discussions not resolved stays rejected",
			readbackStatus: http.StatusOK,
			readbackBody:   `{"state":"opened","has_conflicts":false,"detailed_merge_status":"discussions_not_resolved"}`,
		},
		{
			name:           "not approved stays rejected",
			readbackStatus: http.StatusOK,
			readbackBody:   `{"state":"opened","has_conflicts":false,"detailed_merge_status":"not_approved"}`,
		},
		{
			name:           "checking stays rejected",
			readbackStatus: http.StatusOK,
			readbackBody:   `{"state":"opened","has_conflicts":false,"detailed_merge_status":"checking"}`,
		},
		{
			name:           "unchecked stays rejected",
			readbackStatus: http.StatusOK,
			readbackBody:   `{"state":"opened","has_conflicts":false,"detailed_merge_status":"unchecked"}`,
		},
		{
			name:           "need rebase stays rejected",
			readbackStatus: http.StatusOK,
			readbackBody:   `{"state":"opened","has_conflicts":false,"detailed_merge_status":"need_rebase"}`,
		},
		{
			name:           "blocked status stays rejected",
			readbackStatus: http.StatusOK,
			readbackBody:   `{"state":"opened","has_conflicts":false,"detailed_merge_status":"blocked_status"}`,
		},
		{
			name:           "readback server error stays rejected",
			readbackStatus: http.StatusInternalServerError,
			readbackBody:   `{"message":"temporary"}`,
		},
		{
			name:           "readback client error stays rejected",
			readbackStatus: http.StatusNotFound,
			readbackBody:   `{"message":"gone"}`,
		},
		{
			name:         "readback network failure stays rejected",
			readbackFail: "network",
		},
	}
	for _, status := range statuses {
		for _, tc := range cases {
			t.Run(fmt.Sprintf("%d/%s", status, tc.name), func(t *testing.T) {
				var readbackRequests atomic.Int64
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodGet {
						readbackRequests.Add(1)
						if r.URL.EscapedPath() != "/api/v4/projects/group%2Fframework/merge_requests/7" {
							t.Errorf("unexpected readback path %s", r.URL.EscapedPath())
						}
						if r.URL.RawQuery != "with_merge_status_recheck=true" {
							t.Errorf("unexpected readback query %s", r.URL.RawQuery)
						}
						if tc.readbackFail == "network" {
							hijacker, ok := w.(http.Hijacker)
							if !ok {
								t.Errorf("response writer does not support hijacking")
								return
							}
							conn, _, err := hijacker.Hijack()
							if err != nil {
								t.Errorf("hijack connection: %v", err)
								return
							}
							_ = conn.Close()
							return
						}
						w.Header().Set("Content-Type", "application/json")
						if tc.readbackStatus != http.StatusOK {
							w.WriteHeader(tc.readbackStatus)
						}
						_, _ = w.Write([]byte(tc.readbackBody))
						return
					}
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(status)
					_, _ = w.Write([]byte(`{"message":"merge refused"}`))
				}))
				t.Cleanup(server.Close)
				client := NewClient(server.URL, "test-token", WithHTTPClient(server.Client()))
				_, err := client.MergePullRequest(context.Background(), "group/framework", 7, codehost.MergePullRequestRequest{
					ExpectedHeadSHA: "abc123",
				})
				if err == nil {
					t.Fatal("expected merge error")
				}
				if got := errors.Is(err, codehost.ErrMergeConflict); got != tc.wantConflict {
					t.Fatalf("conflict = %v, want %v: %v", got, tc.wantConflict, err)
				}
				if tc.wantConflict {
					if errors.Is(err, codehost.ErrMergeRejected) || errors.Is(err, codehost.ErrMergeHeadMismatch) {
						t.Fatalf("conflict error carries another sentinel: %v", err)
					}
				} else {
					if !errors.Is(err, codehost.ErrMergeRejected) {
						t.Fatalf("expected ErrMergeRejected: %v", err)
					}
					if errors.Is(err, codehost.ErrMergeHeadMismatch) {
						t.Fatalf("unexpected ErrMergeHeadMismatch: %v", err)
					}
				}
				if tc.readbackFail == "network" {
					if got := readbackRequests.Load(); got < 1 {
						t.Fatalf("readback requests = %d, want at least 1", got)
					}
				} else if got := readbackRequests.Load(); got != 1 {
					t.Fatalf("readback requests = %d, want 1", got)
				}
			})
		}
	}
}

func TestMergePullRequestTruncatedErrorBodyStaysRejected(t *testing.T) {
	var readbackRequests atomic.Int64
	largeBody := `{"message":"` + strings.Repeat("x", 64*1024) + `"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			readbackRequests.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"state":"opened","has_conflicts":true}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(largeBody))
	}))
	t.Cleanup(server.Close)

	client := NewClient(server.URL, "test-token", WithHTTPClient(server.Client()))
	_, err := client.MergePullRequest(context.Background(), "group/framework", 7, codehost.MergePullRequestRequest{
		ExpectedHeadSHA: "abc123",
	})
	if err == nil {
		t.Fatal("expected merge error")
	}
	if !errors.Is(err, codehost.ErrMergeRejected) {
		t.Fatalf("expected ErrMergeRejected: %v", err)
	}
	if errors.Is(err, codehost.ErrMergeConflict) {
		t.Fatalf("unexpected ErrMergeConflict: %v", err)
	}
	if got := readbackRequests.Load(); got != 0 {
		t.Fatalf("readback requests = %d, want 0", got)
	}
}
