package registeredrepo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type labelEnsurerRecorder struct {
	calls      int
	baseURL    string
	token      string
	path       string
	specs      []LabelSpec
	result     LabelSyncResult
	err        error
	seenLabels []string
}

func (recorder *labelEnsurerRecorder) EnsureLabels(_ context.Context, baseURL, token, pathWithNamespace string, specs []LabelSpec) (LabelSyncResult, error) {
	recorder.calls++
	recorder.baseURL = baseURL
	recorder.token = token
	recorder.path = pathWithNamespace
	recorder.specs = append([]LabelSpec(nil), specs...)
	for _, spec := range specs {
		recorder.seenLabels = append(recorder.seenLabels, spec.Name)
	}
	if recorder.err != nil {
		return LabelSyncResult{Created: []string{}, Existing: []string{}}, recorder.err
	}
	result := recorder.result
	if result.Created == nil {
		result.Created = []string{}
	}
	if result.Existing == nil {
		result.Existing = []string{}
	}
	return result, nil
}

func TestGitHubLabelEnsurerChecksThenCreatesAndStripsColor(t *testing.T) {
	var posts int
	var createdPayload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer repo-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/org/repo/labels/developer-agent":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"name":"developer-agent"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/repos/org/repo/labels/reviewer-agent":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Not Found"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/org/repo/labels":
			posts++
			if err := json.NewDecoder(r.Body).Decode(&createdPayload); err != nil {
				t.Errorf("decode github create payload: %v", err)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"name":"reviewer-agent"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	ensurer := NewLabelEnsurer("github", server.Client())
	result, err := ensurer.EnsureLabels(context.Background(), server.URL, "repo-token", "org/repo", RequiredLabels)
	if err != nil {
		t.Fatalf("ensure labels: %v", err)
	}
	if posts != 1 {
		t.Fatalf("post count = %d, want 1", posts)
	}
	if len(result.Existing) != 1 || result.Existing[0] != "developer-agent" {
		t.Fatalf("existing = %#v", result.Existing)
	}
	if len(result.Created) != 1 || result.Created[0] != "reviewer-agent" {
		t.Fatalf("created = %#v", result.Created)
	}
	if createdPayload["name"] != "reviewer-agent" || createdPayload["color"] != "8bfe23" || createdPayload["description"] != "The reviewer agent will take over the relevant issues." {
		t.Fatalf("github create payload = %#v", createdPayload)
	}
}

func TestGitHubLabelEnsurerTreatsAlreadyExistsConflictAsExisting(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"message":"Validation Failed","errors":[{"resource":"Label","code":"already_exists","field":"name"}]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	result, err := NewLabelEnsurer("github", server.Client()).EnsureLabels(context.Background(), server.URL, "token", "org/repo", RequiredLabels[:1])
	if err != nil {
		t.Fatalf("already exists should be tolerated: %v", err)
	}
	if len(result.Created) != 0 || len(result.Existing) != 1 || result.Existing[0] != "developer-agent" {
		t.Fatalf("result = %#v", result)
	}
}

func TestGitHubLabelEnsurerAbortsOnForbidden(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"Forbidden"}`))
	}))
	defer server.Close()

	if _, err := NewLabelEnsurer("github", server.Client()).EnsureLabels(context.Background(), server.URL, "token", "org/repo", RequiredLabels[:1]); err == nil {
		t.Fatal("403 must abort label sync")
	}
}

func TestGitLabLabelEnsurerCreatesOnSubstringOnlySearchMatch(t *testing.T) {
	var posts int
	var createdPayload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "repo-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/labels") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		switch r.Method {
		case http.MethodGet:
			if r.URL.Query().Get("search") != "developer-agent" {
				t.Errorf("search query = %q", r.URL.Query().Get("search"))
			}
			// Only a substring match: must not count as the required exact label.
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[{"name":"developer-agent-staging"}]`))
		case http.MethodPost:
			posts++
			if err := json.NewDecoder(r.Body).Decode(&createdPayload); err != nil {
				t.Errorf("decode gitlab create payload: %v", err)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"name":"developer-agent"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	result, err := NewLabelEnsurer("gitlab", server.Client()).EnsureLabels(context.Background(), server.URL, "repo-token", "group/repo", RequiredLabels[:1])
	if err != nil {
		t.Fatalf("ensure labels: %v", err)
	}
	if posts != 1 {
		t.Fatalf("post count = %d, want 1", posts)
	}
	if len(result.Created) != 1 || result.Created[0] != "developer-agent" || len(result.Existing) != 0 {
		t.Fatalf("result = %#v", result)
	}
	if createdPayload["color"] != "#8cec7e" {
		t.Fatalf("gitlab color = %#v, want leading #", createdPayload["color"])
	}
}

func TestGitLabLabelEnsurerSkipsCreateForExactMatch(t *testing.T) {
	var posts int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts++
			w.WriteHeader(http.StatusCreated)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`[{"name":"developer-agent-staging"},{"name":"developer-agent"}]`))
	}))
	defer server.Close()

	result, err := NewLabelEnsurer("gitlab", server.Client()).EnsureLabels(context.Background(), server.URL, "token", "group/repo", RequiredLabels[:1])
	if err != nil {
		t.Fatalf("ensure labels: %v", err)
	}
	if posts != 0 {
		t.Fatalf("post count = %d, want 0", posts)
	}
	if len(result.Existing) != 1 || result.Existing[0] != "developer-agent" {
		t.Fatalf("result = %#v", result)
	}
}

func TestGitLabLabelEnsurerTreatsDuplicateCreateStatusesAsExisting(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusConflict, http.StatusUnprocessableEntity} {
		t.Run(fmt.Sprintf("status_%d", status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(`[]`))
					return
				}
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"message":"Label already exists"}`))
			}))
			defer server.Close()

			result, err := NewLabelEnsurer("gitlab", server.Client()).EnsureLabels(context.Background(), server.URL, "token", "group/repo", RequiredLabels[:1])
			if err != nil {
				t.Fatalf("duplicate status %d should be tolerated: %v", status, err)
			}
			if len(result.Existing) != 1 || result.Existing[0] != "developer-agent" || len(result.Created) != 0 {
				t.Fatalf("result = %#v", result)
			}
		})
	}
}

func TestGiteaLabelEnsurerPaginatesAndSkipsCreateWhenFoundLater(t *testing.T) {
	var posts int
	var pages []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "token repo-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodPost {
			posts++
			w.WriteHeader(http.StatusCreated)
			return
		}
		if r.URL.Path != "/api/v1/repos/group/repo/labels" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		page := r.URL.Query().Get("page")
		pages = append(pages, page)
		if r.URL.Query().Get("limit") != "50" {
			t.Errorf("limit = %q, want 50", r.URL.Query().Get("limit"))
		}
		switch page {
		case "1":
			labels := make([]map[string]string, 0, 50)
			for i := 0; i < 50; i++ {
				labels = append(labels, map[string]string{"name": fmt.Sprintf("existing-%d", i)})
			}
			_ = json.NewEncoder(w).Encode(labels)
		case "2":
			_, _ = w.Write([]byte(`[{"name":"reviewer-agent"}]`))
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer server.Close()

	result, err := NewLabelEnsurer("gitea", server.Client()).EnsureLabels(context.Background(), server.URL, "repo-token", "group/repo", []LabelSpec{RequiredLabels[1]})
	if err != nil {
		t.Fatalf("ensure labels: %v", err)
	}
	if len(pages) != 3 || pages[0] != "1" || pages[1] != "2" || pages[2] != "3" {
		t.Fatalf("pages = %#v", pages)
	}
	if posts != 0 {
		t.Fatalf("post count = %d, want 0", posts)
	}
	if len(result.Existing) != 1 || result.Existing[0] != "reviewer-agent" || len(result.Created) != 0 {
		t.Fatalf("result = %#v", result)
	}
}

func TestGiteaLabelEnsurerCreatesMissingWithHashColor(t *testing.T) {
	var createdPayload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "token repo-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/api/v1/repos/group/repo/labels" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		switch r.Method {
		case http.MethodGet:
			_, _ = w.Write([]byte(`[]`))
		case http.MethodPost:
			if err := json.NewDecoder(r.Body).Decode(&createdPayload); err != nil {
				t.Errorf("decode gitea create payload: %v", err)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"name":"developer-agent"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	result, err := NewLabelEnsurer("gitea", server.Client()).EnsureLabels(context.Background(), server.URL, "repo-token", "group/repo", RequiredLabels[:1])
	if err != nil {
		t.Fatalf("ensure labels: %v", err)
	}
	if len(result.Created) != 1 || result.Created[0] != "developer-agent" || len(result.Existing) != 0 {
		t.Fatalf("result = %#v", result)
	}
	if createdPayload["color"] != "#8cec7e" {
		t.Fatalf("gitea color = %#v, want leading #", createdPayload["color"])
	}
}

func TestGiteaLabelEnsurerTreatsDuplicateCreateStatusesAsExisting(t *testing.T) {
	for _, status := range []int{http.StatusUnprocessableEntity, http.StatusConflict} {
		t.Run(fmt.Sprintf("status_%d", status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					_, _ = w.Write([]byte(`[]`))
					return
				}
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"message":"label already exists"}`))
			}))
			defer server.Close()

			result, err := NewLabelEnsurer("gitea", server.Client()).EnsureLabels(context.Background(), server.URL, "token", "group/repo", RequiredLabels[:1])
			if err != nil {
				t.Fatalf("duplicate status %d should be tolerated: %v", status, err)
			}
			if len(result.Existing) != 1 || result.Existing[0] != "developer-agent" || len(result.Created) != 0 {
				t.Fatalf("result = %#v", result)
			}
		})
	}
}

func TestGitLabLabelEnsurerRejectsNonDuplicateCreateFailures(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusUnprocessableEntity} {
		t.Run(fmt.Sprintf("status_%d", status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(`[]`))
					return
				}
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"message":"color is invalid"}`))
			}))
			defer server.Close()

			result, err := NewLabelEnsurer("gitlab", server.Client()).EnsureLabels(context.Background(), server.URL, "token", "group/repo", RequiredLabels[:1])
			if err == nil {
				t.Fatal("non-duplicate create failure must abort label sync")
			}
			if len(result.Existing) != 0 || len(result.Created) != 0 {
				t.Fatalf("result = %#v, want empty", result)
			}
		})
	}
}

func TestEnableBlockedWhenGitLabCreateFailsWithValidationError(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusUnprocessableEntity} {
		t.Run(fmt.Sprintf("status_%d", status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("PRIVATE-TOKEN") != "super-secret-token" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				if r.Method == http.MethodGet {
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(`[]`))
					return
				}
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"message":"Validation failed"}`))
			}))
			defer server.Close()

			svc, _ := newServiceWithProbe(t)
			svc.WithLabelEnsurerFactory(func(provider string) LabelEnsurer {
				return NewLabelEnsurer(provider, server.Client())
			})
			repo := seedEnableCandidate(t, svc, StatusDisabled)
			repo.BaseURL = server.URL
			if err := svc.store.UpdateExcludingMount(context.Background(), repo); err != nil {
				t.Fatalf("update base url: %v", err)
			}

			view, labelSync, err := svc.Enable(context.Background(), repo.RepositoryID)
			if !errors.Is(err, ErrLabelSyncFailed) {
				t.Fatalf("err = %v, want ErrLabelSyncFailed", err)
			}
			if labelSync != nil {
				t.Fatalf("label sync = %#v, want nil", labelSync)
			}
			if view == nil || view.Status != StatusDisabled {
				t.Fatalf("view = %#v, want disabled", view)
			}
			stored, getErr := svc.store.Get(context.Background(), repo.RepositoryID)
			if getErr != nil {
				t.Fatal(getErr)
			}
			if stored.Status != StatusDisabled {
				t.Fatalf("stored status = %q, want disabled", stored.Status)
			}
		})
	}
}

func TestGiteaLabelEnsurerRejectsNonDuplicateCreateFailures(t *testing.T) {
	for _, status := range []int{http.StatusUnprocessableEntity, http.StatusConflict} {
		t.Run(fmt.Sprintf("status_%d", status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(`[]`))
					return
				}
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"message":"Validation failed"}`))
			}))
			defer server.Close()

			result, err := NewLabelEnsurer("gitea", server.Client()).EnsureLabels(context.Background(), server.URL, "token", "group/repo", RequiredLabels[:1])
			if err == nil {
				t.Fatal("non-duplicate create failure must abort label sync")
			}
			if len(result.Existing) != 0 || len(result.Created) != 0 {
				t.Fatalf("result = %#v, want empty", result)
			}
		})
	}
}

func TestGiteaLabelEnsurerPaginatesWhenServerCapsPageSizeBelowLimit(t *testing.T) {
	var posts int
	var pages []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "token repo-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodPost {
			posts++
			w.WriteHeader(http.StatusCreated)
			return
		}
		page := r.URL.Query().Get("page")
		pages = append(pages, page)
		// 模拟实例强制分页上限为 2（远小于请求 limit=50）。
		switch page {
		case "1":
			_, _ = w.Write([]byte(`[{"name":"alpha"},{"name":"beta"}]`))
		case "2":
			_, _ = w.Write([]byte(`[{"name":"gamma"},{"name":"delta"}]`))
		case "3":
			_, _ = w.Write([]byte(`[{"name":"reviewer-agent"}]`))
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer server.Close()

	result, err := NewLabelEnsurer("gitea", server.Client()).EnsureLabels(context.Background(), server.URL, "repo-token", "group/repo", []LabelSpec{RequiredLabels[1]})
	if err != nil {
		t.Fatalf("ensure labels: %v", err)
	}
	if posts != 0 {
		t.Fatalf("post count = %d, want 0", posts)
	}
	if len(pages) != 4 || pages[0] != "1" || pages[1] != "2" || pages[2] != "3" || pages[3] != "4" {
		t.Fatalf("pages = %#v", pages)
	}
	if len(result.Existing) != 1 || result.Existing[0] != "reviewer-agent" || len(result.Created) != 0 {
		t.Fatalf("result = %#v", result)
	}
}

func TestGiteaLabelEnsurerStopsAtXTotalCount(t *testing.T) {
	var pages []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		pages = append(pages, page)
		w.Header().Set("X-Total-Count", "3")
		switch page {
		case "1":
			_, _ = w.Write([]byte(`[{"name":"alpha"},{"name":"beta"}]`))
		default:
			_, _ = w.Write([]byte(`[{"name":"reviewer-agent"}]`))
		}
	}))
	defer server.Close()

	result, err := NewLabelEnsurer("gitea", server.Client()).EnsureLabels(context.Background(), server.URL, "token", "group/repo", []LabelSpec{RequiredLabels[1]})
	if err != nil {
		t.Fatalf("ensure labels: %v", err)
	}
	if len(pages) != 2 {
		t.Fatalf("pages = %#v, want 2 pages before total reached", pages)
	}
	if len(result.Existing) != 1 || result.Existing[0] != "reviewer-agent" {
		t.Fatalf("result = %#v", result)
	}
}

func seedEnableCandidate(t *testing.T, svc *Service, status RepositoryStatus) *RegisteredRepository {
	t.Helper()
	repo := &RegisteredRepository{
		DisplayName:        "Enable Candidate",
		PathWithNamespace:  "group/a",
		Provider:           "gitlab",
		BaseURL:            "https://gitlab.example.com",
		Token:              "super-secret-token",
		TokenScopeAttested: true,
		WebhookSecret:      "hook-secret",
		Status:             status,
	}
	if err := svc.store.Create(context.Background(), repo); err != nil {
		t.Fatalf("seed repository: %v", err)
	}
	return repo
}

func TestEnableSkipsLabelSyncWhenRefreshIdentityFails(t *testing.T) {
	svc, probe := newServiceWithProbe(t)
	recorder := &labelEnsurerRecorder{}
	svc.WithLabelEnsurerFactory(func(string) LabelEnsurer { return recorder })
	repo := seedEnableCandidate(t, svc, StatusConfiguring)
	probe.err = errors.New("probe failed for super-secret-token")

	_, labelSync, err := svc.Enable(context.Background(), repo.RepositoryID)
	if err == nil {
		t.Fatal("expected probe failure")
	}
	if recorder.calls != 0 {
		t.Fatalf("label ensurer calls = %d, want 0", recorder.calls)
	}
	if labelSync != nil {
		t.Fatalf("label sync result should be nil on probe failure, got %#v", labelSync)
	}
}

func TestEnableBlocksOnLabelSyncFailureAndPersistsRedactedError(t *testing.T) {
	for _, failingLabel := range []string{"developer-agent", "reviewer-agent"} {
		t.Run(failingLabel, func(t *testing.T) {
			svc, _ := newServiceWithProbe(t)
			recorder := &labelEnsurerRecorder{err: fmt.Errorf("sync label %s failed with token super-secret-token", failingLabel)}
			svc.WithLabelEnsurerFactory(func(string) LabelEnsurer { return recorder })
			repo := seedEnableCandidate(t, svc, StatusDisabled)
			repo.LastConfigurationError = "previous error"
			if err := svc.store.UpdateExcludingMount(context.Background(), repo); err != nil {
				t.Fatalf("seed previous error: %v", err)
			}

			view, labelSync, err := svc.Enable(context.Background(), repo.RepositoryID)
			if !errors.Is(err, ErrLabelSyncFailed) {
				t.Fatalf("err = %v, want ErrLabelSyncFailed", err)
			}
			if labelSync != nil {
				t.Fatalf("label sync result = %#v, want nil", labelSync)
			}
			if strings.Contains(err.Error(), "super-secret-token") {
				t.Fatalf("token leaked in enable error: %v", err)
			}
			if view == nil {
				t.Fatal("expected view with error state")
			}
			if view.Status != StatusDisabled {
				t.Fatalf("view status = %q, want previous disabled", view.Status)
			}
			stored, getErr := svc.store.Get(context.Background(), repo.RepositoryID)
			if getErr != nil {
				t.Fatal(getErr)
			}
			if stored.Status != StatusDisabled {
				t.Fatalf("stored status = %q, want previous disabled", stored.Status)
			}
			if !strings.Contains(stored.LastConfigurationError, failingLabel) || !strings.Contains(stored.LastConfigurationError, "***") {
				t.Fatalf("last configuration error = %q, want label and redacted token", stored.LastConfigurationError)
			}
			if strings.Contains(stored.LastConfigurationError, "super-secret-token") {
				t.Fatalf("token leaked in last configuration error: %q", stored.LastConfigurationError)
			}
			if recorder.calls != 1 {
				t.Fatalf("label ensurer calls = %d, want 1", recorder.calls)
			}
		})
	}
}

func TestEnableSuccessReturnsLabelSyncResultAndEnables(t *testing.T) {
	svc, _ := newServiceWithProbe(t)
	recorder := &labelEnsurerRecorder{result: LabelSyncResult{
		Created:  []string{"developer-agent"},
		Existing: []string{"reviewer-agent"},
	}}
	svc.WithLabelEnsurerFactory(func(string) LabelEnsurer { return recorder })
	repo := seedEnableCandidate(t, svc, StatusConfiguring)
	repo.LastConfigurationError = "stale error"
	if err := svc.store.UpdateExcludingMount(context.Background(), repo); err != nil {
		t.Fatalf("seed stale error: %v", err)
	}

	view, labelSync, err := svc.Enable(context.Background(), repo.RepositoryID)
	if err != nil {
		t.Fatalf("enable: %v", err)
	}
	if view.Status != StatusEnabled || view.LastConfigurationError != "" {
		t.Fatalf("view = %#v", view)
	}
	if labelSync == nil || len(labelSync.Created) != 1 || labelSync.Created[0] != "developer-agent" ||
		len(labelSync.Existing) != 1 || labelSync.Existing[0] != "reviewer-agent" {
		t.Fatalf("label sync = %#v", labelSync)
	}
	if recorder.baseURL != repo.BaseURL || recorder.token != repo.Token || recorder.path != repo.PathWithNamespace {
		t.Fatalf("ensurer args = base=%q token=%q path=%q", recorder.baseURL, recorder.token, recorder.path)
	}
	if len(recorder.specs) != len(RequiredLabels) {
		t.Fatalf("specs len = %d, want %d", len(recorder.specs), len(RequiredLabels))
	}
	stored, getErr := svc.store.Get(context.Background(), repo.RepositoryID)
	if getErr != nil {
		t.Fatal(getErr)
	}
	if stored.Status != StatusEnabled || stored.LastConfigurationError != "" {
		t.Fatalf("stored = %#v", stored)
	}
}

func TestEnableHandlesCustomLabelSlicesWithMoreThanTwoEntries(t *testing.T) {
	svc, _ := newServiceWithProbe(t)
	custom := []LabelSpec{
		{Name: "developer-agent", Color: "#8cec7e", Description: "dev"},
		{Name: "reviewer-agent", Color: "#8bfe23", Description: "review"},
		{Name: "security-agent", Color: "#112233", Description: "security"},
		{Name: "ops-agent", Color: "#445566", Description: "ops"},
	}
	recorder := &labelEnsurerRecorder{result: LabelSyncResult{
		Created:  []string{"security-agent", "ops-agent"},
		Existing: []string{"developer-agent", "reviewer-agent"},
	}}
	svc.WithRequiredLabels(custom)
	svc.WithLabelEnsurerFactory(func(string) LabelEnsurer { return recorder })
	repo := seedEnableCandidate(t, svc, StatusConfiguring)

	_, labelSync, err := svc.Enable(context.Background(), repo.RepositoryID)
	if err != nil {
		t.Fatalf("enable: %v", err)
	}
	if len(recorder.specs) != 4 {
		t.Fatalf("specs len = %d, want 4", len(recorder.specs))
	}
	for i, spec := range custom {
		if recorder.specs[i].Name != spec.Name {
			t.Fatalf("spec[%d] = %#v, want %#v", i, recorder.specs[i], spec)
		}
	}
	if labelSync == nil || len(labelSync.Created) != 2 || len(labelSync.Existing) != 2 {
		t.Fatalf("label sync = %#v", labelSync)
	}
}
