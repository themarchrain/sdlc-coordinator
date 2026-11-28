import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useLocation, useNavigate } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { AdminApiError, adminApi } from '../api/client'
import type { ConfigurationView } from '../api/types'
import { ConfigurationBoundary } from '../app/ConfigurationBoundary'
import { WorkspaceSessionProvider } from '../app/workspaceSession'
import { APP_VERSION } from '../app/version'
import { ConfigurationPage } from './ConfigurationPage'

afterEach(() => vi.restoreAllMocks())

function RouteProbe({ label }: { label: string }) {
  const location = useLocation()
  const navigate = useNavigate()
  return (
    <div>
      <span data-testid={`location-${label}`}>{location.pathname}</span>
      {label === 'home' ? <button onClick={() => navigate('/tasks')}>go-tasks</button> : null}
    </div>
  )
}

const configuration: ConfigurationView = {
  revision: 2,
  config: {
    agent_runner: { service_url: 'http://agent-runner:8081', provider: 'codex-cli', pi_api: 'openai-completions', provider_base_url: 'https://gateway.example', model: 'deepseek-v4-flash-0731', effort: 'high', task_timeout: '30m' },
    scheduler: {
      enabled: true, interval: '30s',
      callback_base_url: 'http://127.0.0.1:8080',
      dispatch_limit: 1, poll_limit: 5, reconciliation_limit: 5, finalization_limit: 5, recovery_limit: 5, effect_limit: 5,
    },
  },
  secrets: {
    agent_runner_api_key_configured: true,
    agent_runner_custom_headers_configured: true,
  },
}

beforeEach(() => {
  vi.spyOn(adminApi, 'listPeople').mockResolvedValue({
    items: [],
    page: 1, page_size: 100, total: 0,
  })
})

describe('ConfigurationPage', () => {
  it('renders the four-step system wizard without org-scoped steps', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue(configuration)

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)

    expect(await screen.findByText('运行配置')).toBeInTheDocument()
    expect(screen.getByText('运行边界')).toBeInTheDocument()
    expect(screen.getAllByText('Agent Runner').length).toBeGreaterThan(0)
    expect(screen.getByText('调度')).toBeInTheDocument()
    expect(screen.getByText('保存启用')).toBeInTheDocument()
    // 组织段两步已移交组织管理员,系统向导不再出现。
    expect(screen.queryByText('代码仓库')).not.toBeInTheDocument()
    expect(screen.queryByText('通知')).not.toBeInTheDocument()
  })

  it('does not load people for the system wizard', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue(configuration)

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)
    await screen.findByText('运行配置')

    expect(adminApi.listPeople).not.toHaveBeenCalled()
  })

  it('shows masked secret state without rendering secret values', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue(configuration)

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)

    expect(await screen.findByText('运行配置')).toBeInTheDocument()
    expect(screen.getByText('2 / 2 已配置')).toBeInTheDocument()
    expect(screen.getByText('系统版本')).toBeInTheDocument()
    expect(screen.getByText(APP_VERSION)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    expect(screen.getAllByText('已配置').length).toBeGreaterThan(0)
    expect(screen.queryByDisplayValue('session-secret')).not.toBeInTheDocument()
  })

  it('configures the reviewer execution service with masked provider secrets', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue(configuration)

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)
    await screen.findByText('运行配置')
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))

    expect(screen.getByLabelText('Runner 服务地址')).toHaveValue('http://agent-runner:8081')
    expect(screen.queryByLabelText('共享工作区')).not.toBeInTheDocument()
    // 执行 Provider 已撤出向导：不再提供选择 UI，只按加载值展示协议说明。
    expect(screen.queryByLabelText('执行 Provider')).not.toBeInTheDocument()
    expect(screen.queryByText('Codex CLI')).not.toBeInTheDocument()
    expect(screen.getByLabelText('执行模型')).toHaveValue('deepseek-v4-flash-0731')
    // 推理强度与单任务超时已下沉组织配置：系统向导不再渲染编辑 UI。
    expect(screen.queryByLabelText('推理强度')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('单任务超时（分钟）')).not.toBeInTheDocument()
    expect(screen.getByText('裸 Agent，不加载个人 Codex 配置、MCP、skills 或历史会话。协议要求：接入地址必须兼容 OpenAI Responses API。')).toBeInTheDocument()
    expect(screen.getByText('由使用者自行提供，且协议必须兼容当前执行 Provider：Codex 要求 Responses API，Claude Code 要求 Messages API。Coordinator 只做透传，不做协议适配。')).toBeInTheDocument()
    expect(screen.getAllByText('已配置').length).toBeGreaterThanOrEqual(2)
    expect(screen.queryByDisplayValue('runner-api-key')).not.toBeInTheDocument()
  })

  it('states the bare-agent guarantee and protocol requirement for the claude provider', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue({ ...configuration, config: { ...configuration.config, agent_runner: { ...configuration.config.agent_runner, provider: 'claude-cli' } } })

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)
    await screen.findByText('运行配置')
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))

    expect(screen.getByText('裸 Agent，不加载个人 Claude Code 配置、MCP、skills 或历史会话。协议要求：接入地址必须兼容 Anthropic Messages API。')).toBeInTheDocument()
    expect(screen.getByText('由使用者自行提供，且协议必须兼容当前执行 Provider：Codex 要求 Responses API，Claude Code 要求 Messages API。Coordinator 只做透传，不做协议适配。')).toBeInTheDocument()
    expect(screen.queryByText(/个人 Claude 配置/)).not.toBeInTheDocument()
  })

  it('edits the pi wire protocol only for the pi provider', async () => {
    const piConfiguration: ConfigurationView = { ...configuration, config: { ...configuration.config, agent_runner: { ...configuration.config.agent_runner, provider: 'pi-cli', pi_api: 'openai-completions' } } }
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue(piConfiguration)
    vi.spyOn(adminApi, 'validateConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateConfiguration').mockResolvedValue({
      mode: 'restart_required', revision: 3, source: 'ui', configuration: { ...piConfiguration, revision: 3 },
    })
    vi.spyOn(adminApi, 'restartConfiguration').mockResolvedValue({ status: 'shutdown_scheduled' })

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)
    await screen.findByText('运行配置')
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))

    expect(screen.getByText('裸 Agent，不加载个人 Pi 配置、MCP、skills 或历史会话。协议按下方"pi 协议"选择，网关需兼容所选协议。')).toBeInTheDocument()
    const protocol = screen.getByRole('combobox', { name: 'pi 协议' })
    expect(protocol.closest('.ant-select')).toHaveTextContent('OpenAI Completions')
    fireEvent.mouseDown(protocol)
    fireEvent.click(await screen.findByText('Anthropic Messages'))

    for (let index = 0; index < 2; index += 1) fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并启用/ }))

    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    expect(update).toHaveBeenCalledWith(expect.objectContaining({
      config: expect.objectContaining({
        agent_runner: expect.objectContaining({ provider: 'pi-cli', pi_api: 'anthropic-messages' }),
      }),
    }))
  })

  it('hides the pi protocol selector for other providers', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue(configuration)

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)
    await screen.findByText('运行配置')
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))

    expect(screen.queryByRole('combobox', { name: 'pi 协议' })).not.toBeInTheDocument()
  })

  it('keeps the hidden claude provider code in the save payload', async () => {
    const claudeConfiguration: ConfigurationView = { ...configuration, config: { ...configuration.config, agent_runner: { ...configuration.config.agent_runner, provider: 'claude-cli' } } }
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue(claudeConfiguration)
    vi.spyOn(adminApi, 'validateConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateConfiguration').mockResolvedValue({
      mode: 'restart_required', revision: 3, source: 'ui', configuration: { ...claudeConfiguration, revision: 3 },
    })
    vi.spyOn(adminApi, 'restartConfiguration').mockResolvedValue({ status: 'shutdown_scheduled' })

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)
    await screen.findByText('运行配置')
    for (let index = 0; index < 3; index += 1) fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并启用/ }))

    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    expect(update).toHaveBeenCalledWith(expect.objectContaining({
      config: expect.objectContaining({
        agent_runner: expect.objectContaining({ provider: 'claude-cli' }),
      }),
    }))
  })

  it('saves runtime settings without workspace paths', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue(configuration)
    vi.spyOn(adminApi, 'validateConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateConfiguration').mockResolvedValue({
      mode: 'restart_required', revision: 3, source: 'ui', configuration: { ...configuration, revision: 3 },
    })
    vi.spyOn(adminApi, 'restartConfiguration').mockResolvedValue({ status: 'shutdown_scheduled' })

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)
    await screen.findByText('运行配置')
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    expect(screen.queryByRole('textbox', { name: '共享工作区' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    expect(screen.queryByRole('textbox', { name: '工作区根目录' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并启用/ }))

    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    expect(update.mock.calls[0][0].config.agent_runner).not.toHaveProperty('workspace_root')
    expect(update.mock.calls[0][0].config.scheduler).not.toHaveProperty('workspace_root')
  })

  it('validates, saves, and requests restart from the final step with a system-only payload', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'setup_pending', revision: 0 })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue({ ...configuration, revision: 0 })
    vi.spyOn(adminApi, 'validateConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateConfiguration').mockResolvedValue({
      mode: 'restart_required', revision: 1, source: 'ui', configuration: { ...configuration, revision: 1 },
    })
    const restart = vi.spyOn(adminApi, 'restartConfiguration').mockResolvedValue({ status: 'shutdown_scheduled' })

    render(<MemoryRouter initialEntries={['/setup']}><ConfigurationPage /></MemoryRouter>)
    await screen.findByText('首次启动')
    for (let index = 0; index < 3; index += 1) fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并启用/ }))

    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    // provider 与 effort 已无 UI 编辑，但保存 payload 必须原样回传加载值：
    // 后端整行替换语义下缺键会把系统兜底值静默清空。
    expect(update).toHaveBeenCalledWith(expect.objectContaining({
      expected_revision: 0,
      config: expect.objectContaining({
        agent_runner: expect.objectContaining({
          service_url: 'http://agent-runner:8081',
          provider: 'codex-cli',
          model: 'deepseek-v4-flash-0731',
          effort: 'high',
          task_timeout: '30m',
        }),
        scheduler: expect.objectContaining({ callback_base_url: 'http://127.0.0.1:8080' }),
      }),
    }))
    const payload = update.mock.calls[0][0].config as unknown as Record<string, unknown>
    expect('codehost' in payload).toBe(false)
    expect('im' in payload).toBe(false)
    expect(restart).toHaveBeenCalledTimes(1)
  })

  it('explains that a stale runtime configuration must be reloaded', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 3, source: 'ui' })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue(configuration)
    vi.spyOn(adminApi, 'validateConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    vi.spyOn(adminApi, 'updateConfiguration').mockRejectedValue(new AdminApiError(409, 'revision_conflict', '运行配置已被其他管理员更新，请刷新页面后重新提交'))

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)
    await screen.findByText('运行配置')
    for (let index = 0; index < 3; index += 1) fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并启用/ }))

    expect(await screen.findByText('运行配置已被其他管理员更新，请刷新页面后重新提交')).toBeInTheDocument()
  })

  it('submits the revision belonging to the loaded configuration when status is newer', async () => {
    const staleView = { ...configuration, revision: 1 }
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue(staleView)
    vi.spyOn(adminApi, 'validateConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateConfiguration').mockRejectedValue(new AdminApiError(409, 'revision_conflict', '运行配置已被其他管理员更新，请刷新页面后重新提交'))

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)
    await screen.findByText('运行配置')
    for (let index = 0; index < 3; index += 1) fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并启用/ }))

    expect(await screen.findByText('运行配置已被其他管理员更新，请刷新页面后重新提交')).toBeInTheDocument()
    expect(update).toHaveBeenCalledWith(expect.objectContaining({ expected_revision: 1 }))
  })

  it('can save from the configuration-error state through the four steps', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({
      mode: 'configuration_error',
      revision: 4,
      configuration_error: 'runtime configuration validation failed: runtime configuration has 4 validation error(s)',
    })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue({ ...configuration, revision: 4 })
    vi.spyOn(adminApi, 'validateConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateConfiguration').mockResolvedValue({
      mode: 'restart_required', revision: 5, source: 'ui', configuration: { ...configuration, revision: 5 },
    })
    vi.spyOn(adminApi, 'restartConfiguration').mockResolvedValue({ status: 'shutdown_scheduled' })

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)
    expect(await screen.findByText('已保存配置无法装配')).toBeInTheDocument()
    for (let index = 0; index < 3; index += 1) fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并启用/ }))

    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
  })

  it('lists masked revision history with restore precheck after expanding the panel', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue(configuration)
    const revisions = vi.spyOn(adminApi, 'configurationRevisions').mockResolvedValue({
      revisions: [
        {
          revision: 2, status: 'restart_required', source: 'ui', created_at: '2026-11-28T10:00:00Z',
          restorable: true,
          config: configuration.config,
          secrets: configuration.secrets,
        },
        {
          revision: 1, status: 'ready', source: 'env_import', created_at: '2026-11-27T10:00:00Z',
          restorable: false, unrestorable_reason: '历史快照 schema 过期，无法按当前结构解析',
        },
      ],
      total: 2, page: 1, page_size: 20,
    })

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)
    await screen.findByText('运行配置')
    expect(revisions).not.toHaveBeenCalled()

    fireEvent.click(screen.getByRole('button', { name: '历史版本' }))

    expect(await screen.findByText('rev 2')).toBeInTheDocument()
    expect(screen.getByText('rev 1')).toBeInTheDocument()
    expect(screen.getByText('管理员保存')).toBeInTheDocument()
    expect(screen.getByText('环境导入')).toBeInTheDocument()
    expect(screen.getByText('当前版本')).toBeInTheDocument()
    expect(screen.queryByText('可恢复')).not.toBeInTheDocument()
    expect(screen.getByText('历史快照 schema 过期，无法按当前结构解析')).toBeInTheDocument()
    // 当前版本行与预检不过的行都不提供可点击的恢复按钮。
    for (const button of screen.getAllByRole('button', { name: /恢\s*复/ })) {
      expect(button).toBeDisabled()
    }
    // 历史视图与当前配置一样只承载 configured 状态，不出现密钥值。
    expect(screen.queryByDisplayValue('session-secret')).not.toBeInTheDocument()
  })

  it('does not render the history panel during first-time setup', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'setup_pending', revision: 0 })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue({ ...configuration, revision: 0 })

    render(<MemoryRouter initialEntries={['/setup']}><ConfigurationPage /></MemoryRouter>)
    await screen.findByText('首次启动')

    expect(screen.queryByRole('button', { name: '历史版本' })).not.toBeInTheDocument()
  })

  it('shows the masked diff and restores a revision with the loaded expected revision', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue(configuration)
    vi.spyOn(adminApi, 'configurationRevisions').mockResolvedValue({
      revisions: [
        {
          revision: 1, status: 'ready', source: 'ui', created_at: '2026-11-27T10:00:00Z',
          restorable: true,
          config: { ...configuration.config, agent_runner: { ...configuration.config.agent_runner, model: 'claude-sonnet-4-5' } },
          secrets: configuration.secrets,
        },
      ],
      total: 1, page: 1, page_size: 20,
    })
    const restore = vi.spyOn(adminApi, 'restoreConfiguration').mockResolvedValue({
      mode: 'restart_required', revision: 3, source: 'restore', configuration: { ...configuration, revision: 3 },
    })
    const restart = vi.spyOn(adminApi, 'restartConfiguration').mockResolvedValue({ status: 'shutdown_scheduled' })

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)
    await screen.findByText('运行配置')
    fireEvent.click(screen.getByRole('button', { name: '历史版本' }))
    expect(await screen.findByText('可恢复')).toBeInTheDocument()
    fireEvent.click(await screen.findByRole('button', { name: /恢\s*复/ }))

    // diff 只承载脱敏值：字段值与 configured 状态，不出现密钥值。
    expect(await screen.findByText('恢复 rev 1')).toBeInTheDocument()
    // 密钥回滚必须有显式告知：恢复会把所选版本的密钥值带回（明文不显示），未配置的清空。
    expect(screen.getByText(/一并恢复为该历史版本的值/)).toBeInTheDocument()
    expect(screen.getByText('claude-sonnet-4-5')).toBeInTheDocument()
    expect(screen.getByText('deepseek-v4-flash-0731')).toBeInTheDocument()
    expect(screen.queryByDisplayValue('session-secret')).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '确认恢复' }))

    await waitFor(() => expect(restore).toHaveBeenCalledWith({ revision: 1, expected_revision: 2 }))
    await waitFor(() => expect(restart).toHaveBeenCalledTimes(1))
    expect(await screen.findByText('服务正在重启')).toBeInTheDocument()
  })

  it('surfaces restore conflicts without entering the restart flow', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue(configuration)
    vi.spyOn(adminApi, 'configurationRevisions').mockResolvedValue({
      revisions: [
        {
          revision: 1, status: 'ready', source: 'ui', created_at: '2026-11-27T10:00:00Z',
          restorable: true, config: configuration.config, secrets: configuration.secrets,
        },
      ],
      total: 1, page: 1, page_size: 20,
    })
    const restore = vi.spyOn(adminApi, 'restoreConfiguration').mockRejectedValue(new AdminApiError(409, 'revision_conflict', '运行配置已被其他管理员更新，请刷新页面后重新提交'))
    const restart = vi.spyOn(adminApi, 'restartConfiguration').mockResolvedValue({ status: 'shutdown_scheduled' })

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)
    await screen.findByText('运行配置')
    fireEvent.click(screen.getByRole('button', { name: '历史版本' }))
    fireEvent.click(await screen.findByRole('button', { name: /恢\s*复/ }))
    fireEvent.click(await screen.findByRole('button', { name: '确认恢复' }))

    expect(await screen.findByText('运行配置已被其他管理员更新，请刷新页面后重新提交')).toBeInTheDocument()
    expect(restore).toHaveBeenCalledTimes(1)
    expect(restart).not.toHaveBeenCalled()
  })

  it('clears the history load error once a reload succeeds', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue(configuration)
    vi.spyOn(adminApi, 'configurationRevisions')
      .mockRejectedValueOnce(new Error('network down'))
      .mockResolvedValue({
        revisions: [
          {
            revision: 1, status: 'ready', source: 'ui', created_at: '2026-11-27T10:00:00Z',
            restorable: true, config: configuration.config, secrets: configuration.secrets,
          },
        ],
        total: 1, page: 1, page_size: 20,
      })

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)
    await screen.findByText('运行配置')
    fireEvent.click(screen.getByRole('button', { name: '历史版本' }))
    expect(await screen.findByText('历史版本读取失败')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /收\s*起/ }))
    fireEvent.click(screen.getByRole('button', { name: '历史版本' }))

    expect(await screen.findByText('rev 1')).toBeInTheDocument()
    expect(screen.queryByText('历史版本读取失败')).not.toBeInTheDocument()
  })

  it('shows rule-expired restore rejections with field errors in the dialog', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue(configuration)
    vi.spyOn(adminApi, 'configurationRevisions').mockResolvedValue({
      revisions: [
        {
          revision: 1, status: 'ready', source: 'ui', created_at: '2026-11-27T10:00:00Z',
          restorable: true, config: configuration.config, secrets: configuration.secrets,
        },
      ],
      total: 1, page: 1, page_size: 20,
    })
    const restore = vi.spyOn(adminApi, 'restoreConfiguration').mockRejectedValue(new AdminApiError(422, 'validation_failed', '运行配置校验失败', { agent_runner_model: '不能为空' }))

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)
    await screen.findByText('运行配置')
    fireEvent.click(screen.getByRole('button', { name: '历史版本' }))
    fireEvent.click(await screen.findByRole('button', { name: /恢\s*复/ }))
    fireEvent.click(await screen.findByRole('button', { name: '确认恢复' }))

    expect(await screen.findByText('恢复被拒绝：所选版本未通过当前校验规则')).toBeInTheDocument()
    expect(screen.getByText(/agent_runner_model/)).toBeInTheDocument()
    expect(restore).toHaveBeenCalledTimes(1)
  })

  it('lands on the workspace after restart and navigates admin routes without bouncing back to setup', async () => {
    // 02-admin-setup-stale-configuration-boundary 全链回归：
    // 初始 setup_pending → 保存重启 → 轮询 ready → 访问各管理路由不再弹回 /setup。
    const status = vi.spyOn(adminApi, 'configurationStatus')
    status.mockResolvedValueOnce({ mode: 'setup_pending', revision: 0 }) // 边界挂载
      .mockResolvedValueOnce({ mode: 'setup_pending', revision: 0 }) // 页面初始加载
      .mockResolvedValue({ mode: 'ready', revision: 1, source: 'ui' }) // 重启轮询
    vi.spyOn(adminApi, 'configuration').mockResolvedValue({ ...configuration, revision: 0 })
    vi.spyOn(adminApi, 'validateConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    vi.spyOn(adminApi, 'updateConfiguration').mockResolvedValue({
      mode: 'restart_required', revision: 1, source: 'ui', configuration: { ...configuration, revision: 1 },
    })
    vi.spyOn(adminApi, 'restartConfiguration').mockResolvedValue({ status: 'shutdown_scheduled' })

    render(
      <MemoryRouter initialEntries={['/setup']}>
        <WorkspaceSessionProvider value={{ session: null, role: 'super_admin', superAdmin: true }}>
          <ConfigurationBoundary>
            <Routes>
              <Route path="/" element={<RouteProbe label="home" />} />
              <Route path="/setup" element={<ConfigurationPage />} />
              <Route path="/tasks" element={<RouteProbe label="tasks" />} />
            </Routes>
          </ConfigurationBoundary>
        </WorkspaceSessionProvider>
      </MemoryRouter>,
    )

    await screen.findByText('首次启动')
    for (let index = 0; index < 3; index += 1) fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并启用/ }))

    // 轮询首个 tick 在 1.2s 后；读到 ready 即导航首页。
    await waitFor(() => expect(screen.getByTestId('location-home')).toHaveTextContent('/'), { timeout: 4000 })

    // 不刷新浏览器直接访问其他管理路由，边界按同步后的 ready 放行。
    fireEvent.click(screen.getByRole('button', { name: 'go-tasks' }))
    await waitFor(() => expect(screen.getByTestId('location-tasks')).toHaveTextContent('/tasks'))
  }, 10000)
})
