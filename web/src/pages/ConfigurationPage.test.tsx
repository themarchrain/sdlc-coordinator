import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useLocation, useNavigate } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { AdminApiError, adminApi } from '../api/client'
import type { ConfigurationCapabilities, ConfigurationValidationResult, ConfigurationView } from '../api/types'
import { ConfigurationBoundary } from '../app/ConfigurationBoundary'
import { WorkspaceSessionProvider } from '../app/workspaceSession'
import { APP_VERSION } from '../app/version'
import { setLocale } from '../i18n'
import { ConfigurationPage } from './ConfigurationPage'

afterEach(() => vi.restoreAllMocks())

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: unknown) => void
  const promise = new Promise<T>((resolvePromise, rejectPromise) => {
    resolve = resolvePromise
    reject = rejectPromise
  })
  return { promise, resolve, reject }
}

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

const capabilities: ConfigurationCapabilities = {
  supported_clis: ['codex-cli'],
  cli_reasons: {
    'claude-cli': '未配置 anthropic-messages 槽位',
    'pi-cli': '未配置任何完整的接入槽位',
  },
}

// 槽位化视图：connections 只含已配置槽位；secrets 按槽位分键。
const configuration: ConfigurationView = {
  revision: 2,
  config: {
    agent_runner: {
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

const completionsOnlyCapabilities: ConfigurationCapabilities = {
  supported_clis: ['pi-cli'],
  cli_reasons: {
    'codex-cli': '未配置 openai-responses 槽位',
    'claude-cli': '未配置 anthropic-messages 槽位',
  },
  pi_protocol: 'openai-completions',
  pi_model: 'm-completions',
}

const completionsOnlyView: ConfigurationView = {
  revision: 2,
  config: {
    agent_runner: {
      provider: 'pi-cli',
      connections: {
        'openai-completions': { base_url: 'https://completions.example', model: 'm-completions' },
      },
      effort: 'high',
      task_timeout: '30m',
    },
    scheduler: configuration.config.scheduler,
  },
  secrets: {
    connections: {
      'openai-completions': { api_key_configured: true, custom_headers_configured: false },
    },
  },
}

beforeEach(() => {
  vi.spyOn(adminApi, 'listPeople').mockResolvedValue({
    items: [],
    page: 1, page_size: 100, total: 0,
  })
  vi.spyOn(adminApi, 'configurationCapabilities').mockResolvedValue(capabilities)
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
    expect(screen.queryByLabelText('Runner 服务地址')).not.toBeInTheDocument()
    expect(document.body.textContent).not.toContain('默认 Runner 地址')
    expect(screen.getByText('Codex')).toBeInTheDocument()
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

  it('opens one protocol editor at a time and preserves edits when switching tabs', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue(configuration)

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)
    await screen.findByText('运行配置')
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))

    const anthropic = screen.getByRole('tab', { name: 'Anthropic Messages 未配置' })
    const completions = screen.getByRole('tab', { name: 'OpenAI Completions 未配置' })
    const responses = screen.getByRole('tab', { name: 'OpenAI Responses 已配置' })
    expect(screen.getAllByRole('tabpanel')).toHaveLength(1)
    expect(responses).toHaveAttribute('aria-selected', 'true')
    expect(screen.queryByDisplayValue('runner-api-key')).not.toBeInTheDocument()
    expect(screen.getByLabelText(/openai-responses 接入地址/)).toHaveValue('https://gateway.example')
    expect(screen.getByLabelText(/openai-responses 模型/)).toHaveValue('deepseek-v4-flash-0731')
    expect(screen.getByText('1 / 3 已配置')).toBeInTheDocument()

    fireEvent.click(completions)
    expect(responses).toHaveAttribute('aria-selected', 'false')
    const model = screen.getByLabelText(/openai-completions 模型/)
    fireEvent.change(model, { target: { value: 'edited-model' } })
    fireEvent.click(anthropic)
    expect(screen.getAllByRole('tabpanel')).toHaveLength(1)
    fireEvent.click(completions)
    expect(completions).toHaveAttribute('aria-selected', 'true')
    expect(screen.getByLabelText(/openai-completions 模型/)).toHaveValue('edited-model')
  })

  it('default cli options come from capabilities and pi derivation is read-only', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue(completionsOnlyView)
    vi.spyOn(adminApi, 'configurationCapabilities').mockResolvedValue(completionsOnlyCapabilities)

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)
    await screen.findByText('运行配置')
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))

    const providerSelect = screen.getByRole('combobox', { name: '默认执行 CLI' })
    fireEvent.mouseDown(providerSelect)
    // 下拉选项只含支持的 CLI；选中值与选项都可能出现 pi-cli 文本。
    expect((await screen.findAllByText('pi-cli')).length).toBeGreaterThan(0)
    expect(screen.queryByText('codex-cli')).not.toBeInTheDocument()
    expect(screen.queryByText('claude-cli')).not.toBeInTheDocument()
    // pi 派生值只读展示，不落库、不可编辑。
    // pi 派生协议/模型在只读提示内展示；同页槽位卡标题同名文本会重复出现，
    // 因此按提示容器整体断言。
    const piNote = screen.getByText(/Pi 生效协议/).closest('div')
    expect(piNote?.textContent).toContain('openai-completions')
    expect(piNote?.textContent).toContain('m-completions')
    expect(screen.queryByRole('combobox', { name: 'pi 协议' })).not.toBeInTheDocument()
  })

  it('409 conflict lists affected runs and keeps the form', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue(configuration)
    vi.spyOn(adminApi, 'validateConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    vi.spyOn(adminApi, 'updateConfiguration').mockRejectedValue(new AdminApiError(
      409, 'active_runs_conflict', '存在在途执行使用该接入槽位',
      { runs: [{ run_id: 'run-1', provider: 'pi-cli', api: 'openai-completions' }] },
    ))

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)
    await screen.findByText('运行配置')
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    const urlInput = screen.getByLabelText(/openai-responses 接入地址/)
    fireEvent.change(urlInput, { target: { value: 'https://changed.example' } })
    for (let index = 0; index < 2; index += 1) fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并启用/ }))

    expect(await screen.findByText('存在在途执行使用该接入槽位')).toBeInTheDocument()
    expect(screen.getByText('run-1')).toBeInTheDocument()
    expect(screen.getByText(/pi-cli \/ openai-completions/)).toBeInTheDocument()
    // 表单内容保留，不自动刷新或重试。
    expect(screen.getByLabelText(/openai-responses 接入地址/)).toHaveValue('https://changed.example')
  })

  it('saves the slot connections and editable provider in the payload', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue(configuration)
    vi.spyOn(adminApi, 'validateConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateConfiguration').mockResolvedValue({
      mode: 'restart_required', revision: 3, source: 'ui', configuration: { ...configuration, revision: 3 },
    })
    vi.spyOn(adminApi, 'restartConfiguration').mockResolvedValue({ status: 'shutdown_scheduled' })

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)
    await screen.findByText('运行配置')
    for (let index = 0; index < 3; index += 1) fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并启用/ }))

    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    const payload = update.mock.calls[0][0]
    expect(payload.config.agent_runner).toEqual(expect.objectContaining({
      provider: 'codex-cli',
      effort: 'high',
      task_timeout: '30m',
      connections: expect.objectContaining({
        'openai-responses': { base_url: 'https://gateway.example', model: 'deepseek-v4-flash-0731' },
      }),
    }))
    expect(payload.config.agent_runner).not.toHaveProperty('pi_api')
    expect(payload.config.agent_runner).not.toHaveProperty('provider_base_url')
    expect(payload.config.agent_runner).not.toHaveProperty('service_url')
    expect(payload.secrets).toEqual({})
  })

  it('omits untouched empty slot keys so fewer slots are expressible', async () => {
    // 表单提交删除后的完整候选状态——未配置/清空的槽位必须以“缺席”
    // 表达，否则后端按部分填写拒绝，系统永远无法以少于三个槽位保存。
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue(configuration)
    vi.spyOn(adminApi, 'validateConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateConfiguration').mockResolvedValue({
      mode: 'restart_required', revision: 3, source: 'ui', configuration: { ...configuration, revision: 3 },
    })
    vi.spyOn(adminApi, 'restartConfiguration').mockResolvedValue({ status: 'shutdown_scheduled' })

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)
    await screen.findByText('运行配置')
    for (let index = 0; index < 3; index += 1) fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并启用/ }))

    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    const connections = update.mock.calls[0][0].config.agent_runner.connections as Record<string, unknown>
    expect(Object.keys(connections).sort()).toEqual(['openai-responses'])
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
    expect(update).toHaveBeenCalledWith(expect.objectContaining({
      expected_revision: 0,
      config: expect.objectContaining({
        agent_runner: expect.objectContaining({
          provider: 'codex-cli',
          connections: expect.objectContaining({
            'openai-responses': { base_url: 'https://gateway.example', model: 'deepseek-v4-flash-0731' },
          }),
          effort: 'high',
          task_timeout: '30m',
        }),
        scheduler: expect.objectContaining({ callback_base_url: 'http://127.0.0.1:8080' }),
      }),
    }))
    const payload = update.mock.calls[0][0].config as unknown as Record<string, unknown>
    expect('codehost' in payload).toBe(false)
    expect('im' in payload).toBe(false)
    expect(update.mock.calls[0][0].config.agent_runner).not.toHaveProperty('service_url')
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
    expect(screen.getByText('不可恢复')).toBeInTheDocument()
    const reason = '历史快照 schema 过期，无法按当前结构解析'
    expect(screen.queryByText(reason)).not.toBeInTheDocument()
    const restoreButtons = screen.getAllByRole('button', { name: /^恢\s*复$/ })
    expect(restoreButtons).toHaveLength(2)
    for (const button of restoreButtons) expect(button).toBeDisabled()

    fireEvent.click(screen.getByRole('button', { name: '查看 rev 1 不可恢复原因' }))
    expect(await screen.findByRole('dialog', { name: 'rev 1 不可恢复原因' })).toHaveTextContent(reason)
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
          config: {
            ...configuration.config,
            agent_runner: {
              ...configuration.config.agent_runner,
              connections: {
                ...configuration.config.agent_runner.connections,
                'openai-responses': { ...configuration.config.agent_runner.connections['openai-responses'], model: 'claude-sonnet-4-5' },
              },
            },
          },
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

  it('changes locale without reseeding draft or reviving stale field errors', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue(configuration)
    const delayed = deferred<ConfigurationValidationResult>()
    const validate = vi.spyOn(adminApi, 'validateConfiguration').mockReturnValueOnce(delayed.promise)
    const update = vi.spyOn(adminApi, 'updateConfiguration')

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)
    await screen.findByText('运行配置')
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.change(screen.getByLabelText(/openai-responses 接入地址/), { target: { value: 'https://draft.example.test' } })
    for (let index = 0; index < 2; index += 1) fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并启用/ }))

    await act(async () => { await setLocale('en') })
    await act(async () => {
      delayed.resolve({ valid: false, field_errors: { agent_runner_effort: '仅支持 low、medium、high、xhigh 或 max' } })
    })

    expect(screen.getByDisplayValue('https://draft.example.test')).toBeInTheDocument()
    expect(validate).toHaveBeenCalledTimes(1)
    expect(update).not.toHaveBeenCalled()
    expect(screen.queryByText(/仅支持 low、medium、high、xhigh 或 max/)).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: /保存并启用|Save/ })).toBeInTheDocument()

    vi.mocked(adminApi.validateConfiguration).mockResolvedValueOnce({
      valid: false,
      field_errors: { agent_runner_effort: 'Use low, medium, high, xhigh, or max.' },
    })
    fireEvent.click(screen.getByRole('button', { name: /保存并启用|Save/ }))
    expect(await screen.findByText(/Use low, medium, high, xhigh, or max\./)).toBeInTheDocument()
  })

  it('keeps a late valid precheck on the original save path and writes once', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue(configuration)
    const delayed = deferred<ConfigurationValidationResult>()
    vi.spyOn(adminApi, 'validateConfiguration').mockReturnValueOnce(delayed.promise)
    const update = vi.spyOn(adminApi, 'updateConfiguration').mockResolvedValue({
      mode: 'restart_required', revision: 3, source: 'ui', configuration: { ...configuration, revision: 3 },
    })
    const restart = vi.spyOn(adminApi, 'restartConfiguration').mockResolvedValue({ status: 'shutdown_scheduled' })

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)
    await screen.findByText('运行配置')
    for (let index = 0; index < 3; index += 1) fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并启用/ }))

    await act(async () => { await setLocale('en') })
    await act(async () => { delayed.resolve({ valid: true, field_errors: {} }) })

    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    expect(restart).toHaveBeenCalledTimes(1)
  })

  it('keeps same-locale field errors after a language round trip', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue(configuration)
    vi.spyOn(adminApi, 'validateConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const delayed = deferred<never>()
    const update = vi.spyOn(adminApi, 'updateConfiguration').mockReturnValueOnce(delayed.promise)

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)
    await screen.findByText('运行配置')
    for (let index = 0; index < 3; index += 1) fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并启用/ }))
    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))

    await act(async () => { await setLocale('en') })
    await act(async () => { await setLocale('zh-CN') })
    await act(async () => {
      delayed.reject(new AdminApiError(422, 'validation_failed', '运行配置校验失败', { agent_runner_model: '不能为空' }))
    })

    expect(await screen.findByText(/不能为空/)).toBeInTheDocument()
    expect(update).toHaveBeenCalledTimes(1)
  })

  it('does not refill field errors from a response issued in another language', async () => {
    vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({ mode: 'ready', revision: 2, source: 'ui' })
    vi.spyOn(adminApi, 'configuration').mockResolvedValue(configuration)
    vi.spyOn(adminApi, 'validateConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const delayed = deferred<never>()
    const update = vi.spyOn(adminApi, 'updateConfiguration').mockReturnValueOnce(delayed.promise)

    render(<MemoryRouter initialEntries={['/settings']}><ConfigurationPage /></MemoryRouter>)
    await screen.findByText('运行配置')
    for (let index = 0; index < 3; index += 1) fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并启用/ }))
    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))

    await act(async () => { await setLocale('en') })
    await act(async () => {
      delayed.reject(new AdminApiError(422, 'validation_failed', '运行配置校验失败', { agent_runner_model: '不能为空' }))
    })

    expect(screen.queryByText(/不能为空/)).not.toBeInTheDocument()
    expect(update).toHaveBeenCalledTimes(1)
  })
})
