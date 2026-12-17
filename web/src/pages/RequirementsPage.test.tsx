import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { adminApi } from '../api/client'
import type { RegisteredRepository, Requirement } from '../api/types'
import { WorkspaceSessionProvider } from '../app/workspaceSession'
import { RequirementsPage } from './RequirementsPage'

vi.mock('../api/client', () => ({
  adminApi: {
    listRequirements: vi.fn(),
    listRepositories: vi.fn(),
    createRequirement: vi.fn(),
    patchRequirement: vi.fn(),
    publishRequirement: vi.fn(),
    cancelRequirement: vi.fn(),
    completeRequirement: vi.fn(),
    triggerRequirementSync: vi.fn(),
  },
}))

const mockedApi = vi.mocked(adminApi)

const requirement: Requirement = {
  requirement_id: 'req_1',
  title: '支付回调幂等',
  description: '防重',
  status: 'queued',
  repository_id: 'repo-1',
  labels: ['backend'],
  priority: 'high',
  issue_iid: 0,
  issue_url: '',
  last_error: '',
  published_at: null,
  completed_at: null,
  created_at: '2026-08-28T10:00:00Z',
  updated_at: '2026-08-28T10:00:00Z',
}

const repository: RegisteredRepository = {
  repository_id: 'repo-1',
  display_name: 'Demo',
provider: 'gitlab',
base_url: 'https://gitlab.example.com',
  codehost_project_id: '',
  path_with_namespace: 'group/demo',
  token_configured: true,
  webhook_secret_configured: true,
  default_branch: 'master',
  status: 'enabled',

  last_configuration_error: '',

}

beforeEach(() => {
  vi.clearAllMocks()
  mockedApi.listRequirements.mockResolvedValue({ items: [requirement], page: 1, page_size: 20, total: 1 })
  mockedApi.listRepositories.mockResolvedValue({ items: [repository] })
})

function renderPage() {
  return render(
    <MemoryRouter>
      <WorkspaceSessionProvider value={{ session: null, role: 'tenant_admin', superAdmin: false }}>
        <RequirementsPage />
      </WorkspaceSessionProvider>
    </MemoryRouter>,
  )
}

describe('RequirementsPage', () => {
  it('renders requirements with status tag', async () => {
    renderPage()
    expect(await screen.findByText('支付回调幂等')).toBeInTheDocument()
    expect(screen.getByText('待同步')).toHaveClass('status-tag', 'ant-tag-warning')
    expect(screen.getByText('高')).toBeInTheDocument()
  })

  it('creates a requirement through the modal form', async () => {
    mockedApi.createRequirement.mockResolvedValue(requirement)
    renderPage()
    fireEvent.click(await screen.findByRole('button', { name: /新建需求/ }))
    fireEvent.change(await screen.findByPlaceholderText('需求标题'), { target: { value: '新需求' } })
    // 第一个下拉是"目标仓库"(其后为优先级、标签)
    fireEvent.mouseDown(screen.getAllByRole('combobox')[0])
    const option = await screen.findByText('Demo', { selector: '.ant-select-item-option-content' })
    fireEvent.click(option.closest('.ant-select-item')!)
    fireEvent.click(screen.getByRole('button', { name: /保\s*存/ }))
    await waitFor(() => expect(mockedApi.createRequirement).toHaveBeenCalled())
  })

  it('prevents duplicate requirement saves and keeps the modal busy', async () => {
    let resolveCreate: ((value: Requirement) => void) | undefined
    mockedApi.createRequirement.mockImplementation(() => new Promise((resolve) => { resolveCreate = resolve }))
    renderPage()
    fireEvent.click(await screen.findByRole('button', { name: /新建需求/ }))
    fireEvent.change(await screen.findByPlaceholderText('需求标题'), { target: { value: '新需求' } })
    fireEvent.mouseDown(screen.getAllByRole('combobox')[0])
    const option = await screen.findByText('Demo', { selector: '.ant-select-item-option-content' })
    fireEvent.click(option.closest('.ant-select-item')!)
    const save = screen.getByRole('button', { name: /保\s*存/ })
    fireEvent.click(save)
    fireEvent.click(save)
    await waitFor(() => expect(mockedApi.createRequirement).toHaveBeenCalledTimes(1))
    expect(save).toHaveClass('ant-btn-loading')
    expect(save).toBeDisabled()
    await act(async () => { resolveCreate?.(requirement) })
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  })

  it('triggers manual sync', async () => {
    mockedApi.triggerRequirementSync.mockResolvedValue({
      result: { created: 1, recovered: 0, failed: 0, skipped: 0, mirrored: 0, mirror_errors: 0 },
    })
    renderPage()
    fireEvent.click(await screen.findByRole('button', { name: /立即同步/ }))
    await waitFor(() => expect(mockedApi.triggerRequirementSync).toHaveBeenCalled())
  })

  it('prevents duplicate manual sync requests while loading', async () => {
    let resolveSync: ((value: { result: { created: number; recovered: number; failed: number; skipped: number; mirrored: number; mirror_errors: number } }) => void) | undefined
    mockedApi.triggerRequirementSync.mockImplementation(() => new Promise((resolve) => { resolveSync = resolve }))
    renderPage()
    const sync = await screen.findByRole('button', { name: /立即同步/ })
    fireEvent.click(sync)
    fireEvent.click(sync)
    await waitFor(() => expect(mockedApi.triggerRequirementSync).toHaveBeenCalledTimes(1))
    expect(sync).toHaveClass('ant-btn-loading')
    await act(async () => { resolveSync?.({ result: { created: 1, recovered: 0, failed: 0, skipped: 0, mirrored: 0, mirror_errors: 0 } }) })
    await waitFor(() => expect(sync).not.toHaveClass('ant-btn-loading'))
  })

  it('prevents duplicate row actions while one is in flight', async () => {
    mockedApi.listRequirements.mockResolvedValue({ items: [{ ...requirement, status: 'failed' }], page: 1, page_size: 20, total: 1 })
    let resolvePublish: ((value: Requirement) => void) | undefined
    const publish = vi.spyOn(adminApi, 'publishRequirement').mockImplementation(() => new Promise((resolve) => { resolvePublish = resolve }))
    renderPage()
    const retry = await screen.findByRole('button', { name: /重试发布/ })
    fireEvent.click(retry)
    fireEvent.click(retry)
    await waitFor(() => expect(publish).toHaveBeenCalledTimes(1))
    expect(retry).toHaveClass('ant-btn-loading')
    await act(async () => { resolvePublish?.(requirement) })
    await waitFor(() => expect(retry).not.toHaveClass('ant-btn-loading'))
  })

  it('ignores stale requirement responses when a newer page resolves first', async () => {
    let resolvePage2: ((value: Awaited<ReturnType<typeof adminApi.listRequirements>>) => void) | undefined
    let resolvePage3: ((value: Awaited<ReturnType<typeof adminApi.listRequirements>>) => void) | undefined
    const list = vi.spyOn(adminApi, 'listRequirements')
      .mockResolvedValueOnce({ items: [requirement], page: 1, page_size: 20, total: 41 })
      .mockImplementationOnce(() => new Promise((resolve) => { resolvePage2 = resolve }))
      .mockImplementationOnce(() => new Promise((resolve) => { resolvePage3 = resolve }))
    renderPage()
    expect(await screen.findByText('支付回调幂等')).toBeInTheDocument()

    fireEvent.click(screen.getByTitle('2'))
    await waitFor(() => expect(list).toHaveBeenCalledTimes(2))
    fireEvent.click(screen.getByTitle('3'))
    await waitFor(() => expect(list).toHaveBeenCalledTimes(3))

    await act(async () => {
      resolvePage3?.({ items: [{ ...requirement, requirement_id: 'req_3', title: '第三页需求' }], page: 3, page_size: 20, total: 41 })
    })
    expect(await screen.findByText('第三页需求')).toBeInTheDocument()
    await act(async () => {
      resolvePage2?.({ items: [{ ...requirement, requirement_id: 'req_2', title: '第二页需求' }], page: 2, page_size: 20, total: 41 })
    })
    expect(screen.getByText('第三页需求')).toBeInTheDocument()
    expect(screen.queryByText('第二页需求')).not.toBeInTheDocument()
  })

  it('uses shared table surface and toolbar layout', async () => {
    const { container } = renderPage()
    await screen.findByText('支付回调幂等')
    expect(container.querySelector('.surface-panel.table-panel .admin-table')).toBeInTheDocument()
    expect(container.querySelector('.table-toolbar')).toBeInTheDocument()
    expect(container.querySelector('.people-toolbar')).toBeNull()
    expect(container.querySelector('.table-pagination')).toBeInTheDocument()
    const table = container.querySelector('.admin-table table') as HTMLElement
    expect(table.style.width).toBe('1320px')
    expect(table.style.tableLayout).toBe('fixed')
  })

  it('keeps the table and old rows while loading a new page', async () => {
    let resolveSecond: ((value: Awaited<ReturnType<typeof adminApi.listRequirements>>) => void) | undefined
    mockedApi.listRequirements.mockReset()
    mockedApi.listRequirements
      .mockResolvedValueOnce({ items: [requirement], page: 1, page_size: 20, total: 41 })
      .mockImplementationOnce(() => new Promise((resolve) => { resolveSecond = resolve }))
    const { container } = renderPage()
    expect(await screen.findByText('支付回调幂等')).toBeInTheDocument()
    fireEvent.click(screen.getByTitle('2'))
    await waitFor(() => expect(mockedApi.listRequirements).toHaveBeenCalledTimes(2))
    expect(screen.getByText('支付回调幂等')).toBeInTheDocument()
    expect(screen.queryByLabelText('正在加载')).not.toBeInTheDocument()
    expect(container.querySelector('.admin-table .ant-spin-spinning')).toBeInTheDocument()

    await act(async () => {
      resolveSecond?.({ items: [{ ...requirement, requirement_id: 'req_2', title: '第二页需求' }], page: 2, page_size: 20, total: 41 })
    })
    expect(await screen.findByText('第二页需求')).toBeInTheDocument()
    expect(screen.queryByText('支付回调幂等')).not.toBeInTheDocument()
  })

  it('keeps old rows and shows an error when loading the next page fails', async () => {
    mockedApi.listRequirements.mockReset()
    mockedApi.listRequirements
      .mockResolvedValueOnce({ items: [requirement], page: 1, page_size: 20, total: 41 })
      .mockRejectedValueOnce(new Error('需求翻页失败'))
    renderPage()
    expect(await screen.findByText('支付回调幂等')).toBeInTheDocument()
    fireEvent.click(screen.getByTitle('2'))
    await waitFor(() => expect(mockedApi.listRequirements).toHaveBeenCalledTimes(2))
    expect(await screen.findByText('数据加载失败')).toBeInTheDocument()
    expect(screen.getByText('支付回调幂等')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '重新加载' })).toBeInTheDocument()
  })

  it('hides write actions for organization members', async () => {
    const { container } = render(
      <MemoryRouter>
        <WorkspaceSessionProvider value={{ session: null, role: 'member', superAdmin: false }}>
          <RequirementsPage />
        </WorkspaceSessionProvider>
      </MemoryRouter>,
    )
    expect(await screen.findByText('支付回调幂等')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /新建需求/ })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /立即同步/ })).not.toBeInTheDocument()
    expect(screen.queryByRole('columnheader', { name: '操作' })).not.toBeInTheDocument()
    expect(container.querySelector('.table-toolbar')).toBeNull()
    expect(container.querySelector('.people-toolbar')).toBeNull()
    expect((container.querySelector('.admin-table table') as HTMLElement).style.width).toBe('1080px')
  })
})
