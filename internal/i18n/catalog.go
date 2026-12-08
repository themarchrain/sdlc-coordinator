package i18n

import "fmt"

// Key identifies a system-owned message in the embedded catalog.
type Key string

const (
	KeyCommonMessageUnavailable Key = "common.messageUnavailable"

	KeyAuthSignInRequired          Key = "auth.signInRequired"
	KeyAuthPasswordChangeRequired  Key = "auth.passwordChangeRequired"
	KeyAuthSessionRevoked          Key = "auth.sessionRevoked"
	KeyAuthSuperAdminScopeRequired Key = "auth.superAdminScopeRequired"
	KeyAuthTenantScopeRequired     Key = "auth.tenantScopeRequired"
	KeyAuthTenantDisabled          Key = "auth.tenantDisabled"
	KeyAuthAdminRoleRequired       Key = "auth.adminRoleRequired"
	KeyAuthSuperAdminRoleRequired  Key = "auth.superAdminRoleRequired"
	KeyAuthForbidden               Key = "auth.forbidden"

	KeyConfigurationGateNotReady Key = "configuration.gateNotReady"
)

type catalogEntry struct {
	zh string
	en string
}

var catalog = map[Key]catalogEntry{
	KeyCommonMessageUnavailable: {zh: "提示暂不可用。", en: "Message unavailable."},

	KeyAuthSignInRequired:          {zh: "请先登录", en: "Please sign in."},
	KeyAuthPasswordChangeRequired:  {zh: "首次登录请先修改密码", en: "Change your password before continuing."},
	KeyAuthSessionRevoked:          {zh: "会话已失效，请重新登录", en: "Your session has expired. Please sign in again."},
	KeyAuthSuperAdminScopeRequired: {zh: "超级管理员需通过支持访问进入组织上下文", en: "Super administrators must enter an organization through support access."},
	KeyAuthTenantScopeRequired:     {zh: "请先选择组织", en: "Select an organization first."},
	KeyAuthTenantDisabled:          {zh: "该组织已被停用", en: "This organization is disabled."},
	KeyAuthAdminRoleRequired:       {zh: "需要组织管理员权限", en: "Organization administrator permission is required."},
	KeyAuthSuperAdminRoleRequired:  {zh: "需要超级管理员权限", en: "Super administrator permission is required."},
	KeyAuthForbidden:               {zh: "没有执行该操作的权限", en: "You do not have permission to perform this action."},

	KeyConfigurationGateNotReady: {zh: "Coordinator 尚未完成运行配置，当前入口不会推进状态机", en: "The coordinator has not finished runtime configuration; this entry point will not advance the state machine."},
}

// Text renders one catalog entry in the requested language. A missing entry
// falls back to Chinese, and an unknown key never echoes itself.
func Text(locale Locale, key Key, args ...any) string {
	template := catalogText(locale, key)
	if template == "" {
		template = catalogText(locale, KeyCommonMessageUnavailable)
	}
	if len(args) == 0 {
		return template
	}
	return fmt.Sprintf(template, args...)
}

func catalogText(locale Locale, key Key) string {
	entry, ok := catalog[key]
	if !ok {
		return ""
	}
	if locale == EN {
		if entry.en != "" {
			return entry.en
		}
		return entry.zh
	}
	if entry.zh != "" {
		return entry.zh
	}
	return entry.en
}
