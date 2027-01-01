package github

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"sdlc-coordinator/internal/adapters/codehost"
)

func TestMergePullRequestConflictWithDirtyPullRequestMapsToConflictSentinel(t *testing.T) {
	for _, mergeMessage := range []string{"Pull Request is not mergeable", "Merge conflict"} {
		t.Run(mergeMessage, func(t *testing.T) {
			var paths []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.Method+" "+r.URL.EscapedPath())
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodPut {
					w.WriteHeader(http.StatusMethodNotAllowed)
					_, _ = w.Write([]byte(`{"message":"` + mergeMessage + `","documentation_url":"https://docs.github.com/rest/pulls/pulls#merge-a-pull-request"}`))
					return
				}
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"number":7,"mergeable":false,"mergeable_state":"dirty","head":{"ref":"feature","sha":"abc"},"base":{"ref":"main"}}`))
			}))
			t.Cleanup(server.Close)

			client := NewClient(server.URL, "test-token", WithHTTPClient(server.Client()))
			_, err := client.MergePullRequest(context.Background(), "agent/framework", 7, codehost.MergePullRequestRequest{
				ExpectedHeadSHA: "abc",
			})
			if !errors.Is(err, codehost.ErrMergeConflict) {
				t.Fatalf("dirty pull request 405 must map to the conflict sentinel, got %v", err)
			}
			if errors.Is(err, codehost.ErrMergeRejected) || errors.Is(err, codehost.ErrMergeHeadMismatch) {
				t.Fatalf("conflict must not carry a different merge sentinel: %v", err)
			}
			if len(paths) != 2 || paths[0] != "PUT /repos/agent/framework/pulls/7/merge" || paths[1] != "GET /repos/agent/framework/pulls/7" {
				t.Fatalf("unexpected requests: %#v", paths)
			}
		})
	}
}

func TestMergePullRequestNotMergeableStaysRejectedUnlessPullIsDirty(t *testing.T) {
	cases := []struct {
		name       string
		mergeBody  string
		readStatus int
		readBody   string
		wantReads  int
	}{
		{
			name:       "blocked by branch protection",
			mergeBody:  `{"message":"Pull Request is not mergeable"}`,
			readStatus: http.StatusOK,
			readBody:   `{"number":7,"mergeable":false,"mergeable_state":"blocked"}`,
			wantReads:  1,
		},
		{
			name:       "mergeability still unknown",
			mergeBody:  `{"message":"Pull Request is not mergeable"}`,
			readStatus: http.StatusOK,
			readBody:   `{"number":7,"mergeable":null,"mergeable_state":"unknown"}`,
			wantReads:  1,
		},
		{
			name:       "pull state read fails",
			mergeBody:  `{"message":"Pull Request is not mergeable"}`,
			readStatus: http.StatusInternalServerError,
			readBody:   `{"message":"boom"}`,
			wantReads:  1,
		},
		{
			name:       "merge conflict wording without dirty state",
			mergeBody:  `{"message":"Merge conflict"}`,
			readStatus: http.StatusOK,
			readBody:   `{"number":7,"mergeable":false,"mergeable_state":"blocked"}`,
			wantReads:  1,
		},
		{
			name:      "specific protection message",
			mergeBody: `{"message":"2 of 2 required status checks have not succeeded: 1 failing and 1 pending."}`,
			wantReads: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reads := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodPut {
					w.WriteHeader(http.StatusMethodNotAllowed)
					_, _ = w.Write([]byte(tc.mergeBody))
					return
				}
				reads++
				w.WriteHeader(tc.readStatus)
				_, _ = w.Write([]byte(tc.readBody))
			}))
			t.Cleanup(server.Close)

			client := NewClient(server.URL, "test-token", WithHTTPClient(server.Client()))
			_, err := client.MergePullRequest(context.Background(), "agent/framework", 7, codehost.MergePullRequestRequest{
				ExpectedHeadSHA: "abc",
			})
			if !errors.Is(err, codehost.ErrMergeRejected) {
				t.Fatalf("non-conflict 405 must stay rejected, got %v", err)
			}
			if errors.Is(err, codehost.ErrMergeConflict) {
				t.Fatalf("non-conflict 405 must not map to conflict, got %v", err)
			}
			if reads != tc.wantReads {
				t.Fatalf("pull reads = %d, want %d", reads, tc.wantReads)
			}
		})
	}
}
