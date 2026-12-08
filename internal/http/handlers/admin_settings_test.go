package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"sdlc-coordinator/internal/controlplane"

	"github.com/gin-gonic/gin"
)

type fakeSettingsService struct {
	listErr error
	setErr  error
	resets  int
}

func (service *fakeSettingsService) ListSettings(context.Context) ([]controlplane.SettingView, error) {
	return nil, service.listErr
}

func (service *fakeSettingsService) SetSetting(context.Context, *controlplane.Actor, string, string) error {
	return service.setErr
}

func (service *fakeSettingsService) ResetSetting(_ context.Context, actor *controlplane.Actor, _ string) error {
	if actor == nil {
		return controlplane.ErrForbidden
	}
	service.resets++
	return nil
}

func TestAdminSettingsHandlerMapsServiceErrors(t *testing.T) {
	cases := []struct {
		name       string
		service    *fakeSettingsService
		method     string
		wantStatus int
		wantCode   string
	}{
		{"unreadable settings", &fakeSettingsService{listErr: errors.New("db down")}, http.MethodGet, http.StatusServiceUnavailable, "settings_unavailable"},
		{"forbidden write", &fakeSettingsService{setErr: controlplane.ErrForbidden}, http.MethodPut, http.StatusForbidden, "forbidden"},
		{"unknown key", &fakeSettingsService{setErr: controlplane.ErrUnknownSetting}, http.MethodPut, http.StatusNotFound, "unknown_setting"},
		{"invalid value", &fakeSettingsService{setErr: controlplane.ErrInvalidSettingValue}, http.MethodPut, http.StatusBadRequest, "invalid_setting_value"},
		{"failed write", &fakeSettingsService{setErr: errors.New("db down")}, http.MethodPut, http.StatusInternalServerError, "internal_error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			router := gin.New()
			NewAdminSettingsHandler(tc.service).RegisterRoutes(router.Group("/api/admin"))
			path := "/api/admin/settings"
			var body any
			if tc.method == http.MethodPut {
				path += "/scheduler.paused"
				body = map[string]string{"value": "true"}
			}

			response := performAdminOperationRequest(router, tc.method, path, body)
			if response.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d body=%s", response.Code, tc.wantStatus, response.Body.String())
			}
			var payload struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			if payload.Error.Code != tc.wantCode {
				t.Fatalf("code = %s, want %s", payload.Error.Code, tc.wantCode)
			}
		})
	}
}

func TestAdminSettingsHandlerRejectsOversizedUpdateBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	NewAdminSettingsHandler(&fakeSettingsService{}).RegisterRoutes(router.Group("/api/admin"))

	response := httptest.NewRecorder()
	body := `{"value":"` + strings.Repeat("a", 5000) + `"}`
	request := httptest.NewRequest(http.MethodPut, "/api/admin/settings/scheduler.paused", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(response, request)

	if response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body = %d, want 413 body=%s", response.Code, response.Body.String())
	}
	var payload struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Error.Code != "request_too_large" {
		t.Fatalf("code = %s, want request_too_large", payload.Error.Code)
	}
}

func TestAdminSettingsHandlerReportsTrailingOversizeAsTooLarge(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	NewAdminSettingsHandler(&fakeSettingsService{}).RegisterRoutes(router.Group("/api/admin"))

	response := httptest.NewRecorder()
	body := `{"value":"true"}` + strings.Repeat(" ", 5000)
	request := httptest.NewRequest(http.MethodPut, "/api/admin/settings/scheduler.paused", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(response, request)

	if response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("trailing oversize body = %d, want 413 body=%s", response.Code, response.Body.String())
	}
	var payload struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Error.Code != "request_too_large" {
		t.Fatalf("code = %s, want request_too_large", payload.Error.Code)
	}
}

func TestAdminSettingsHandlerRejectsMalformedUpdateBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	NewAdminSettingsHandler(&fakeSettingsService{}).RegisterRoutes(router.Group("/api/admin"))

	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPut, "/api/admin/settings/scheduler.paused", strings.NewReader(`{"enabled":true}`))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("malformed body = %d, want 400 body=%s", response.Code, response.Body.String())
	}
}
