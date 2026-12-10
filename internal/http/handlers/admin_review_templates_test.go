package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"sdlc-coordinator/internal/controlplane"
	"sdlc-coordinator/internal/registeredrepo"
	"sdlc-coordinator/internal/reviewtemplate"
	"sdlc-coordinator/internal/reviewtemplate/skillfile"
	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/tenantdb"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type reviewTemplateSwitchStub struct {
	enabled     bool
	err         error
	setCalls    int
	lastEnabled bool
}

func (stub *reviewTemplateSwitchStub) ReviewTemplatesEnabled(context.Context) (bool, error) {
	return stub.enabled, stub.err
}

func (stub *reviewTemplateSwitchStub) SetReviewTemplatesEnabled(_ context.Context, actor *controlplane.Actor, enabled bool) error {
	if actor == nil {
		return controlplane.ErrForbidden
	}
	stub.setCalls++
	stub.lastEnabled = enabled
	stub.enabled = enabled
	return nil
}

func openReviewTemplateHTTPDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "tenant.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	if err := reviewtemplate.NewStore(db).Migrate(); err != nil {
		t.Fatalf("migrate review templates: %v", err)
	}
	if err := registeredrepo.NewStore(db).Migrate(); err != nil {
		t.Fatalf("migrate repositories: %v", err)
	}
	return db
}

func newReviewTemplateHTTPRouter(t *testing.T, db *gorm.DB, stub *reviewTemplateSwitchStub) *gin.Engine {
	t.Helper()
	router := gin.New()
	router.Use(BrowserLocale())
	router.Use(func(c *gin.Context) {
		setTenantStore(c, &tenantdb.Store{DB: db})
		c.Set(cpSessionKey, &controlplane.SessionInfo{
			User:            &controlplane.User{ID: 1, Username: "admin"},
			EffectiveTenant: &controlplane.Tenant{ID: 2, Status: controlplane.TenantStatusActive},
			EffectiveRole:   controlplane.RoleTenantAdmin,
		})
		c.Set(cpActorKey, &controlplane.Actor{ID: 1, Username: "admin"})
	})
	group := router.Group("/api/admin")
	builtins := reviewtemplate.NewBuiltinResolver()
	templateHandler := NewAdminReviewTemplateHandler(stub)
	templateHandler.SetBuiltinResolver(builtins)
	templateHandler.RegisterRoutes(group)
	repoService := registeredrepo.NewService(registeredrepo.NewStore(db), nil, nil)
	repoService.WithProbeFactory(func(string) registeredrepo.ProjectProbe { return repoProbeStub{} })
	repoHandler := NewAdminRepositoryHandler(repoService)
	repoHandler.SetReviewTemplatesSwitch(stub)
	repoHandler.SetBuiltinReviewTemplates(builtins)
	repoHandler.RegisterRoutes(group)
	return router
}

func performReviewTemplateJSON(t *testing.T, router http.Handler, method, path string, body any) *httptest.ResponseRecorder {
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

func templateCreateBody(name string) map[string]any {
	return map[string]any{
		"name":        name,
		"description": "样例",
		"files": []map[string]string{
			{"path": "SKILL.md", "content": "# Review\n\n见 [清单](reference/checklist.md)。\n"},
			{"path": "reference/checklist.md", "content": "# 清单\n"},
		},
	}
}

func decodeTemplateResponse(t *testing.T, response *httptest.ResponseRecorder) (string, int) {
	t.Helper()
	var payload struct {
		TemplateID      string `json:"template_id"`
		CurrentRevision int    `json:"current_revision"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode template response: %v: %s", err, response.Body.String())
	}
	return payload.TemplateID, payload.CurrentRevision
}

func TestReviewTemplateCreateAcceptsArbitrarySkillDirectories(t *testing.T) {
	db := openReviewTemplateHTTPDB(t)
	stub := &reviewTemplateSwitchStub{enabled: true}
	router := newReviewTemplateHTTPRouter(t, db, stub)

	created := performReviewTemplateJSON(t, router, http.MethodPost, "/api/admin/review-templates", map[string]any{
		"name":        "Robustness",
		"description": "样例",
		"files": []map[string]string{
			{"path": "SKILL.md", "content": "# Review\n\n见 [清单](references/checklist.md) 与 [脚本](scripts/run.sh)。\n"},
			{"path": "references/checklist.md", "content": "# 清单\n"},
			{"path": "scripts/run.sh", "content": "echo hi\n"},
			{"path": "agents/openai.yaml", "content": "interface: {}\n"},
		},
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", created.Code, created.Body.String())
	}
	templateID, _ := decodeTemplateResponse(t, created)
	detail := performReviewTemplateJSON(t, router, http.MethodGet, "/api/admin/review-templates/"+templateID, nil)
	if detail.Code != http.StatusOK ||
		!strings.Contains(detail.Body.String(), "references/checklist.md") ||
		!strings.Contains(detail.Body.String(), "scripts/run.sh") ||
		!strings.Contains(detail.Body.String(), "agents/openai.yaml") {
		t.Fatalf("detail = %d: %s", detail.Code, detail.Body.String())
	}

	rejected := performReviewTemplateJSON(t, router, http.MethodPost, "/api/admin/review-templates", map[string]any{
		"name":        "Junk",
		"description": "样例",
		"files": []map[string]string{
			{"path": "SKILL.md", "content": "# Review\n"},
			{"path": "node_modules/x.js", "content": "x\n"},
		},
	})
	if rejected.Code != http.StatusUnprocessableEntity || !strings.Contains(rejected.Body.String(), "node_modules/x.js") {
		t.Fatalf("junk create = %d: %s", rejected.Code, rejected.Body.String())
	}
}

func TestReviewTemplateRoutesFollowSwitch(t *testing.T) {
	db := openReviewTemplateHTTPDB(t)
	stub := &reviewTemplateSwitchStub{enabled: false}
	router := newReviewTemplateHTTPRouter(t, db, stub)

	if response := performReviewTemplateJSON(t, router, http.MethodGet, "/api/admin/review-templates", nil); response.Code != http.StatusNotFound {
		t.Fatalf("list while disabled = %d, want 404", response.Code)
	}
	if response := performReviewTemplateJSON(t, router, http.MethodPost, "/api/admin/review-templates", templateCreateBody("Off")); response.Code != http.StatusNotFound {
		t.Fatalf("create while disabled = %d, want 404", response.Code)
	}

	stub.err = context.DeadlineExceeded
	if response := performReviewTemplateJSON(t, router, http.MethodGet, "/api/admin/review-templates", nil); response.Code != http.StatusServiceUnavailable {
		t.Fatalf("list while switch unreadable = %d, want 503", response.Code)
	}
	stub.err = nil
	stub.enabled = true

	created := performReviewTemplateJSON(t, router, http.MethodPost, "/api/admin/review-templates", templateCreateBody("Go 代码审查"))
	if created.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", created.Code, created.Body.String())
	}
	templateID, revision := decodeTemplateResponse(t, created)
	if templateID == "" || revision != 1 {
		t.Fatalf("created template = %q revision %d", templateID, revision)
	}

	listed := performReviewTemplateJSON(t, router, http.MethodGet, "/api/admin/review-templates", nil)
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), templateID) {
		t.Fatalf("list = %d: %s", listed.Code, listed.Body.String())
	}
	detail := performReviewTemplateJSON(t, router, http.MethodGet, "/api/admin/review-templates/"+templateID, nil)
	if detail.Code != http.StatusOK || !strings.Contains(detail.Body.String(), "reference/checklist.md") {
		t.Fatalf("detail = %d: %s", detail.Code, detail.Body.String())
	}

	update := performReviewTemplateJSON(t, router, http.MethodPut, "/api/admin/review-templates/"+templateID, map[string]any{
		"base_revision": 1,
		"name":          "Go 代码审查",
		"files": []map[string]string{
			{"path": "SKILL.md", "content": "# Review v2\n"},
		},
	})
	if update.Code != http.StatusOK {
		t.Fatalf("update = %d: %s", update.Code, update.Body.String())
	}
	if _, nextRevision := decodeTemplateResponse(t, update); nextRevision != 2 {
		t.Fatalf("updated revision = %d, want 2", nextRevision)
	}
	stale := performReviewTemplateJSON(t, router, http.MethodPut, "/api/admin/review-templates/"+templateID, map[string]any{
		"base_revision": 1,
		"name":          "Go 代码审查",
		"files":         []map[string]string{{"path": "SKILL.md", "content": "# stale\n"}},
	})
	if stale.Code != http.StatusConflict || !strings.Contains(stale.Body.String(), "revision_conflict") {
		t.Fatalf("stale update = %d: %s", stale.Code, stale.Body.String())
	}

	if response := performReviewTemplateJSON(t, router, http.MethodGet, "/api/admin/review-templates/"+templateID+"/preview", nil); response.Code != http.StatusOK ||
		!strings.Contains(response.Body.String(), "review-skills/") {
		t.Fatalf("preview = %d: %s", response.Code, response.Body.String())
	}
	if response := performReviewTemplateJSON(t, router, http.MethodGet, "/api/admin/review-templates/"+templateID+"/repositories", nil); response.Code != http.StatusOK {
		t.Fatalf("repositories = %d: %s", response.Code, response.Body.String())
	}
	if response := performReviewTemplateJSON(t, router, http.MethodPost, "/api/admin/review-templates/"+templateID+"/archive", nil); response.Code != http.StatusOK {
		t.Fatalf("archive = %d: %s", response.Code, response.Body.String())
	}
	archivedPreview := performReviewTemplateJSON(t, router, http.MethodGet, "/api/admin/review-templates/"+templateID+"/preview", nil)
	if archivedPreview.Code != http.StatusOK || !strings.Contains(archivedPreview.Body.String(), "review-skills/") {
		t.Fatalf("archived preview = %d: %s", archivedPreview.Code, archivedPreview.Body.String())
	}
	if response := performReviewTemplateJSON(t, router, http.MethodPost, "/api/admin/review-templates/"+templateID+"/restore", nil); response.Code != http.StatusOK {
		t.Fatalf("restore = %d: %s", response.Code, response.Body.String())
	}
	duplicate := performReviewTemplateJSON(t, router, http.MethodPost, "/api/admin/review-templates/"+templateID+"/duplicate", map[string]any{"name": "Copy"})
	if duplicate.Code != http.StatusCreated {
		t.Fatalf("duplicate = %d: %s", duplicate.Code, duplicate.Body.String())
	}

	enabled := performReviewTemplateJSON(t, router, http.MethodPut, "/api/admin/configuration/review-templates", map[string]any{"enabled": true})
	if enabled.Code != http.StatusOK || stub.setCalls != 1 || !stub.lastEnabled {
		t.Fatalf("switch write = %d calls=%d enabled=%v: %s", enabled.Code, stub.setCalls, stub.lastEnabled, enabled.Body.String())
	}
}

func TestReviewTemplateWriteRejectsOversizedBody(t *testing.T) {
	db := openReviewTemplateHTTPDB(t)
	router := newReviewTemplateHTTPRouter(t, db, &reviewTemplateSwitchStub{enabled: true})

	oversized := `{"name":"` + strings.Repeat("a", (8<<20)+1) + `","files":[]}`
	request := httptest.NewRequest(http.MethodPost, "/api/admin/review-templates", strings.NewReader(oversized))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusRequestEntityTooLarge || !strings.Contains(response.Body.String(), "request_too_large") {
		t.Fatalf("oversized template body = %d: %s", response.Code, response.Body.String())
	}
}

func TestReviewTemplateMountedRepositoriesTenantScope(t *testing.T) {
	dbA := openReviewTemplateHTTPDB(t)
	dbB := openReviewTemplateHTTPDB(t)
	serviceA := reviewtemplate.NewService(dbA)
	serviceB := reviewtemplate.NewService(dbB)
	ctx := context.Background()
	templateA, err := serviceA.Create(ctx, "admin", reviewtemplate.TemplateInput{Name: "A", Files: []skillfile.File{{Path: "SKILL.md", Content: "# A\n"}}})
	if err != nil {
		t.Fatalf("create A: %v", err)
	}
	templateB, err := serviceB.Create(ctx, "admin", reviewtemplate.TemplateInput{Name: "B", Files: []skillfile.File{{Path: "SKILL.md", Content: "# B\n"}}})
	if err != nil {
		t.Fatalf("create B: %v", err)
	}
	repoA := &registeredrepo.RegisteredRepository{
		RepositoryID: "repo_a", DisplayName: "A repo", Provider: "gitlab", BaseURL: "https://gitlab.example.com",
		PathWithNamespace: "group/a", Status: registeredrepo.StatusEnabled, ReviewTemplateID: templateA.TemplateID,
	}
	repoB := &registeredrepo.RegisteredRepository{
		RepositoryID: "repo_b", DisplayName: "B repo", Provider: "gitlab", BaseURL: "https://gitlab.example.com",
		PathWithNamespace: "group/b", Status: registeredrepo.StatusEnabled, ReviewTemplateID: templateB.TemplateID,
	}
	if err := registeredrepo.NewStore(dbA).Create(ctx, repoA); err != nil {
		t.Fatalf("create repo A: %v", err)
	}
	if err := registeredrepo.NewStore(dbB).Create(ctx, repoB); err != nil {
		t.Fatalf("create repo B: %v", err)
	}

	stub := &reviewTemplateSwitchStub{enabled: true}
	routerA := newReviewTemplateHTTPRouter(t, dbA, stub)
	response := performReviewTemplateJSON(t, routerA, http.MethodGet, "/api/admin/review-templates/"+templateA.TemplateID+"/repositories", nil)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "repo_a") || strings.Contains(response.Body.String(), "repo_b") {
		t.Fatalf("tenant A repositories = %d: %s", response.Code, response.Body.String())
	}
	foreign := performReviewTemplateJSON(t, routerA, http.MethodGet, "/api/admin/review-templates/"+templateB.TemplateID+"/repositories", nil)
	if foreign.Code != http.StatusNotFound {
		t.Fatalf("foreign template id = %d, want 404: %s", foreign.Code, foreign.Body.String())
	}
}

func TestRepositoryPatchPreservesArchivedMount(t *testing.T) {
	db := openReviewTemplateHTTPDB(t)
	stub := &reviewTemplateSwitchStub{enabled: true}
	router := newReviewTemplateHTTPRouter(t, db, stub)
	service := reviewtemplate.NewService(db)
	ctx := context.Background()

	published, err := service.Create(ctx, "admin", reviewtemplate.TemplateInput{Name: "Published", Files: []skillfile.File{{Path: "SKILL.md", Content: "# Published\n"}}})
	if err != nil {
		t.Fatalf("create published: %v", err)
	}
	archived, err := service.Create(ctx, "admin", reviewtemplate.TemplateInput{Name: "Archived", Files: []skillfile.File{{Path: "SKILL.md", Content: "# Archived\n"}}})
	if err != nil {
		t.Fatalf("create archived: %v", err)
	}
	if err := service.Archive(ctx, "admin", archived.TemplateID); err != nil {
		t.Fatalf("archive: %v", err)
	}
	repo := &registeredrepo.RegisteredRepository{
		RepositoryID: "repo_keep", DisplayName: "Keep", Provider: "gitlab", BaseURL: "https://gitlab.example.com",
		PathWithNamespace: "group/keep", Status: registeredrepo.StatusEnabled, ReviewTemplateID: published.TemplateID,
	}
	if err := registeredrepo.NewStore(db).Create(ctx, repo); err != nil {
		t.Fatalf("create repo: %v", err)
	}
	if err := service.Archive(ctx, "admin", published.TemplateID); err != nil {
		t.Fatalf("archive mounted template: %v", err)
	}

	patched := performReviewTemplateJSON(t, router, http.MethodPatch, "/api/admin/repositories/repo_keep", map[string]any{"display_name": "Renamed"})
	if patched.Code != http.StatusOK || !strings.Contains(patched.Body.String(), published.TemplateID) {
		t.Fatalf("unrelated patch = %d: %s", patched.Code, patched.Body.String())
	}

	rejected := performReviewTemplateJSON(t, router, http.MethodPatch, "/api/admin/repositories/repo_keep", map[string]any{"review_template_id": archived.TemplateID})
	if rejected.Code != http.StatusConflict || !strings.Contains(rejected.Body.String(), "review_template_archived") {
		t.Fatalf("new archived mount = %d: %s", rejected.Code, rejected.Body.String())
	}

	unbound := performReviewTemplateJSON(t, router, http.MethodPatch, "/api/admin/repositories/repo_keep", map[string]any{"review_template_id": ""})
	if unbound.Code != http.StatusOK {
		t.Fatalf("unbind = %d: %s", unbound.Code, unbound.Body.String())
	}
	var payload struct {
		ReviewTemplateID string `json:"review_template_id"`
	}
	if err := json.Unmarshal(unbound.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload.ReviewTemplateID != "" {
		t.Fatalf("review_template_id = %q, want empty", payload.ReviewTemplateID)
	}
}

func TestRepositoryMountChangeRequiresEnabledSwitch(t *testing.T) {
	db := openReviewTemplateHTTPDB(t)
	stub := &reviewTemplateSwitchStub{enabled: false}
	router := newReviewTemplateHTTPRouter(t, db, stub)
	service := reviewtemplate.NewService(db)
	ctx := context.Background()
	published, err := service.Create(ctx, "admin", reviewtemplate.TemplateInput{Name: "Published", Files: []skillfile.File{{Path: "SKILL.md", Content: "# Published\n"}}})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	repo := &registeredrepo.RegisteredRepository{
		RepositoryID: "repo_off", DisplayName: "Off", Provider: "gitlab", BaseURL: "https://gitlab.example.com",
		PathWithNamespace: "group/off", Status: registeredrepo.StatusEnabled,
	}
	if err := registeredrepo.NewStore(db).Create(ctx, repo); err != nil {
		t.Fatalf("create repo: %v", err)
	}

	rejected := performReviewTemplateJSON(t, router, http.MethodPatch, "/api/admin/repositories/repo_off", map[string]any{"review_template_id": published.TemplateID})
	if rejected.Code != http.StatusBadRequest || !strings.Contains(rejected.Body.String(), "review_templates_disabled") {
		t.Fatalf("mount while disabled = %d: %s", rejected.Code, rejected.Body.String())
	}
	allowed := performReviewTemplateJSON(t, router, http.MethodPatch, "/api/admin/repositories/repo_off", map[string]any{"display_name": "Still editable"})
	if allowed.Code != http.StatusOK {
		t.Fatalf("unrelated patch while disabled = %d: %s", allowed.Code, allowed.Body.String())
	}

	stub.err = context.DeadlineExceeded
	unavailable := performReviewTemplateJSON(t, router, http.MethodPatch, "/api/admin/repositories/repo_off", map[string]any{"review_template_id": published.TemplateID})
	if unavailable.Code != http.StatusServiceUnavailable {
		t.Fatalf("mount while switch unreadable = %d, want 503: %s", unavailable.Code, unavailable.Body.String())
	}
}

func TestBuiltinTemplateVisibleAndCopiedToTenant(t *testing.T) {
	db := openReviewTemplateHTTPDB(t)
	stub := &reviewTemplateSwitchStub{enabled: true}
	router := newReviewTemplateHTTPRouter(t, db, stub)

	listed := performReviewTemplateJSON(t, router, http.MethodGet, "/api/admin/review-templates", nil)
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), reviewtemplate.BuiltinGoCodeReview) {
		t.Fatalf("list = %d: %s", listed.Code, listed.Body.String())
	}
	if strings.Contains(listed.Body.String(), "0001-01-01") {
		t.Fatalf("builtin list must omit zero updated_at: %s", listed.Body.String())
	}
	detail := performReviewTemplateJSON(t, router, http.MethodGet, "/api/admin/review-templates/"+reviewtemplate.BuiltinGoCodeReview, nil)
	if detail.Code != http.StatusOK || !strings.Contains(detail.Body.String(), "结论映射") || !strings.Contains(detail.Body.String(), "builtin") {
		t.Fatalf("builtin detail = %d: %s", detail.Code, detail.Body.String())
	}
	if strings.Contains(detail.Body.String(), "0001-01-01") {
		t.Fatalf("builtin detail must omit zero timestamps: %s", detail.Body.String())
	}
	if response := performReviewTemplateJSON(t, router, http.MethodGet, "/api/admin/review-templates/"+reviewtemplate.BuiltinGoCodeReview+"/repositories", nil); response.Code != http.StatusOK {
		t.Fatalf("builtin repositories = %d: %s", response.Code, response.Body.String())
	}

	copied := performReviewTemplateJSON(t, router, http.MethodPost, "/api/admin/review-templates/"+reviewtemplate.BuiltinGoCodeReview+"/duplicate", map[string]any{"name": "我的 Go 审查"})
	if copied.Code != http.StatusCreated {
		t.Fatalf("duplicate builtin = %d: %s", copied.Code, copied.Body.String())
	}
	copiedID, _ := decodeTemplateResponse(t, copied)
	if copiedID == "" || strings.HasPrefix(copiedID, "builtin:") {
		t.Fatalf("copied template id = %q", copiedID)
	}

	repo := &registeredrepo.RegisteredRepository{
		RepositoryID: "repo_builtin", DisplayName: "Builtin repo", Provider: "gitlab",
		BaseURL: "https://gitlab.example.com", PathWithNamespace: "group/builtin",
		Status: registeredrepo.StatusEnabled,
	}
	if err := registeredrepo.NewStore(db).Create(context.Background(), repo); err != nil {
		t.Fatalf("seed repo: %v", err)
	}
	mounted := performReviewTemplateJSON(t, router, http.MethodPatch, "/api/admin/repositories/repo_builtin", map[string]any{"review_template_id": reviewtemplate.BuiltinGoCodeReview})
	if mounted.Code != http.StatusOK || !strings.Contains(mounted.Body.String(), reviewtemplate.BuiltinGoCodeReview) {
		t.Fatalf("mount builtin = %d: %s", mounted.Code, mounted.Body.String())
	}
}

func TestReviewTemplateDisabledLocaleKeepsStatus(t *testing.T) {
	db := openReviewTemplateHTTPDB(t)
	router := newReviewTemplateHTTPRouter(t, db, &reviewTemplateSwitchStub{enabled: false})
	cases := []struct {
		header  string
		message string
	}{
		{header: "", message: "审查模板功能未开启"},
		{header: "en", message: "Review templates are disabled."},
	}
	for _, testCase := range cases {
		request := httptest.NewRequest(http.MethodGet, "/api/admin/review-templates", nil)
		if testCase.header != "" {
			request.Header.Set("Accept-Language", testCase.header)
		}
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("%q status = %d body=%s", testCase.header, recorder.Code, recorder.Body.String())
		}
		var payload struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if payload.Error.Code != "review_templates_disabled" || payload.Error.Message != testCase.message {
			t.Fatalf("%q error = %#v", testCase.header, payload.Error)
		}
	}
}
