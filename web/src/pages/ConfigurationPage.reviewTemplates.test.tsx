import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { adminApi } from '../api/client'
import type { ConfigurationCapabilities, ConfigurationStatus, ConfigurationView } from '../api/types'
import { ConfigurationPage } from './ConfigurationPage'

afterEach(() => vi.restoreAllMocks())

const configuration: ConfigurationView = {
  revision: 2,
  config: {
    agent_runner: {
      service_url: 'http://agent-runner:8081',
      provider: 'codex-cli',
      connections: {
        'openai-responses': { base_url: 'https://gateway.example', model: 'deepseek-v4-flash-0731' },
      },
      effort: 'high',
      task_timeout: '30m',
    },
    scheduler: {
      enabled: true, interval: '30s',
      callback_base_url: 'http://127.0.0.1:8080',
      dispatch_limit: 1, poll_limit: 5, reconciliation_limit: 5, finalization_limit: 5, recovery_limit: 5, effect_limit: 5,
    },
  },
  secrets: {
    connections: {
      'openai-responses': { api_key_configured: true, custom_headers_configured: true },
    },
  },
}

const capabilities: ConfigurationCapabilities = {
  supported_clis: ['codex-cli'],
  cli_reasons: {
    'claude-cli': '未配置 anthropic-messages 槽位',
    'pi-cli': '未配置任何完整的接入槽位',
  },
}

beforeEach(() => {
  vi.spyOn(adminApi, 'configuration').mockResolvedValue(configuration)
  vi.spyOn(adminApi, 'configurationCapabilities').mockResolvedValue(capabilities)
  vi.spyOn(adminApi, 'listPeople').mockResolvedValue({ items: [], page: 1, page_size: 100, total: 0 })
  vi.spyOn(adminApi, 'listSettings').mockResolvedValue({ items: [] })
})

function renderPage(status: ConfigurationStatus) {
  vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue(status)
  return render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)
}

async function expandSwitches() {
  fireEvent.click(await screen.findByRole('button', { name: '功能开关与运行参数' }))
  return screen.findByRole('switch', { name: '审查模板全站开关' })
}

describe('ConfigurationPage review templates switch', () => {
  it('groups the switch into a hot feature-flags card below runtime configuration', async () => {
    renderPage({ mode: 'ready', revision: 2, source: 'ui', review_templates_enabled: true })
    await expandSwitches()
    const card = (await screen.findByText('功能开关')).closest('section')
    expect(card).not.toBeNull()
    expect(within(card!).getByText('即时生效')).toBeInTheDocument()
    expect(within(card!).queryByText('即时生效 · 不重启')).not.toBeInTheDocument()
    expect(within(card!).getByRole('switch', { name: '审查模板全站开关' })).toBeInTheDocument()
    const runtime = screen.getByText('当前模式').closest('section')
    expect(runtime).not.toBeNull()
    expect(runtime!.compareDocumentPosition(card!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  }, 15000)

  it('treats a missing switch field as disabled and writes the switch', async () => {
    renderPage({ mode: 'ready', revision: 2, source: 'ui' })
    const toggle = await expandSwitches()
    expect(toggle).not.toBeChecked()

    const update = vi.spyOn(adminApi, 'updateReviewTemplatesSwitch').mockResolvedValue({ review_templates_enabled: true })
    fireEvent.click(toggle)

    await waitFor(() => expect(update).toHaveBeenCalledWith(true))
    await waitFor(() => expect(toggle).toBeChecked())
  })

  it('renders an enabled switch from the status payload', async () => {
    renderPage({ mode: 'ready', revision: 2, source: 'ui', review_templates_enabled: true })
    expect(await expandSwitches()).toBeChecked()
  })

  it('keeps the switch unchanged when the write fails', async () => {
    renderPage({ mode: 'ready', revision: 2, source: 'ui', review_templates_enabled: false })
    const toggle = await expandSwitches()
    vi.spyOn(adminApi, 'updateReviewTemplatesSwitch').mockRejectedValue(new Error('写入失败'))

    fireEvent.click(toggle)
    await waitFor(() => expect(adminApi.updateReviewTemplatesSwitch).toHaveBeenCalledWith(true))
    await waitFor(() => expect(toggle).not.toBeChecked())
  })
})
