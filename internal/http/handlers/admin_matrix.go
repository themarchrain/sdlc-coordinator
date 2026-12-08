package handlers

import (
	"net/http"

	"sdlc-coordinator/internal/controlplane"
	"sdlc-coordinator/internal/i18n"

	"github.com/gin-gonic/gin"
)

// AdminRouteAccess 是一条 /api/admin 路由对三角色的放行位。
type AdminRouteAccess struct {
	SuperAdmin bool
	// SuperAdminSupportOnly：super_admin 仅在支持访问（带审计）
	// 中放行；tenant_admin/member 列不受影响。
	SuperAdminSupportOnly bool
	TenantAdmin           bool
	Member                bool
}

// AdminRoutePolicy 按 gin FullPath 查找矩阵放行位；未登记则 found=false，门禁 fail-closed。
type AdminRoutePolicy interface {
	Lookup(method, path string) (AdminRouteAccess, bool)
}

// SetAdminRoutePolicy 注入 /api/admin 矩阵；由 router 装配。
func (handler *ControlPlaneHandler) SetAdminRoutePolicy(policy AdminRoutePolicy) {
	handler.adminPolicy = policy
}

// RequireAdminMatrix 在已通过 RequirePortalAuth 的请求上执行矩阵 RBAC：
// 未登录 401；无组织作用域 403 tenant_scope_required；角色不足 403；
// super_admin 不要求组织作用域。
func (handler *ControlPlaneHandler) RequireAdminMatrix(c *gin.Context) {
	info := handler.sessionInfo(c)
	if info == nil {
		writeLocalizedError(c, http.StatusUnauthorized, "unauthenticated", i18n.KeyAuthSignInRequired)
		c.Abort()
		return
	}
	if handler.adminPolicy == nil {
		writeLocalizedError(c, http.StatusForbidden, "forbidden", i18n.KeyAuthForbidden)
		c.Abort()
		return
	}
	access, found := handler.adminPolicy.Lookup(c.Request.Method, c.FullPath())
	if !found {
		writeLocalizedError(c, http.StatusForbidden, "forbidden", i18n.KeyAuthForbidden)
		c.Abort()
		return
	}
	allowed, code, key := decideAdminMatrix(info, access)
	if !allowed {
		writeLocalizedError(c, http.StatusForbidden, code, key)
		c.Abort()
		return
	}
	if info.EffectiveTenant != nil {
		c.Set(cpTenantKey, info.EffectiveTenant)
		c.Set(cpRoleKey, info.EffectiveRole)
		c.Set(cpSupportKey, info.SupportMode)
	}
	c.Next()
}

func decideAdminMatrix(info *controlplane.SessionInfo, access AdminRouteAccess) (bool, string, i18n.Key) {
	if info.SuperAdminMode {
		if access.SuperAdmin {
			return true, "", ""
		}
		// 业务面收窄为 support_only——仅在带审计的支持访问中放行。
		if access.SuperAdminSupportOnly && info.SupportMode {
			return true, "", ""
		}
		return false, "forbidden", i18n.KeyAuthForbidden
	}
	if info.EffectiveTenant == nil {
		return false, "tenant_scope_required", i18n.KeyAuthTenantScopeRequired
	}
	if info.EffectiveTenant.Status != controlplane.TenantStatusActive {
		return false, "tenant_disabled", i18n.KeyAuthTenantDisabled
	}
	switch info.EffectiveRole {
	case controlplane.RoleTenantAdmin:
		if access.TenantAdmin {
			return true, "", ""
		}
	case controlplane.RoleMember:
		if access.Member {
			return true, "", ""
		}
	}
	return false, "forbidden", i18n.KeyAuthForbidden
}
