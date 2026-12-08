package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"sdlc-coordinator/internal/controlplane"

	"github.com/gin-gonic/gin"
)

type fakeSettingsService struct {
	listErr error
	items   []controlplane.SettingView
	setErr  error
	resets  int
}

func (service *fakeSettingsService) ListSettings(context.Context) ([]controlplane.SettingView, error) {
	if service.listErr != nil {
		return nil, service.listErr
	}
	return service.items, nil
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

func newLocalizedSettingsRouter(service SettingsService) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	NewAdminSettingsHandler(service).RegisterRoutes(router.Group("/api/admin", BrowserLocale()))
	return router
}

func performSettingsRequest(router http.Handler, method, path, body, language string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if language != "" {
		request.Header.Set("Accept-Language", language)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func decodeSettingsError(t *testing.T, recorder *httptest.ResponseRecorder) (string, string) {
	t.Helper()
	var payload struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode %q: %v", recorder.Body.String(), err)
	}
	return payload.Error.Code, payload.Error.Message
}

func TestAdminSettingsLocalizedErrors(t *testing.T) {
	oversized := `{"value":"` + strings.Repeat("a", 5000) + `"}`
	cases := []struct {
		name       string
		service    *fakeSettingsService
		method     string
		path       string
		body       string
		wantStatus int
		wantCode   string
		chinese    string
		english    string
	}{
		{
			name: "unavailable", service: &fakeSettingsService{listErr: errors.New("db down")},
			method: http.MethodGet, path: "/api/admin/settings", wantStatus: http.StatusServiceUnavailable, wantCode: "settings_unavailable",
			chinese: "热设置暂不可读，请稍后重试", english: "Hot settings are unavailable. Please try again later.",
		},
		{
			name: "forbidden", service: &fakeSettingsService{setErr: controlplane.ErrForbidden},
			method: http.MethodPut, path: "/api/admin/settings/scheduler.paused", body: `{"value":"true"}`,
			wantStatus: http.StatusForbidden, wantCode: "forbidden",
			chinese: "没有执行该操作的权限", english: "You do not have permission to perform this action.",
		},
		{
			name: "unknown setting", service: &fakeSettingsService{setErr: controlplane.ErrUnknownSetting},
			method: http.MethodPut, path: "/api/admin/settings/nope", body: `{"value":"true"}`,
			wantStatus: http.StatusNotFound, wantCode: "unknown_setting",
			chinese: "未登记的设置项", english: "Unknown setting.",
		},
		{
			name: "invalid value", service: &fakeSettingsService{setErr: fmt.Errorf("%w: synthetic", controlplane.ErrInvalidSettingValue)},
			method: http.MethodPut, path: "/api/admin/settings/scheduler.paused", body: `{"value":"maybe"}`,
			wantStatus: http.StatusBadRequest, wantCode: "invalid_setting_value",
			chinese: "设置值不合法：", english: "Invalid setting value: ",
		},
		{
			name: "request too large", service: &fakeSettingsService{},
			method: http.MethodPut, path: "/api/admin/settings/scheduler.paused", body: oversized,
			wantStatus: http.StatusRequestEntityTooLarge, wantCode: "request_too_large",
			chinese: "请求体超过 4 KiB", english: "Request body exceeds 4 KiB.",
		},
		{
			name: "invalid body", service: &fakeSettingsService{},
			method: http.MethodPut, path: "/api/admin/settings/scheduler.paused", body: `{"enabled":true}`,
			wantStatus: http.StatusBadRequest, wantCode: "invalid_body",
			chinese: "请求 JSON 非法", english: "Request JSON is invalid.",
		},
		{
			name: "internal error", service: &fakeSettingsService{setErr: errors.New("db down")},
			method: http.MethodPut, path: "/api/admin/settings/scheduler.paused", body: `{"value":"true"}`,
			wantStatus: http.StatusInternalServerError, wantCode: "internal_error",
			chinese: "热设置写入失败", english: "Failed to write hot settings.",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			router := newLocalizedSettingsRouter(testCase.service)
			for _, variant := range []struct{ language, want string }{{"", testCase.chinese}, {"en", testCase.english}} {
				recorder := performSettingsRequest(router, testCase.method, testCase.path, testCase.body, variant.language)
				if recorder.Code != testCase.wantStatus {
					t.Fatalf("%q status = %d, want %d body=%s", variant.language, recorder.Code, testCase.wantStatus, recorder.Body.String())
				}
				code, message := decodeSettingsError(t, recorder)
				if code != testCase.wantCode {
					t.Fatalf("%q code = %q, want %q", variant.language, code, testCase.wantCode)
				}
				if !strings.HasPrefix(message, variant.want) {
					t.Fatalf("%q message = %q, want prefix %q", variant.language, message, variant.want)
				}
			}
		})
	}
}

func TestAdminSettingsDescriptionsFollowLocale(t *testing.T) {
	service := &fakeSettingsService{items: []controlplane.SettingView{
		{Key: "orchestrator.artifact_retention", Kind: controlplane.SettingKindDuration, Value: "168h", Default: "168h", Source: "default", Description: "执行产物保留时长，到期后分批清理"},
		{Key: "scheduler.paused", Kind: controlplane.SettingKindBool, Value: "false", Default: "false", Source: "default", Description: "暂停自动调度：暂停新任务派发、过期恢复、效果执行与产物清理；在途 run 仍会轮询、续租并在完成时落账；手动触发不受影响"},
	}}
	router := newLocalizedSettingsRouter(service)

	chinese := performSettingsRequest(router, http.MethodGet, "/api/admin/settings", "", "")
	if chinese.Code != http.StatusOK {
		t.Fatalf("chinese list = %d body=%s", chinese.Code, chinese.Body.String())
	}
	if body := chinese.Body.String(); !strings.Contains(body, "暂停自动调度") || !strings.Contains(body, "执行产物保留时长") {
		t.Fatalf("chinese descriptions changed: %s", body)
	}

	english := performSettingsRequest(router, http.MethodGet, "/api/admin/settings", "", "en")
	if english.Code != http.StatusOK {
		t.Fatalf("english list = %d body=%s", english.Code, english.Body.String())
	}
	body := english.Body.String()
	if strings.ContainsRune(body, '暂') || strings.ContainsRune(body, '执') || strings.ContainsRune(body, '设') {
		t.Fatalf("english descriptions still contain Chinese: %s", body)
	}
	for _, want := range []string{
		"Automatically pause scheduling: stops new task dispatch, expiry recovery, effect execution, and artifact cleanup; in-flight runs keep polling, renewing leases, and settling on completion; manual triggers are unaffected.",
		"Execution artifact retention period; expired artifacts are cleaned up in batches.",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("english descriptions lack %q: %s", want, body)
		}
	}
}
