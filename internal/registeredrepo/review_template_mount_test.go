package registeredrepo

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"sdlc-coordinator/internal/adapters/github"
	"sdlc-coordinator/internal/model"

	"gorm.io/gorm"
)

type mountSwitchStub struct {
	enabled bool
	err     error
	calls   int
}

func (stub *mountSwitchStub) ReviewTemplatesEnabled(context.Context) (bool, error) {
	stub.calls++
	return stub.enabled, stub.err
}

type mountGuardStub struct {
	err      error
	calls    int
	targets  []string
	currents []string
}

func (stub *mountGuardStub) GuardReviewTemplateMount(_ context.Context, _ *gorm.DB, templateID, currentMount string) error {
	stub.calls++
	stub.targets = append(stub.targets, templateID)
	stub.currents = append(stub.currents, currentMount)
	return stub.err
}

func mountCreateRequest(path, templateID string) CreateRequest {
	return CreateRequest{
		DisplayName:        path,
		PathWithNamespace:  path,
		Provider:           "gitlab",
		BaseURL:            "https://gitlab.example.com",
		Token:              "token",
		TokenScopeAttested: true,
		WebhookSecret:      "secret",
		ReviewTemplateID:   templateID,
	}
}

func TestCreateMountValidatedInWriteTransaction(t *testing.T) {
	svc, probe := newServiceWithProbe(t)
	gate := &mountSwitchStub{enabled: true}
	guard := &mountGuardStub{}
	svc.SetReviewTemplatesSwitch(gate)
	svc.SetReviewTemplateMountGuard(guard)

	view, err := svc.Create(context.Background(), mountCreateRequest("group/mounted", "rtpl_one"))
	if err != nil {
		t.Fatalf("create mounted: %v", err)
	}
	if view.ReviewTemplateID != "rtpl_one" {
		t.Fatalf("review_template_id = %q", view.ReviewTemplateID)
	}
	if probe.calls != 1 {
		t.Fatalf("probe calls = %d, want 1", probe.calls)
	}
	if guard.calls != 1 || guard.targets[0] != "rtpl_one" || guard.currents[0] != "" {
		t.Fatalf("guard calls = %d targets=%v currents=%v", guard.calls, guard.targets, guard.currents)
	}
}

func TestCreateMountGuardFailureLeavesNoRow(t *testing.T) {
	svc, _ := newServiceWithProbe(t)
	svc.SetReviewTemplatesSwitch(&mountSwitchStub{enabled: true})
	guardErr := errors.New("template archived")
	svc.SetReviewTemplateMountGuard(&mountGuardStub{err: guardErr})

	_, err := svc.Create(context.Background(), mountCreateRequest("group/rejected", "rtpl_archived"))
	if !errors.Is(err, guardErr) {
		t.Fatalf("create err = %v, want guard error", err)
	}
	if _, err := svc.store.first(context.Background(), "path_with_namespace = ?", "group/rejected"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("repository row survived rejected mount: %v", err)
	}
}

func TestCreateMountRejectedWhenSwitchOffOrUnreadable(t *testing.T) {
	svc, _ := newServiceWithProbe(t)
	gate := &mountSwitchStub{enabled: false}
	svc.SetReviewTemplatesSwitch(gate)
	guard := &mountGuardStub{}
	svc.SetReviewTemplateMountGuard(guard)

	if _, err := svc.Create(context.Background(), mountCreateRequest("group/off", "rtpl_one")); !errors.Is(err, ErrReviewTemplatesDisabled) {
		t.Fatalf("disabled create err = %v", err)
	}
	if guard.calls != 0 {
		t.Fatalf("guard ran while switch off")
	}

	gate.err = errors.New("control plane down")
	if _, err := svc.Create(context.Background(), mountCreateRequest("group/unreadable", "rtpl_one")); !errors.Is(err, ErrReviewTemplatesUnavailable) {
		t.Fatalf("unreadable create err = %v", err)
	}
}

func TestPatchMountChangeSemantics(t *testing.T) {
	svc, _ := newServiceWithProbe(t)
	gate := &mountSwitchStub{enabled: true}
	svc.SetReviewTemplatesSwitch(gate)
	guard := &mountGuardStub{}
	svc.SetReviewTemplateMountGuard(guard)
	ctx := context.Background()

	repo := &RegisteredRepository{
		DisplayName: "Mounted", Provider: "gitlab", BaseURL: "https://gitlab.example.com",
		PathWithNamespace: "group/patch", Status: StatusEnabled, ReviewTemplateID: "rtpl_old",
	}
	if err := svc.store.Create(ctx, repo); err != nil {
		t.Fatalf("seed repo: %v", err)
	}

	if _, err := svc.Patch(ctx, repo.RepositoryID, PatchRequest{}); err != nil {
		t.Fatalf("nil template id patch: %v", err)
	}
	if gate.calls != 0 || guard.calls != 0 {
		t.Fatalf("nil template id touched the gate: switch=%d guard=%d", gate.calls, guard.calls)
	}

	same := "rtpl_old"
	if _, err := svc.Patch(ctx, repo.RepositoryID, PatchRequest{ReviewTemplateID: &same}); err != nil {
		t.Fatalf("same template id patch: %v", err)
	}
	if gate.calls != 0 || guard.calls != 0 {
		t.Fatalf("same template id touched the gate: switch=%d guard=%d", gate.calls, guard.calls)
	}

	next := "rtpl_new"
	view, err := svc.Patch(ctx, repo.RepositoryID, PatchRequest{ReviewTemplateID: &next})
	if err != nil {
		t.Fatalf("mount change: %v", err)
	}
	if view.ReviewTemplateID != "rtpl_new" {
		t.Fatalf("review_template_id = %q", view.ReviewTemplateID)
	}
	if guard.calls != 1 || guard.targets[0] != "rtpl_new" || guard.currents[0] != "rtpl_old" {
		t.Fatalf("guard calls = %d targets=%v currents=%v", guard.calls, guard.targets, guard.currents)
	}

	guard.err = errors.New("template archived")
	archived := "rtpl_archived"
	if _, err := svc.Patch(ctx, repo.RepositoryID, PatchRequest{ReviewTemplateID: &archived}); !errors.Is(err, guard.err) {
		t.Fatalf("rejected mount change err = %v", err)
	}
	stored, err := svc.store.Get(ctx, repo.RepositoryID)
	if err != nil {
		t.Fatalf("reload repo: %v", err)
	}
	if stored.ReviewTemplateID != "rtpl_new" {
		t.Fatalf("stored mount = %q after rejected change", stored.ReviewTemplateID)
	}

	guard.err = nil
	empty := ""
	if _, err := svc.Patch(ctx, repo.RepositoryID, PatchRequest{ReviewTemplateID: &empty}); err != nil {
		t.Fatalf("unbind: %v", err)
	}
	stored, err = svc.store.Get(ctx, repo.RepositoryID)
	if err != nil {
		t.Fatalf("reload repo after unbind: %v", err)
	}
	if stored.ReviewTemplateID != "" {
		t.Fatalf("stored mount = %q after unbind", stored.ReviewTemplateID)
	}
}

func TestUpdatePreservingMountRejectsConcurrentMountChange(t *testing.T) {
	svc, _ := newServiceWithProbe(t)
	ctx := context.Background()
	repo := &RegisteredRepository{
		DisplayName: "Mounted", Provider: "gitlab", BaseURL: "https://gitlab.example.com",
		PathWithNamespace: "group/concurrent", Status: StatusEnabled, ReviewTemplateID: "rtpl_old",
	}
	if err := svc.store.Create(ctx, repo); err != nil {
		t.Fatalf("seed repo: %v", err)
	}
	stale := *repo

	concurrent, err := svc.store.Get(ctx, repo.RepositoryID)
	if err != nil {
		t.Fatalf("reload repo: %v", err)
	}
	concurrent.ReviewTemplateID = "rtpl_new"
	if err := svc.store.Update(ctx, concurrent); err != nil {
		t.Fatalf("concurrent mount update: %v", err)
	}

	if err := svc.store.UpdatePreservingMount(ctx, &stale, "rtpl_old", nil); !errors.Is(err, ErrReviewTemplateMountChanged) {
		t.Fatalf("stale save err = %v, want %v", err, ErrReviewTemplateMountChanged)
	}
	stored, err := svc.store.Get(ctx, repo.RepositoryID)
	if err != nil {
		t.Fatalf("reload repo after stale save: %v", err)
	}
	if stored.ReviewTemplateID != "rtpl_new" || stored.DisplayName != "Mounted" {
		t.Fatalf("stale save changed repository: %+v", stored)
	}
}

func TestPatchMountChangeRejectedWhenSwitchOff(t *testing.T) {
	svc, _ := newServiceWithProbe(t)
	gate := &mountSwitchStub{enabled: false}
	svc.SetReviewTemplatesSwitch(gate)
	svc.SetReviewTemplateMountGuard(&mountGuardStub{})
	ctx := context.Background()
	repo := &RegisteredRepository{
		DisplayName: "Off", Provider: "gitlab", BaseURL: "https://gitlab.example.com",
		PathWithNamespace: "group/off", Status: StatusEnabled,
	}
	if err := svc.store.Create(ctx, repo); err != nil {
		t.Fatalf("seed repo: %v", err)
	}
	target := "rtpl_one"
	if _, err := svc.Patch(ctx, repo.RepositoryID, PatchRequest{ReviewTemplateID: &target}); !errors.Is(err, ErrReviewTemplatesDisabled) {
		t.Fatalf("mount change while off err = %v", err)
	}
	display := "Renamed"
	if _, err := svc.Patch(ctx, repo.RepositoryID, PatchRequest{DisplayName: &display}); err != nil {
		t.Fatalf("unrelated patch while off: %v", err)
	}
}

// —— 挂载列并发保护：读仓行之后的异步段（探活/启停/身份回写）不拥有挂载列 —— /

// interleavingProbe 在平台探活回调里执行并发写，模拟探活窗口内另一管理员
// 的操作落库。
type interleavingProbe struct {
	ident ProjectIdentity
	err   error
	hook  func()
}

func (p *interleavingProbe) GetProject(context.Context, string, string, string) (ProjectIdentity, error) {
	if p.hook != nil {
		p.hook()
	}
	if p.err != nil {
		return ProjectIdentity{}, p.err
	}
	return p.ident, nil
}

type interleavingActivity struct {
	hook func(repositoryID string)
}

func (a interleavingActivity) HasActiveWork(_ context.Context, repositoryID string) (bool, error) {
	if a.hook != nil {
		a.hook(repositoryID)
	}
	return false, nil
}

// remountConcurrently 模拟另一管理员在本管理员的读取之后提交挂载变更。
func remountConcurrently(t *testing.T, svc *Service, repositoryID, expected, next string) {
	t.Helper()
	ctx := context.Background()
	fresh, err := svc.store.Get(ctx, repositoryID)
	if err != nil {
		t.Fatalf("reload repo: %v", err)
	}
	fresh.ReviewTemplateID = next
	if err := svc.store.UpdatePreservingMount(ctx, fresh, expected, nil); err != nil {
		t.Fatalf("concurrent mount change: %v", err)
	}
}

func seedMountedRepo(t *testing.T, svc *Service, path string) *RegisteredRepository {
	t.Helper()
	repo := &RegisteredRepository{
		DisplayName: "Mounted", Provider: "gitlab", BaseURL: "https://gitlab.example.com",
		PathWithNamespace: path, Token: "token", TokenScopeAttested: true, WebhookSecret: "secret",
		Status: StatusConfiguring, ReviewTemplateID: "rtpl_old",
	}
	if err := svc.store.Create(context.Background(), repo); err != nil {
		t.Fatalf("seed repo: %v", err)
	}
	return repo
}

func TestEnableDoesNotClobberConcurrentMountChange(t *testing.T) {
	svc, _ := newServiceWithProbe(t)
	ctx := context.Background()
	repo := seedMountedRepo(t, svc, "group/enable-race")
	probe := &interleavingProbe{
		ident: ProjectIdentity{ID: "24207", PathWithNamespace: "group/enable-race", DefaultBranch: "master"},
		hook:  func() { remountConcurrently(t, svc, repo.RepositoryID, "rtpl_old", "rtpl_new") },
	}
	svc.WithProbeFactory(func(string) ProjectProbe { return probe })

	if _, _, err := svc.Enable(ctx, repo.RepositoryID); err != nil {
		t.Fatalf("enable: %v", err)
	}
	stored, err := svc.store.Get(ctx, repo.RepositoryID)
	if err != nil {
		t.Fatalf("reload after enable: %v", err)
	}
	if stored.Status != StatusEnabled {
		t.Fatalf("status = %q, want enabled", stored.Status)
	}
	if stored.ReviewTemplateID != "rtpl_new" {
		t.Fatalf("enable rolled the concurrent mount back to %q, want rtpl_new", stored.ReviewTemplateID)
	}
}

func TestDisableDoesNotClobberConcurrentMountChange(t *testing.T) {
	svc, _ := newServiceWithProbe(t)
	ctx := context.Background()
	repo := seedMountedRepo(t, svc, "group/disable-race")
	repo.Status = StatusEnabled
	if err := svc.store.Update(ctx, repo); err != nil {
		t.Fatalf("seed enabled status: %v", err)
	}
	svc.activity = interleavingActivity{hook: func(string) {
		remountConcurrently(t, svc, repo.RepositoryID, "rtpl_old", "rtpl_new")
	}}

	if err := svc.Disable(ctx, repo.RepositoryID); err != nil {
		t.Fatalf("disable: %v", err)
	}
	stored, err := svc.store.Get(ctx, repo.RepositoryID)
	if err != nil {
		t.Fatalf("reload after disable: %v", err)
	}
	if stored.Status != StatusDisabled {
		t.Fatalf("status = %q, want disabled", stored.Status)
	}
	if stored.ReviewTemplateID != "rtpl_new" {
		t.Fatalf("disable rolled the concurrent mount back to %q, want rtpl_new", stored.ReviewTemplateID)
	}
}

func TestRefreshIdentityDoesNotClobberConcurrentMountChange(t *testing.T) {
	svc, _ := newServiceWithProbe(t)
	ctx := context.Background()
	repo := seedMountedRepo(t, svc, "group/probe-race")
	probe := &interleavingProbe{
		ident: ProjectIdentity{ID: "24207", PathWithNamespace: "group/probe-race", DefaultBranch: "master"},
		hook:  func() { remountConcurrently(t, svc, repo.RepositoryID, "rtpl_old", "rtpl_new") },
	}
	svc.WithProbeFactory(func(string) ProjectProbe { return probe })

	stale, err := svc.store.Get(ctx, repo.RepositoryID)
	if err != nil {
		t.Fatalf("reload repo: %v", err)
	}
	if err := svc.refreshIdentity(ctx, stale); err != nil {
		t.Fatalf("refresh identity: %v", err)
	}
	stored, err := svc.store.Get(ctx, repo.RepositoryID)
	if err != nil {
		t.Fatalf("reload after probe: %v", err)
	}
	if stored.CodeHostProjectID != "24207" {
		t.Fatalf("codehost_project_id = %q, want 24207", stored.CodeHostProjectID)
	}
	if stored.ReviewTemplateID != "rtpl_new" {
		t.Fatalf("identity refresh rolled the concurrent mount back to %q, want rtpl_new", stored.ReviewTemplateID)
	}
}

// claimLosingRouteIndex 在写穿时执行并发挂载变更后返回身份被抢占，触发
// Patch 的败者身份回写路径。
type claimLosingRouteIndex struct {
	hook func()
}

func (f *claimLosingRouteIndex) Upsert(context.Context, uint, RouteIndexEntry) error {
	if f.hook != nil {
		f.hook()
	}
	return ErrRouteIdentityClaimed
}

func (f *claimLosingRouteIndex) Delete(context.Context, RouteIndexEntry) error { return nil }

func (f *claimLosingRouteIndex) Lookup(context.Context, RouteIndexEntry) (uint, bool, error) {
	return 0, false, nil
}

func TestPatchLostRouteClaimKeepsConcurrentMountChange(t *testing.T) {
	svc, _ := newServiceWithProbe(t)
	ctx := context.Background()
	repo := seedMountedRepo(t, svc, "group/claim-race")
	repo.Status = StatusEnabled
	if err := svc.store.Update(ctx, repo); err != nil {
		t.Fatalf("seed enabled status: %v", err)
	}
	svc.SetRouteIndexSync(&claimLosingRouteIndex{hook: func() {
		remountConcurrently(t, svc, repo.RepositoryID, "rtpl_old", "rtpl_new")
	}}, 1)

	display := "Renamed"
	if _, err := svc.Patch(ctx, repo.RepositoryID, PatchRequest{DisplayName: &display}); !errors.Is(err, ErrRouteIdentityClaimed) {
		t.Fatalf("patch err = %v, want %v", err, ErrRouteIdentityClaimed)
	}
	stored, err := svc.store.Get(ctx, repo.RepositoryID)
	if err != nil {
		t.Fatalf("reload after patch: %v", err)
	}
	if stored.ReviewTemplateID != "rtpl_new" {
		t.Fatalf("lost-claim restore rolled the concurrent mount back to %q, want rtpl_new", stored.ReviewTemplateID)
	}
}

func TestWritebackAuthDemotionKeepsConcurrentMountChange(t *testing.T) {
	svc, _ := newServiceWithProbe(t)
	ctx := context.Background()
	repo := seedMountedRepo(t, svc, "group/writeback-race")
	repo.Status = StatusEnabled
	if err := svc.store.Update(ctx, repo); err != nil {
		t.Fatalf("seed enabled status: %v", err)
	}
	probe := &interleavingProbe{
		ident: ProjectIdentity{ID: "24207", PathWithNamespace: "group/writeback-race", DefaultBranch: "master"},
		err:   errors.New("probe: 401 unauthorized"),
		hook:  func() { remountConcurrently(t, svc, repo.RepositoryID, "rtpl_old", "rtpl_new") },
	}
	handler := NewWritebackAuthHandler(svc.store, nil).WithProbeFactory(func(string) ProjectProbe { return probe })

	var err error = &github.StatusError{StatusCode: http.StatusForbidden, Message: "forbidden"}
	if !handler.HandleWritebackFailure(ctx, &model.Task{RepositoryID: &repo.RepositoryID}, err) {
		t.Fatal("expected writeback degradation to run")
	}
	stored, err := svc.store.Get(ctx, repo.RepositoryID)
	if err != nil {
		t.Fatalf("reload after writeback demotion: %v", err)
	}
	if stored.Status != StatusConfiguring {
		t.Fatalf("status = %q, want configuring", stored.Status)
	}
	if stored.ReviewTemplateID != "rtpl_new" {
		t.Fatalf("writeback demotion rolled the concurrent mount back to %q, want rtpl_new", stored.ReviewTemplateID)
	}
}
