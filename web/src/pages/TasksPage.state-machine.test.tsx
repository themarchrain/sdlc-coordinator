import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, useSearchParams } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { adminApi } from '../api/client'
import type { TimelineEvent } from '../api/types'
import { setLocale } from '../i18n'
import { TasksPage } from './TasksPage'

beforeEach(() => {
  vi.spyOn(adminApi, 'listTasks').mockResolvedValue({ items: [], page: 1, page_size: 20, total: 0 })
  vi.spyOn(adminApi, 'taskTimeline').mockResolvedValue({ items: [] })
})
afterEach(() => vi.restoreAllMocks())

describe('Task drawer state machine', () => {
  it('shows a pending Task without a Run', async () => {
    vi.spyOn(adminApi, 'getTask').mockResolvedValue({ task_id: 'task-a', status: 'pending' })
    openTask()

    expect(await screen.findByRole('group', { name: '待派发（pending），当前状态' })).toBeInTheDocument()
  })

  it('uses the Task status even when the Run timeline has a different status', async () => {
    vi.spyOn(adminApi, 'getTask').mockResolvedValue({ task_id: 'task-a', status: 'human_required' })
    vi.mocked(adminApi.taskTimeline).mockResolvedValue({ items: [{ event_id: 'e1', occurred_at: '2026-10-21T00:00:00Z', category: 'run', action: 'completed', status: 'succeeded', title: 'Run 已结束', summary: '', entity_type: 'run', entity_id: 'run-a' }] })
    openTask()

    expect(await screen.findByRole('group', { name: '需要人工（human_required），当前状态' })).toBeInTheDocument()
    expect(screen.getByRole('group', { name: '已成功（succeeded）' })).not.toHaveAttribute('aria-current')
  })

  it('refreshes the Task and graph together', async () => {
    const getTask = vi.spyOn(adminApi, 'getTask').mockResolvedValueOnce({ task_id: 'task-a', status: 'pending' }).mockResolvedValue({ task_id: 'task-a', status: 'running' })
    openTask()
    await screen.findByRole('group', { name: '待派发（pending），当前状态' })
    fireEvent.click(screen.getByRole('button', { name: /刷\s*新/ }))

    expect(await screen.findByRole('group', { name: '运行中（running），当前状态' })).toBeInTheDocument()
    expect(getTask).toHaveBeenCalledTimes(2)
    expect(adminApi.taskTimeline).toHaveBeenCalledTimes(2)
    expect(screen.getByText(/读取于/)).toBeInTheDocument()
  })

  it('ignores a stale response after switching Tasks', async () => {
    const old = deferred<Record<string, unknown>>()
    vi.spyOn(adminApi, 'getTask').mockImplementation((id) => id === 'task-a' ? old.promise : Promise.resolve({ task_id: 'task-b', status: 'succeeded', objective: 'new task objective' }))
    openTask()
    await waitFor(() => expect(adminApi.getTask).toHaveBeenCalledWith('task-a'))
    fireEvent.click(screen.getByRole('button', { name: 'switch-task' }))
    await screen.findByRole('group', { name: '已成功（succeeded），当前状态' })
    await act(async () => old.resolve({ task_id: 'task-a', status: 'running', objective: 'stale objective' }))

    expect(screen.getByText('new task objective')).toBeInTheDocument()
    expect(screen.queryByText('stale objective')).not.toBeInTheDocument()
    expect(screen.getByRole('group', { name: '已成功（succeeded），当前状态' })).toBeInTheDocument()
  })

  it('ignores an older refresh response for the same Task', async () => {
    const old = deferred<Record<string, unknown>>()
    const getTask = vi.spyOn(adminApi, 'getTask').mockResolvedValueOnce({ task_id: 'task-a', status: 'pending' }).mockReturnValueOnce(old.promise).mockResolvedValue({ task_id: 'task-a', status: 'succeeded' })
    openTask()
    await screen.findByRole('group', { name: '待派发（pending），当前状态' })
    fireEvent.click(screen.getByRole('button', { name: /刷\s*新/ }))
    await waitFor(() => expect(getTask).toHaveBeenCalledTimes(2))
    fireEvent.click(screen.getByRole('button', { name: /刷\s*新/ }))
    await screen.findByRole('group', { name: '已成功（succeeded），当前状态' })
    await act(async () => old.resolve({ task_id: 'task-a', status: 'running' }))

    expect(screen.getByRole('group', { name: '已成功（succeeded），当前状态' })).toBeInTheDocument()
  })

  it('keeps the latest timeline on a rapid locale round trip', async () => {
    const getTask = vi.spyOn(adminApi, 'getTask').mockResolvedValue({ task_id: 'task-a', status: 'pending' })
    const earliest = deferred<{ items: TimelineEvent[] }>()
    const english = deferred<{ items: TimelineEvent[] }>()
    const latest = deferred<{ items: TimelineEvent[] }>()
    vi.mocked(adminApi.taskTimeline)
      .mockReturnValueOnce(earliest.promise)
      .mockReturnValueOnce(english.promise)
      .mockReturnValueOnce(latest.promise)
    openTask()
    await waitFor(() => expect(adminApi.taskTimeline).toHaveBeenCalledTimes(1))

    await act(async () => { await setLocale('en') })
    await waitFor(() => expect(adminApi.taskTimeline).toHaveBeenCalledTimes(2))
    await act(async () => english.resolve({ items: [timelineEvent('Task created')] }))
    expect(await screen.findByText('Task created')).toBeInTheDocument()

    await act(async () => { await setLocale('zh-CN') })
    await waitFor(() => expect(adminApi.taskTimeline).toHaveBeenCalledTimes(3))
    await act(async () => latest.resolve({ items: [timelineEvent('最新中文时间线')] }))
    expect(await screen.findByText('最新中文时间线')).toBeInTheDocument()

    await act(async () => earliest.resolve({ items: [timelineEvent('首次中文时间线')] }))
    expect(screen.queryByText('首次中文时间线')).not.toBeInTheDocument()
    expect(screen.getByText('最新中文时间线')).toBeInTheDocument()
    expect(getTask).toHaveBeenCalledTimes(1)
  })

  it('lets a failed detail load be retried', async () => {
    vi.spyOn(adminApi, 'getTask').mockRejectedValueOnce(new Error('temporary failure')).mockResolvedValue({ task_id: 'task-a', status: 'pending' })
    openTask()
    await screen.findByText('请求失败')
    fireEvent.click(screen.getByRole('button', { name: '重新加载' }))

    expect(await screen.findByRole('group', { name: '待派发（pending），当前状态' })).toBeInTheDocument()
  })
})

function openTask() {
  return render(<MemoryRouter initialEntries={['/tasks?task_id=task-a']}><Navigation /><TasksPage /></MemoryRouter>)
}

function Navigation() {
  const [, setParams] = useSearchParams()
  return <button onClick={() => setParams({ task_id: 'task-b' })}>switch-task</button>
}

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((complete) => { resolve = complete })
  return { promise, resolve }
}

function timelineEvent(title: string): TimelineEvent {
  return {
    event_id: `event-${title}`,
    occurred_at: '2026-10-21T00:00:00Z',
    category: 'task',
    action: 'updated',
    status: '',
    title,
    summary: '',
    entity_type: 'task',
    entity_id: 'task-a',
  }
}
