package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"sdlc-coordinator/internal/registeredrepo"
	"sdlc-coordinator/internal/store"

	"github.com/gin-gonic/gin"
)

func newArtifactRetentionRepositoryRouter(t *testing.T, activity registeredrepo.ActivityChecker) *gin.Engine {
	t.Helper()
	name := strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())
	db, err := store.Open("file:artifact_retention_handler_" + name + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	repoStore := registeredrepo.NewStore(db)
	if err := repoStore.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	svc := registeredrepo.NewService(repoStore, nil, activity)
	svc.WithProbeFactory(func(string) registeredrepo.ProjectProbe { return repoProbeStub{} })
	svc.WithLabelEnsurerFactory(func(string) registeredrepo.LabelEnsurer { return &adminRepoLabelEnsurerStub{} })
	router := gin.New()
	NewAdminRepositoryHandler(svc).RegisterRoutes(router.Group("/api/admin"))
	return router
}

func artifactRetentionCreatePayload() map[string]any {
	return map[string]any{
		"display_name":         "Coordinator",
		"path_with_namespace":  "group/coordinator",
		"provider":             "gitlab",
		"base_url":             "https://gitlab.example.com",
		"token":                "repo-token-value",
		"token_scope_attested": true,
		"webhook_secret":       "repo-hook-secret",
	}
}

func decodeJSONBody(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		t.Fatalf("decode body %s: %v", body, err)
	}
	return parsed
}

func responseErrorCode(t *testing.T, body map[string]any) any {
	t.Helper()
	errorBody, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("error object missing: %v", body)
	}
	return errorBody["code"]
}

func assertArtifactRetentionField(t *testing.T, body map[string]any, want *int) {
	t.Helper()
	value, present := body["artifact_retention_hours"]
	if !present {
		t.Fatalf("artifact_retention_hours missing from response: %v", body)
	}
	if want == nil {
		if value != nil {
			t.Fatalf("artifact_retention_hours = %v, want null", value)
		}
		return
	}
	number, ok := value.(float64)
	if !ok || int(number) != *want {
		t.Fatalf("artifact_retention_hours = %v, want %d", value, *want)
	}
}

func createdRepositoryID(t *testing.T, body map[string]any) string {
	t.Helper()
	id, ok := body["repository_id"].(string)
	if !ok || id == "" {
		t.Fatalf("repository_id missing: %v", body)
	}
	return id
}

func TestAdminRepositoriesCreateArtifactRetentionHours(t *testing.T) {
	cases := []struct {
		name       string
		value      any
		include    bool
		wantStatus int
		wantCode   string
		wantValue  *int
	}{
		{name: "omitted", include: false, wantStatus: http.StatusCreated, wantValue: nil},
		{name: "null", value: nil, include: true, wantStatus: http.StatusCreated, wantValue: nil},
		{name: "minimum", value: 24, include: true, wantStatus: http.StatusCreated, wantValue: intPointer(24)},
		{name: "days", value: 72, include: true, wantStatus: http.StatusCreated, wantValue: intPointer(72)},
		{name: "maximum", value: 2160, include: true, wantStatus: http.StatusCreated, wantValue: intPointer(2160)},
		{name: "zero", value: 0, include: true, wantStatus: http.StatusUnprocessableEntity, wantCode: "invalid_artifact_retention_hours"},
		{name: "negative", value: -1, include: true, wantStatus: http.StatusUnprocessableEntity, wantCode: "invalid_artifact_retention_hours"},
		{name: "below minimum", value: 23, include: true, wantStatus: http.StatusUnprocessableEntity, wantCode: "invalid_artifact_retention_hours"},
		{name: "above maximum", value: 2161, include: true, wantStatus: http.StatusUnprocessableEntity, wantCode: "invalid_artifact_retention_hours"},
		{name: "float", value: 72.5, include: true, wantStatus: http.StatusBadRequest, wantCode: "invalid_body"},
		{name: "string", value: "72", include: true, wantStatus: http.StatusBadRequest, wantCode: "invalid_body"},
		{name: "bool", value: true, include: true, wantStatus: http.StatusBadRequest, wantCode: "invalid_body"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			router := newArtifactRetentionRepositoryRouter(t, nil)
			payload := artifactRetentionCreatePayload()
			if testCase.include {
				payload["artifact_retention_hours"] = testCase.value
			}
			resp := performAdminRepositoryJSON(t, router, http.MethodPost, "/api/admin/repositories", payload)
			if resp.Code != testCase.wantStatus {
				t.Fatalf("status = %d, want %d, body=%s", resp.Code, testCase.wantStatus, resp.Body.String())
			}
			body := decodeJSONBody(t, resp.Body.Bytes())
			if testCase.wantCode != "" {
				if responseErrorCode(t, body) != testCase.wantCode {
					t.Fatalf("code = %v, want %s, body=%s", responseErrorCode(t, body), testCase.wantCode, resp.Body.String())
				}
				return
			}
			assertArtifactRetentionField(t, body, testCase.wantValue)
			id := createdRepositoryID(t, body)
			got := performAdminRepositoryJSON(t, router, http.MethodGet, "/api/admin/repositories/"+id, nil)
			if got.Code != http.StatusOK {
				t.Fatalf("get status = %d body=%s", got.Code, got.Body.String())
			}
			assertArtifactRetentionField(t, decodeJSONBody(t, got.Body.Bytes()), testCase.wantValue)
		})
	}
}

func TestAdminRepositoriesPatchArtifactRetentionHours(t *testing.T) {
	router := newArtifactRetentionRepositoryRouter(t, nil)
	createPayload := artifactRetentionCreatePayload()
	createPayload["artifact_retention_hours"] = 72
	created := performAdminRepositoryJSON(t, router, http.MethodPost, "/api/admin/repositories", createPayload)
	if created.Code != http.StatusCreated {
		t.Fatalf("create status = %d body=%s", created.Code, created.Body.String())
	}
	createdBody := decodeJSONBody(t, created.Body.Bytes())
	assertArtifactRetentionField(t, createdBody, intPointer(72))
	id := createdRepositoryID(t, createdBody)
	path := "/api/admin/repositories/" + id

	omitted := performAdminRepositoryJSON(t, router, http.MethodPatch, path, map[string]any{"display_name": "Renamed"})
	if omitted.Code != http.StatusOK {
		t.Fatalf("patch omitted status = %d body=%s", omitted.Code, omitted.Body.String())
	}
	assertArtifactRetentionField(t, decodeJSONBody(t, omitted.Body.Bytes()), intPointer(72))

	updated := performAdminRepositoryJSON(t, router, http.MethodPatch, path, map[string]any{"artifact_retention_hours": 48})
	if updated.Code != http.StatusOK {
		t.Fatalf("patch 48 status = %d body=%s", updated.Code, updated.Body.String())
	}
	assertArtifactRetentionField(t, decodeJSONBody(t, updated.Body.Bytes()), intPointer(48))

	for _, invalid := range []any{0, -1, 23, 2161} {
		t.Run(fmt.Sprintf("range_%v", invalid), func(t *testing.T) {
			resp := performAdminRepositoryJSON(t, router, http.MethodPatch, path, map[string]any{"artifact_retention_hours": invalid})
			if resp.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422, body=%s", resp.Code, resp.Body.String())
			}
			if responseErrorCode(t, decodeJSONBody(t, resp.Body.Bytes())) != "invalid_artifact_retention_hours" {
				t.Fatalf("body=%s", resp.Body.String())
			}
			got := performAdminRepositoryJSON(t, router, http.MethodGet, path, nil)
			assertArtifactRetentionField(t, decodeJSONBody(t, got.Body.Bytes()), intPointer(48))
		})
	}

	for _, invalidType := range []any{72.5, "48", true} {
		t.Run(fmt.Sprintf("type_%T", invalidType), func(t *testing.T) {
			resp := performAdminRepositoryJSON(t, router, http.MethodPatch, path, map[string]any{"artifact_retention_hours": invalidType})
			if resp.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400, body=%s", resp.Code, resp.Body.String())
			}
			got := performAdminRepositoryJSON(t, router, http.MethodGet, path, nil)
			assertArtifactRetentionField(t, decodeJSONBody(t, got.Body.Bytes()), intPointer(48))
		})
	}

	cleared := performAdminRepositoryJSON(t, router, http.MethodPatch, path, map[string]any{"artifact_retention_hours": nil})
	if cleared.Code != http.StatusOK {
		t.Fatalf("patch null status = %d body=%s", cleared.Code, cleared.Body.String())
	}
	assertArtifactRetentionField(t, decodeJSONBody(t, cleared.Body.Bytes()), nil)
	afterClear := performAdminRepositoryJSON(t, router, http.MethodGet, path, nil)
	assertArtifactRetentionField(t, decodeJSONBody(t, afterClear.Body.Bytes()), nil)

	for _, value := range []int{24, 2160} {
		resp := performAdminRepositoryJSON(t, router, http.MethodPatch, path, map[string]any{"artifact_retention_hours": value})
		if resp.Code != http.StatusOK {
			t.Fatalf("patch %d status = %d body=%s", value, resp.Code, resp.Body.String())
		}
		assertArtifactRetentionField(t, decodeJSONBody(t, resp.Body.Bytes()), intPointer(value))
	}
}

func intPointer(value int) *int { return &value }
