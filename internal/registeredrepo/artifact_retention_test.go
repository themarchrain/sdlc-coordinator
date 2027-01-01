package registeredrepo

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"sdlc-coordinator/internal/store"
)

func intPtr(value int) *int { return &value }

func newArtifactRetentionService(t *testing.T) (*Service, *fakeProbe) {
	t.Helper()
	name := strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())
	db, err := store.Open("file:artifact_retention_" + name + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	repoStore := NewStore(db)
	if err := repoStore.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	probe := &fakeProbe{ident: ProjectIdentity{ID: "24207", DefaultBranch: "main"}}
	svc := NewService(repoStore, nil, fakeActivity{})
	svc.WithProbeFactory(func(string) ProjectProbe { return probe })
	svc.WithLabelEnsurerFactory(func(string) LabelEnsurer { return &labelEnsurerRecorder{} })
	return svc, probe
}

func artifactRetentionCreateRequest(hours *int) CreateRequest {
	return CreateRequest{
		DisplayName:            "A",
		PathWithNamespace:      "group/a",
		Provider:               "gitea",
		BaseURL:                "https://gitea.example.com",
		Token:                  "token-a",
		WebhookSecret:          "hook-secret-a",
		ArtifactRetentionHours: hours,
	}
}

func sameIntPtr(left, right *int) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

func TestCreateArtifactRetentionHours(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name    string
		hours   *int
		want    *int
		wantErr bool
	}{
		{name: "omitted", hours: nil, want: nil},
		{name: "minimum", hours: intPtr(24), want: intPtr(24)},
		{name: "days", hours: intPtr(72), want: intPtr(72)},
		{name: "maximum", hours: intPtr(2160), want: intPtr(2160)},
		{name: "zero", hours: intPtr(0), wantErr: true},
		{name: "negative", hours: intPtr(-1), wantErr: true},
		{name: "below minimum", hours: intPtr(23), wantErr: true},
		{name: "above maximum", hours: intPtr(2161), wantErr: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			svc, probe := newArtifactRetentionService(t)
			view, err := svc.Create(ctx, artifactRetentionCreateRequest(testCase.hours))
			if testCase.wantErr {
				if !errors.Is(err, ErrInvalidArtifactRetentionHours) {
					t.Fatalf("error = %v, want ErrInvalidArtifactRetentionHours", err)
				}
				if probe.calls != 0 {
					t.Fatal("invalid retention must not probe the platform")
				}
				items, listErr := svc.store.List(ctx)
				if listErr != nil {
					t.Fatalf("list: %v", listErr)
				}
				if len(items) != 0 {
					t.Fatalf("invalid retention must not persist a repository: %+v", items)
				}
				return
			}
			if err != nil {
				t.Fatalf("create: %v", err)
			}
			if !sameIntPtr(view.ArtifactRetentionHours, testCase.want) {
				t.Fatalf("view hours = %v, want %v", view.ArtifactRetentionHours, testCase.want)
			}
			stored, err := svc.store.Get(ctx, view.RepositoryID)
			if err != nil {
				t.Fatalf("get stored repository: %v", err)
			}
			if !sameIntPtr(stored.ArtifactRetentionHours, testCase.want) {
				t.Fatalf("stored hours = %v, want %v", stored.ArtifactRetentionHours, testCase.want)
			}
		})
	}
}

func TestPatchArtifactRetentionHours(t *testing.T) {
	ctx := context.Background()
	svc, _ := newArtifactRetentionService(t)
	created, err := svc.Create(ctx, artifactRetentionCreateRequest(intPtr(72)))
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	omitted, err := svc.Patch(ctx, created.RepositoryID, PatchRequest{})
	if err != nil {
		t.Fatalf("patch omitted: %v", err)
	}
	if !sameIntPtr(omitted.ArtifactRetentionHours, intPtr(72)) {
		t.Fatalf("omitted patch changed hours to %v", omitted.ArtifactRetentionHours)
	}

	unsetWithValue, err := svc.Patch(ctx, created.RepositoryID, PatchRequest{ArtifactRetentionHours: OptionalInt{Set: false, Value: intPtr(24)}})
	if err != nil {
		t.Fatalf("patch unset: %v", err)
	}
	if !sameIntPtr(unsetWithValue.ArtifactRetentionHours, intPtr(72)) {
		t.Fatalf("unset patch changed hours to %v", unsetWithValue.ArtifactRetentionHours)
	}

	for _, hours := range []int{24, 2160, 72} {
		updated, patchErr := svc.Patch(ctx, created.RepositoryID, PatchRequest{ArtifactRetentionHours: OptionalInt{Set: true, Value: intPtr(hours)}})
		if patchErr != nil {
			t.Fatalf("patch %d: %v", hours, patchErr)
		}
		if !sameIntPtr(updated.ArtifactRetentionHours, intPtr(hours)) {
			t.Fatalf("patched hours = %v, want %d", updated.ArtifactRetentionHours, hours)
		}
	}

	updated, err := svc.Patch(ctx, created.RepositoryID, PatchRequest{ArtifactRetentionHours: OptionalInt{Set: true, Value: intPtr(24)}})
	if err != nil {
		t.Fatalf("seed value before invalid patch: %v", err)
	}
	if !sameIntPtr(updated.ArtifactRetentionHours, intPtr(24)) {
		t.Fatalf("seed hours = %v, want 24", updated.ArtifactRetentionHours)
	}
	for _, hours := range []int{0, -1, 23, 2161} {
		_, patchErr := svc.Patch(ctx, created.RepositoryID, PatchRequest{ArtifactRetentionHours: OptionalInt{Set: true, Value: intPtr(hours)}})
		if !errors.Is(patchErr, ErrInvalidArtifactRetentionHours) {
			t.Fatalf("patch %d error = %v, want ErrInvalidArtifactRetentionHours", hours, patchErr)
		}
		stored, getErr := svc.store.Get(ctx, created.RepositoryID)
		if getErr != nil {
			t.Fatalf("get after invalid patch: %v", getErr)
		}
		if !sameIntPtr(stored.ArtifactRetentionHours, intPtr(24)) {
			t.Fatalf("invalid patch %d persisted %v", hours, stored.ArtifactRetentionHours)
		}
	}

	cleared, err := svc.Patch(ctx, created.RepositoryID, PatchRequest{ArtifactRetentionHours: OptionalInt{Set: true}})
	if err != nil {
		t.Fatalf("patch clear: %v", err)
	}
	if cleared.ArtifactRetentionHours != nil {
		t.Fatalf("cleared hours = %v, want nil", *cleared.ArtifactRetentionHours)
	}
	stored, err := svc.store.Get(ctx, created.RepositoryID)
	if err != nil {
		t.Fatalf("get after clear: %v", err)
	}
	if stored.ArtifactRetentionHours != nil {
		t.Fatalf("stored hours after clear = %v, want nil", *stored.ArtifactRetentionHours)
	}
}

func TestPatchArtifactRetentionHoursKeepsEnabledStatus(t *testing.T) {
	ctx := context.Background()
	svc, _ := newArtifactRetentionService(t)
	created, err := svc.Create(ctx, artifactRetentionCreateRequest(nil))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	enabled, _, err := svc.Enable(ctx, created.RepositoryID)
	if err != nil {
		t.Fatalf("enable: %v", err)
	}
	if enabled.Status != StatusEnabled {
		t.Fatalf("enabled status = %q", enabled.Status)
	}
	patched, err := svc.Patch(ctx, created.RepositoryID, PatchRequest{ArtifactRetentionHours: OptionalInt{Set: true, Value: intPtr(72)}})
	if err != nil {
		t.Fatalf("patch retention on enabled repository: %v", err)
	}
	if patched.Status != StatusEnabled {
		t.Fatalf("status after retention patch = %q, want enabled", patched.Status)
	}
	if !sameIntPtr(patched.ArtifactRetentionHours, intPtr(72)) {
		t.Fatalf("patched hours = %v, want 72", patched.ArtifactRetentionHours)
	}
	cleared, err := svc.Patch(ctx, created.RepositoryID, PatchRequest{ArtifactRetentionHours: OptionalInt{Set: true}})
	if err != nil {
		t.Fatalf("clear retention on enabled repository: %v", err)
	}
	if cleared.Status != StatusEnabled {
		t.Fatalf("status after clearing retention = %q, want enabled", cleared.Status)
	}
	stored, err := svc.store.Get(ctx, created.RepositoryID)
	if err != nil {
		t.Fatalf("get stored repository: %v", err)
	}
	if stored.Status != StatusEnabled {
		t.Fatalf("stored status = %q, want enabled", stored.Status)
	}
}

func TestOptionalIntUnmarshalJSON(t *testing.T) {
	cases := []struct {
		name      string
		raw       string
		wantSet   bool
		wantValue *int
		wantErr   bool
	}{
		{name: "absent", raw: `{}`, wantSet: false},
		{name: "null", raw: `{"artifact_retention_hours":null}`, wantSet: true, wantValue: nil},
		{name: "integer", raw: `{"artifact_retention_hours":72}`, wantSet: true, wantValue: intPtr(72)},
		{name: "zero", raw: `{"artifact_retention_hours":0}`, wantSet: true, wantValue: intPtr(0)},
		{name: "negative", raw: `{"artifact_retention_hours":-1}`, wantSet: true, wantValue: intPtr(-1)},
		{name: "float", raw: `{"artifact_retention_hours":72.5}`, wantErr: true},
		{name: "integral float", raw: `{"artifact_retention_hours":72.0}`, wantErr: true},
		{name: "exponent", raw: `{"artifact_retention_hours":7e1}`, wantErr: true},
		{name: "string", raw: `{"artifact_retention_hours":"72"}`, wantErr: true},
		{name: "bool", raw: `{"artifact_retention_hours":true}`, wantErr: true},
		{name: "array", raw: `{"artifact_retention_hours":[72]}`, wantErr: true},
		{name: "object", raw: `{"artifact_retention_hours":{"hours":72}}`, wantErr: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var body struct {
				ArtifactRetentionHours OptionalInt `json:"artifact_retention_hours"`
			}
			err := json.Unmarshal([]byte(testCase.raw), &body)
			if testCase.wantErr {
				if err == nil {
					t.Fatalf("expected decode error for %s", testCase.raw)
				}
				return
			}
			if err != nil {
				t.Fatalf("decode %s: %v", testCase.raw, err)
			}
			if body.ArtifactRetentionHours.Set != testCase.wantSet {
				t.Fatalf("Set = %v, want %v", body.ArtifactRetentionHours.Set, testCase.wantSet)
			}
			if !sameIntPtr(body.ArtifactRetentionHours.Value, testCase.wantValue) {
				t.Fatalf("Value = %v, want %v", body.ArtifactRetentionHours.Value, testCase.wantValue)
			}
		})
	}
}

func TestListArtifactRetentions(t *testing.T) {
	ctx := context.Background()
	svc, _ := newArtifactRetentionService(t)
	rows := []*RegisteredRepository{
		{RepositoryID: "repo_none", DisplayName: "none", Provider: "gitea", BaseURL: "https://gitea.example.com", PathWithNamespace: "group/none", Token: "t", WebhookSecret: "w", Status: StatusConfiguring},
		{RepositoryID: "repo_72", DisplayName: "72", Provider: "gitea", BaseURL: "https://gitea.example.com", PathWithNamespace: "group/72", Token: "t", WebhookSecret: "w", Status: StatusConfiguring, ArtifactRetentionHours: intPtr(72)},
		{RepositoryID: "repo_2160", DisplayName: "2160", Provider: "gitea", BaseURL: "https://gitea.example.com", PathWithNamespace: "group/2160", Token: "t", WebhookSecret: "w", Status: StatusEnabled, ArtifactRetentionHours: intPtr(2160)},
	}
	for _, row := range rows {
		if err := svc.store.Create(ctx, row); err != nil {
			t.Fatalf("create %s: %v", row.RepositoryID, err)
		}
	}
	items, err := svc.store.ListArtifactRetentions(ctx)
	if err != nil {
		t.Fatalf("list artifact retentions: %v", err)
	}
	got := map[string]int{}
	for _, item := range items {
		got[item.RepositoryID] = item.Hours
	}
	if len(items) != 2 {
		t.Fatalf("entries = %+v, want 2", items)
	}
	if got["repo_72"] != 72 || got["repo_2160"] != 2160 {
		t.Fatalf("entries = %+v", items)
	}
	if _, ok := got["repo_none"]; ok {
		t.Fatalf("null retention row returned: %+v", items)
	}
}

func TestMigrateAddsArtifactRetentionHoursColumnIdempotently(t *testing.T) {
	repoStore := openLegacySchemaTestDB(t)
	ctx := context.Background()
	if err := repoStore.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if !hasColumn(t, repoStore, "artifact_retention_hours") {
		t.Fatal("artifact_retention_hours column missing after migrate")
	}
	first, err := repoStore.Get(ctx, "repo_legacy_a")
	if err != nil {
		t.Fatalf("reload legacy row: %v", err)
	}
	if first.ArtifactRetentionHours != nil {
		t.Fatalf("legacy row retention = %v, want nil", *first.ArtifactRetentionHours)
	}
	before := tableColumns(t, repoStore)
	if err := repoStore.Migrate(); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
	after := tableColumns(t, repoStore)
	if strings.Join(before, ",") != strings.Join(after, ",") {
		t.Fatalf("column set drifted: %v vs %v", before, after)
	}
	again, err := repoStore.Get(ctx, "repo_legacy_a")
	if err != nil || again.ArtifactRetentionHours != nil {
		t.Fatalf("second migrate changed retention: %v %+v", err, again)
	}
}
