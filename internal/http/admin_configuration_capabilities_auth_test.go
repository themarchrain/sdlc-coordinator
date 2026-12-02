package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"sdlc-coordinator/internal/configuration"
	"sdlc-coordinator/internal/controlplane"
)

func TestSuperAdminWithoutSupportAccessCanReadConfigurationCapabilities(t *testing.T) {
	service := configuration.NewService(nil, configuration.Resolution{
		Mode: configuration.ModeReady,
		Prefill: configuration.RuntimeConfig{
			AgentRunner: configuration.AgentRunnerConfig{
				Connections: map[string]configuration.ConnectionSlot{
					configuration.APIFormatOpenAICompletions: {
						BaseURL: "https://completions.example",
						APIKey:  "completions-key",
						Model:   "completions-model",
					},
				},
			},
		},
	})
	world := newFullyWiredWorld(t, WithConfigurationService(service, configuration.NewShutdownSignal()))
	tenantID := world.seedTenant(t, "acme")
	superToken := world.loginSuperAdmin(t)

	response := world.portalDo(t, http.MethodGet, "/api/admin/configuration/capabilities", superToken, nil)
	if response.Code != http.StatusOK {
		t.Fatalf("super_admin capabilities without support access = %d body=%s", response.Code, response.Body.String())
	}
	body := decodeJSONMap(t, response)
	supported, _ := body["supported_clis"].([]any)
	if len(supported) != 1 || supported[0] != "pi-cli" {
		t.Fatalf("unexpected supported_clis: %#v", body["supported_clis"])
	}
	if body["pi_protocol"] != configuration.APIFormatOpenAICompletions || body["pi_model"] != "completions-model" {
		t.Fatalf("pi derivation missing: %#v", body)
	}
	for _, leaked := range []string{"https://completions.example", "completions-key"} {
		if strings.Contains(response.Body.String(), leaked) {
			t.Fatalf("capabilities response leaked %q: %s", leaked, response.Body.String())
		}
	}
	assertJSONLacksKeys(t, body, "base_url", "api_key", "headers")

	if err := world.ControlPlane.EnterSupportAccess(context.Background(), superToken, tenantID, "能力读取回归"); err != nil {
		t.Fatalf("enter support access: %v", err)
	}
	supportedMode := world.portalDo(t, http.MethodGet, "/api/admin/configuration/capabilities", superToken, nil)
	if supportedMode.Code != http.StatusOK {
		t.Fatalf("super_admin capabilities with support access = %d body=%s", supportedMode.Code, supportedMode.Body.String())
	}

	adminToken := world.seedUserWithRole(t, tenantID, "acme-admin", controlplane.RoleTenantAdmin)
	admin := world.portalDo(t, http.MethodGet, "/api/admin/configuration/capabilities", adminToken, nil)
	if admin.Code != http.StatusOK {
		t.Fatalf("tenant_admin capabilities = %d body=%s", admin.Code, admin.Body.String())
	}

	memberToken := world.seedUserWithRole(t, tenantID, "acme-member", controlplane.RoleMember)
	member := world.portalDo(t, http.MethodGet, "/api/admin/configuration/capabilities", memberToken, nil)
	if member.Code != http.StatusForbidden {
		t.Fatalf("member capabilities = %d, want 403 body=%s", member.Code, member.Body.String())
	}

	unauthenticated := world.portalDo(t, http.MethodGet, "/api/admin/configuration/capabilities", "", nil)
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated capabilities = %d, want 401 body=%s", unauthenticated.Code, unauthenticated.Body.String())
	}
}
