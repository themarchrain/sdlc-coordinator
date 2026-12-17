import type { CSSProperties, KeyboardEvent as ReactKeyboardEvent, MouseEvent as ReactMouseEvent, ReactNode } from 'react'
import { useEffect, useRef, useState } from 'react'
import {
  ApiOutlined,
  AppstoreOutlined,
  AuditOutlined,
  BankOutlined,
  BulbOutlined,
  ControlOutlined,
  DatabaseOutlined,
  DownOutlined,
  FolderOutlined,
  MenuFoldOutlined,
  MenuUnfoldOutlined,
  ProfileOutlined,
  ReadOutlined,
  RobotOutlined,
  SettingOutlined,
  TeamOutlined,
} from '@ant-design/icons'
import { NavLink, useLocation, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { AppearanceDrawerButton } from '../components/AppearanceDrawer'
import { BrandIcon } from '../components/BrandIcon'
import { PageHeadingHostContext } from '../components/PageHeading'
import { RepositorySwitcher } from '../components/RepositorySwitcher'
import { SidebarAccountMenu } from './SidebarAccountMenu'
import { useReviewTemplatesEnabled } from './configurationStatus'
import { supportsRepositoryScope } from './repositoryScope'
import { useWorkspaceSession } from './workspaceSession'

const SIDEBAR_MIN_WIDTH = 232
const SIDEBAR_MAX_WIDTH = 420
const SIDEBAR_STEP = 16
const DEFAULT_SIDEBAR_WIDTH = 236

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

type NavEntry = { to: string; labelKey: string; icon: ReactNode; end?: boolean }
type NavGroupKey = 'workspace' | 'agents' | 'admin'

function withRepository(path: string, repositoryID: string | null) {
  if (!repositoryID) return path
  return `${path}?repository_id=${encodeURIComponent(repositoryID)}`
}

function clampSidebarWidth(width: number) {
  return Math.min(SIDEBAR_MAX_WIDTH, Math.max(SIDEBAR_MIN_WIDTH, width))
}

function readSidebarWidth(element: HTMLElement | null, fallback: number) {
  if (!element) return fallback
  const value = Number.parseFloat(getComputedStyle(element).getPropertyValue('--sidebar-w'))
  return Number.isFinite(value) ? value : fallback
}

function NavigationGroup({
  id,
  label,
  variant,
  items,
  open,
  onToggle,
  repositoryID,
}: {
  id: string
  label: string
  variant: 'caption' | 'title'
  items: NavEntry[]
  open: boolean
  onToggle: () => void
  repositoryID: string | null
}) {
  const { t } = useTranslation()
  return (
    <div className="nav-group">
      <button
        type="button"
        className={`nav-group-toggle ${variant === 'caption' ? 'nav-caption' : 'nav-group-title'}`}
        aria-expanded={open}
        aria-controls={id}
        onClick={onToggle}
      >
        <span>{label}</span>
        <DownOutlined className="nav-group-toggle__chevron" aria-hidden="true" />
      </button>
      <div className="nav-group-links" id={id} data-open={open}>
        {items.map((item) => (
          <NavLink key={item.to} to={withRepository(item.to, repositoryID)} end={item.end ?? false} title={t(item.labelKey)}>
            {item.icon}<span className="nav-label">{t(item.labelKey)}</span>
          </NavLink>
        ))}
      </div>
    </div>
  )
}

export function AppShell({ children }: { children: ReactNode }) {
  const [collapsed, setCollapsed] = useState(false)
  const [closedGroups, setClosedGroups] = useState<Record<NavGroupKey, boolean>>({
    workspace: false,
    agents: false,
    admin: false,
  })
  const [sidebarWidth, setSidebarWidth] = useState(DEFAULT_SIDEBAR_WIDTH)
  const [sidebarResized, setSidebarResized] = useState(false)
  const [resizing, setResizing] = useState(false)
  const stopResizeRef = useRef<(() => void) | null>(null)
  const roomRef = useRef<HTMLDivElement | null>(null)
  const [pageHeadingHost, setPageHeadingHost] = useState<HTMLDivElement | null>(null)
  const [searchParams] = useSearchParams()
  const location = useLocation()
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
  const workspaceItems: NavEntry[] = member
    ? [
        { to: '/', labelKey: 'shell:nav.workbench', icon: <AppstoreOutlined />, end: true },
        { to: '/requirements', labelKey: 'shell:nav.requirements', icon: <BulbOutlined /> },
        { to: '/tasks', labelKey: 'shell:nav.tasks', icon: <ProfileOutlined /> },
        { to: '/explorer', labelKey: 'shell:nav.explorer', icon: <DatabaseOutlined /> },
      ]
    : superAdminSolo
      ? superAdminWorkspaces
      : workspaces
  const adminItems: NavEntry[] = member
    ? []
    : superAdminSolo
      ? superAdminAdminWorkspaces
      : [
          ...visibleAdminWorkspaces.slice(0, 1),
          ...(role === 'tenant_admin' && reviewTemplatesEnabled ? [{ to: '/review-templates', labelKey: 'shell:nav.reviewTemplates', icon: <ReadOutlined /> }] : []),
          ...visibleAdminWorkspaces.slice(1),
          ...(role === 'tenant_admin' ? [{ to: '/org', labelKey: 'shell:nav.orgManagement', icon: <BankOutlined /> }] : []),
        ]
  const agentItems: NavEntry[] = superAdminSolo ? [] : agentWorkspaces

  useEffect(() => () => stopResizeRef.current?.(), [])

  const groupOpen = (key: NavGroupKey) => collapsed || !closedGroups[key]
  const toggleGroup = (key: NavGroupKey) => setClosedGroups((groups) => ({ ...groups, [key]: !groups[key] }))

  const applySidebarWidth = (width: number) => {
    setSidebarResized(true)
    setSidebarWidth(clampSidebarWidth(width))
  }

  const beginResize = (event: ReactMouseEvent<HTMLDivElement>) => {
    if (event.button !== 0) return
    event.preventDefault()
    stopResizeRef.current?.()
    const startX = event.clientX
    const startWidth = readSidebarWidth(roomRef.current, sidebarWidth)
    setResizing(true)
    const handleMove = (moveEvent: MouseEvent) => {
      if (moveEvent.buttons === 0) {
        stop()
        return
      }
      applySidebarWidth(startWidth + moveEvent.clientX - startX)
    }
    const stop = () => {
      setResizing(false)
      window.removeEventListener('mousemove', handleMove)
      window.removeEventListener('mouseup', stop)
      window.removeEventListener('blur', stop)
      stopResizeRef.current = null
    }
    stopResizeRef.current = stop
    window.addEventListener('mousemove', handleMove)
    window.addEventListener('mouseup', stop)
    window.addEventListener('blur', stop)
  }

  const resizeWithKeyboard = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    let width: number | undefined
    switch (event.key) {
      case 'ArrowLeft':
        width = sidebarWidth - SIDEBAR_STEP
        break
      case 'ArrowRight':
        width = sidebarWidth + SIDEBAR_STEP
        break
      case 'Home':
        width = SIDEBAR_MIN_WIDTH
        break
      case 'End':
        width = SIDEBAR_MAX_WIDTH
        break
      default:
        return
    }
    event.preventDefault()
    applySidebarWidth(width)
  }

  const shellStyle = collapsed || !sidebarResized ? undefined : ({ '--sidebar-w': `${sidebarWidth}px` } as CSSProperties)
  const showRepositorySwitcher = supportsRepositoryScope(location.pathname, role)

  return (
    <div ref={roomRef} className={`control-room${collapsed ? ' control-room--collapsed' : ''}${resizing ? ' control-room--resizing' : ''}`} style={shellStyle}>
      <aside className="control-sidebar">
        <header className="brand-block">
          <BrandIcon />
          <div><strong>Coordinator</strong><span>Control room</span></div>
        </header>

        <nav className="workspace-nav" aria-label={t('shell:nav.navAria')}>
          <NavigationGroup
            id="nav-group-workspace"
            label={t('shell:nav.workspaceGroup')}
            variant="caption"
            items={workspaceItems}
            open={groupOpen('workspace')}
            onToggle={() => toggleGroup('workspace')}
            repositoryID={repositoryID}
          />
          {agentItems.length > 0 ? (
            <NavigationGroup
              id="nav-group-agents"
              label={t('shell:nav.agentGroup')}
              variant="title"
              items={agentItems}
              open={groupOpen('agents')}
              onToggle={() => toggleGroup('agents')}
              repositoryID={repositoryID}
            />
          ) : null}
          {adminItems.length > 0 ? (
            <NavigationGroup
              id="nav-group-admin"
              label={t('shell:nav.adminGroup')}
              variant="title"
              items={adminItems}
              open={groupOpen('admin')}
              onToggle={() => toggleGroup('admin')}
              repositoryID={repositoryID}
            />
          ) : null}
        </nav>

        {collapsed ? null : (
          <div
            className="sidebar-resize-handle"
            role="separator"
            tabIndex={0}
            aria-orientation="vertical"
            aria-label={t('shell:resize.aria')}
            aria-valuemin={SIDEBAR_MIN_WIDTH}
            aria-valuemax={SIDEBAR_MAX_WIDTH}
            aria-valuenow={sidebarWidth}
            aria-valuetext={`${sidebarWidth}px`}
            onMouseDown={beginResize}
            onKeyDown={resizeWithKeyboard}
          />
        )}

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
          {showRepositorySwitcher ? <RepositorySwitcher /> : null}
        </header>
        <PageHeadingHostContext.Provider value={pageHeadingHost}>
          <main className="workspace-canvas">{children}</main>
        </PageHeadingHostContext.Provider>
      </section>
    </div>
  )
}
