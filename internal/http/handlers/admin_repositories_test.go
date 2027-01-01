package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"sdlc-coordinator/internal/controlplane"
	"sdlc-coordinator/internal/registeredrepo"
	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/tenantdb"

	"github.com/gin-gonic/gin"
)

type repoProbeStub struct {
	ident registeredrepo.ProjectIdentity
}

func (stub repoProbeStub) GetProject(_ context.Context, _, _, path string) (registeredrepo.ProjectIdentity, error) {
	ident := stub.ident
	if ident.PathWithNamespace == "" {
		ident.PathWithNamespace = path
	}
	if ident.ID == "" {
		ident.ID = "24207"
	}
	if ident.DefaultBranch == "" {
		ident.DefaultBranch = "master"
	}
	return ident, nil
}

type adminRepoLabelEnsurerStub struct {
	result registeredrepo.LabelSyncResult
	err    error
}

func (stub *adminRepoLabelEnsurerStub) EnsureLabels(context.Context, string, string, string, []registeredrepo.LabelSpec) (registeredrepo.LabelSyncResult, error) {
	if stub.err != nil {
		return registeredrepo.LabelSyncResult{Created: []string{}, Existing: []string{}}, stub.err
	}
	result := stub.result
	if result.Created == nil {
		result.Created = []string{}
	}
	if result.Existing == nil {
		result.Existing = []string{}
	}
	return result, nil
}

func newRepositoryRouter(t *testing.T, activity registeredrepo.ActivityChecker) *gin.Engine {
	t.Helper()
	return newRepositoryRouterWithLabelEnsurer(t, activity, &adminRepoLabelEnsurerStub{})
}

func newRepositoryRouterWithLabelEnsurer(t *testing.T, activity registeredrepo.ActivityChecker, ensurer registeredrepo.LabelEnsurer) *gin.Engine {
	t.Helper()
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	repoStore := registeredrepo.NewStore(db)
	if err := repoStore.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	svc := registeredrepo.NewService(repoStore, nil, activity)
	svc.WithProbeFactory(func(string) registeredrepo.ProjectProbe { return repoProbeStub{} })
	svc.WithLabelEnsurerFactory(func(string) registeredrepo.LabelEnsurer { return ensurer })
	router := gin.New()
	NewAdminRepositoryHandler(svc).RegisterRoutes(router.Group("/api/admin"))
	return router
}

func performAdminRepositoryJSON(t *testing.T, router http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
	}
	request := httptest.NewRequest(method, path, bytes.NewReader(payload))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func TestAdminRepositoriesCreateRequiresWebhookSecret(t *testing.T) {
	router := newRepositoryRouter(t, nil)
	resp := performAdminRepositoryJSON(t, router, http.MethodPost, "/api/admin/repositories", map[string]any{
		"display_name":         "Coordinator",
		"path_with_namespace":  "group/coordinator",
		"provider":             "gitlab",
		"base_url":             "https://gitlab.example.com",
		"token":                "repo-token-value",
		"token_scope_attested": true,
	})
	if resp.Code != http.StatusBadRequest || !strings.Contains(resp.Body.String(), "webhook_secret_required") {
		t.Fatalf("status %d body %s", resp.Code, resp.Body.String())
	}
}

func TestAdminRepositoriesCreateMasksWebhookSecret(t *testing.T) {
	router := newRepositoryRouter(t, nil)
	resp := performAdminRepositoryJSON(t, router, http.MethodPost, "/api/admin/repositories", map[string]any{
		"display_name":         "Coordinator",
		"path_with_namespace":  "group/coordinator",
		"provider":             "gitlab",
		"base_url":             "https://gitlab.example.com",
		"token":                "repo-token-value",
		"token_scope_attested": true,
		"webhook_secret":       "repo-hook-secret-value",
	})
	if resp.Code != http.StatusCreated {
		t.Fatalf("status %d body %s", resp.Code, resp.Body.Bytes())
	}
	if strings.Contains(resp.Body.String(), "repo-hook-secret-value") {
		t.Fatal("webhook secret leaked")
	}
	var body map[string]any
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["webhook_secret_configured"] != true {
		t.Fatalf("webhook_secret_configured=%v", body["webhook_secret_configured"])
	}
}

func TestAdminRepositoriesPatchRotatesWebhookSecret(t *testing.T) {
	router := newRepositoryRouter(t, nil)
	created := performAdminRepositoryJSON(t, router, http.MethodPost, "/api/admin/repositories", map[string]any{
		"display_name": "A", "path_with_namespace": "group/a", "provider": "gitlab", "base_url": "https://gitlab.example.com", "token": "token-a",
		"token_scope_attested": true, "webhook_secret": "hook-secret-a",
	})
	var body struct {
		RepositoryID string `json:"repository_id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	patched := performAdminRepositoryJSON(t, router, http.MethodPatch, "/api/admin/repositories/"+body.RepositoryID, map[string]any{
		"webhook_secret": "hook-secret-b",
	})
	if patched.Code != http.StatusOK {
		t.Fatalf("patch %d %s", patched.Code, patched.Body.String())
	}
	if strings.Contains(patched.Body.String(), "hook-secret") {
		t.Fatal("webhook secret leaked in patch response")
	}
	var patchedBody map[string]any
	if err := json.Unmarshal(patched.Body.Bytes(), &patchedBody); err != nil {
		t.Fatal(err)
	}
	if patchedBody["webhook_secret_configured"] != true {
		t.Fatalf("webhook_secret_configured=%v", patchedBody["webhook_secret_configured"])
	}
}

func TestAdminRepositoriesCreateMasksToken(t *testing.T) {
	router := newRepositoryRouter(t, nil)
	resp := performAdminRepositoryJSON(t, router, http.MethodPost, "/api/admin/repositories", map[string]any{
		"display_name":         "Coordinator",
		"path_with_namespace":  "group/coordinator",
		"provider":             "gitlab",
		"base_url":             "https://gitlab.example.com",
		"token":                "repo-token-value",
		"token_scope_attested": true,
		"webhook_secret":       "repo-hook-secret",
	})
	if resp.Code != http.StatusCreated {
		t.Fatalf("status %d body %s", resp.Code, resp.Body.Bytes())
	}
	if strings.Contains(resp.Body.String(), "repo-token-value") {
		t.Fatal("token leaked")
	}
	var body map[string]any
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["token_configured"] != true {
		t.Fatalf("token_configured=%v", body["token_configured"])
	}
	if body["status"] != "configuring" {
		t.Fatalf("status=%v", body["status"])
	}
	if body["codehost_project_id"] != "24207" {
		t.Fatalf("codehost_project_id=%v", body["codehost_project_id"])
	}
}

func TestAdminRepositoriesExposeIssueLabels(t *testing.T) {
	router := newRepositoryRouter(t, nil)
	created := performAdminRepositoryJSON(t, router, http.MethodPost, "/api/admin/repositories", map[string]any{
		"display_name":          "Coordinator",
		"path_with_namespace":   "group/coordinator",
		"provider":              "gitlab",
		"base_url":              "https://gitlab.example.com",
		"token":                 "repo-token-value",
		"token_scope_attested":  true,
		"webhook_secret":        "repo-hook-secret",
		"codehost_issue_labels": []string{"developer-agent"},
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("create %d %s", created.Code, created.Body.String())
	}
	var repository struct {
		RepositoryID        string   `json:"repository_id"`
		CodeHostIssueLabels []string `json:"codehost_issue_labels"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &repository); err != nil {
		t.Fatal(err)
	}
	if len(repository.CodeHostIssueLabels) != 1 || repository.CodeHostIssueLabels[0] != "developer-agent" {
		t.Fatalf("labels=%#v", repository.CodeHostIssueLabels)
	}
}

func TestAdminRepositoryRetiredConnectorRoutesReturn404(t *testing.T) {
	router := newRepositoryRouter(t, nil)
	created := performAdminRepositoryJSON(t, router, http.MethodPost, "/api/admin/repositories", map[string]any{
		"display_name": "A", "path_with_namespace": "group/a", "provider": "gitlab", "base_url": "https://gitlab.example.com", "token": "token-a", "token_scope_attested": true, "webhook_secret": "hook-secret-a",
	})
	var body struct {
		RepositoryID string `json:"repository_id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	resp := performAdminRepositoryJSON(t, router, http.MethodGet, "/api/admin/repositories/"+body.RepositoryID+"/connector/runs", map[string]any{})
	if resp.Code != http.StatusNotFound {
		t.Fatalf("GET connector/runs expected 404, got %d %s", resp.Code, resp.Body.String())
	}
}

func TestAdminRepositoriesDisableBusyConflict(t *testing.T) {
	router := newRepositoryRouter(t, busyActivity{})
	created := performAdminRepositoryJSON(t, router, http.MethodPost, "/api/admin/repositories", map[string]any{
		"display_name": "A", "path_with_namespace": "group/a", "provider": "gitlab", "base_url": "https://gitlab.example.com", "token": "token-a", "token_scope_attested": true, "webhook_secret": "hook-secret-a",
	})
	var body struct {
		RepositoryID string `json:"repository_id"`
	}
	json.Unmarshal(created.Body.Bytes(), &body)
	disabled := performAdminRepositoryJSON(t, router, http.MethodPost, "/api/admin/repositories/"+body.RepositoryID+"/disable", nil)
	if disabled.Code != http.StatusConflict || !strings.Contains(disabled.Body.String(), "repository_busy") {
		t.Fatalf("status %d body %s", disabled.Code, disabled.Body.String())
	}
}

func TestAdminRepositoriesUnknownIDNotFound(t *testing.T) {
	router := newRepositoryRouter(t, nil)
	resp := performAdminRepositoryJSON(t, router, http.MethodGet, "/api/admin/repositories/repo_missing", nil)
	if resp.Code != http.StatusNotFound || !strings.Contains(resp.Body.String(), "repository_not_found") {
		t.Fatalf("status %d body %s", resp.Code, resp.Body.String())
	}
}

func TestAdminRepositoriesRejectUnattestedToken(t *testing.T) {
	router := newRepositoryRouter(t, nil)
	resp := performAdminRepositoryJSON(t, router, http.MethodPost, "/api/admin/repositories", map[string]any{
		"path_with_namespace": "group/a", "provider": "gitlab", "base_url": "https://gitlab.example.com", "token": "secret",
	})
	if resp.Code != http.StatusBadRequest || !strings.Contains(resp.Body.String(), "token_not_attested") {
		t.Fatalf("status %d body %s", resp.Code, resp.Body.String())
	}
	if strings.Contains(resp.Body.String(), "secret") {
		t.Fatal("token leaked")
	}
}

type busyActivity struct{}

func (busyActivity) HasActiveWork(context.Context, string) (bool, error) {
	return true, nil
}

// TestAdminRepositoriesRejectRetiredGitLabIssueLabelsKey 锁定契约切换:
// DisallowUnknownFields 下改名前的旧键(gitlab_issue_labels)创建/更新必 400,
// 不做双读;旧管理页刷新加载新 bundle 即自愈。新键全链照常。
func TestAdminRepositoriesRejectRetiredGitLabIssueLabelsKey(t *testing.T) {
	router := newRepositoryRouter(t, nil)
	create := performAdminRepositoryJSON(t, router, http.MethodPost, "/api/admin/repositories", map[string]any{
		"display_name": "A", "path_with_namespace": "group/a", "provider": "gitlab",
		"base_url": "https://gitlab.example.com", "token": "repo-token-value", "token_scope_attested": true,
		"webhook_secret": "hook-secret-a", "gitlab_issue_labels": []string{"developer-agent"},
	})
	if create.Code != http.StatusBadRequest {
		t.Fatalf("retired create key must be rejected: %d %s", create.Code, create.Body.String())
	}
	patch := performAdminRepositoryJSON(t, router, http.MethodPatch, "/api/admin/repositories/repo-x", map[string]any{
		"gitlab_issue_labels": []string{"developer-agent"},
	})
	if patch.Code != http.StatusBadRequest {
		t.Fatalf("retired patch key must be rejected: %d %s", patch.Code, patch.Body.String())
	}
	accept := performAdminRepositoryJSON(t, router, http.MethodPost, "/api/admin/repositories", map[string]any{
		"display_name": "A", "path_with_namespace": "group/a", "provider": "gitlab",
		"base_url": "https://gitlab.example.com", "token": "repo-token-value", "token_scope_attested": true,
		"webhook_secret": "hook-secret-a", "codehost_issue_labels": []string{"developer-agent"},
	})
	if accept.Code != http.StatusCreated {
		t.Fatalf("new key must be accepted: %d %s", accept.Code, accept.Body.String())
	}
}

type claimingRouteIndexSync struct{}

func (claimingRouteIndexSync) Upsert(context.Context, uint, registeredrepo.RouteIndexEntry) error {
	return fmt.Errorf("%w: concurrent claim won", registeredrepo.ErrRouteIdentityClaimed)
}

func (claimingRouteIndexSync) Delete(context.Context, registeredrepo.RouteIndexEntry) error {
	return nil
}

func (claimingRouteIndexSync) Lookup(context.Context, registeredrepo.RouteIndexEntry) (uint, bool, error) {
	return 0, false, nil
}

// 注册竞态败者的 HTTP 链路：预检通过但写穿索引撞上并发占用（唯一索引
// 拒绝），必须以 409 + route_identity_claimed 收场，而不是建了一座永远
// 路由不到的仓却回 201 假成功。
func TestAdminRepositoriesCreateReturns409WhenRouteClaimLosesRace(t *testing.T) {
	db, err := store.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	repoStore := registeredrepo.NewStore(db)
	if err := repoStore.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	svc := registeredrepo.NewService(repoStore, nil, nil)
	svc.WithProbeFactory(func(string) registeredrepo.ProjectProbe { return repoProbeStub{} })
	handler := NewAdminRepositoryHandler(svc)
	handler.SetRouteIndexSync(claimingRouteIndexSync{})

	router := gin.New()
	// 模拟租户会话绑定：reposFor 按会话租户把写穿端口挂到本次请求。
	router.Use(func(c *gin.Context) {
		setTenantStore(c, &tenantdb.Store{DB: db})
		c.Set(cpSessionKey, &controlplane.SessionInfo{EffectiveTenant: &controlplane.Tenant{ID: 2}})
	})
	handler.RegisterRoutes(router.Group("/api/admin"))

	resp := performAdminRepositoryJSON(t, router, http.MethodPost, "/api/admin/repositories", map[string]any{
		"display_name":         "Raced",
		"path_with_namespace":  "group/raced",
		"provider":             "gitlab",
		"base_url":             "https://gitlab.example.com",
		"token":                "repo-token-value",
		"token_scope_attested": true,
		"webhook_secret":       "repo-hook-secret-value",
	})
	if resp.Code != http.StatusConflict || !strings.Contains(resp.Body.String(), "route_identity_claimed") {
		t.Fatalf("race loser must get 409 route_identity_claimed, got %d: %s", resp.Code, resp.Body.String())
	}
	var count int64
	if err := db.Model(&registeredrepo.RegisteredRepository{}).Count(&count).Error; err != nil {
		t.Fatalf("count repositories: %v", err)
	}
	if count != 0 {
		t.Fatalf("race loser must leave no orphan row, got %d", count)
	}
}

func TestAdminRepositoriesVerifyCommandRoundTrip(t *testing.T) {
	router := newRepositoryRouter(t, nil)
	created := performAdminRepositoryJSON(t, router, http.MethodPost, "/api/admin/repositories", map[string]any{
		"display_name":         "Coordinator",
		"path_with_namespace":  "group/coordinator",
		"provider":             "gitlab",
		"base_url":             "https://gitlab.example.com",
		"token":                "repo-token-value",
		"token_scope_attested": true,
		"webhook_secret":       "repo-hook-secret",
		"verify_command":       "go test ./...",
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("create %d %s", created.Code, created.Body.String())
	}
	var repository struct {
		RepositoryID  string `json:"repository_id"`
		VerifyCommand string `json:"verify_command"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &repository); err != nil {
		t.Fatal(err)
	}
	if repository.VerifyCommand != "go test ./..." {
		t.Fatalf("verify_command=%q", repository.VerifyCommand)
	}

	patched := performAdminRepositoryJSON(t, router, http.MethodPatch, "/api/admin/repositories/"+repository.RepositoryID, map[string]any{
		"verify_command": "make test",
	})
	if patched.Code != http.StatusOK {
		t.Fatalf("patch %d %s", patched.Code, patched.Body.String())
	}
	if err := json.Unmarshal(patched.Body.Bytes(), &repository); err != nil {
		t.Fatal(err)
	}
	if repository.VerifyCommand != "make test" {
		t.Fatalf("patched verify_command=%q", repository.VerifyCommand)
	}

	rejected := performAdminRepositoryJSON(t, router, http.MethodPatch, "/api/admin/repositories/"+repository.RepositoryID, map[string]any{
		"verify_command": strings.Repeat("x", 513),
	})
	if rejected.Code != http.StatusUnprocessableEntity || !strings.Contains(rejected.Body.String(), "verify_command_too_long") {
		t.Fatalf("overlong command must be rejected 422, got %d: %s", rejected.Code, rejected.Body.String())
	}
}

func TestAdminRepositoriesTesterDisabledRoundTrip(t *testing.T) {
	router := newRepositoryRouter(t, nil)
	created := performAdminRepositoryJSON(t, router, http.MethodPost, "/api/admin/repositories", map[string]any{
		"display_name": "Coordinator", "path_with_namespace": "group/coordinator", "provider": "gitlab",
		"base_url": "https://gitlab.example.com", "token": "repo-token-value", "token_scope_attested": true,
		"webhook_secret": "repo-hook-secret", "verify_command": "go test ./...",
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("create %d %s", created.Code, created.Body.String())
	}
	var repository struct {
		RepositoryID   string `json:"repository_id"`
		TesterDisabled *bool  `json:"tester_disabled"`
		VerifyCommand  string `json:"verify_command"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &repository); err != nil {
		t.Fatal(err)
	}
	if repository.TesterDisabled == nil || *repository.TesterDisabled {
		t.Fatalf("created repository must default tester_disabled to false, got %#v", repository.TesterDisabled)
	}

	patched := performAdminRepositoryJSON(t, router, http.MethodPatch, "/api/admin/repositories/"+repository.RepositoryID, map[string]any{
		"tester_disabled": true,
	})
	if patched.Code != http.StatusOK {
		t.Fatalf("patch %d %s", patched.Code, patched.Body.String())
	}
	var patchedRepository struct {
		TesterDisabled bool   `json:"tester_disabled"`
		VerifyCommand  string `json:"verify_command"`
	}
	if err := json.Unmarshal(patched.Body.Bytes(), &patchedRepository); err != nil {
		t.Fatal(err)
	}
	if !patchedRepository.TesterDisabled || patchedRepository.VerifyCommand != "go test ./..." {
		t.Fatalf("tester_disabled patch must preserve verify_command: %+v", patchedRepository)
	}

	renamed := performAdminRepositoryJSON(t, router, http.MethodPatch, "/api/admin/repositories/"+repository.RepositoryID, map[string]any{
		"display_name": "Renamed Coordinator",
	})
	if renamed.Code != http.StatusOK {
		t.Fatalf("rename %d %s", renamed.Code, renamed.Body.String())
	}
	if err := json.Unmarshal(renamed.Body.Bytes(), &patchedRepository); err != nil {
		t.Fatal(err)
	}
	if !patchedRepository.TesterDisabled || patchedRepository.VerifyCommand != "go test ./..." {
		t.Fatalf("patch without tester_disabled must keep the stored flag: %+v", patchedRepository)
	}

	fetched := performAdminRepositoryJSON(t, router, http.MethodGet, "/api/admin/repositories/"+repository.RepositoryID, nil)
	if fetched.Code != http.StatusOK {
		t.Fatalf("get %d %s", fetched.Code, fetched.Body.String())
	}
	var fetchedRepository struct {
		TesterDisabled bool `json:"tester_disabled"`
	}
	if err := json.Unmarshal(fetched.Body.Bytes(), &fetchedRepository); err != nil {
		t.Fatal(err)
	}
	if !fetchedRepository.TesterDisabled {
		t.Fatal("GET repository must echo tester_disabled")
	}

	explicit := performAdminRepositoryJSON(t, router, http.MethodPost, "/api/admin/repositories", map[string]any{
		"display_name": "Disabled", "path_with_namespace": "group/disabled", "provider": "gitlab",
		"base_url": "https://gitlab.example.com", "token": "repo-token-value", "token_scope_attested": true,
		"webhook_secret": "repo-hook-secret", "tester_disabled": true,
	})
	if explicit.Code != http.StatusCreated {
		t.Fatalf("create explicit %d %s", explicit.Code, explicit.Body.String())
	}
	var explicitRepository struct {
		TesterDisabled bool `json:"tester_disabled"`
	}
	if err := json.Unmarshal(explicit.Body.Bytes(), &explicitRepository); err != nil {
		t.Fatal(err)
	}
	if !explicitRepository.TesterDisabled {
		t.Fatal("POST repository must persist tester_disabled")
	}

	listed := performAdminRepositoryJSON(t, router, http.MethodGet, "/api/admin/repositories", nil)
	if listed.Code != http.StatusOK {
		t.Fatalf("list %d %s", listed.Code, listed.Body.String())
	}
	var listing struct {
		Items []struct {
			RepositoryID   string `json:"repository_id"`
			TesterDisabled *bool  `json:"tester_disabled"`
		} `json:"items"`
	}
	if err := json.Unmarshal(listed.Body.Bytes(), &listing); err != nil {
		t.Fatal(err)
	}
	foundDisabled := false
	for _, item := range listing.Items {
		if item.TesterDisabled == nil {
			t.Fatalf("list item %s must include tester_disabled", item.RepositoryID)
		}
		if item.RepositoryID == repository.RepositoryID && *item.TesterDisabled {
			foundDisabled = true
		}
	}
	if !foundDisabled {
		t.Fatalf("list must reflect the patched tester_disabled flag: %+v", listing.Items)
	}
}

func TestAdminRepositoriesEnableIncludesLabelSyncOnlyOnEnable(t *testing.T) {
	ensurer := &adminRepoLabelEnsurerStub{result: registeredrepo.LabelSyncResult{
		Created:  []string{"developer-agent", "reviewer-agent"},
		Existing: []string{},
	}}
	router := newRepositoryRouterWithLabelEnsurer(t, nil, ensurer)
	created := performAdminRepositoryJSON(t, router, http.MethodPost, "/api/admin/repositories", map[string]any{
		"display_name": "Coordinator", "path_with_namespace": "group/coordinator",
		"provider": "gitlab", "base_url": "https://gitlab.example.com", "token": "repo-token-value",
		"token_scope_attested": true, "webhook_secret": "hook-secret-a",
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("create %d %s", created.Code, created.Body.String())
	}
	var repository struct {
		RepositoryID string `json:"repository_id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &repository); err != nil {
		t.Fatal(err)
	}

	enabled := performAdminRepositoryJSON(t, router, http.MethodPost, "/api/admin/repositories/"+repository.RepositoryID+"/enable", nil)
	if enabled.Code != http.StatusOK {
		t.Fatalf("enable %d %s", enabled.Code, enabled.Body.String())
	}
	var enabledBody struct {
		Status    string `json:"status"`
		LabelSync *struct {
			Created  []string `json:"created"`
			Existing []string `json:"existing"`
		} `json:"label_sync"`
	}
	if err := json.Unmarshal(enabled.Body.Bytes(), &enabledBody); err != nil {
		t.Fatal(err)
	}
	if enabledBody.Status != "enabled" || enabledBody.LabelSync == nil {
		t.Fatalf("enable body = %s", enabled.Body.String())
	}
	if len(enabledBody.LabelSync.Created) != 2 || enabledBody.LabelSync.Created[0] != "developer-agent" || enabledBody.LabelSync.Created[1] != "reviewer-agent" {
		t.Fatalf("created = %#v", enabledBody.LabelSync.Created)
	}
	if enabledBody.LabelSync.Existing == nil || len(enabledBody.LabelSync.Existing) != 0 {
		t.Fatalf("existing = %#v, want JSON empty array", enabledBody.LabelSync.Existing)
	}

	for _, tc := range []struct {
		name   string
		method string
		path   string
		body   any
	}{
		{name: "get", method: http.MethodGet, path: "/api/admin/repositories/" + repository.RepositoryID},
		{name: "list", method: http.MethodGet, path: "/api/admin/repositories"},
		{name: "patch", method: http.MethodPatch, path: "/api/admin/repositories/" + repository.RepositoryID, body: map[string]any{"display_name": "Renamed"}},
		{name: "disable", method: http.MethodPost, path: "/api/admin/repositories/" + repository.RepositoryID + "/disable"},
	} {
		resp := performAdminRepositoryJSON(t, router, tc.method, tc.path, tc.body)
		if resp.Code != http.StatusOK {
			t.Fatalf("%s status %d body %s", tc.name, resp.Code, resp.Body.String())
		}
		if strings.Contains(resp.Body.String(), "label_sync") {
			t.Fatalf("%s response must omit label_sync: %s", tc.name, resp.Body.String())
		}
	}
}

func TestAdminRepositoriesEnableLabelSyncFailureReturns502(t *testing.T) {
	ensurer := &adminRepoLabelEnsurerStub{err: fmt.Errorf("sync required label failed with token repo-token-value")}
	router := newRepositoryRouterWithLabelEnsurer(t, nil, ensurer)
	created := performAdminRepositoryJSON(t, router, http.MethodPost, "/api/admin/repositories", map[string]any{
		"display_name": "Coordinator", "path_with_namespace": "group/coordinator",
		"provider": "gitlab", "base_url": "https://gitlab.example.com", "token": "repo-token-value",
		"token_scope_attested": true, "webhook_secret": "hook-secret-a",
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("create %d %s", created.Code, created.Body.String())
	}
	var repository struct {
		RepositoryID string `json:"repository_id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &repository); err != nil {
		t.Fatal(err)
	}

	enabled := performAdminRepositoryJSON(t, router, http.MethodPost, "/api/admin/repositories/"+repository.RepositoryID+"/enable", nil)
	if enabled.Code != http.StatusBadGateway {
		t.Fatalf("enable label failure status = %d, want 502: %s", enabled.Code, enabled.Body.String())
	}
	if !strings.Contains(enabled.Body.String(), `"code":"label_sync_failed"`) {
		t.Fatalf("missing label_sync_failed code: %s", enabled.Body.String())
	}
	if strings.Contains(enabled.Body.String(), "internal_error") {
		t.Fatalf("must not fall back to internal_error: %s", enabled.Body.String())
	}
	if strings.Contains(enabled.Body.String(), "repo-token-value") {
		t.Fatalf("token leaked in response: %s", enabled.Body.String())
	}

	fetched := performAdminRepositoryJSON(t, router, http.MethodGet, "/api/admin/repositories/"+repository.RepositoryID, nil)
	if fetched.Code != http.StatusOK {
		t.Fatalf("get %d %s", fetched.Code, fetched.Body.String())
	}
	var body struct {
		Status                 string `json:"status"`
		LastConfigurationError string `json:"last_configuration_error"`
	}
	if err := json.Unmarshal(fetched.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Status != "configuring" {
		t.Fatalf("status = %q, want previous configuring", body.Status)
	}
	if strings.Contains(body.LastConfigurationError, "repo-token-value") || !strings.Contains(body.LastConfigurationError, "***") {
		t.Fatalf("last_configuration_error = %q, want redacted sync error", body.LastConfigurationError)
	}
}
