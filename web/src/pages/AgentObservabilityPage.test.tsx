import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, useLocation, useSearchParams } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { adminApi } from '../api/client'
import type { AgentExecutionDetail, AgentExecutionEvent, AgentExecutionSummary, StopStatus } from '../api/types'
import { WorkspaceSessionProvider, type WorkspaceSessionValue } from '../app/workspaceSession'
import { DEFAULT_THEME } from '../themes/registry'
import { AgentObservabilityPage, eventTypeColor } from './AgentObservabilityPage'

const initialMatchMedia = window.matchMedia
const RING_CIRCUMFERENCE = 2 * Math.PI * 20

const summary: AgentExecutionSummary = {
  total_executions: 2, status_counts: { succeeded: 1, failed: 1 }, average_duration_seconds: 42,
  p50_duration_seconds: 35, p90_duration_seconds: 61, input_tokens: 150, cached_input_tokens: 100,
  output_tokens: 30, cache_hit_ratio: 2 / 3, turn_count: 2, error_count: 1, timeout_count: 1,
  generated_at: '2026-08-19T10:00:00Z',
}

function LocationProbe() {
  const location = useLocation()
  return <div data-testid="location-search">{location.search}</div>
}

function executionEvent(seq: number, type = 'claude_session', payload: Record<string, unknown> = { session_id: `session-${seq}` }): AgentExecutionEvent {
  return { seq, type, occurred_at: '2026-08-19T09:00:00Z', payload }
}

function makeDetail(overrides: Partial<AgentExecutionDetail> = {}): AgentExecutionDetail {
  return {
    execution_id: 'run-live', run_id: 'run-live', task_id: 'task-live', task_type: 'review_mr', role: 'ReviewerWorker',
    repository: 'group/repo', provider: 'claude-cli', status: 'running', model: 'claude-alpha', effort: 'high',
    request_hash: 'hash', duration_seconds: 10, created_at: '2026-08-19T09:00:00Z',
    events: [executionEvent(1)],
    can_stop: true,
    ...overrides,
  }
}

function workspaceValue(tenantID: number, role: 'tenant_admin' | 'member' = 'tenant_admin'): WorkspaceSessionValue {
  return {
    session: {
      user: { id: 1, username: 'tester', role, must_change_password: false },
      scope: {
        kind: 'tenant',
        role,
        tenant: { id: tenantID, slug: `tenant-${tenantID}`, display_name: `Tenant ${tenantID}`, status: 'active' },
      },
    },
    role,
    superAdmin: false,
  }
}

function ExecutionSwitcher({ id }: { id: string }) {
  const [, setSearchParams] = useSearchParams()
  return <button type="button" onClick={() => setSearchParams({ execution_id: id })}>switch-to-{id}</button>
}

function pageTree(entry = '/agents?execution_id=run-live', workspace?: WorkspaceSessionValue) {
  const content = <MemoryRouter initialEntries={[entry]}><AgentObservabilityPage /></MemoryRouter>
  return workspace ? <WorkspaceSessionProvider value={workspace}>{content}</WorkspaceSessionProvider> : content
}

async function settle() {
  await act(async () => { await vi.advanceTimersByTimeAsync(0) })
}

async function advance(ms: number) {
  await act(async () => { await vi.advanceTimersByTimeAsync(ms) })
}

async function flushPromises() {
  await act(async () => { await Promise.resolve() })
}

describe('AgentObservabilityPage', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
    vi.spyOn(adminApi, 'agentExecutionSummary').mockResolvedValue(summary)
    vi.spyOn(adminApi, 'listAgentExecutions').mockResolvedValue({
      items: [
        { execution_id: 'run-claude', run_id: 'run-claude', task_id: 'task-claude', task_type: 'review_mr', role: 'ReviewerWorker', repository: 'group/repo', provider: 'claude-cli', status: 'succeeded', model: 'claude-alpha', effort: 'high', request_hash: 'hash', duration_seconds: 30, created_at: '2026-08-19T09:00:00Z' },
        { execution_id: 'run-codex', run_id: 'run-codex', task_id: 'task-codex', task_type: 'review_mr', role: 'DeveloperWorker', repository: 'group/repo', provider: 'codex-cli', status: 'succeeded', model: 'gpt-alpha', effort: 'high', request_hash: 'hash', duration_seconds: 35, created_at: '2026-08-19T08:00:00Z' },
      ],
      page: 1, page_size: 10, total: 2,
    })
  })

  it('keeps the execution table mounted with a spinner on first load', async () => {
    vi.mocked(adminApi.listAgentExecutions).mockReset()
    vi.mocked(adminApi.listAgentExecutions).mockImplementationOnce(() => new Promise(() => {}))
    const { container } = render(<MemoryRouter><AgentObservabilityPage /></MemoryRouter>)
    await waitFor(() => expect(container.querySelector('.admin-table .ant-spin-spinning')).toBeInTheDocument())
    await waitFor(() => expect(container.querySelector('.state-box')).toBeNull())
    expect(screen.queryByLabelText('正在加载')).not.toBeInTheDocument()
  })

  it('renders cross-provider summary with a provider filter defaulting to all', async () => {
    render(<MemoryRouter><AgentObservabilityPage /></MemoryRouter>)

    expect(await screen.findByText('缓存命中')).toBeInTheDocument()
    expect(screen.getByText('100 个缓存 Token')).toBeInTheDocument()
    expect(screen.getByText('66.7%')).toBeInTheDocument()
    expect(screen.getByText('150')).toBeInTheDocument()
    expect(screen.getByText('Claude Code')).toBeInTheDocument()
    expect(screen.getByText('Codex')).toBeInTheDocument()
    expect(screen.queryByText('claude-cli')).not.toBeInTheDocument()
    await waitFor(() => expect(adminApi.listAgentExecutions).toHaveBeenNthCalledWith(1, { page: 1, page_size: 5 }))
  })

  it('defaults to five rows per page and offers five as a page-size option', async () => {
    const { container } = render(<MemoryRouter><AgentObservabilityPage /></MemoryRouter>)
    expect(await screen.findByText('run-claude')).toBeInTheDocument()
    const options = container.querySelector('.ant-pagination-options') as HTMLElement
    expect(options.querySelector('.ant-select-selection-item')).toHaveTextContent(/^5 /)

    fireEvent.mouseDown(options.querySelector('.ant-select-selector')!)
    const ten = await waitFor(() => {
      const option = [...document.querySelectorAll('.ant-select-item-option')].find((item) => /^10 /.test(item.textContent ?? ''))
      if (!option) throw new Error('10 option not rendered')
      return option as HTMLElement
    })
    fireEvent.click(ten)
    await waitFor(() => expect(adminApi.listAgentExecutions).toHaveBeenLastCalledWith({ page: 1, page_size: 10 }))
  })

  it('uses a focusable row trigger that ignores text selection and opens from the keyboard', async () => {
    vi.spyOn(adminApi, 'getAgentExecution').mockResolvedValue({
      execution_id: 'run-claude', run_id: 'run-claude', task_id: 'task-claude', task_type: 'review_mr', role: 'ReviewerWorker',
      repository: 'group/repo', provider: 'claude-cli', status: 'succeeded', model: 'claude-alpha', effort: 'high',
      request_hash: 'hash', duration_seconds: 30, created_at: '2026-08-19T09:00:00Z', events: [],
    })
    const user = userEvent.setup()
    render(<MemoryRouter><AgentObservabilityPage /></MemoryRouter>)

    const trigger = await screen.findByRole('button', { name: 'run-claude' })
    expect(trigger).toHaveClass('row-trigger')
    const selection = vi.spyOn(window, 'getSelection').mockReturnValue({ toString: () => 'run-claude' } as unknown as Selection)
    fireEvent.click(trigger)
    fireEvent.click(trigger.closest('tr')!.cells[2])
    expect(adminApi.getAgentExecution).not.toHaveBeenCalled()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()

    selection.mockRestore()
    trigger.focus()
    expect(trigger).toHaveFocus()
    await user.keyboard('{Enter}')
    expect(await screen.findByRole('dialog')).toBeInTheDocument()
    expect(adminApi.getAgentExecution).toHaveBeenCalledWith('run-claude', expect.any(AbortSignal))
  })

  it('keeps old rows while a new page loads', async () => {
    let resolveSecond: ((value: Awaited<ReturnType<typeof adminApi.listAgentExecutions>>) => void) | undefined
    const list = vi.mocked(adminApi.listAgentExecutions)
    list.mockReset()
    list.mockResolvedValueOnce({
      items: [
        { execution_id: 'run-claude', run_id: 'run-claude', task_id: 'task-claude', task_type: 'review_mr', role: 'ReviewerWorker', repository: 'group/repo', provider: 'claude-cli', status: 'succeeded', model: 'claude-alpha', effort: 'high', request_hash: 'hash', duration_seconds: 30, created_at: '2026-08-19T09:00:00Z' },
      ],
      page: 1, page_size: 10, total: 21,
    }).mockImplementationOnce(() => new Promise((resolve) => { resolveSecond = resolve }))

    render(<MemoryRouter><AgentObservabilityPage /></MemoryRouter>)
    expect(await screen.findByText('run-claude')).toBeInTheDocument()
    fireEvent.click(screen.getByTitle('2'))
    await waitFor(() => expect(list).toHaveBeenCalledTimes(2))
    expect(screen.getByText('run-claude')).toBeInTheDocument()
    expect(screen.queryByLabelText('正在加载')).not.toBeInTheDocument()
    expect(document.querySelector('.admin-table .ant-spin-spinning')).toBeInTheDocument()

    await act(async () => {
      resolveSecond?.({
        items: [
          { execution_id: 'run-next', run_id: 'run-next', task_id: 'task-next', task_type: 'review_mr', role: 'ReviewerWorker', repository: 'group/repo', provider: 'codex-cli', status: 'succeeded', model: 'gpt-alpha', effort: 'high', request_hash: 'hash', duration_seconds: 31, created_at: '2026-08-19T08:30:00Z' },
        ],
        page: 2, page_size: 10, total: 21,
      })
    })
    expect(await screen.findByText('run-next')).toBeInTheDocument()
    expect(screen.queryByText('run-claude')).not.toBeInTheDocument()
  })

  it('keeps old rows and shows a reload error when refreshing fails', async () => {
    const list = vi.mocked(adminApi.listAgentExecutions)
    list.mockReset()
    list.mockResolvedValueOnce({
      items: [
        { execution_id: 'run-claude', run_id: 'run-claude', task_id: 'task-claude', task_type: 'review_mr', role: 'ReviewerWorker', repository: 'group/repo', provider: 'claude-cli', status: 'succeeded', model: 'claude-alpha', effort: 'high', request_hash: 'hash', duration_seconds: 30, created_at: '2026-08-19T09:00:00Z' },
      ],
      page: 1, page_size: 10, total: 1,
    }).mockRejectedValueOnce(new Error('刷新失败'))

    render(<MemoryRouter><AgentObservabilityPage /></MemoryRouter>)
    expect(await screen.findByText('run-claude')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '刷新快照' }))
    await waitFor(() => expect(list).toHaveBeenCalledTimes(2))
    expect(await screen.findByText('数据加载失败')).toBeInTheDocument()
    expect(screen.getByText('run-claude')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '重新加载' })).toBeInTheDocument()
  })

  it('filters by provider and renders unknown event types in the detail drawer', async () => {
    const detail: AgentExecutionDetail = {
      execution_id: 'run-claude', run_id: 'run-claude', task_id: 'task-claude', task_type: 'review_mr', role: 'ReviewerWorker', repository: 'group/repo', provider: 'claude-cli', status: 'succeeded', model: 'claude-alpha', effort: 'high', request_hash: 'hash', duration_seconds: 30, created_at: '2026-08-19T09:00:00Z',
      events: [
        { seq: 1, type: 'claude_session', occurred_at: '2026-08-19T09:00:00Z', payload: { session_id: 'session-1' } },
        { seq: 2, type: 'claude_usage', occurred_at: '2026-08-19T09:00:20Z', payload: { model: 'claude-alpha', usage: { input_tokens: 200, output_tokens: 40 } } },
        { seq: 3, type: 'brand_new_event', occurred_at: '2026-08-19T09:00:30Z', payload: { foo: 'bar' } },
      ],
    }
    vi.spyOn(adminApi, 'getAgentExecution').mockResolvedValue(detail)
    render(<MemoryRouter><AgentObservabilityPage /></MemoryRouter>)

    fireEvent.click(await screen.findByText('run-claude'))
    expect(await screen.findByRole('link', { name: '查看 Task' })).toHaveAttribute('href', '/tasks?task_id=task-claude')
    expect(screen.getByRole('link', { name: '查看 Run' })).toHaveAttribute('href', '/explorer?entity=runs&run_id=run-claude')
    expect(screen.getByText('claude_usage')).toBeInTheDocument()
    expect(screen.getByText(/usage: \{"input_tokens":200,"output_tokens":40\}/)).toBeInTheDocument()
    expect(screen.getByText('brand_new_event')).toBeInTheDocument()
    expect(screen.getByText(/foo: bar/)).toBeInTheDocument()
    expect(screen.queryByText(/\[object Object\]/)).not.toBeInTheDocument()

    fireEvent.mouseDown(screen.getAllByRole('combobox')[0])
    const option = (await screen.findAllByText('Codex')).find((element) => element.closest('.ant-select-item-option'))
    fireEvent.click(option!)
    expect(document.querySelector('.filter-panel .ant-select-selection-item')).toHaveTextContent('Codex')
    fireEvent.click(screen.getByRole('button', { name: /查\s*询/ }))
    await waitFor(() => expect(adminApi.listAgentExecutions).toHaveBeenLastCalledWith(expect.objectContaining({ provider: 'codex-cli' })))

    fireEvent.change(screen.getByPlaceholderText('Task ID'), { target: { value: 'task-filter' } })
    fireEvent.click(screen.getByRole('button', { name: /查\s*询/ }))
    await waitFor(() => expect(adminApi.listAgentExecutions).toHaveBeenLastCalledWith(expect.objectContaining({ provider: 'codex-cli', task_id: 'task-filter' })))
  })

  it('derives drawer tokens from the terminal claude_result when per-turn usage is zero', async () => {
    const detail: AgentExecutionDetail = {
      execution_id: 'run-relay', run_id: 'run-relay', task_id: 'task-relay', task_type: 'develop_from_issue', role: 'DeveloperWorker', repository: 'octo-org/external', provider: 'claude-cli', status: 'succeeded', model: 'glm-5.3-flash', effort: 'high', request_hash: 'hash', duration_seconds: 68, created_at: '2026-09-09T12:10:30Z',
      events: [
        { seq: 1, type: 'claude_session', occurred_at: '2026-09-09T12:10:30Z', payload: { model: 'glm-5.3-flash' } },
        { seq: 2, type: 'claude_usage', occurred_at: '2026-09-09T12:10:40Z', payload: { model: 'glm-5.3-flash', usage: { input_tokens: 0, output_tokens: 0 } } },
        { seq: 3, type: 'claude_result', occurred_at: '2026-09-09T12:11:38Z', payload: { subtype: 'success', total_cost_usd: 0.0987, usage: { input_tokens: 7061, output_tokens: 1749, cache_creation_input_tokens: 0, cache_read_input_tokens: 39360 } } },
      ],
    }
    vi.spyOn(adminApi, 'getAgentExecution').mockResolvedValue(detail)
    vi.spyOn(adminApi, 'listAgentExecutions').mockResolvedValue({
      items: [
        { execution_id: 'run-relay', run_id: 'run-relay', task_id: 'task-relay', task_type: 'develop_from_issue', role: 'DeveloperWorker', repository: 'octo-org/external', provider: 'claude-cli', status: 'succeeded', model: 'glm-5.3-flash', effort: 'high', request_hash: 'hash', duration_seconds: 68, created_at: '2026-09-09T12:10:30Z' },
      ],
      page: 1, page_size: 10, total: 1,
    })
    render(<MemoryRouter><AgentObservabilityPage /></MemoryRouter>)

    fireEvent.click(await screen.findByText('run-relay'))
    expect(await screen.findByText(/输入 46,421 · 其中缓存 39,360 · 输出 1,749/)).toBeInTheDocument()
    expect(screen.getByText('$0.0987')).toBeInTheDocument()
  })

  it('renders provider icons in list rows and execution details', async () => {
    const detail: AgentExecutionDetail = {
      execution_id: 'run-codex', run_id: 'run-codex', task_id: 'task-codex', task_type: 'review_mr', role: 'DeveloperWorker', repository: 'group/repo', provider: 'codex-cli', status: 'succeeded', model: 'gpt-alpha', effort: 'high', request_hash: 'hash', duration_seconds: 35, created_at: '2026-08-19T08:00:00Z',
      events: [],
    }
    vi.spyOn(adminApi, 'getAgentExecution').mockResolvedValue(detail)
    render(<MemoryRouter><AgentObservabilityPage /></MemoryRouter>)

    const codexRow = (await screen.findByText('run-codex')).closest('tr')!
    const claudeRow = screen.getByText('run-claude').closest('tr')!
    expect(codexRow.querySelector('.agent-icon--codex')).toBeInTheDocument()
    expect(codexRow.querySelector('.agent-icon--claude')).toBeNull()
    expect(claudeRow.querySelector('.agent-icon--claude')).toBeInTheDocument()
    expect(claudeRow.querySelector('.agent-icon--codex')).toBeNull()

    fireEvent.click(screen.getByText('run-codex'))
    const drawer = (await screen.findByRole('link', { name: '查看 Task' })).closest('.ant-drawer') as HTMLElement
    const providerRow = within(drawer).getByText('Provider').closest('tr')!
    expect(providerRow.querySelector('.agent-icon--codex')).toBeInTheDocument()
    expect(providerRow).toHaveTextContent('Codex')
    expect(providerRow).not.toHaveTextContent('codex-cli')
  })

  it('keeps provider filter values and clear behavior unchanged', async () => {
    render(<MemoryRouter><AgentObservabilityPage /></MemoryRouter>)
    await screen.findByText('run-claude')

    fireEvent.mouseDown(screen.getAllByRole('combobox')[0])
    const codexOption = (await screen.findAllByText('Codex')).find((element) => element.closest('.ant-select-item-option'))!
    const claudeOption = (await screen.findAllByText('Claude Code')).find((element) => element.closest('.ant-select-item-option'))!
    expect(codexOption.closest('.ant-select-item-option')!.querySelector('.agent-icon--codex')).toBeInTheDocument()
    expect(claudeOption.closest('.ant-select-item-option')!.querySelector('.agent-icon--claude')).toBeInTheDocument()

    fireEvent.click(codexOption)
    const selection = document.querySelector('.ant-select-selection-item')!
    expect(selection.querySelector('.agent-icon--codex')).toBeInTheDocument()
    expect(selection).toHaveTextContent('Codex')

    fireEvent.click(screen.getByRole('button', { name: /查\s*询/ }))
    await waitFor(() => expect(adminApi.listAgentExecutions).toHaveBeenLastCalledWith(expect.objectContaining({ provider: 'codex-cli' })))

    fireEvent.click(screen.getByRole('button', { name: /清\s*空/ }))
    await waitFor(() => expect(vi.mocked(adminApi.listAgentExecutions).mock.lastCall?.[0]).not.toHaveProperty('provider'))
    expect(await screen.findByText('Provider（全部）')).toBeInTheDocument()
    const providerSelect = screen.getByText('Provider（全部）').closest('.ant-select')!
    expect(providerSelect.querySelector('.ant-select-selection-item')).toBeNull()
  })

  it('preserves unknown and empty provider text without inferring from the model', async () => {
    vi.spyOn(adminApi, 'listAgentExecutions').mockResolvedValue({
      items: [
        { execution_id: 'run-unknown', run_id: 'run-unknown', task_id: 'task-unknown', task_type: 'review_mr', role: 'ReviewerWorker', repository: 'group/repo', provider: 'future-cli', status: 'succeeded', model: 'claude-alpha', effort: 'high', request_hash: 'hash', duration_seconds: 31, created_at: '2026-08-19T07:00:00Z' },
        { execution_id: 'run-empty', run_id: 'run-empty', task_id: 'task-empty', task_type: 'review_mr', role: 'DeveloperWorker', repository: 'group/repo', provider: '', status: 'succeeded', model: 'gpt-alpha', effort: 'high', request_hash: 'hash', duration_seconds: 32, created_at: '2026-08-19T07:30:00Z' },
      ],
      page: 1, page_size: 10, total: 2,
    })
    vi.spyOn(adminApi, 'getAgentExecution').mockResolvedValue({
      execution_id: 'run-unknown', run_id: 'run-unknown', task_id: 'task-unknown', task_type: 'review_mr', role: 'ReviewerWorker', repository: 'group/repo', provider: 'future-cli', status: 'succeeded', model: 'claude-alpha', effort: 'high', request_hash: 'hash', duration_seconds: 31, created_at: '2026-08-19T07:00:00Z',
      events: [],
    })
    render(<MemoryRouter><AgentObservabilityPage /></MemoryRouter>)

    const unknownRow = (await screen.findByText('run-unknown')).closest('tr')!
    expect(within(unknownRow).getByText('future-cli')).toBeInTheDocument()
    expect(unknownRow.querySelector('.agent-icon--fallback')).toBeInTheDocument()
    expect(unknownRow.querySelector('.agent-icon--claude')).toBeNull()

    const emptyRow = screen.getByText('run-empty').closest('tr')!
    expect(emptyRow.querySelectorAll('td')[2]).toHaveTextContent('—')
    expect(emptyRow.querySelector('.agent-icon')).toBeNull()

    fireEvent.click(screen.getByText('run-unknown'))
    const drawer = (await screen.findByRole('link', { name: '查看 Task' })).closest('.ant-drawer') as HTMLElement
    const providerRow = within(drawer).getByText('Provider').closest('tr')!
    expect(providerRow.querySelector('.agent-icon--fallback')).toBeInTheDocument()
    expect(providerRow).toHaveTextContent('future-cli')
  })

  it('renders the product name for a provider supplied by the URL and keeps the query string', async () => {
    render(
      <MemoryRouter initialEntries={['/agents?provider=claude-cli']}>
        <AgentObservabilityPage />
        <LocationProbe />
      </MemoryRouter>,
    )

    const selection = await waitFor(() => {
      const item = document.querySelector('.filter-panel .ant-select-selection-item')
      if (!item) throw new Error('provider selection not rendered')
      return item as HTMLElement
    })
    expect(selection).toHaveTextContent('Claude Code')
    expect(selection.querySelector('.agent-icon--claude')).toBeInTheDocument()
    expect(screen.getByTestId('location-search')).toHaveTextContent('?provider=claude-cli')
    await waitFor(() => expect(adminApi.listAgentExecutions).toHaveBeenCalledWith(expect.objectContaining({ provider: 'claude-cli' })))
  })

  it('derives drawer tokens from per-turn pi usage events', async () => {
    const detail: AgentExecutionDetail = {
      execution_id: 'run-pi', run_id: 'run-pi', task_id: 'task-pi', task_type: 'review_mr', role: 'ReviewerWorker', repository: 'group/project', provider: 'pi-cli', status: 'succeeded', model: 'deepseek-v4-flash', effort: 'high', request_hash: 'hash', duration_seconds: 42, created_at: '2026-11-20T10:00:00Z',
      events: [
        { seq: 1, type: 'pi_session', occurred_at: '2026-11-20T10:00:00Z', payload: { session_id: 'pi-session', cwd: '.' } },
        { seq: 2, type: 'pi_usage', occurred_at: '2026-11-20T10:00:10Z', payload: { usage: { input: 1200, output: 300, cacheRead: 800, cacheWrite: 100, totalTokens: 2400, cost: { total: 0 } }, stop_reason: 'toolUse' } },
        { seq: 3, type: 'pi_usage', occurred_at: '2026-11-20T10:00:20Z', payload: { usage: { input: 800, output: 200, cacheRead: 400, cacheWrite: 0, totalTokens: 1400, cost: { total: 0 } }, stop_reason: 'stop' } },
      ],
    }
    vi.spyOn(adminApi, 'getAgentExecution').mockResolvedValue(detail)
    vi.spyOn(adminApi, 'listAgentExecutions').mockResolvedValue({
      items: [
        { execution_id: 'run-pi', run_id: 'run-pi', task_id: 'task-pi', task_type: 'review_mr', role: 'ReviewerWorker', repository: 'group/project', provider: 'pi-cli', status: 'succeeded', model: 'deepseek-v4-flash', effort: 'high', request_hash: 'hash', duration_seconds: 42, created_at: '2026-11-20T10:00:00Z' },
      ],
      page: 1, page_size: 10, total: 1,
    })
    render(<MemoryRouter><AgentObservabilityPage /></MemoryRouter>)

    fireEvent.click(await screen.findByText('run-pi'))
    expect(await screen.findByText(/输入 3,300 · 其中缓存 1,200 · 输出 500/)).toBeInTheDocument()
    const drawer = (await screen.findByRole('link', { name: '查看 Task' })).closest('.ant-drawer') as HTMLElement
    const costRow = within(drawer).getByText('估算费用').closest('tr')!
    // 我们不下发模型价格，0 不是"免费"，费用保持未知。
    expect(costRow).toHaveTextContent('—')
  })

  it('colors error and usage events from every provider and defaults unknown to info', () => {
    const slots = DEFAULT_THEME.slots.eventType
    expect(eventTypeColor('codex_error', slots)).toBe(slots.error)
    expect(eventTypeColor('claude_error', slots)).toBe(slots.error)
    expect(eventTypeColor('codex_usage', slots)).toBe(slots.usage)
    expect(eventTypeColor('claude_usage', slots)).toBe(slots.usage)
    expect(eventTypeColor('pi_error', slots)).toBe(slots.error)
    expect(eventTypeColor('pi_usage', slots)).toBe(slots.usage)
    expect(eventTypeColor('claude_result', slots)).toBe(slots.info)
    expect(eventTypeColor('brand_new_event', slots)).toBe(slots.info)
  })
})

describe('AgentExecutionDrawer live timeline', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
    vi.spyOn(adminApi, 'agentExecutionSummary').mockResolvedValue(summary)
    vi.spyOn(adminApi, 'listAgentExecutions').mockResolvedValue({ items: [], page: 1, page_size: 5, total: 0 })
  })

  afterEach(() => {
    vi.restoreAllMocks()
    vi.useRealTimers()
    Reflect.deleteProperty(document, 'hidden')
    window.matchMedia = initialMatchMedia
  })

  it('polls non-terminal executions every 2000ms without overlapping and stops at terminal state', async () => {
    vi.useFakeTimers()
    let resolveSecond!: (detail: AgentExecutionDetail) => void
    let resolveThird!: (detail: AgentExecutionDetail) => void
    const get = vi.spyOn(adminApi, 'getAgentExecution')
      .mockResolvedValueOnce(makeDetail())
      .mockImplementationOnce(() => new Promise((resolve) => { resolveSecond = resolve }))
      .mockImplementationOnce(() => new Promise((resolve) => { resolveThird = resolve }))

    render(pageTree())
    await settle()

    expect(get).toHaveBeenCalledTimes(1)
    expect(get.mock.calls[0][1]).toBeInstanceOf(AbortSignal)
    expect(screen.getByText('执行中…')).toBeInTheDocument()
    expect(document.querySelector('.agent-timeline-spinner')).toBeInTheDocument()

    await advance(1999)
    expect(get).toHaveBeenCalledTimes(1)
    await advance(1)
    expect(get).toHaveBeenCalledTimes(2)

    await advance(5000)
    expect(get).toHaveBeenCalledTimes(2)

    await act(async () => { resolveSecond(makeDetail({ duration_seconds: 12, events: [executionEvent(1), executionEvent(2)] })) })
    await settle()
    expect(screen.getByText('#2')).toBeInTheDocument()
    expect(screen.getByText('执行中…')).toBeInTheDocument()

    await advance(1999)
    expect(get).toHaveBeenCalledTimes(2)
    await advance(1)
    expect(get).toHaveBeenCalledTimes(3)

    await act(async () => { resolveThird(makeDetail({ status: 'succeeded', duration_seconds: 20 })) })
    await settle()
    expect(screen.queryByText('执行中…')).not.toBeInTheDocument()
    expect(document.querySelector('.agent-timeline-spinner')).toBeNull()
    await advance(6000)
    expect(get).toHaveBeenCalledTimes(3)
  })

  it('pauses polling while the document is hidden and immediately refreshes when visible again', async () => {
    vi.useFakeTimers()
    const get = vi.spyOn(adminApi, 'getAgentExecution').mockResolvedValue(makeDetail())

    render(pageTree())
    await settle()
    expect(get).toHaveBeenCalledTimes(1)

    act(() => {
      Object.defineProperty(document, 'hidden', { configurable: true, value: true })
      document.dispatchEvent(new Event('visibilitychange'))
    })
    await settle()
    await advance(4000)
    expect(get).toHaveBeenCalledTimes(1)

    act(() => {
      Object.defineProperty(document, 'hidden', { configurable: true, value: false })
      document.dispatchEvent(new Event('visibilitychange'))
    })
    await settle()
    expect(get).toHaveBeenCalledTimes(2)
    await advance(1999)
    expect(get).toHaveBeenCalledTimes(2)
    await advance(1)
    expect(get).toHaveBeenCalledTimes(3)
  })

  it('aborts the in-flight poll and stops polling when the drawer closes', async () => {
    vi.useFakeTimers()
    let resolveSecond!: (detail: AgentExecutionDetail) => void
    const get = vi.spyOn(adminApi, 'getAgentExecution')
      .mockResolvedValueOnce(makeDetail())
      .mockImplementationOnce(() => new Promise((resolve) => { resolveSecond = resolve }))

    render(pageTree())
    await settle()
    await advance(2000)
    expect(get).toHaveBeenCalledTimes(2)
    const signal = get.mock.calls[1][1] as AbortSignal
    expect(signal.aborted).toBe(false)

    fireEvent.click(document.querySelector('.ant-drawer-close') as HTMLElement)
    await settle()
    expect(signal.aborted).toBe(true)
    await advance(4000)
    expect(get).toHaveBeenCalledTimes(2)
    expect(resolveSecond).toBeTypeOf('function')
  })

  it('aborts the previous execution request and ignores stale responses when execution ID changes', async () => {
    vi.useFakeTimers()
    let resolveOld!: (detail: AgentExecutionDetail) => void
    const get = vi.spyOn(adminApi, 'getAgentExecution').mockImplementation((id) => {
      if (id === 'run-one') return new Promise((resolve) => { resolveOld = resolve })
      return Promise.resolve(makeDetail({ execution_id: 'run-two', run_id: 'run-two', duration_seconds: 58, events: [executionEvent(10)] }))
    })

    render(
      <MemoryRouter initialEntries={['/agents?execution_id=run-one']}>
        <AgentObservabilityPage />
        <ExecutionSwitcher id="run-two" />
      </MemoryRouter>,
    )
    await settle()
    expect(get).toHaveBeenCalledTimes(1)
    const oldSignal = get.mock.calls[0][1] as AbortSignal
    expect(screen.getByLabelText('正在加载')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'switch-to-run-two' }))
    await settle()
    expect(oldSignal.aborted).toBe(true)
    expect(get).toHaveBeenCalledTimes(2)
    expect(screen.getByText('#10')).toBeInTheDocument()
    expect(screen.getByText('58.0 秒')).toBeInTheDocument()

    await act(async () => { resolveOld(makeDetail({ execution_id: 'run-one', duration_seconds: 1, events: [executionEvent(1)] })) })
    await settle()
    expect(screen.queryByText('#1')).not.toBeInTheDocument()
    expect(screen.getByText('#10')).toBeInTheDocument()
    expect(screen.getByText('58.0 秒')).toBeInTheDocument()
  })

  it('aborts the previous tenant request and ignores stale responses when tenant changes', async () => {
    vi.useFakeTimers()
    let resolveFirst!: (detail: AgentExecutionDetail) => void
    const get = vi.spyOn(adminApi, 'getAgentExecution')
      .mockImplementationOnce(() => new Promise((resolve) => { resolveFirst = resolve }))
      .mockResolvedValueOnce(makeDetail({ duration_seconds: 55, events: [executionEvent(20)] }))

    const view = render(pageTree('/agents?execution_id=run-live', workspaceValue(1)))
    await settle()
    expect(get).toHaveBeenCalledTimes(1)
    const firstSignal = get.mock.calls[0][1] as AbortSignal

    view.rerender(pageTree('/agents?execution_id=run-live', workspaceValue(2)))
    await settle()
    expect(firstSignal.aborted).toBe(true)
    expect(get).toHaveBeenCalledTimes(2)
    expect(screen.getByText('#20')).toBeInTheDocument()
    expect(screen.getByText('55.0 秒')).toBeInTheDocument()

    await act(async () => { resolveFirst(makeDetail({ duration_seconds: 3, events: [executionEvent(1)] })) })
    await settle()
    expect(screen.queryByText('#1')).not.toBeInTheDocument()
    expect(screen.getByText('#20')).toBeInTheDocument()
    expect(screen.getByText('55.0 秒')).toBeInTheDocument()
  })

  it('aborts the in-flight poll and refreshes immediately when manual reload follows a stop action', async () => {
    vi.useFakeTimers()
    const stopStatus: StopStatus = {
      stop_id: 'stop-live', scope: 'execution_cleanup', task_id: 'task-live', run_id: 'run-live', execution_id: 'run-live',
      task_status: 'running', delivery_status: 'waiting_exit', exit_confirmed: false, requested_by: 'tester', requested_at: '2026-08-19T09:01:00Z',
    }
    let resolvePoll!: (detail: AgentExecutionDetail) => void
    const get = vi.spyOn(adminApi, 'getAgentExecution')
      .mockResolvedValueOnce(makeDetail())
      .mockImplementationOnce(() => new Promise((resolve) => { resolvePoll = resolve }))
      .mockResolvedValueOnce(makeDetail({ can_stop: false, stop: stopStatus, duration_seconds: 30, events: [executionEvent(1), executionEvent(2)] }))
    const stop = vi.spyOn(adminApi, 'stopTarget').mockResolvedValue(stopStatus)

    render(pageTree('/agents?execution_id=run-live', workspaceValue(1)))
    await settle()
    expect(screen.getByRole('button', { name: /停\s*止/ })).toBeInTheDocument()

    await advance(2000)
    expect(get).toHaveBeenCalledTimes(2)
    const pollSignal = get.mock.calls[1][1] as AbortSignal
    expect(pollSignal.aborted).toBe(false)

    fireEvent.click(screen.getByRole('button', { name: /停\s*止/ }))
    await settle()
    expect(stop).toHaveBeenCalledWith('execution', 'run-live')
    expect(pollSignal.aborted).toBe(true)
    expect(get).toHaveBeenCalledTimes(3)
    expect(screen.getByText('#2')).toBeInTheDocument()

    await act(async () => { resolvePoll(makeDetail({ duration_seconds: 999, events: [executionEvent(99)] })) })
    await settle()
    expect(screen.queryByText('#99')).not.toBeInTheDocument()
    expect(screen.getByText('#2')).toBeInTheDocument()
    expect(screen.getByText('30.0 秒')).toBeInTheDocument()
  })

  it('shows the error state when the initial load fails and retries on demand', async () => {
    vi.useFakeTimers()
    const get = vi.spyOn(adminApi, 'getAgentExecution')
      .mockRejectedValueOnce(new Error('initial load failed'))
      .mockResolvedValueOnce(makeDetail({ status: 'succeeded' }))

    render(pageTree())
    await settle()
    expect(screen.getByText('数据加载失败')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '重新加载' })).toBeInTheDocument()
    expect(screen.queryByText('执行中…')).not.toBeInTheDocument()
    await advance(4000)
    expect(get).toHaveBeenCalledTimes(1)

    fireEvent.click(screen.getByRole('button', { name: '重新加载' }))
    await settle()
    expect(get).toHaveBeenCalledTimes(2)
    expect(screen.getByText('#1')).toBeInTheDocument()
  })

  it('keeps the current snapshot and silently retries when a poll fails', async () => {
    vi.useFakeTimers()
    let calls = 0
    const get = vi.spyOn(adminApi, 'getAgentExecution').mockImplementation(() => {
      calls += 1
      if (calls === 1) return Promise.resolve(makeDetail())
      if (calls === 2) return Promise.reject(new Error('poll failed'))
      return Promise.resolve(makeDetail({ duration_seconds: 21, events: [executionEvent(1), executionEvent(2)] }))
    })

    render(pageTree())
    await settle()
    expect(screen.getByText('#1')).toBeInTheDocument()

    await advance(2000)
    await settle()
    expect(get).toHaveBeenCalledTimes(2)
    expect(screen.getByText('#1')).toBeInTheDocument()
    expect(screen.getByText('执行中…')).toBeInTheDocument()
    expect(screen.queryByText('数据加载失败')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('正在加载')).not.toBeInTheDocument()

    await advance(1999)
    expect(get).toHaveBeenCalledTimes(2)
    await advance(1)
    await settle()
    expect(get).toHaveBeenCalledTimes(3)
    expect(screen.getByText('#2')).toBeInTheDocument()
    expect(screen.getByText('21.0 秒')).toBeInTheDocument()
  })

  it('keeps event keys stable, animates only new seqs, and refreshes the header summary and controls', async () => {
    vi.useFakeTimers()
    const stopStatus: StopStatus = {
      stop_id: 'stop-live', scope: 'execution_cleanup', task_id: 'task-live', run_id: 'run-live', execution_id: 'run-live',
      task_status: 'running', delivery_status: 'waiting_exit', exit_confirmed: false, requested_by: 'stop-actor', requested_at: '2026-08-19T09:01:00Z',
    }
    const firstEvent = executionEvent(1, 'claude_usage', { usage: { input_tokens: 100, output_tokens: 20 } })
    const secondEvent = executionEvent(2, 'claude_usage', { usage: { input_tokens: 50, output_tokens: 30 } })
    const thirdEvent = executionEvent(3, 'claude_result', { total_cost_usd: 0.4567, usage: { input_tokens: 300, output_tokens: 100, cache_read_input_tokens: 40, cache_creation_input_tokens: 0 } })
    const get = vi.spyOn(adminApi, 'getAgentExecution')
      .mockResolvedValueOnce(makeDetail({ status: 'running', duration_seconds: 10, can_stop: true, stop: null, events: [firstEvent] }))
      .mockResolvedValueOnce(makeDetail({ status: 'running', duration_seconds: 18, can_stop: true, stop: null, events: [firstEvent, secondEvent] }))
      .mockResolvedValueOnce(makeDetail({ status: 'failed', duration_seconds: 25, error_code: 'runner_failed', can_stop: false, stop: stopStatus, events: [firstEvent, secondEvent, thirdEvent] }))

    render(pageTree('/agents?execution_id=run-live', workspaceValue(1)))
    await settle()

    const drawer = screen.getByRole('dialog')
    const row = (label: string) => within(drawer).getByText(label).closest('tr') as HTMLElement
    const firstNode = within(drawer).getByText('#1').closest('.ant-timeline-item') as HTMLElement
    expect(row('状态')).toHaveTextContent('running')
    expect(row('耗时')).toHaveTextContent('10.0 秒')
    expect(row('Token 消耗')).toHaveTextContent('输入 100 · 其中缓存 0 · 输出 20')
    expect(row('估算费用')).toHaveTextContent('—')
    expect(row('错误')).toHaveTextContent('—')
    expect(within(drawer).getByRole('button', { name: /停\s*止/ })).toBeInTheDocument()
    expect(within(drawer).getByText('执行中…')).toBeInTheDocument()
    expect(firstNode.querySelector('.timeline-entry')).not.toHaveClass('timeline-entry--entering')

    await advance(2000)
    await settle()
    expect(get).toHaveBeenCalledTimes(2)
    expect(row('耗时')).toHaveTextContent('18.0 秒')
    expect(row('Token 消耗')).toHaveTextContent('输入 150 · 其中缓存 0 · 输出 50')
    expect(row('估算费用')).toHaveTextContent('—')
    expect(within(drawer).getByText('#1').closest('.ant-timeline-item')).toBe(firstNode)
    expect(firstNode.querySelector('.timeline-entry')).not.toHaveClass('timeline-entry--entering')
    const secondNode = within(drawer).getByText('#2').closest('.ant-timeline-item') as HTMLElement
    expect(secondNode.querySelector('.timeline-entry')).toHaveClass('timeline-entry--entering')

    await advance(2000)
    await settle()
    expect(get).toHaveBeenCalledTimes(3)
    expect(row('状态')).toHaveTextContent('failed')
    expect(row('耗时')).toHaveTextContent('25.0 秒')
    expect(row('Token 消耗')).toHaveTextContent('输入 340 · 其中缓存 40 · 输出 100')
    expect(row('估算费用')).toHaveTextContent('$0.4567')
    expect(row('错误')).toHaveTextContent('runner_failed')
    expect(within(drawer).getByText('stop-actor')).toBeInTheDocument()
    expect(within(drawer).queryByRole('button', { name: /停\s*止/ })).not.toBeInTheDocument()
    expect(within(drawer).queryByText('执行中…')).not.toBeInTheDocument()
    expect(within(drawer).getByText('#1').closest('.ant-timeline-item')).toBe(firstNode)
    expect(within(drawer).getByText('#2').closest('.ant-timeline-item')).toBe(secondNode)
    expect(secondNode.querySelector('.timeline-entry')).not.toHaveClass('timeline-entry--entering')
    expect(within(drawer).getByText('#3').closest('.timeline-entry')).toHaveClass('timeline-entry--entering')
    const jumpButton = drawer.querySelector('.agent-jump-bottom')
    expect(jumpButton?.querySelector('svg.agent-jump-bottom__ring')).toBeInTheDocument()
    expect(jumpButton?.querySelector('.agent-jump-bottom__progress')).toBeInTheDocument()
    await advance(4000)
    expect(get).toHaveBeenCalledTimes(3)
  })

  it('opens the drawer at the top without scrolling to the latest event', async () => {
    vi.useFakeTimers()
    let resolveLoad!: (detail: AgentExecutionDetail) => void
    vi.spyOn(adminApi, 'getAgentExecution').mockImplementation(() => new Promise((resolve) => { resolveLoad = resolve }))

    render(pageTree())
    await settle()
    const scroller = document.querySelector('.agent-drawer-scroll') as HTMLElement
    let scrollTop = 0
    const scrollTo = vi.fn()
    Object.defineProperties(scroller, {
      scrollHeight: { configurable: true, value: 1000 },
      clientHeight: { configurable: true, value: 300 },
      scrollTop: { configurable: true, get: () => scrollTop, set: (value: number) => { scrollTop = value } },
    })
    Object.defineProperty(scroller, 'scrollTo', { configurable: true, writable: true, value: scrollTo })

    await act(async () => {
      resolveLoad(makeDetail({ events: [executionEvent(1), executionEvent(2)] }))
    })
    await settle()

    expect(scrollTop).toBe(0)
    expect(scrollTo).not.toHaveBeenCalled()
    expect(screen.getByText('#2')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '回到最新事件' })).toBeInTheDocument()
  })

  it('updates the SVG scroll progress ring from the real scroll position', async () => {
    vi.useFakeTimers()
    vi.spyOn(adminApi, 'getAgentExecution').mockResolvedValue(makeDetail())

    render(pageTree())
    await settle()
    const scroller = document.querySelector('.agent-drawer-scroll') as HTMLElement
    let scrollTop = 350
    Object.defineProperties(scroller, {
      scrollHeight: { configurable: true, value: 1000 },
      clientHeight: { configurable: true, value: 300 },
      scrollTop: { configurable: true, get: () => scrollTop, set: (value: number) => { scrollTop = value } },
    })
    fireEvent.scroll(scroller)

    const jump = screen.getByRole('button', { name: '回到最新事件' })
    const ring = jump.querySelector('svg.agent-jump-bottom__ring') as SVGSVGElement
    expect(ring).toBeInTheDocument()
    expect(ring).toHaveStyle({ transform: 'rotate(-90deg)' })
    const circles = ring.querySelectorAll('circle')
    expect(circles).toHaveLength(2)
    circles.forEach((circle) => { expect(circle).toHaveAttribute('r', '20') })
    expect(ring.querySelector('.agent-jump-bottom__track')).toBeInTheDocument()
    const progress = ring.querySelector('.agent-jump-bottom__progress') as SVGCircleElement
    expect(progress).toHaveAttribute('stroke-dasharray', String(RING_CIRCUMFERENCE))
    expect(Number(progress.getAttribute('stroke-dashoffset'))).toBeCloseTo(RING_CIRCUMFERENCE / 2, 5)
  })

  it('keeps the jump button hidden when content cannot scroll', async () => {
    vi.useFakeTimers()
    vi.spyOn(adminApi, 'getAgentExecution').mockResolvedValue(makeDetail())

    render(pageTree())
    await settle()
    const scroller = document.querySelector('.agent-drawer-scroll') as HTMLElement
    Object.defineProperties(scroller, {
      scrollHeight: { configurable: true, value: 300 },
      clientHeight: { configurable: true, value: 300 },
      scrollTop: { configurable: true, writable: true, value: 0 },
    })
    fireEvent.scroll(scroller)

    expect(screen.queryByRole('button', { name: '回到最新事件' })).not.toBeInTheDocument()
  })

  it('auto-scrolls smoothly when new events arrive while within 60px of the bottom', async () => {
    vi.useFakeTimers()
    vi.spyOn(adminApi, 'getAgentExecution')
      .mockResolvedValueOnce(makeDetail())
      .mockResolvedValueOnce(makeDetail({ events: [executionEvent(1), executionEvent(2)], duration_seconds: 12 }))

    render(pageTree())
    await settle()
    const scroller = document.querySelector('.agent-drawer-scroll') as HTMLElement
    expect(scroller).toBeInTheDocument()
    Object.defineProperties(scroller, {
      scrollHeight: { configurable: true, value: 1000 },
      clientHeight: { configurable: true, value: 300 },
      scrollTop: { configurable: true, writable: true, value: 700 },
    })
    const scrollTo = vi.fn()
    Object.defineProperty(scroller, 'scrollTo', { configurable: true, writable: true, value: scrollTo })

    await advance(2000)
    await advance(16)
    await settle()
    expect(scrollTo).toHaveBeenCalledWith({ top: 1000, behavior: 'smooth' })
    expect(screen.queryByRole('button', { name: '回到最新事件' })).not.toBeInTheDocument()
  })

  it('does not steal the scroll position beyond 60px, shows a centered badge-less jump button, and jumps smoothly', async () => {
    vi.useFakeTimers()
    vi.spyOn(adminApi, 'getAgentExecution')
      .mockResolvedValueOnce(makeDetail())
      .mockResolvedValueOnce(makeDetail({ events: [executionEvent(1), executionEvent(2)], duration_seconds: 12 }))

    render(pageTree())
    await settle()
    const scroller = document.querySelector('.agent-drawer-scroll') as HTMLElement
    let scrollTop = 500
    Object.defineProperties(scroller, {
      scrollHeight: { configurable: true, value: 1000 },
      clientHeight: { configurable: true, value: 300 },
      scrollTop: { configurable: true, get: () => scrollTop, set: (value: number) => { scrollTop = value } },
    })
    const scrollTo = vi.fn((options: ScrollToOptions) => { if (typeof options.top === 'number') scrollTop = options.top })
    Object.defineProperty(scroller, 'scrollTo', { configurable: true, writable: true, value: scrollTo })

    fireEvent.scroll(scroller)
    const jump = screen.getByRole('button', { name: '回到最新事件' })
    expect(jump).toHaveClass('agent-jump-bottom--visible')
    expect(jump).toHaveClass('agent-jump-bottom')
    expect(jump.querySelector('svg.agent-jump-bottom__ring')).toBeInTheDocument()
    const progress = jump.querySelector('.agent-jump-bottom__progress') as SVGCircleElement
    expect(Number(progress.getAttribute('stroke-dashoffset'))).toBeCloseTo(RING_CIRCUMFERENCE * (1 - 500 / 700), 5)
    expect(jump).toHaveTextContent('')
    expect(jump.querySelector('.ant-badge')).toBeNull()

    await advance(2000)
    await advance(16)
    await settle()
    expect(screen.getByText('#2')).toBeInTheDocument()
    expect(scrollTo).not.toHaveBeenCalled()
    expect(scrollTop).toBe(500)
    expect(screen.getByRole('button', { name: '回到最新事件' })).toHaveClass('agent-jump-bottom--visible')

    fireEvent.click(screen.getByRole('button', { name: '回到最新事件' }))
    expect(scrollTo).toHaveBeenCalledWith({ top: 1000, behavior: 'smooth' })
    expect(screen.queryByRole('button', { name: '回到最新事件' })).not.toBeInTheDocument()
  })

  it('uses instant scrolling for the jump button when reduced motion is preferred', async () => {
    vi.useFakeTimers()
    window.matchMedia = ((query: string) => ({
      matches: query.includes('prefers-reduced-motion'),
      media: query,
      onchange: null,
      addListener: () => undefined,
      removeListener: () => undefined,
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
      dispatchEvent: () => false,
    })) as typeof window.matchMedia
    vi.spyOn(adminApi, 'getAgentExecution').mockResolvedValue(makeDetail())

    render(pageTree())
    await settle()
    const scroller = document.querySelector('.agent-drawer-scroll') as HTMLElement
    Object.defineProperties(scroller, {
      scrollHeight: { configurable: true, value: 1000 },
      clientHeight: { configurable: true, value: 300 },
      scrollTop: { configurable: true, writable: true, value: 400 },
    })
    const scrollTo = vi.fn()
    Object.defineProperty(scroller, 'scrollTo', { configurable: true, writable: true, value: scrollTo })

    fireEvent.scroll(scroller)
    const progress = document.querySelector('.agent-jump-bottom__progress') as SVGCircleElement
    expect(Number(progress.getAttribute('stroke-dashoffset'))).toBeCloseTo(RING_CIRCUMFERENCE * (1 - 400 / 700), 5)
    fireEvent.click(screen.getByRole('button', { name: '回到最新事件' }))
    expect(scrollTo).toHaveBeenCalledWith({ top: 1000, behavior: 'auto' })
  })

  it('polls and shows the running state for dispatching executions', async () => {
    vi.useFakeTimers()
    const get = vi.spyOn(adminApi, 'getAgentExecution')
      .mockResolvedValueOnce(makeDetail({ status: 'dispatching', events: [executionEvent(1)] }))
      .mockResolvedValueOnce(makeDetail({ status: 'starting', events: [executionEvent(1), executionEvent(2)] }))

    render(pageTree())
    await settle()
    expect(get).toHaveBeenCalledTimes(1)
    expect(screen.getByText('执行中…')).toBeInTheDocument()
    expect(document.querySelector('.agent-timeline-spinner')).toBeInTheDocument()

    await advance(1999)
    expect(get).toHaveBeenCalledTimes(1)
    await advance(1)
    await settle()
    expect(get).toHaveBeenCalledTimes(2)
    expect(screen.getByText('#2')).toBeInTheDocument()
    expect(screen.getByText('执行中…')).toBeInTheDocument()
  })
})
