import { Spin } from 'antd'
import { lazy, Suspense, type ReactNode } from 'react'
import { Navigate, Route, Routes } from 'react-router-dom'

import { LoadingState } from '../components/PageState'
import { MemberHomePage } from '../pages/MemberHomePage'
import { OverviewPage } from '../pages/OverviewPage'
import { LoginPage } from '../pages/LoginPage'
import { SuperAdminOverviewPage } from '../superadmin/SuperAdminOverviewPage'
import { AppShell } from './AppShell'
import { AuthenticationBoundary } from './AuthenticationBoundary'
import { ConfigurationBoundary } from './ConfigurationBoundary'
import { useReviewTemplatesEnabled } from './configurationStatus'
import { useWorkspaceSession, type WorkspaceRole } from './workspaceSession'

const ConfigurationPage = lazy(() => import('../pages/ConfigurationPage').then((module) => ({ default: module.ConfigurationPage })))
const DataExplorerPage = lazy(() => import('../pages/DataExplorerPage').then((module) => ({ default: module.DataExplorerPage })))
const OperationsPage = lazy(() => import('../pages/OperationsPage').then((module) => ({ default: module.OperationsPage })))
const OrgManagementPage = lazy(() => import('../portal/OrgManagementPage').then((module) => ({ default: module.OrgManagementPage })))
const OrgConfigurationPage = lazy(() => import('../pages/OrgConfigurationPage').then((module) => ({ default: module.OrgConfigurationPage })))
const OrgAgentSettingsPage = lazy(() => import('../pages/OrgAgentSettingsPage').then((module) => ({ default: module.OrgAgentSettingsPage })))
const PeoplePage = lazy(() => import('../pages/PeoplePage').then((module) => ({ default: module.PeoplePage })))
const RepositoriesPage = lazy(() => import('../pages/RepositoriesPage').then((module) => ({ default: module.RepositoriesPage })))
const RequirementsPage = lazy(() => import('../pages/RequirementsPage').then((module) => ({ default: module.RequirementsPage })))
const ReviewTemplatesPage = lazy(() => import('../pages/ReviewTemplatesPage').then((module) => ({ default: module.ReviewTemplatesPage })))
const TasksPage = lazy(() => import('../pages/TasksPage').then((module) => ({ default: module.TasksPage })))
const ConnectorsPage = lazy(() => import('../pages/ConnectorsPage').then((module) => ({ default: module.ConnectorsPage })))
const AgentObservabilityPage = lazy(() => import('../pages/AgentObservabilityPage').then((module) => ({ default: module.AgentObservabilityPage })))
const PortalApp = lazy(() => import('../portal/PortalApp').then((module) => ({ default: module.PortalApp })))
const SuperAdminApp = lazy(() => import('../superadmin/SuperAdminApp').then((module) => ({ default: module.SuperAdminApp })))

const rank: Record<WorkspaceRole, number> = { member: 0, tenant_admin: 1, super_admin: 2 }

function RoleGate({ min, children }: { min: WorkspaceRole; children: ReactNode }) {
  const { role, superAdmin } = useWorkspaceSession()
  const current = superAdmin ? 2 : rank[role]
  if (current < rank[min]) return <Navigate to="/" replace />
  return children
}

// SupportOnlyGate：组织级业务页面（需求/仓库/任务/数据/人员/安全操作/
// 连接器/Agent 观测）对无支持访问的超管整体关闭——直达 URL 一律引导回
// 首页，不再渲染必然 403 或越权可见的页面；支持访问中（role 降为
// tenant_admin）与组织管理员不受影响。
function SupportOnlyGate({ children }: { children: ReactNode }) {
  const { superAdmin, session } = useWorkspaceSession()
  if (superAdmin && !session?.support?.active) return <Navigate to="/" replace />
  return children
}

// ReviewTemplatesGate：全站开关缺失或关闭时，模板页直达 URL 回到首页；
// 导航入口同样按这个开关隐藏，后端仍逐次校验。
function ReviewTemplatesGate({ children }: { children: ReactNode }) {
  if (!useReviewTemplatesEnabled()) return <Navigate to="/" replace />
  return children
}

// 首页按身份分流：超管看系统总览（组织规模），成员看工作台，
// 组织管理员（含支持访问中的超管）看组织级运行总览。
function HomeRoute() {
  const { role } = useWorkspaceSession()
  if (role === 'super_admin') return <SuperAdminOverviewPage />
  if (role === 'member') return <MemberHomePage />
  return <OverviewPage />
}

export function App() {
  return (
    <Routes>
      <Route path="login" element={<LoginPage />} />
      <Route path="portal/*" element={<Suspense fallback={<main className="flex min-h-screen items-center justify-center"><Spin /></main>}><PortalApp /></Suspense>} />
      <Route path="*" element={<AuthenticationBoundary><ConfigurationBoundary><AppShell><Suspense fallback={<LoadingState />}><AdminRoutes /></Suspense></AppShell></ConfigurationBoundary></AuthenticationBoundary>} />
    </Routes>
  )
}

function AdminRoutes() {
  return (
    <Routes>
          <Route index element={<HomeRoute />} />
          <Route path="setup" element={<RoleGate min="super_admin"><ConfigurationPage /></RoleGate>} />
          <Route path="settings" element={<RoleGate min="super_admin"><ConfigurationPage /></RoleGate>} />
          <Route path="people" element={<RoleGate min="tenant_admin"><SupportOnlyGate><PeoplePage /></SupportOnlyGate></RoleGate>} />
          {/* 组织管理内嵌工作台：菜单直达 /org；portal 区只留无壳页。 */}
          <Route path="org" element={<RoleGate min="tenant_admin"><OrgManagementPage /></RoleGate>} />
          {/* 组织段运行配置（代码仓库默认值+通知）：组织管理员向导，保存热生效。 */}
          <Route path="org/settings" element={<RoleGate min="tenant_admin"><OrgConfigurationPage /></RoleGate>} />
          <Route path="org/settings/agents" element={<RoleGate min="tenant_admin"><OrgAgentSettingsPage /></RoleGate>} />
          <Route path="requirements" element={<SupportOnlyGate><RequirementsPage /></SupportOnlyGate>} />
          <Route path="repositories" element={<RoleGate min="tenant_admin"><SupportOnlyGate><RepositoriesPage /></SupportOnlyGate></RoleGate>} />
          <Route path="review-templates" element={<RoleGate min="tenant_admin"><SupportOnlyGate><ReviewTemplatesGate><ReviewTemplatesPage /></ReviewTemplatesGate></SupportOnlyGate></RoleGate>} />
          <Route path="tasks" element={<SupportOnlyGate><TasksPage /></SupportOnlyGate>} />
          <Route path="explorer" element={<SupportOnlyGate><DataExplorerPage /></SupportOnlyGate>} />
          <Route path="connectors" element={<RoleGate min="tenant_admin"><SupportOnlyGate><ConnectorsPage /></SupportOnlyGate></RoleGate>} />
          <Route path="operations" element={<RoleGate min="tenant_admin"><SupportOnlyGate><OperationsPage /></SupportOnlyGate></RoleGate>} />
          <Route path="agents" element={<SupportOnlyGate><AgentObservabilityPage /></SupportOnlyGate>} />
          {/* 超管子应用整合进主壳：页面渲染在 AppShell 内，子应用自带会话门闸。 */}
          <Route path="super-admin/*" element={<SuperAdminApp />} />
          <Route path="*" element={<Navigate to="/" replace />} />
    </Routes>
  )
}
