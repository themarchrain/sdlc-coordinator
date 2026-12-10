import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { AdminApiError, adminApi } from '../api/client'
import type { SettingView } from '../api/types'
import { setLocale } from '../i18n'
import { ConfigurationSwitchesPanel } from './ConfigurationSwitchesPanel'

afterEach(() => vi.restoreAllMocks())

function setting(partial: Partial<SettingView>): SettingView {
  return { key: '', kind: 'bool', value: 'false', default: 'false', source: 'default', description: '', ...partial }
}

function settingsList(): SettingView[] {
  return [
    setting({ key: 'orchestrator.artifact_retention', kind: 'duration', value: '168h', default: '168h', description: '执行产物保留时长' }),
    setting({ key: 'scheduler.paused', description: '暂停自动调度：暂停新任务派发、过期恢复、效果执行与产物清理；在途 run 仍会轮询、续租并在完成时落账；手动触发不受影响' }),
  ]
}

function rowOf(label: string): HTMLElement {
  const row = screen.getByText(label).closest('.configuration-switch-row')
  expect(row).not.toBeNull()
  return row as HTMLElement
}

function renderPanel(overrides: Partial<{
  reviewTemplatesEnabled: boolean
  switchingReviewTemplates: boolean
  onToggleReviewTemplates: (enabled: boolean) => void
}> = {}) {
  const props = {
    reviewTemplatesEnabled: false,
    switchingReviewTemplates: false,
    onToggleReviewTemplates: vi.fn(),
    ...overrides,
  }
  render(<ConfigurationSwitchesPanel {...props} />)
  return props
}

async function expand() {
  fireEvent.click(screen.getByRole('button', { name: '功能开关与运行参数' }))
  await screen.findByRole('switch', { name: '审查模板全站开关' })
}

beforeEach(() => {
  vi.spyOn(adminApi, 'listSettings').mockResolvedValue({ items: settingsList() })
})

describe('ConfigurationSwitchesPanel', () => {
  it('collapses both groups into a history-style entry by default', () => {
    renderPanel()

    expect(screen.getByRole('button', { name: '功能开关与运行参数' })).toBeInTheDocument()
    expect(screen.getByText('审查模板开关与即时生效的运行参数。')).toBeInTheDocument()
    expect(screen.queryByText('功能开关')).not.toBeInTheDocument()
    expect(screen.queryByText('运行参数')).not.toBeInTheDocument()
    expect(adminApi.listSettings).not.toHaveBeenCalled()
  })

  it('expands into one card with the feature switch and both runtime settings', async () => {
    renderPanel({ reviewTemplatesEnabled: true })

    await expand()

    const card = screen.getByText('功能开关').closest('section')
    expect(card).not.toBeNull()
    expect(within(card!).getByText('即时生效')).toBeInTheDocument()
    expect(within(card!).queryByText('即时生效 · 不重启')).not.toBeInTheDocument()
    expect(within(card!).getByRole('switch', { name: '审查模板全站开关' })).toBeChecked()
    expect(within(card!).getByRole('switch', { name: '暂停自动调度' })).toBeInTheDocument()
    expect(within(card!).getByText('产物保留时长（小时）')).toBeInTheDocument()
    expect(within(card!).getByDisplayValue('168')).toBeInTheDocument()
    expect(adminApi.listSettings).toHaveBeenCalledTimes(1)
  }, 15000)

  it('removes the section, setting, and footer subtitles', async () => {
    renderPanel()
    await expand()

    for (const text of [
      '只影响功能入口和新的 Reviewer Run；已有 Run 使用自己的快照。',
      '允许组织管理员管理审查模板并给仓库挂载。',
      '下一轮调度读到新值，不重启。',
      '暂停自动调度：暂停新任务派发、过期恢复、效果执行与产物清理；在途 run 仍会轮询、续租并在完成时落账；手动触发不受影响',
      '执行产物保留时长',
      '写入共享控制面并记录审计；不进入运行配置 revision 历史。',
    ]) {
      expect(screen.queryByText(text)).not.toBeInTheDocument()
    }
  }, 15000)

  it('orders runtime rows by topic instead of by key', async () => {
    renderPanel()
    await expand()

    const labels = Array.from(document.querySelectorAll('.configuration-switch-row > div > strong')).map((node) => node.textContent)
    expect(labels).toEqual(['审查模板', '暂停自动调度', '产物保留时长（小时）'])
  }, 15000)

  it('collapses again from the card header', async () => {
    renderPanel()
    await expand()

    fireEvent.click(screen.getByRole('button', { name: /收\s*起/ }))

    expect(screen.getByRole('button', { name: '功能开关与运行参数' })).toBeInTheDocument()
    expect(screen.queryByText('运行参数')).not.toBeInTheDocument()
  }, 15000)

  it('writes the review templates switch through its owner', async () => {
    const props = renderPanel()
    await expand()

    fireEvent.click(screen.getByRole('switch', { name: '审查模板全站开关' }))

    expect(props.onToggleReviewTemplates).toHaveBeenCalledWith(true)
  }, 15000)

  it('writes a runtime switch and reloads the list', async () => {
    const update = vi.spyOn(adminApi, 'updateSetting').mockResolvedValue({ key: 'scheduler.paused', value: 'true' })
    renderPanel()
    await expand()

    fireEvent.click(screen.getByRole('switch', { name: '暂停自动调度' }))

    await waitFor(() => expect(update).toHaveBeenCalledWith('scheduler.paused', 'true'))
    await waitFor(() => expect(adminApi.listSettings).toHaveBeenCalledTimes(2))
  }, 15000)

  it('saves the retention in hours', async () => {
    const update = vi.spyOn(adminApi, 'updateSetting').mockResolvedValue({ key: 'orchestrator.artifact_retention', value: '72h' })
    renderPanel()
    await expand()
    const row = rowOf('产物保留时长（小时）')

    fireEvent.change(within(row).getByDisplayValue('168'), { target: { value: '72' } })
    fireEvent.click(within(row).getByRole('button', { name: /保\s*存/ }))

    await waitFor(() => expect(update).toHaveBeenCalledWith('orchestrator.artifact_retention', '72h'))
  }, 15000)

  it('keeps a duration that is not a whole number of hours intact', async () => {
    vi.spyOn(adminApi, 'listSettings').mockResolvedValue({ items: [
      setting({ key: 'orchestrator.artifact_retention', kind: 'duration', value: '24h30m', default: '168h', source: 'stored', description: '执行产物保留时长' }),
    ] })
    renderPanel()
    await expand()
    const row = rowOf('产物保留时长（小时）')

    expect(within(row).getByDisplayValue('24.5')).toBeInTheDocument()
    expect(within(row).getByRole('button', { name: /保\s*存/ })).toBeDisabled()
  }, 15000)

  it('converts a stored minute duration into hours', async () => {
    vi.spyOn(adminApi, 'listSettings').mockResolvedValue({ items: [
      setting({ key: 'orchestrator.artifact_retention', kind: 'duration', value: '2160m', default: '168h', source: 'stored', description: '执行产物保留时长' }),
    ] })
    renderPanel()
    await expand()
    const row = rowOf('产物保留时长（小时）')

    expect(within(row).getByDisplayValue('36')).toBeInTheDocument()
    expect(within(row).getByRole('button', { name: /保\s*存/ })).toBeDisabled()
  }, 15000)

  it('accepts a stored duration with a leading plus', async () => {
    vi.spyOn(adminApi, 'listSettings').mockResolvedValue({ items: [
      setting({ key: 'orchestrator.artifact_retention', kind: 'duration', value: '+24h', default: '168h', source: 'stored', description: '执行产物保留时长' }),
    ] })
    renderPanel()
    await expand()
    const row = rowOf('产物保留时长（小时）')

    expect(within(row).getByDisplayValue('24')).toBeInTheDocument()
    expect(within(row).getByRole('button', { name: /保\s*存/ })).toBeDisabled()
  }, 15000)

  it('saves an edited fractional duration as hours', async () => {
    vi.spyOn(adminApi, 'listSettings').mockResolvedValue({ items: [
      setting({ key: 'orchestrator.artifact_retention', kind: 'duration', value: '24h30m', default: '168h', source: 'stored', description: '执行产物保留时长' }),
    ] })
    const update = vi.spyOn(adminApi, 'updateSetting').mockResolvedValue({ key: 'orchestrator.artifact_retention', value: '25h' })
    renderPanel()
    await expand()
    const row = rowOf('产物保留时长（小时）')

    fireEvent.change(within(row).getByDisplayValue('24.5'), { target: { value: '25' } })
    fireEvent.click(within(row).getByRole('button', { name: /保\s*存/ }))

    await waitFor(() => expect(update).toHaveBeenCalledWith('orchestrator.artifact_retention', '25h'))
  }, 15000)

  it('offers a reset only for a stored value and resets on request', async () => {
    vi.spyOn(adminApi, 'listSettings').mockResolvedValue({ items: [
      setting({ key: 'scheduler.paused', source: 'stored', value: 'true' }),
      setting({ key: 'orchestrator.artifact_retention', kind: 'duration', value: '168h', default: '168h' }),
    ] })
    const reset = vi.spyOn(adminApi, 'resetSetting').mockResolvedValue({ key: 'scheduler.paused', reset: true })
    renderPanel()
    await expand()

    expect(within(rowOf('暂停自动调度')).queryByRole('button', { name: '恢复默认' })).toBeInTheDocument()
    expect(within(rowOf('产物保留时长（小时）')).queryByRole('button', { name: '恢复默认' })).not.toBeInTheDocument()

    fireEvent.click(within(rowOf('暂停自动调度')).getByRole('button', { name: '恢复默认' }))

    await waitFor(() => expect(reset).toHaveBeenCalledWith('scheduler.paused'))
    await waitFor(() => expect(adminApi.listSettings).toHaveBeenCalledTimes(2))
  }, 15000)

  it('places reset to the left of the primary control', async () => {
    vi.spyOn(adminApi, 'listSettings').mockResolvedValue({ items: [
      setting({ key: 'scheduler.paused', source: 'stored', value: 'true' }),
      setting({ key: 'orchestrator.artifact_retention', kind: 'duration', value: '72h', default: '168h', source: 'stored', description: '执行产物保留时长' }),
    ] })
    renderPanel()
    await expand()

    const boolRow = rowOf('暂停自动调度')
    const boolReset = within(boolRow).getByRole('button', { name: '恢复默认' })
    const toggle = within(boolRow).getByRole('switch', { name: '暂停自动调度' })
    expect(boolReset.compareDocumentPosition(toggle) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()

    const durationRow = rowOf('产物保留时长（小时）')
    const durationReset = within(durationRow).getByRole('button', { name: '恢复默认' })
    const input = within(durationRow).getByDisplayValue('72')
    const save = within(durationRow).getByRole('button', { name: /保\s*存/ })
    expect(durationReset.compareDocumentPosition(input) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(durationReset.compareDocumentPosition(save) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  }, 15000)

  it('keeps a runtime switch unchanged when the write fails', async () => {
    vi.spyOn(adminApi, 'updateSetting').mockRejectedValue(new AdminApiError(400, 'invalid_setting_value', '设置值不合法'))
    renderPanel()
    await expand()
    const toggle = screen.getByRole('switch', { name: '暂停自动调度' })

    fireEvent.click(toggle)

    await waitFor(() => expect(adminApi.updateSetting).toHaveBeenCalledWith('scheduler.paused', 'true'))
    await waitFor(() => expect(toggle).not.toBeChecked())
  }, 15000)

  it('flags an invalid stored value', async () => {
    vi.spyOn(adminApi, 'listSettings').mockResolvedValue({ items: [
      setting({ key: 'scheduler.paused', source: 'invalid', value: 'maybe' }),
    ] })
    renderPanel()
    await expand()

    const row = (await screen.findByText('存储值非法：maybe')).closest('.configuration-switch-row')
    expect(row).not.toBeNull()
  }, 15000)

  it('offers a retry when the settings cannot load', async () => {
    vi.spyOn(adminApi, 'listSettings').mockRejectedValueOnce(new Error('网络异常'))
    renderPanel()

    fireEvent.click(screen.getByRole('button', { name: '功能开关与运行参数' }))

    expect(await screen.findByText('运行参数暂不可读，请稍后重试')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /重\s*试/ }))

    expect(await screen.findByRole('switch', { name: '暂停自动调度' })).toBeInTheDocument()
  }, 15000)

  it('renders feature switches and runtime rows in English', async () => {
    await setLocale('en')
    renderPanel()
    fireEvent.click(screen.getByRole('button', { name: 'Feature switches and runtime parameters' }))

    expect(await screen.findByRole('switch', { name: 'Site-wide review template switch' })).toBeInTheDocument()
    expect(screen.getByText('Feature switches')).toBeInTheDocument()
    expect(screen.getByText('Runtime parameters')).toBeInTheDocument()
    expect(screen.getByText('Pause automatic scheduling')).toBeInTheDocument()
    expect(screen.getByText('Artifact retention (hours)')).toBeInTheDocument()
  }, 15000)
})
