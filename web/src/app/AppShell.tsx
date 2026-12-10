import type { ReactNode } from 'react'
import { useState } from 'react'
import {
  ApiOutlined,
  AppstoreOutlined,
  AuditOutlined,
  BankOutlined,
  BulbOutlined,
  ControlOutlined,
  DatabaseOutlined,
  FolderOutlined,
  MenuFoldOutlined,
  MenuUnfoldOutlined,
  ProfileOutlined,
  ReadOutlined,
  RobotOutlined,
  SettingOutlined,
  TeamOutlined,
} from '@ant-design/icons'
import { NavLink, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { AppearanceDrawerButton } from '../components/AppearanceDrawer'
import { PageHeadingHostContext } from '../components/PageHeading'
import { RepositorySwitcher } from '../components/RepositorySwitcher'
import { SidebarAccountMenu } from './SidebarAccountMenu'
import { useReviewTemplatesEnabled } from './configurationStatus'
import { useWorkspaceSession } from './workspaceSession'

const workspaces = [
  { to: '/', labelKey: 'shell:nav.overview', icon: <AppstoreOutlined />, end: true },
  { to: '/requirements', labelKey: 'shell:nav.requirements', icon: <BulbOutlined /> },
  { to: '/repositories', labelKey: 'shell:nav.repositories', icon: <FolderOutlined /> },
  { to: '/tasks', labelKey: 'shell:nav.tasks', icon: <ProfileOutlined /> },
  { to: '/explorer', labelKey: 'shell:nav.explorer', icon: <DatabaseOutlined /> },
]

const adminWorkspaces = [
  { to: '/people', labelKey: 'shell:nav.people', icon: <TeamOutlined /> },
  { to: '/settings', labelKey: 'shell:nav.settings', icon: <SettingOutlined /> },
  { to: '/operations', labelKey: 'shell:nav.operations', icon: <ControlOutlined /> },
  { to: '/connectors', labelKey: 'shell:nav.connectors', icon: <ApiOutlined /> },
]

const agentWorkspaces = [
  { to: '/agents', labelKey: 'shell:nav.agents', icon: <RobotOutlined /> },
]

// 超管是独立身份、不属于任何组织：工作区只留系统总览，业务视图整体退出；
// 管理组换成系统配置 + 超管子应用两个入口。
const superAdminWorkspaces = [
  { to: '/', labelKey: 'shell:nav.systemOverview', icon: <AppstoreOutlined />, end: true },
]

const superAdminAdminWorkspaces = [
  { to: '/settings', labelKey: 'shell:nav.settings', icon: <SettingOutlined /> },
  { to: '/super-admin/tenants', labelKey: 'shell:nav.orgManagement', icon: <BankOutlined /> },
  { to: '/super-admin/audit-log', labelKey: 'shell:nav.auditLog', icon: <AuditOutlined /> },
]

function withRepository(path: string, repositoryID: string | null) {
  if (!repositoryID) return path
  return `${path}?repository_id=${encodeURIComponent(repositoryID)}`
}

export function AppShell({ children }: { children: ReactNode }) {
  const [collapsed, setCollapsed] = useState(false)
  const [pageHeadingHost, setPageHeadingHost] = useState<HTMLDivElement | null>(null)
  const [searchParams] = useSearchParams()
  const repositoryID = searchParams.get('repository_id')
  const { role, superAdmin } = useWorkspaceSession()
  const { t } = useTranslation()
  const reviewTemplatesEnabled = useReviewTemplatesEnabled()
  const member = role === 'member' && !superAdmin
  // 超管无租户身份：菜单整体收敛为系统级三件事（系统总览 / 系统配置 /
  // 组织管理+审计日志），Agent 观测组对超管隐藏；支持访问中的超管 role 视作
  // tenant_admin，走组织侧完整菜单，不受此收敛影响。
  const superAdminSolo = role === 'super_admin'
  // 支持访问中的超管（superAdmin 标记仍在）可继续直达系统配置排障。
  const visibleAdminWorkspaces = adminWorkspaces.filter((item) => item.to !== '/settings' || superAdmin)
  const workspaceItems = member
    ? [
        { to: '/', labelKey: 'shell:nav.workbench', icon: <AppstoreOutlined />, end: true },
        { to: '/requirements', labelKey: 'shell:nav.requirements', icon: <BulbOutlined /> },
        { to: '/tasks', labelKey: 'shell:nav.tasks', icon: <ProfileOutlined /> },
        { to: '/explorer', labelKey: 'shell:nav.explorer', icon: <DatabaseOutlined /> },
      ]
    : superAdminSolo
      ? superAdminWorkspaces
      : workspaces
  const adminItems = member
    ? []
    : superAdminSolo
      ? superAdminAdminWorkspaces
      : [
          ...visibleAdminWorkspaces.slice(0, 1),
          ...(role === 'tenant_admin' && reviewTemplatesEnabled ? [{ to: '/review-templates', labelKey: 'shell:nav.reviewTemplates', icon: <ReadOutlined /> }] : []),
          ...visibleAdminWorkspaces.slice(1),
          ...(role === 'tenant_admin' ? [{ to: '/org', labelKey: 'shell:nav.orgManagement', icon: <BankOutlined /> }] : []),
        ]
  const agentItems = superAdminSolo ? [] : agentWorkspaces

  return (
    <div className={`control-room${collapsed ? ' control-room--collapsed' : ''}`}>
      <aside className="control-sidebar">
        <header className="brand-block">
          <div className="brand-mark" aria-hidden="true"><span /><span /><span /></div>
          <div><strong>Coordinator</strong><span>Control room</span></div>
        </header>

        <nav className="workspace-nav" aria-label={t('shell:nav.navAria')}>
          <div className="nav-caption">{t('shell:nav.workspaceGroup')}</div>
          {workspaceItems.map((item) => (
            <NavLink key={item.to} to={withRepository(item.to, repositoryID)} end={'end' in item ? item.end : false} title={t(item.labelKey)}>
              {item.icon}<span className="nav-label">{t(item.labelKey)}</span>
            </NavLink>
          ))}
          {agentItems.length > 0 ? (
            <>
              <div className="nav-group-title">{t('shell:nav.agentGroup')}</div>
              {agentItems.map((item) => (
                <NavLink key={item.to} to={withRepository(item.to, repositoryID)} title={t(item.labelKey)}>
                  {item.icon}<span className="nav-label">{t(item.labelKey)}</span>
                </NavLink>
              ))}
            </>
          ) : null}
          {adminItems.length > 0 ? (
            <>
              <div className="nav-group-title">{t('shell:nav.adminGroup')}</div>
              {adminItems.map((item) => (
                <NavLink key={item.to} to={withRepository(item.to, repositoryID)} title={t(item.labelKey)}>
                  {item.icon}<span className="nav-label">{t(item.labelKey)}</span>
                </NavLink>
              ))}
            </>
          ) : null}
        </nav>

        {/* 账号菜单：所有进入外壳的身份共用；置于折叠按钮上方，窄屏随栅格上移到品牌行。 */}
        <SidebarAccountMenu collapsed={collapsed} />

        <button
          type="button"
          className="collapse-toggle"
          aria-label={collapsed ? t('shell:collapse.expand') : t('shell:collapse.collapse')}
          onClick={() => setCollapsed((value) => !value)}
        >
          {collapsed ? <MenuUnfoldOutlined /> : <MenuFoldOutlined />}
        </button>
      </aside>

      <section className="control-stage">
        <header className="context-bar">
          <div className="context-heading-slot" ref={setPageHeadingHost} />
          {/* 外观主题入口：本地浏览器偏好，对所有登录角色开放（含无 /settings 路由的成员）。 */}
          <AppearanceDrawerButton />
          <RepositorySwitcher />
        </header>
        <PageHeadingHostContext.Provider value={pageHeadingHost}>
          <main className="workspace-canvas">{children}</main>
        </PageHeadingHostContext.Provider>
      </section>
    </div>
  )
}
