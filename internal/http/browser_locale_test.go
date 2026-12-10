package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"sdlc-coordinator/internal/http/handlers"

	"github.com/gin-gonic/gin"
)

func browserRequest(t *testing.T, router http.Handler, path string, headers map[string][]string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, path, nil)
	for name, values := range headers {
		for _, value := range values {
			request.Header.Add(name, value)
		}
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func errorMessage(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	payload := decodeJSONMap(t, recorder)
	errObject, _ := payload["error"].(map[string]any)
	message, _ := errObject["message"].(string)
	return message
}

func TestBrowserAPILocaleBeforeAuth(t *testing.T) {
	world := newFullyWiredWorld(t)
	paths := []string{"/api/admin/tasks", "/api/portal/auth/session", "/api/super-admin/tenants"}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			english := browserRequest(t, world.Router, path, map[string][]string{"Accept-Language": {"en"}})
			if english.Code != http.StatusUnauthorized {
				t.Fatalf("english request status = %d, body %s", english.Code, english.Body.String())
			}
			if code := errorCode(t, english); code != "unauthenticated" {
				t.Fatalf("english error code = %q", code)
			}
			if message := errorMessage(t, english); message != "Please sign in." {
				t.Fatalf("english message = %q", message)
			}
			if language := english.Header().Get("Content-Language"); language != "en" {
				t.Fatalf("english content language = %q", language)
			}

			defaulted := browserRequest(t, world.Router, path, nil)
			if defaulted.Code != http.StatusUnauthorized {
				t.Fatalf("default request status = %d", defaulted.Code)
			}
			if message := errorMessage(t, defaulted); message != "请先登录" {
				t.Fatalf("default message = %q", message)
			}
			if language := defaulted.Header().Get("Content-Language"); language != "zh-CN" {
				t.Fatalf("default content language = %q", language)
			}
		})
	}
}

func TestLocalizedAuthRequestsDoNotShareLocale(t *testing.T) {
	world := newFullyWiredWorld(t)
	const workers = 24
	var wait sync.WaitGroup
	failures := make(chan string, workers)
	for index := 0; index < workers; index++ {
		english := index%2 == 0
		wait.Add(1)
		go func() {
			defer wait.Done()
			path := "/api/portal/auth/session"
			request := httptest.NewRequest(http.MethodGet, path, nil)
			if english {
				request.Header.Set("Accept-Language", "en")
			}
			recorder := httptest.NewRecorder()
			world.Router.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusUnauthorized {
				failures <- "unexpected status " + recorder.Header().Get("Content-Language")
				return
			}
			var payload struct {
				Error struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
				failures <- "invalid JSON: " + err.Error()
				return
			}
			if payload.Error.Code != "unauthenticated" {
				failures <- "unexpected code " + payload.Error.Code
				return
			}
			wantLanguage, wantMessage := "zh-CN", "请先登录"
			if english {
				wantLanguage, wantMessage = "en", "Please sign in."
			}
			if got := recorder.Header().Get("Content-Language"); got != wantLanguage {
				failures <- "content language " + got
				return
			}
			if payload.Error.Message != wantMessage {
				failures <- "message " + payload.Error.Message
			}
		}()
	}
	wait.Wait()
	close(failures)
	for failure := range failures {
		t.Errorf("concurrent auth request: %s", failure)
	}
}

func TestBrowserLocaleMergesRepeatedHeaders(t *testing.T) {
	world := newFullyWiredWorld(t)
	response := browserRequest(t, world.Router, "/api/portal/auth/session", map[string][]string{
		"Accept-Language": {"en;q=0.5", "zh;q=0.5"},
	})
	if message := errorMessage(t, response); message != "Please sign in." {
		t.Fatalf("merged header message = %q", message)
	}
	if language := response.Header().Get("Content-Language"); language != "en" {
		t.Fatalf("merged header content language = %q", language)
	}
}

func TestBrowserLocaleFallsBackForOversizedHeader(t *testing.T) {
	world := newFullyWiredWorld(t)
	oversized := strings.Repeat("en,", 2048) + "en"
	response := browserRequest(t, world.Router, "/api/portal/auth/session", map[string][]string{
		"Accept-Language": {oversized},
	})
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("oversized header status = %d, body %s", response.Code, response.Body.String())
	}
	if message := errorMessage(t, response); message != "请先登录" {
		t.Fatalf("oversized header message = %q", message)
	}
	if language := response.Header().Get("Content-Language"); language != "zh-CN" {
		t.Fatalf("oversized header content language = %q", language)
	}
	if vary := response.Header().Get("Vary"); !strings.Contains(vary, "Accept-Language") {
		t.Fatalf("oversized header vary = %q", vary)
	}
}

func TestBrowserLocaleMergesVary(t *testing.T) {
	cases := []struct {
		name     string
		existing []string
		want     string
	}{
		{name: "adds header", want: "Accept-Language"},
		{name: "keeps old value", existing: []string{"Origin"}, want: "Origin, Accept-Language"},
		{name: "dedupes case insensitive", existing: []string{"accept-language"}, want: "accept-language"},
		{name: "keeps wildcard", existing: []string{"*"}, want: "*"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			router := gin.New()
			router.Use(func(c *gin.Context) {
				for _, value := range testCase.existing {
					c.Writer.Header().Add("Vary", value)
				}
			})
			router.Use(handlers.BrowserLocale())
			router.GET("/probe", func(c *gin.Context) { c.Status(http.StatusNoContent) })

			response := browserRequest(t, router, "/probe", map[string][]string{"Accept-Language": {"en"}})
			if got := response.Header().Get("Vary"); got != testCase.want {
				t.Fatalf("Vary = %q, want %q", got, testCase.want)
			}
			if got := response.Header().Get("Content-Language"); got != "en" {
				t.Fatalf("Content-Language = %q", got)
			}
		})
	}
}

func TestNonBrowserRoutesHaveNoLocaleHeaders(t *testing.T) {
	world := newFullyWiredWorld(t)
	response := browserRequest(t, world.Router, "/healthz", map[string][]string{"Accept-Language": {"en"}})
	if language := response.Header().Get("Content-Language"); language != "" {
		t.Fatalf("healthz content language = %q", language)
	}
	if vary := response.Header().Get("Vary"); strings.Contains(strings.ToLower(vary), "accept-language") {
		t.Fatalf("healthz vary = %q", vary)
	}
}
