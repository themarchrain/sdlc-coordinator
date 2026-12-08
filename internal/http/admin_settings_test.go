package api

import (
	"net/http"
	"strings"
	"testing"

	"sdlc-coordinator/internal/controlplane"
	"sdlc-coordinator/internal/http/handlers"
)

func TestSettingsRouteMatrixRoles(t *testing.T) {
	rows := map[string]MatrixRow{}
	for _, row := range HTTPRouteMatrix() {
		rows[routeKey(row.Method, row.Path)] = row
	}
	for _, key := range []string{
		"GET /api/admin/settings",
		"PUT /api/admin/settings/:key",
		"DELETE /api/admin/settings/:key",
	} {
		row, ok := rows[key]
		if !ok {
			t.Fatalf("missing matrix row %s", key)
		}
		if row.SuperAdmin != AccessAllow || row.TenantAdmin != AccessDeny || row.Member != AccessDeny || row.Unauthenticated != AccessDeny {
			t.Fatalf("%s roles = sa:%s ta:%s member:%s anon:%s", key, row.SuperAdmin, row.TenantAdmin, row.Member, row.Unauthenticated)
		}
		if row.CurrentMiddleware != mwPortalSuperAdmin {
			t.Fatalf("%s middleware = %q, want %q", key, row.CurrentMiddleware, mwPortalSuperAdmin)
		}
	}
}

func TestSettingsRoutesAreSuperAdminOnly(t *testing.T) {
	world := newFullyWiredWorld(t)
	tenantID := world.seedTenant(t, "acme")
	adminToken := world.seedUserWithRole(t, tenantID, "t4-admin", controlplane.RoleTenantAdmin)
	memberToken := world.seedUserWithRole(t, tenantID, "t4-member", controlplane.RoleMember)

	calls := []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/api/admin/settings", nil},
		{http.MethodPut, "/api/admin/settings/scheduler.paused", map[string]string{"value": "true"}},
		{http.MethodDelete, "/api/admin/settings/scheduler.paused", nil},
	}
	for name, token := range map[string]string{"tenant_admin": adminToken, "member": memberToken} {
		for _, call := range calls {
			if got := world.portalDo(t, call.method, call.path, token, call.body); got.Code != http.StatusForbidden {
				t.Errorf("%s %s as %s = %d, want 403 body=%s", call.method, call.path, name, got.Code, got.Body.String())
			}
		}
	}
	for _, call := range calls {
		if got := world.do(t, call.method, call.path, handlers.PortalSessionCookieName, "", call.body); got.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without a session = %d, want 401", call.method, call.path, got.Code)
		}
	}
}

func TestSuperAdminManagesHotSettings(t *testing.T) {
	world := newFullyWiredWorld(t)
	superToken := world.loginSuperAdmin(t)

	list := world.portalDo(t, http.MethodGet, "/api/admin/settings", superToken, nil)
	if list.Code != http.StatusOK {
		t.Fatalf("list settings = %d body=%s", list.Code, list.Body.String())
	}
	body := list.Body.String()
	for _, want := range []string{`"key":"orchestrator.artifact_retention"`, `"key":"scheduler.paused"`, `"source":"default"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("settings list lacks %s: %s", want, body)
		}
	}

	update := world.portalDo(t, http.MethodPut, "/api/admin/settings/scheduler.paused", superToken, map[string]string{"value": "true"})
	if update.Code != http.StatusOK || !strings.Contains(update.Body.String(), `"value":"true"`) {
		t.Fatalf("update setting = %d body=%s", update.Code, update.Body.String())
	}
	update = world.portalDo(t, http.MethodPut, "/api/admin/settings/orchestrator.artifact_retention", superToken, map[string]string{"value": "72h"})
	if update.Code != http.StatusOK || !strings.Contains(update.Body.String(), `"value":"72h"`) {
		t.Fatalf("update retention = %d body=%s", update.Code, update.Body.String())
	}
	list = world.portalDo(t, http.MethodGet, "/api/admin/settings", superToken, nil)
	for _, want := range []string{
		`"key":"scheduler.paused","kind":"bool","value":"true","default":"false","source":"stored"`,
		`"key":"orchestrator.artifact_retention","kind":"duration","value":"72h","default":"168h","source":"stored"`,
	} {
		if !strings.Contains(list.Body.String(), want) {
			t.Fatalf("stored setting not listed: %s", list.Body.String())
		}
	}

	invalid := world.portalDo(t, http.MethodPut, "/api/admin/settings/scheduler.paused", superToken, map[string]string{"value": "maybe"})
	if invalid.Code != http.StatusBadRequest || errorCode(t, invalid) != "invalid_setting_value" {
		t.Fatalf("invalid value = %d code=%s body=%s", invalid.Code, errorCode(t, invalid), invalid.Body.String())
	}
	unknown := world.portalDo(t, http.MethodPut, "/api/admin/settings/nope", superToken, map[string]string{"value": "true"})
	if unknown.Code != http.StatusNotFound || errorCode(t, unknown) != "unknown_setting" {
		t.Fatalf("unknown key = %d code=%s body=%s", unknown.Code, errorCode(t, unknown), unknown.Body.String())
	}

	for _, key := range []string{"scheduler.paused", "orchestrator.artifact_retention"} {
		reset := world.portalDo(t, http.MethodDelete, "/api/admin/settings/"+key, superToken, nil)
		if reset.Code != http.StatusOK {
			t.Fatalf("reset %s = %d body=%s", key, reset.Code, reset.Body.String())
		}
	}
	list = world.portalDo(t, http.MethodGet, "/api/admin/settings", superToken, nil)
	if strings.Contains(list.Body.String(), `"source":"stored"`) {
		t.Fatalf("reset settings must be back on their defaults: %s", list.Body.String())
	}
}
