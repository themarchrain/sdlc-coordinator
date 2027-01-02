import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { portalApi, type PortalRunner } from '../api/portal'
import { RunnersPage } from './RunnersPage'

afterEach(() => vi.restoreAllMocks())

const runners: PortalRunner[] = [
  {
    id: 1,
    name: 'runner-a',
    endpoint_url: 'http://runner-a:8081',
    tenant_id: null,
    tenant_slug: '',
    tenant_display_name: '',
    tenant_status: '',
    created_at: '2026-09-01T00:00:00Z',
    updated_at: '2026-09-01T00:00:00Z',
  },
  {
    id: 2,
    name: 'runner-b',
    endpoint_url: 'http://runner-b:8081',
    tenant_id: 1,
    tenant_slug: 'acme',
    tenant_display_name: 'Acme 组织',
    tenant_status: 'active',
    created_at: '2026-09-02T00:00:00Z',
    updated_at: '2026-09-02T00:00:00Z',
  },
  {
    id: 3,
    name: 'runner-c',
    endpoint_url: 'http://runner-c:8081',
    tenant_id: 2,
    tenant_slug: 'beta',
    tenant_display_name: 'Beta 组织',
    tenant_status: 'disabled',
    created_at: '2026-09-03T00:00:00Z',
    updated_at: '2026-09-03T00:00:00Z',
  },
]

const pool = {
  runners,
  summary: { total: 3, available_count: 1, assigned_count: 2 },
}

function LocationProbe() {
  const location = useLocation()
  return <span data-testid="location">{location.pathname}</span>
}

function renderPage() {
  return render(
    <MemoryRouter initialEntries={['/super-admin/runners']}>
      <Routes>
        <Route path="/super-admin/runners" element={<RunnersPage />} />
        <Route path="/super-admin/tenants/:id" element={<LocationProbe />} />
      </Routes>
    </MemoryRouter>,
  )
}

describe('RunnersPage', () => {
  it('renders the registration boundary, summary counts, and ownership states', async () => {
    const user = userEvent.setup()
    vi.spyOn(portalApi, 'superListRunners').mockResolvedValue(pool)

    renderPage()

    expect(await screen.findByText('http://runner-a:8081')).toBeInTheDocument()
    expect(screen.getByText('此处用于登记由运维在服务器上部署完成的 Runner 实例地址，系统不创建或扩缩容容器。')).toBeInTheDocument()
    expect(screen.getByText('总登记数')).toBeInTheDocument()
    expect(screen.getByText('3')).toBeInTheDocument()
    expect(screen.getByText('空闲可用')).toBeInTheDocument()
    expect(screen.getByText('已分配')).toBeInTheDocument()
    expect(screen.getByText('2')).toBeInTheDocument()
    expect(screen.getByText('空闲')).toBeInTheDocument()
    expect(screen.getByText('待过期释放')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '已分配给 Acme 组织' })).toBeInTheDocument()

    const assignedRow = screen.getByText('http://runner-b:8081').closest('tr')!
    expect(within(assignedRow).getByRole('button', { name: /删\s*除/ })).toBeDisabled()
    expect(within(assignedRow).getByRole('button', { name: /删\s*除/ })).toHaveAttribute(
      'title',
      '请先从组织解绑或等待停用组织过期释放后再删除',
    )

    await user.click(screen.getByRole('button', { name: '已分配给 Acme 组织' }))
    expect(await screen.findByTestId('location')).toHaveTextContent('/super-admin/tenants/1')
  })

  it('registers a deployed runner through the dialog', async () => {
    const user = userEvent.setup()
    vi.spyOn(portalApi, 'superListRunners').mockResolvedValue(pool)
    const create = vi.spyOn(portalApi, 'superCreateRunner').mockResolvedValue({ runner: runners[0] })

    renderPage()
    await screen.findByText('http://runner-a:8081')
    await user.click(screen.getByRole('button', { name: /登记 Runner/ }))
    const dialog = await screen.findByRole('dialog', { name: '登记 Runner' })
    await user.type(within(dialog).getByLabelText('Runner 地址'), 'http://runner-d:8081')
    await user.type(within(dialog).getByLabelText('备注名（可选）'), '华东节点')
    await user.click(within(dialog).getByRole('button', { name: /登\s*记/ }))

    await waitFor(() => expect(create).toHaveBeenCalledWith('http://runner-d:8081', '华东节点'))
  })

  it('renames an idle runner and deletes it after confirmation', async () => {
    const user = userEvent.setup()
    vi.spyOn(portalApi, 'superListRunners').mockResolvedValue(pool)
    const update = vi.spyOn(portalApi, 'superUpdateRunner').mockResolvedValue({
      runner: { ...runners[0], name: 'runner-a2' },
    })
    const remove = vi.spyOn(portalApi, 'superDeleteRunner').mockResolvedValue({ ok: true })

    renderPage()
    const idleRow = (await screen.findByText('http://runner-a:8081')).closest('tr')!
    await user.click(within(idleRow).getByRole('button', { name: '重命名' }))
    const dialog = await screen.findByRole('dialog', { name: '重命名 Runner' })
    const nameInput = within(dialog).getByLabelText('名称')
    await user.clear(nameInput)
    await user.type(nameInput, 'runner-a2')
    await user.click(within(dialog).getByRole('button', { name: /保\s*存/ }))

    await waitFor(() => expect(update).toHaveBeenCalledWith(1, 'runner-a2'))

    const refreshedRow = (await screen.findByText('http://runner-a:8081')).closest('tr')!
    await user.click(within(refreshedRow).getByRole('button', { name: /删\s*除/ }))
    fireEvent.click(await screen.findByRole('button', { name: '确认删除' }))
    await waitFor(() => expect(remove).toHaveBeenCalledWith(1))
  })
})
