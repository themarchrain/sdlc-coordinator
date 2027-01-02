import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { adminApi } from '../api/client'
import { PortalApiError, portalApi, type PortalRunner, type PortalSessionPayload, type PortalTenantSummary } from '../api/portal'
import { setLocale } from '../i18n'
import { App } from '../app/App'
import { feedback } from '../ui/feedback'
import { TenantsPage } from './TenantsPage'
import { TenantDetailPage } from './TenantDetailPage'
import { AuditLogPage } from './AuditLogPage'
import { SuperAdminApp } from './SuperAdminApp'

afterEach(() => vi.restoreAllMocks())

const tenants: PortalTenantSummary[] = [
  { id: 1, slug: 'acme', display_name: 'Acme 组织', status: 'active', member_count: 5, runner_count: 1, created_at: '2026-09-01T00:00:00Z' },
  { id: 2, slug: 'beta', display_name: 'Beta 组织', status: 'disabled', member_count: 3, runner_count: 0, created_at: '2026-09-02T00:00:00Z' },
]

const availableRunner: PortalRunner = {
  id: 10,
  name: 'runner-a',
  endpoint_url: 'http://runner-a:8081',
  tenant_id: null,
  tenant_slug: '',
  tenant_display_name: '',
  tenant_status: '',
  created_at: '2026-09-01T00:00:00Z',
  updated_at: '2026-09-01T00:00:00Z',
}

const assignedRunner: PortalRunner = {
  ...availableRunner,
  id: 11,
  name: 'runner-b',
  endpoint_url: 'http://runner-b:8081',
  tenant_id: 2,
  tenant_slug: 'beta',
  tenant_display_name: 'Beta 组织',
  tenant_status: 'disabled',
}

function runnerPool(runners: PortalRunner[]) {
  const available = runners.filter((runner) => runner.tenant_id === null).length
  return {
    runners,
    summary: { total: runners.length, available_count: available, assigned_count: runners.length - available },
  }
}

describe('TenantsPage', () => {
  it('renders the tenant table and lifecycle actions with 组织 wording', async () => {
    vi.spyOn(portalApi, 'superListTenants').mockResolvedValue({ tenants })
    render(
      <MemoryRouter initialEntries={['/super-admin/tenants']}>
        <Routes>
          <Route path="/super-admin/tenants" element={<TenantsPage />} />
        </Routes>
      </MemoryRouter>,
    )
    expect(await screen.findByText('Acme 组织')).toBeInTheDocument()
    expect(screen.getByText('Beta 组织')).toBeInTheDocument()
    expect(screen.getByText('正常')).toHaveClass('status-tag', 'ant-tag-success')
    expect(screen.getByText('已停用')).toHaveClass('status-tag', 'ant-tag-default')
    const acmeRow = screen.getByText('Acme 组织').closest('tr')!
    expect(within(acmeRow).getByText('5').nextElementSibling).toHaveTextContent('1')
    const betaRow = screen.getByText('Beta 组织').closest('tr')!
    expect(within(betaRow).getByText('未分配')).toHaveClass('ant-tag-warning')
    expect(document.body.textContent).not.toContain('租户')
    expect(document.body.textContent).not.toContain('公司')
    expect(document.body.textContent).not.toContain('企业')
  })

  it('renders the organization list in English while keeping raw organization data', async () => {
    await setLocale('en')
    vi.spyOn(portalApi, 'superListTenants').mockResolvedValue({ tenants })
    render(
      <MemoryRouter initialEntries={['/super-admin/tenants']}>
        <Routes>
          <Route path="/super-admin/tenants" element={<TenantsPage />} />
        </Routes>
      </MemoryRouter>,
    )
    expect(await screen.findByText('Acme 组织')).toBeInTheDocument()
    expect(screen.getByText('Organizations')).toBeInTheDocument()
    expect(screen.getByText('Active')).toBeInTheDocument()
    expect(screen.getByText('Disabled')).toBeInTheDocument()
  })

  it('creates a tenant via the dialog', async () => {
    const user = userEvent.setup()
    vi.spyOn(portalApi, 'superListTenants').mockResolvedValue({ tenants })
    vi.spyOn(portalApi, 'superListRunners').mockResolvedValue(runnerPool([availableRunner]))
    const created = vi.spyOn(portalApi, 'superCreateTenant').mockResolvedValue({
      tenant: { id: 3, slug: 'gamma', display_name: 'Gamma 组织', status: 'active' },
    })
    render(
      <MemoryRouter initialEntries={['/super-admin/tenants']}>
        <Routes>
          <Route path="/super-admin/tenants" element={<TenantsPage />} />
        </Routes>
      </MemoryRouter>,
    )
    await user.click(await screen.findByRole('button', { name: /新建组织/ }))
    expect(await screen.findByText('当前空闲 Runner：1 台')).toBeInTheDocument()
    await user.type(await screen.findByLabelText('组织标识'), 'gamma')
    await user.type(screen.getByLabelText('组织名称'), 'Gamma 组织')
    await user.click(screen.getByRole('button', { name: /创\s*建/ }))
    await waitFor(() => expect(created).toHaveBeenCalledWith('gamma', 'Gamma 组织'))
  })

  it('creates a tenant bound to a selected idle runner', async () => {
    const user = userEvent.setup()
    vi.spyOn(portalApi, 'superListTenants').mockResolvedValue({ tenants })
    vi.spyOn(portalApi, 'superListRunners').mockResolvedValue(runnerPool([availableRunner, assignedRunner]))
    const created = vi.spyOn(portalApi, 'superCreateTenant').mockResolvedValue({
      tenant: { id: 3, slug: 'gamma', display_name: 'Gamma 组织', status: 'active' },
    })
    render(
      <MemoryRouter initialEntries={['/super-admin/tenants']}>
        <Routes>
          <Route path="/super-admin/tenants" element={<TenantsPage />} />
        </Routes>
      </MemoryRouter>,
    )
    await user.click(await screen.findByRole('button', { name: /新建组织/ }))
    expect(await screen.findByText('当前空闲 Runner：1 台')).toBeInTheDocument()
    fireEvent.mouseDown(screen.getByRole('combobox', { name: '绑定 Runner' }))
    fireEvent.click(await screen.findByText('runner-a · http://runner-a:8081'))
    await user.type(screen.getByLabelText('组织标识'), 'gamma')
    await user.type(screen.getByLabelText('组织名称'), 'Gamma 组织')
    await user.click(screen.getByRole('button', { name: /创\s*建/ }))
    await waitFor(() => expect(created).toHaveBeenCalledWith('gamma', 'Gamma 组织', 10))
  })

  it('blocks creation and links to the runner pool when no runner is available', async () => {
    const user = userEvent.setup()
    vi.spyOn(portalApi, 'superListTenants').mockResolvedValue({ tenants })
    vi.spyOn(portalApi, 'superListRunners').mockResolvedValue(runnerPool([assignedRunner]))
    render(
      <MemoryRouter initialEntries={['/super-admin/tenants']}>
        <Routes>
          <Route path="/super-admin/tenants" element={<TenantsPage />} />
        </Routes>
      </MemoryRouter>,
    )
    await user.click(await screen.findByRole('button', { name: /新建组织/ }))
    expect(await screen.findByText('当前可用 Runner 数量为 0，暂不可用。请先由运维部署实例并在 Runner 池登记后再创建组织')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '前往 Runner 池登记' })).toHaveAttribute('href', '/super-admin/runners')
    expect(screen.getByRole('button', { name: /创\s*建/ })).toBeDisabled()
    expect(screen.queryByRole('combobox', { name: '绑定 Runner' })).not.toBeInTheDocument()
  })

  it('guides the super admin to the runner pool when restoring finds no idle runner', async () => {
    const user = userEvent.setup()
    vi.spyOn(portalApi, 'superListTenants').mockResolvedValue({ tenants })
    const restore = vi.spyOn(portalApi, 'superRestoreTenant').mockRejectedValue(
      new PortalApiError(409, 'no_available_runner', 'no available runner'),
    )
    const errorFeedback = vi.spyOn(feedback.message, 'error')
    render(
      <MemoryRouter initialEntries={['/super-admin/tenants']}>
        <Routes>
          <Route path="/super-admin/tenants" element={<TenantsPage />} />
        </Routes>
      </MemoryRouter>,
    )
    const betaRow = (await screen.findByText('Beta 组织')).closest('tr')!
    await user.click(within(betaRow).getByRole('button', { name: /恢\s*复/ }))
    await waitFor(() => expect(restore).toHaveBeenCalledWith(2))
    await waitFor(() => expect(errorFeedback).toHaveBeenCalledWith(
      '当前无可用空闲 Runner，无法恢复组织。请先前往 Runner 池登记空闲 Runner 后再恢复。',
    ))
  })
})

describe('TenantDetailPage', () => {
  it('provisions a tenant admin and reveals the one-time initial password', async () => {
    const user = userEvent.setup()
    vi.spyOn(portalApi, 'superListTenantMembers').mockResolvedValue({ members: [] })
    vi.spyOn(portalApi, 'superListInviteCodes').mockResolvedValue({ invite_codes: [] })
    vi.spyOn(portalApi, 'superListRunnerAssignments').mockResolvedValue({ runner_assignments: [] })
    vi.spyOn(portalApi, 'superListRunners').mockResolvedValue(runnerPool([]))
    const provision = vi.spyOn(portalApi, 'superProvisionAdmin').mockResolvedValue({
      user_id: 9, username: 'new-admin', initial_password: 'INITIAL-PASS-01',
    })

    render(
      <MemoryRouter initialEntries={['/super-admin/tenants/1']}>
        <Routes>
          <Route path="/super-admin/tenants/:id" element={<TenantDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )
    await user.type(await screen.findByPlaceholderText('用户名'), 'new-admin')
    await user.click(screen.getByRole('button', { name: /开通组织管理员/ }))
    await waitFor(() => expect(provision).toHaveBeenCalledWith(1, 'new-admin'))
    expect(await screen.findByText(/INITIAL-PASS-01/)).toBeInTheDocument()
  })

  it('renders member roles and invite states with shared status tags', async () => {
    vi.spyOn(portalApi, 'superListTenantMembers').mockResolvedValue({
      members: [
        { user_id: 11, username: 'admin', role: 'tenant_admin', created_at: '2026-09-01T00:00:00Z' },
        { user_id: 12, username: 'member', role: 'member', created_at: '2026-09-02T00:00:00Z' },
      ],
    })
    const future = new Date(Date.now() + 60 * 60 * 1000).toISOString()
    const past = new Date(Date.now() - 60 * 60 * 1000).toISOString()
    vi.spyOn(portalApi, 'superListInviteCodes').mockResolvedValue({
      invite_codes: [
        { id: 1, role: 'member', expires_at: future, max_uses: 1, used_count: 0, revoked_at: null, created_by: 9, created_at: '2026-09-01T00:00:00Z' },
        { id: 2, role: 'member', expires_at: future, max_uses: 1, used_count: 0, revoked_at: '2026-09-03T00:00:00Z', created_by: 9, created_at: '2026-09-01T00:00:00Z' },
        { id: 3, role: 'member', expires_at: past, max_uses: 1, used_count: 0, revoked_at: null, created_by: 9, created_at: '2026-09-01T00:00:00Z' },
        { id: 4, role: 'member', expires_at: future, max_uses: 1, used_count: 1, revoked_at: null, created_by: 9, created_at: '2026-09-01T00:00:00Z' },
      ],
    })
    vi.spyOn(portalApi, 'superListRunnerAssignments').mockResolvedValue({ runner_assignments: [] })
    vi.spyOn(portalApi, 'superListRunners').mockResolvedValue(runnerPool([]))

    render(
      <MemoryRouter initialEntries={['/super-admin/tenants/1']}>
        <Routes>
          <Route path="/super-admin/tenants/:id" element={<TenantDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    expect(await screen.findByText('admin')).toBeInTheDocument()
    expect(screen.getByText('组织管理员')).toHaveClass('status-tag', 'ant-tag-processing')
    expect(screen.getByText('成员')).toHaveClass('status-tag', 'ant-tag-default')
    expect(screen.getByText('可用')).toHaveClass('status-tag', 'ant-tag-success')
    expect(screen.getByText('已吊销')).toHaveClass('status-tag', 'ant-tag-error')
    expect(screen.getByText('已过期')).toHaveClass('status-tag', 'ant-tag-warning')
    expect(screen.getByText('已用尽')).toHaveClass('status-tag', 'ant-tag-warning')
  })

  it('binds runners through a selection-only panel with occupied runners disabled', async () => {
    const user = userEvent.setup()
    const ownRunner: PortalRunner = { ...availableRunner, id: 1, name: 'own-runner', tenant_id: 1, tenant_slug: 'acme', tenant_display_name: 'Acme 组织', tenant_status: 'active' }
    const idleRunner: PortalRunner = { ...availableRunner, id: 2, name: 'idle-runner', endpoint_url: 'http://idle:8081' }
    const otherRunner: PortalRunner = { ...availableRunner, id: 3, name: 'other-runner', endpoint_url: 'http://other:8081', tenant_id: 2, tenant_slug: 'beta', tenant_display_name: 'Beta 组织', tenant_status: 'disabled' }
    vi.spyOn(portalApi, 'superListTenantMembers').mockResolvedValue({ members: [] })
    vi.spyOn(portalApi, 'superListInviteCodes').mockResolvedValue({ invite_codes: [] })
    vi.spyOn(portalApi, 'superListRunnerAssignments').mockResolvedValue({
      runner_assignments: [{ id: 1, name: 'own-runner', endpoint_url: ownRunner.endpoint_url, created_at: ownRunner.created_at }],
    })
    vi.spyOn(portalApi, 'superListRunners').mockResolvedValue(runnerPool([ownRunner, idleRunner, otherRunner]))
    const replace = vi.spyOn(portalApi, 'superReplaceRunnerAssignments').mockResolvedValue({ ok: true })

    render(
      <MemoryRouter initialEntries={['/super-admin/tenants/1']}>
        <Routes>
          <Route path="/super-admin/tenants/:id" element={<TenantDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    const own = await screen.findByRole('checkbox', { name: /own-runner/ })
    const idle = screen.getByRole('checkbox', { name: /idle-runner/ })
    const other = screen.getByRole('checkbox', { name: /other-runner/ })
    expect(own).toBeChecked()
    expect(own).toBeEnabled()
    expect(idle).not.toBeChecked()
    expect(idle).toBeEnabled()
    expect(other).not.toBeChecked()
    expect(other).toBeDisabled()
    expect(screen.getByText('归属组织：Beta 组织')).toBeInTheDocument()
    expect(document.querySelector('textarea')).toBeNull()
    expect(screen.queryByRole('button', { name: /登记 Runner/ })).not.toBeInTheDocument()

    await user.click(idle)
    await user.click(screen.getByRole('button', { name: /保\s*存/ }))
    await waitFor(() => expect(replace).toHaveBeenCalledWith(1, [1, 2]))
  })

  it('shows only a read-only hint when no idle runner can be selected', async () => {
    const otherRunner: PortalRunner = { ...availableRunner, id: 3, name: 'other-runner', endpoint_url: 'http://other:8081', tenant_id: 2, tenant_slug: 'beta', tenant_display_name: 'Beta 组织', tenant_status: 'disabled' }
    vi.spyOn(portalApi, 'superListTenantMembers').mockResolvedValue({ members: [] })
    vi.spyOn(portalApi, 'superListInviteCodes').mockResolvedValue({ invite_codes: [] })
    vi.spyOn(portalApi, 'superListRunnerAssignments').mockResolvedValue({ runner_assignments: [] })
    vi.spyOn(portalApi, 'superListRunners').mockResolvedValue(runnerPool([otherRunner]))

    render(
      <MemoryRouter initialEntries={['/super-admin/tenants/1']}>
        <Routes>
          <Route path="/super-admin/tenants/:id" element={<TenantDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    expect(await screen.findByText('当前无可选空闲 Runner，请由运维在 Runner 池登记后再绑定。')).toBeInTheDocument()
    expect(screen.getByRole('checkbox', { name: /other-runner/ })).toBeDisabled()
    expect(screen.queryByRole('button', { name: /登记/ })).not.toBeInTheDocument()
  })
})

describe('AuditLogPage', () => {
  it('shows an error state and retries when loading audit entries fails', async () => {
    const listed = vi.spyOn(portalApi, 'superListAuditLog')
      .mockRejectedValueOnce(new Error('boom'))
      .mockResolvedValueOnce({
        items: [
          {
            id: 1, actor_user_id: 9, actor_username: 'root', tenant_id: 1,
            action: 'support_access.entered', detail: 'reason=排障', created_at: '2026-09-04T00:00:00Z',
          },
        ],
        total: 1, page: 1, page_size: 20,
      })
    render(
      <MemoryRouter initialEntries={['/super-admin/audit-log']}>
        <Routes>
          <Route path="/super-admin/audit-log" element={<AuditLogPage />} />
        </Routes>
      </MemoryRouter>,
    )
    expect(await screen.findByText('数据加载失败')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '重新加载' }))
    expect(await screen.findByText('support_access.entered')).toBeInTheDocument()
    expect(listed).toHaveBeenCalledTimes(2)
  })

  it('ignores stale audit responses when a newer filter request resolves first', async () => {
    let resolveFirst: ((value: Awaited<ReturnType<typeof portalApi.superListAuditLog>>) => void) | undefined
    let resolveSecond: ((value: Awaited<ReturnType<typeof portalApi.superListAuditLog>>) => void) | undefined
    const listed = vi.spyOn(portalApi, 'superListAuditLog')
      .mockResolvedValueOnce({
        items: [{ id: 1, actor_user_id: 9, actor_username: 'root', tenant_id: 1, action: 'support_access.entered', detail: '', created_at: '2026-09-04T00:00:00Z' }],
        total: 1, page: 1, page_size: 20,
      })
      .mockImplementationOnce(() => new Promise((resolve) => { resolveFirst = resolve }))
      .mockImplementationOnce(() => new Promise((resolve) => { resolveSecond = resolve }))
    render(
      <MemoryRouter initialEntries={['/super-admin/audit-log']}>
        <Routes>
          <Route path="/super-admin/audit-log" element={<AuditLogPage />} />
        </Routes>
      </MemoryRouter>,
    )
    expect(await screen.findByText('support_access.entered')).toBeInTheDocument()
    const select = screen.getByLabelText('审计动作过滤')

    fireEvent.change(select, { target: { value: 'tenant.created' } })
    await waitFor(() => expect(listed).toHaveBeenCalledTimes(2))
    fireEvent.change(select, { target: { value: 'password.reset' } })
    await waitFor(() => expect(listed).toHaveBeenCalledTimes(3))

    await act(async () => {
      resolveSecond?.({ items: [{ id: 3, actor_user_id: 9, actor_username: 'root', tenant_id: 1, action: 'password.reset', detail: '', created_at: '2026-09-04T00:00:00Z' }], total: 1, page: 1, page_size: 20 })
    })
    expect(await screen.findByText('password.reset')).toBeInTheDocument()
    await act(async () => {
      resolveFirst?.({ items: [{ id: 2, actor_user_id: 9, actor_username: 'root', tenant_id: 1, action: 'tenant.created', detail: '', created_at: '2026-09-04T00:00:00Z' }], total: 1, page: 1, page_size: 20 })
    })
    expect(screen.getByText('password.reset')).toBeInTheDocument()
    expect(screen.queryByText('tenant.created')).not.toBeInTheDocument()
  })

  it('debounces tenant id input and only queries once digits settle', async () => {
    const listed = vi.spyOn(portalApi, 'superListAuditLog').mockResolvedValue({ items: [], total: 0, page: 1, page_size: 20 })
    render(
      <MemoryRouter initialEntries={['/super-admin/audit-log']}>
        <Routes>
          <Route path="/super-admin/audit-log" element={<AuditLogPage />} />
        </Routes>
      </MemoryRouter>,
    )
    await waitFor(() => expect(listed).toHaveBeenCalledTimes(1))
    const input = screen.getByPlaceholderText('按组织 ID 过滤')

    fireEvent.change(input, { target: { value: '1a' } })
    fireEvent.change(input, { target: { value: '12b' } })
    fireEvent.change(input, { target: { value: '123c' } })
    expect(input).toHaveValue('123')
    expect(listed).toHaveBeenCalledTimes(1)

    await waitFor(() => expect(listed).toHaveBeenCalledTimes(2), { timeout: 1000 })
    expect(listed).toHaveBeenLastCalledWith(expect.objectContaining({ tenantId: 123, page: 1 }))
  })

  it('queries on Enter before the tenant input debounce elapses', async () => {
    const listed = vi.spyOn(portalApi, 'superListAuditLog').mockResolvedValue({ items: [], total: 0, page: 1, page_size: 20 })
    render(
      <MemoryRouter initialEntries={['/super-admin/audit-log']}>
        <Routes>
          <Route path="/super-admin/audit-log" element={<AuditLogPage />} />
        </Routes>
      </MemoryRouter>,
    )
    await waitFor(() => expect(listed).toHaveBeenCalledTimes(1))
    vi.useFakeTimers()
    try {
      const input = screen.getByPlaceholderText('按组织 ID 过滤')
      fireEvent.change(input, { target: { value: '88' } })
      fireEvent.keyDown(input, { key: 'Enter', code: 'Enter' })
      await act(async () => { await Promise.resolve() })
      expect(listed).toHaveBeenLastCalledWith(expect.objectContaining({ tenantId: 88, page: 1 }))
      expect(listed).toHaveBeenCalledTimes(2)
    } finally {
      vi.useRealTimers()
    }
  })

  it('loads audit entries with filters', async () => {
    const listed = vi.spyOn(portalApi, 'superListAuditLog').mockResolvedValue({
      items: [
        {
          id: 1, actor_user_id: 9, actor_username: 'root', tenant_id: 1,
          action: 'support_access.entered', detail: 'reason=排障', created_at: '2026-09-04T00:00:00Z',
        },
      ],
      total: 1, page: 1, page_size: 20,
    })
    render(
      <MemoryRouter initialEntries={['/super-admin/audit-log']}>
        <Routes>
          <Route path="/super-admin/audit-log" element={<AuditLogPage />} />
        </Routes>
      </MemoryRouter>,
    )
    expect(await screen.findByText('support_access.entered')).toBeInTheDocument()
    expect(screen.getByText(/排障/)).toBeInTheDocument()
    const select = screen.getByLabelText('审计动作过滤') as HTMLSelectElement
    expect([...select.options].map((option) => option.value)).toEqual(expect.arrayContaining([
      'runner_instance.created',
      'runner_instance.updated',
      'runner_instance.deleted',
      'runner_instance.auto_released',
    ]))
    expect([...select.options].map((option) => option.textContent)).toEqual(expect.arrayContaining([
      'Runner 登记',
      'Runner 更新',
      'Runner 删除',
      'Runner 自动释放',
    ]))
    fireEvent.change(select, { target: { value: 'runner_instance.created' } })
    await waitFor(() => expect(listed).toHaveBeenLastCalledWith(expect.objectContaining({ action: 'runner_instance.created' })))
  })
})

describe('SuperAdminApp inside the admin shell', () => {
  it('renders tenant pages within AppShell with menu entries from the sidebar', async () => {
    // 独立壳已移除：超管子应用页面渲染在 /admin 主壳内，菜单入口来自
    // AppShell 侧边栏（组织管理/审计日志），偏好设置入口同源顶栏。
    vi.spyOn(portalApi, 'session').mockResolvedValue({
      user: { id: 9, username: 'root', role: 'super_admin', must_change_password: false },
      scope: { kind: 'super_admin', role: 'super_admin' },
    })
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'listRepositories').mockResolvedValue({ items: [] })
    vi.spyOn(portalApi, 'superListTenants').mockResolvedValue({ tenants })

    const { container } = render(
      <MemoryRouter initialEntries={['/super-admin/tenants']}>
        <App />
      </MemoryRouter>,
    )
    const row = await screen.findByText('Acme 组织')
    expect(screen.getByText('Beta 组织')).toBeInTheDocument()
    expect(container.querySelector('.workspace-canvas')).toContainElement(row)
    const tenantsLink = screen.getByRole('link', { name: /组织管理/ })
    expect(tenantsLink).toHaveAttribute('href', '/super-admin/tenants')
    expect(tenantsLink).toHaveAttribute('aria-current', 'page')
    expect(screen.getByRole('link', { name: /Runner 池/ })).toHaveAttribute('href', '/super-admin/runners')
    expect(screen.getByRole('link', { name: /审计日志/ })).toHaveAttribute('href', '/super-admin/audit-log')
    expect(screen.getByText('Coordinator')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '偏好设置' })).toBeInTheDocument()
    const contextBar = container.querySelector('.context-bar')!
    expect(within(contextBar as HTMLElement).getByText('组织管理')).toBeInTheDocument()
    const canvas = container.querySelector('.workspace-canvas')!
    expect(canvas.querySelector('.page-heading')).toBeNull()
    expect(canvas.querySelector('.ant-card')).toBeNull()
    expect(canvas.querySelector('.surface-panel.table-panel .admin-table')).toBeInTheDocument()
  })

  it('shows the audit title in the top bar with the shared table surface', async () => {
    vi.spyOn(portalApi, 'session').mockResolvedValue({
      user: { id: 9, username: 'root', role: 'super_admin', must_change_password: false },
      scope: { kind: 'super_admin', role: 'super_admin' },
    })
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'listRepositories').mockResolvedValue({ items: [] })
    vi.spyOn(portalApi, 'superListAuditLog').mockResolvedValue({
      items: [
        {
          id: 1, actor_user_id: 9, actor_username: 'root', tenant_id: 1,
          action: 'support_access.entered', detail: 'reason=排障', created_at: '2026-09-04T00:00:00Z',
        },
      ],
      total: 1, page: 1, page_size: 20,
    })

    const { container } = render(
      <MemoryRouter initialEntries={['/super-admin/audit-log']}>
        <App />
      </MemoryRouter>,
    )
    expect(await screen.findByText('support_access.entered')).toBeInTheDocument()
    const contextBar = container.querySelector('.context-bar')!
    expect(within(contextBar as HTMLElement).getByText('审计日志')).toBeInTheDocument()
    const canvas = container.querySelector('.workspace-canvas')!
    expect(canvas.querySelector('.page-heading')).toBeNull()
    expect(canvas.querySelector('.ant-card')).toBeNull()
    expect(canvas.querySelector('.surface-panel.table-panel .admin-table')).toBeInTheDocument()
    expect(canvas.querySelector('.table-pagination')).toBeInTheDocument()
  })

  it('shows the tenant detail title in the top bar with unified panels', async () => {
    vi.spyOn(portalApi, 'session').mockResolvedValue({
      user: { id: 9, username: 'root', role: 'super_admin', must_change_password: false },
      scope: { kind: 'super_admin', role: 'super_admin' },
    })
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'listRepositories').mockResolvedValue({ items: [] })
    vi.spyOn(portalApi, 'superListTenantMembers').mockResolvedValue({ members: [] })
    vi.spyOn(portalApi, 'superListInviteCodes').mockResolvedValue({ invite_codes: [] })
    vi.spyOn(portalApi, 'superListRunnerAssignments').mockResolvedValue({ runner_assignments: [] })
    vi.spyOn(portalApi, 'superListRunners').mockResolvedValue(runnerPool([]))

    const { container } = render(
      <MemoryRouter initialEntries={['/super-admin/tenants/1']}>
        <App />
      </MemoryRouter>,
    )
    expect(await screen.findByPlaceholderText('用户名')).toBeInTheDocument()
    const contextBar = container.querySelector('.context-bar')!
    expect(within(contextBar as HTMLElement).getByText('组织详情')).toBeInTheDocument()
    const canvas = container.querySelector('.workspace-canvas')!
    expect(canvas.querySelector('.page-heading')).toBeNull()
    expect(canvas.querySelector('.ant-card')).toBeNull()
    expect(canvas.querySelectorAll('.surface-panel').length).toBeGreaterThanOrEqual(4)
    expect(canvas.querySelector('.surface-panel.table-panel .admin-table')).toBeInTheDocument()
  })

  it('normalizes the bare /super-admin entry onto the tenants list inside the shell', async () => {
    vi.spyOn(portalApi, 'session').mockResolvedValue({
      user: { id: 9, username: 'root', role: 'super_admin', must_change_password: false },
      scope: { kind: 'super_admin', role: 'super_admin' },
    })
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'listRepositories').mockResolvedValue({ items: [] })
    vi.spyOn(portalApi, 'superListTenants').mockResolvedValue({ tenants })

    render(
      <MemoryRouter initialEntries={['/super-admin']}>
        <App />
      </MemoryRouter>,
    )
    expect(await screen.findByText('Acme 组织')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /组织管理/ })).toHaveAttribute('aria-current', 'page')
  })

  it('renders the runner pool page through the production route mounting inside the shell', async () => {
    vi.spyOn(portalApi, 'session').mockResolvedValue({
      user: { id: 9, username: 'root', role: 'super_admin', must_change_password: false },
      scope: { kind: 'super_admin', role: 'super_admin' },
    })
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'listRepositories').mockResolvedValue({ items: [] })
    vi.spyOn(portalApi, 'superListRunners').mockResolvedValue(runnerPool([availableRunner]))
    const { container } = render(
      <MemoryRouter initialEntries={['/super-admin/runners']}>
        <App />
      </MemoryRouter>,
    )
    expect(await screen.findByText('http://runner-a:8081')).toBeInTheDocument()
    const runnerLink = screen.getByRole('link', { name: /Runner 池/ })
    expect(runnerLink).toHaveAttribute('aria-current', 'page')
    const contextBar = container.querySelector('.context-bar')!
    expect(within(contextBar as HTMLElement).getByText('Runner 池')).toBeInTheDocument()
  })
})

describe('SuperAdminApp mounting shapes', () => {
  const superSession: PortalSessionPayload = {
    user: { id: 9, username: 'root', role: 'super_admin', must_change_password: false },
    scope: { kind: 'super_admin', role: 'super_admin' },
  }

  it('renders the tenant rows through the production route mounting inside the shell', async () => {
    // 生产形态锁定（App.tsx 真实挂法）：super-admin/* 在主壳 AdminRoutes 内，
    // 页面渲染在 AppShell 主区，不再有独立超管壳。
    vi.spyOn(portalApi, 'session').mockResolvedValue(superSession)
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'listRepositories').mockResolvedValue({ items: [] })
    vi.spyOn(portalApi, 'superListTenants').mockResolvedValue({ tenants })
    const { container } = render(
      <MemoryRouter initialEntries={['/super-admin/tenants']}>
        <App />
      </MemoryRouter>,
    )
    const row = await screen.findByText('Acme 组织')
    expect(screen.getByText('Beta 组织')).toBeInTheDocument()
    expect(container.querySelector('.workspace-canvas')).toContainElement(row)
  })

  it('stays usable when mounted directly without the super-admin/* parent route', async () => {
    // 直接渲染形态（无父路由）：兜底导航把无前缀 URL 规范到叶子路由，
    // 两种挂载形态都可用；独立壳移除后不再渲染专属骨架。
    vi.spyOn(portalApi, 'session').mockResolvedValue(superSession)
    vi.spyOn(portalApi, 'superListTenants').mockResolvedValue({ tenants })
    render(
      <MemoryRouter initialEntries={['/super-admin/tenants']}>
        <SuperAdminApp />
      </MemoryRouter>,
    )
    expect(await screen.findByText('Acme 组织')).toBeInTheDocument()
    expect(screen.queryByTestId('super-admin-shell')).not.toBeInTheDocument()
  })
})

describe('SuperAdminSessionGate', () => {
  function LocationProbe() {
    const location = useLocation()
    return <span data-testid="location">{location.pathname}</span>
  }

  it('redirects unauthenticated visitors to the portal login instead of firing protected APIs', async () => {
    vi.spyOn(portalApi, 'session').mockRejectedValue(new Error('401'))
    const superListTenants = vi.spyOn(portalApi, 'superListTenants').mockResolvedValue({ tenants })
    render(
      <MemoryRouter initialEntries={['/super-admin/tenants']}>
        <Routes>
          <Route path="/super-admin/*" element={<SuperAdminApp />} />
          <Route path="/portal/login" element={<LocationProbe />} />
        </Routes>
      </MemoryRouter>,
    )
    expect(await screen.findByTestId('location')).toHaveTextContent('/portal/login')
    expect(superListTenants).not.toHaveBeenCalled()
  })

  it('redirects non-super-admin sessions to the portal login', async () => {
    vi.spyOn(portalApi, 'session').mockResolvedValue({
      user: { id: 3, username: 'plain', role: 'user', must_change_password: false },
      scope: { kind: 'tenant', role: 'member' },
    })
    render(
      <MemoryRouter initialEntries={['/super-admin/tenants']}>
        <Routes>
          <Route path="/super-admin/*" element={<SuperAdminApp />} />
          <Route path="/portal/login" element={<LocationProbe />} />
        </Routes>
      </MemoryRouter>,
    )
    expect(await screen.findByTestId('location')).toHaveTextContent('/portal/login')
  })
})

describe('portal gate for super admins', () => {
  it('redirects super admin without support access away from tenant pages', async () => {
    vi.spyOn(portalApi, 'session').mockResolvedValue({
      user: { id: 9, username: 'root', role: 'super_admin', must_change_password: false },
      scope: { kind: 'super_admin', role: 'super_admin' },
    })
    function LocationProbe() {
      const location = useLocation()
      return <span data-testid="location">{location.pathname}</span>
    }
    const { PortalApp } = await import('../portal/PortalApp')
    render(
      <MemoryRouter initialEntries={['/portal/select-tenant']}>
        <Routes>
          <Route path="/portal/*" element={<PortalApp />} />
          <Route path="/super-admin/tenants" element={<LocationProbe />} />
        </Routes>
      </MemoryRouter>,
    )
    expect(await screen.findByTestId('location')).toHaveTextContent('/super-admin/tenants')
  })

  it('keeps super admin with active support access on the workbench org page', async () => {
    vi.spyOn(portalApi, 'session').mockResolvedValue({
      user: { id: 9, username: 'root', role: 'super_admin', must_change_password: false },
      scope: { kind: 'super_admin', role: 'super_admin' },
      support: { active: true, reason: '排障', entered_at: '2026-09-04T00:00:00Z' },
    })
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'listRepositories').mockResolvedValue({ items: [] })
    vi.spyOn(portalApi, 'tenantProfile').mockResolvedValue({
      tenant: { id: 1, slug: 'acme', display_name: 'Acme 组织', status: 'active' },
      role: 'tenant_admin',
      support: true,
    })
    vi.spyOn(portalApi, 'listMembers').mockResolvedValue({ members: [] })
    vi.spyOn(portalApi, 'listInviteCodes').mockResolvedValue({ invite_codes: [] })
    const { App } = await import('../app/App')
    render(
      <MemoryRouter initialEntries={['/org']}>
        <App />
      </MemoryRouter>,
    )
    expect(await screen.findByText('组织信息')).toBeInTheDocument()
  })
})

describe('SuperAdmin runner error paths', () => {
  it('refreshes the runner pool and resets the selected runner after assignment conflict', async () => {
    const user = userEvent.setup()
    vi.spyOn(portalApi, 'superListTenants').mockResolvedValue({ tenants })
    const idleB: PortalRunner = { ...availableRunner, id: 12, name: 'runner-b', endpoint_url: 'http://runner-b:8081' }
    const assignedA: PortalRunner = {
      ...availableRunner, tenant_id: 2, tenant_slug: 'beta', tenant_display_name: 'Beta 组织', tenant_status: 'disabled',
    }
    const listRunners = vi.spyOn(portalApi, 'superListRunners')
      .mockResolvedValueOnce(runnerPool([availableRunner]))
      .mockResolvedValueOnce(runnerPool([assignedA, idleB]))
    const created = vi.spyOn(portalApi, 'superCreateTenant').mockRejectedValue(
      new PortalApiError(409, 'runner_endpoint_assigned', 'runner endpoint already assigned'),
    )
    const errorFeedback = vi.spyOn(feedback.message, 'error')
    render(
      <MemoryRouter initialEntries={['/super-admin/tenants']}>
        <Routes>
          <Route path="/super-admin/tenants" element={<TenantsPage />} />
        </Routes>
      </MemoryRouter>,
    )
    await user.click(await screen.findByRole('button', { name: /新建组织/ }))
    expect(await screen.findByText('当前空闲 Runner：1 台')).toBeInTheDocument()
    fireEvent.mouseDown(screen.getByRole('combobox', { name: '绑定 Runner' }))
    fireEvent.click(await screen.findByText('runner-a · http://runner-a:8081'))
    await user.type(await screen.findByLabelText('组织标识'), 'gamma')
    await user.type(screen.getByLabelText('组织名称'), 'Gamma 组织')
    await user.click(screen.getByRole('button', { name: /创\s*建/ }))

    await waitFor(() => expect(created).toHaveBeenCalledWith('gamma', 'Gamma 组织', 10))
    await waitFor(() => expect(listRunners).toHaveBeenCalledTimes(2))
    expect(errorFeedback).toHaveBeenCalled()
    expect(await screen.findByText('当前空闲 Runner：1 台')).toBeInTheDocument()
    const selection = screen.getByRole('combobox', { name: '绑定 Runner' }).closest('.ant-select')
    expect(selection?.textContent).toContain('自动绑定 1 台空闲 Runner')
  })

  it('loads tenant detail sections independently and retries the failed section', async () => {
    const user = userEvent.setup()
    const members = vi.spyOn(portalApi, 'superListTenantMembers')
      .mockRejectedValueOnce(new Error('members unavailable'))
      .mockResolvedValueOnce({
        members: [{ user_id: 11, username: 'admin', role: 'tenant_admin', created_at: '2026-09-01T00:00:00Z' }],
      })
    vi.spyOn(portalApi, 'superListInviteCodes').mockResolvedValue({ invite_codes: [] })
    vi.spyOn(portalApi, 'superListRunnerAssignments').mockResolvedValue({ runner_assignments: [] })
    vi.spyOn(portalApi, 'superListRunners').mockResolvedValue(runnerPool([availableRunner]))

    render(
      <MemoryRouter initialEntries={['/super-admin/tenants/1']}>
        <Routes>
          <Route path="/super-admin/tenants/:id" element={<TenantDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    expect(await screen.findByText('数据加载失败')).toBeInTheDocument()
    expect(await screen.findByRole('checkbox', { name: /runner-a/ })).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: '重新加载' }))
    expect(await screen.findByText('admin')).toBeInTheDocument()
    expect(members).toHaveBeenCalledTimes(2)
  })

  it('keeps save success separate from a failed post-save reload', async () => {
    const user = userEvent.setup()
    vi.spyOn(portalApi, 'superListTenantMembers').mockResolvedValue({ members: [] })
    vi.spyOn(portalApi, 'superListInviteCodes').mockResolvedValue({ invite_codes: [] })
    vi.spyOn(portalApi, 'superListRunnerAssignments')
      .mockResolvedValueOnce({ runner_assignments: [] })
      .mockRejectedValueOnce(new Error('reload unavailable'))
    vi.spyOn(portalApi, 'superListRunners').mockResolvedValue(runnerPool([availableRunner]))
    const replace = vi.spyOn(portalApi, 'superReplaceRunnerAssignments').mockResolvedValue({ ok: true })
    const success = vi.spyOn(feedback.message, 'success')
    const error = vi.spyOn(feedback.message, 'error')

    render(
      <MemoryRouter initialEntries={['/super-admin/tenants/1']}>
        <Routes>
          <Route path="/super-admin/tenants/:id" element={<TenantDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await user.click(await screen.findByRole('checkbox', { name: /runner-a/ }))
    await user.click(screen.getByRole('button', { name: /保\s*存/ }))
    await waitFor(() => expect(replace).toHaveBeenCalledWith(1, [10]))
    await waitFor(() => expect(success).toHaveBeenCalledWith('Runner 指派已更新'))
    expect(await screen.findByText('数据加载失败')).toBeInTheDocument()
    expect(error).not.toHaveBeenCalledWith('更新失败')
  })
})
