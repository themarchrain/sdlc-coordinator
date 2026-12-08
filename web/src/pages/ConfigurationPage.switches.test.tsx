import { fireEvent, render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { adminApi } from '../api/client'
import type { ConfigurationCapabilities, ConfigurationView, SettingView } from '../api/types'
import { setLocale } from '../i18n'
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

const settings: SettingView[] = [
  { key: 'orchestrator.artifact_retention', kind: 'duration', value: '168h', default: '168h', source: 'default', description: '执行产物保留时长' },
  { key: 'scheduler.paused', kind: 'bool', value: 'false', default: 'false', source: 'default', description: '暂停自动调度' },
]

beforeEach(() => {
  vi.spyOn(adminApi, 'configuration').mockResolvedValue(configuration)
  vi.spyOn(adminApi, 'configurationCapabilities').mockResolvedValue(capabilities)
  vi.spyOn(adminApi, 'listPeople').mockResolvedValue({ items: [], page: 1, page_size: 100, total: 0 })
  vi.spyOn(adminApi, 'listSettings').mockResolvedValue({ items: settings })
})

describe('ConfigurationPage switches panel', () => {
  it('keeps the feature switch and runtime settings collapsed until requested', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui', review_templates_enabled: true })
    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)

    const entry = await screen.findByRole('button', { name: '功能开关与运行参数' })
    expect(adminApi.listSettings).not.toHaveBeenCalled()

    fireEvent.click(entry)

    expect(await screen.findByText('功能开关')).toBeInTheDocument()
    expect(screen.getByText('运行参数')).toBeInTheDocument()
    expect(screen.getByRole('switch', { name: '审查模板全站开关' })).toBeInTheDocument()
    expect(screen.getByRole('switch', { name: '暂停自动调度' })).toBeInTheDocument()
    expect(screen.getByText('产物保留时长（小时）')).toBeInTheDocument()
  }, 15000)

  it('renders the switches panel copy in English after a language switch', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui', review_templates_enabled: true })
    await setLocale('en')
    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)

    fireEvent.click(await screen.findByRole('button', { name: 'Feature switches and runtime parameters' }))

    expect(await screen.findByText('Feature switches')).toBeInTheDocument()
    expect(screen.getByRole('switch', { name: 'Site-wide review template switch' })).toBeInTheDocument()
    expect(screen.getByRole('switch', { name: 'Pause automatic scheduling' })).toBeInTheDocument()
    expect(screen.getByText('Artifact retention (hours)')).toBeInTheDocument()
  }, 15000)
})
