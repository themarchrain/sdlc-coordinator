import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { AdminApiError, adminApi } from '../api/client'
import type { TenantConfigurationUpdateRequest, TenantConfigurationView } from '../api/types'
import { OrgAgentSettingsPage } from './OrgAgentSettingsPage'

afterEach(() => {
  vi.restoreAllMocks()
  document.body.querySelectorAll('.ant-message-notice').forEach((node) => node.remove())
})

const baseView: TenantConfigurationView = {
  config: {
    codehost: { provider: 'github', base_url: 'https://github.com', rework_allowed_user_ids: ['42'] },
    im: { provider: '', telegram: {}, feishu: {}, reviewer_mentions: [] },
    runner: {
      provider: 'codex-cli',
      effort: 'high',
      role_providers: { developer: 'claude-cli', reviewer: '', tester: 'pi-cli' },
      role_efforts: { developer: '', reviewer: 'xhigh', tester: '' },
      task_timeout: '45m',
    },
  },
  secrets: { telegram_bot_token_configured: false, feishu_secret_configured: false },
  revision: 3,
  configured: true,
}

const richView: TenantConfigurationView = {
  ...baseView,
  config: {
    codehost: { provider: 'github', base_url: 'https://github.com', rework_allowed_user_ids: ['42'], auto_merge_enabled: true },
    im: {
      provider: 'telegram',
      telegram: { api_base: 'https://api.telegram.org', default_chat_id: '-100123', mention_map: { alice: '@alice' } },
      feishu: { webhook_url: 'https://open.feishu.cn/open-apis/bot/v2/hook/synthetic', mention_map: { bob: '@bob' } },
      reviewer_mentions: ['Alice'],
    },
    runner: {
      provider: 'codex-cli',
      effort: 'high',
      role_providers: { developer: 'claude-cli', reviewer: '', tester: 'pi-cli' },
      role_efforts: { developer: '', reviewer: 'xhigh', tester: '' },
      task_timeout: '45m',
    },
  },
  secrets: { telegram_bot_token_configured: true, feishu_secret_configured: false },
  revision: 3,
  configured: true,
}

function renderPage() {
  return render(<MemoryRouter initialEntries={['/org/settings/agents']}><OrgAgentSettingsPage /></MemoryRouter>)
}

function trigger(name: string) {
  return screen.getByRole('button', { name })
}

function roleRow(role: 'developer' | 'reviewer' | 'tester') {
  return document.querySelector(`[data-role="${role}"]`) as HTMLElement
}

function effective(role: 'developer' | 'reviewer' | 'tester') {
  return roleRow(role).querySelector('.agent-role-effective') as HTMLElement
}

async function choose(triggerName: string, optionLabel: string) {
  fireEvent.click(trigger(triggerName))
  const listbox = await screen.findByRole('listbox')
  const option = within(listbox).getByRole('option', { name: optionLabel })
  fireEvent.click(option)
}

beforeEach(() => {
  vi.spyOn(adminApi, 'configurationCapabilities').mockResolvedValue({
    supported_clis: ['codex-cli', 'claude-cli', 'pi-cli'],
    cli_reasons: {},
  })
})

describe('OrgAgentSettingsPage', () => {
  it('renders organization defaults and per-role overrides without extra explanatory copy', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(baseView)

    const { container } = renderPage()
    expect(await screen.findByText('组织默认配置')).toBeInTheDocument()
    expect(container.querySelector('.page-heading__eyebrow')).toHaveTextContent('智能体设置')
    expect(screen.queryByRole('heading', { name: '智能体设置' })).not.toBeInTheDocument()
    expect(screen.queryByText('组织管理 / 组织配置')).not.toBeInTheDocument()
    expect(screen.getByText('默认 Agent')).toBeInTheDocument()
    expect(screen.getByText('默认思考强度')).toBeInTheDocument()
    expect(screen.getByLabelText('单任务超时（分钟）')).toBeInTheDocument()

    expect(trigger('默认 Agent')).toHaveTextContent('Codex')
    const effortTrigger = trigger('默认思考强度')
    expect(effortTrigger).toHaveTextContent('高')
    const brain = effortTrigger.querySelector('svg[aria-hidden="true"]')
    expect(brain).toBeTruthy()
    expect(brain).toHaveAttribute('stroke', 'currentColor')

    expect(screen.getByText('按角色独立覆盖')).toBeInTheDocument()
    const rolesCard = screen.getByText('按角色独立覆盖').closest('section') as HTMLElement
    expect(rolesCard.querySelector('p')).toBeNull()
    for (const roleName of ['DeveloperWorker（开发）', 'ReviewerWorker（审查）', 'TesterWorker（测试）']) {
      expect(screen.getByText(roleName)).toBeInTheDocument()
    }
    expect(screen.getByRole('button', { name: '开发 Agent' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '审查 Agent' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '测试 Agent' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '开发思考强度' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '审查思考强度' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '测试思考强度' })).toBeInTheDocument()

    expect(screen.queryByText(/模型/)).not.toBeInTheDocument()
    expect(container.querySelector('select')).toBeNull()
  })

  it('resolves effective provider and effort independently and updates previews immediately', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(baseView)

    renderPage()
    await screen.findByText('组织默认配置')

    expect(within(effective('developer')).getByText('Claude Code')).toBeInTheDocument()
    expect(within(effective('developer')).getByText('角色覆盖')).toBeInTheDocument()
    expect(within(effective('developer')).getByText('高')).toBeInTheDocument()
    expect(within(effective('developer')).getByText('组织默认')).toBeInTheDocument()
    expect(within(effective('reviewer')).getByText('Codex')).toBeInTheDocument()
    expect(within(effective('reviewer')).getByText('组织默认')).toBeInTheDocument()
    expect(within(effective('reviewer')).getByText('超高')).toBeInTheDocument()
    expect(within(effective('reviewer')).getByText('角色覆盖')).toBeInTheDocument()
    expect(within(effective('tester')).getByText('Pi')).toBeInTheDocument()
    expect(within(effective('tester')).getByText('高')).toBeInTheDocument()

    await choose('默认 Agent', 'Pi')
    expect(within(effective('reviewer')).getByText('Pi')).toBeInTheDocument()

    await choose('开发 Agent', '跟随系统默认')
    expect(within(effective('developer')).getByText('Pi')).toBeInTheDocument()
    expect(within(effective('developer')).getAllByText('组织默认')).toHaveLength(2)

    await choose('默认 Agent', '跟随系统默认')
    await choose('默认思考强度', '跟随系统默认')
    expect(within(effective('reviewer')).getByText('跟随系统默认')).toBeInTheDocument()
    expect(within(effective('reviewer')).getByText('系统默认')).toBeInTheDocument()
    expect(within(effective('reviewer')).getByText('超高')).toBeInTheDocument()
  })

  it('toggles agent and effort capsules independently and closes with Escape', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(baseView)

    renderPage()
    await screen.findByText('组织默认配置')

    const agentTrigger = trigger('开发 Agent')
    const effortTrigger = trigger('开发思考强度')
    fireEvent.click(agentTrigger)
    expect(await screen.findByRole('listbox')).toBeInTheDocument()
    expect(agentTrigger).toHaveAttribute('aria-expanded', 'true')
    fireEvent.keyDown(agentTrigger, { key: 'Escape' })
    expect(screen.queryByRole('listbox')).not.toBeInTheDocument()
    expect(agentTrigger).toHaveAttribute('aria-expanded', 'false')

    await choose('开发 Agent', 'Codex')
    expect(agentTrigger).toHaveTextContent('Codex')
    expect(effortTrigger).toHaveTextContent('跟随系统默认')

    fireEvent.keyDown(effortTrigger, { key: 'ArrowDown' })
    expect(screen.getByRole('listbox')).toBeInTheDocument()
    fireEvent.keyDown(effortTrigger, { key: 'ArrowDown' })
    fireEvent.keyDown(effortTrigger, { key: 'Enter' })
    expect(effortTrigger).toHaveTextContent('低')
    expect(agentTrigger).toHaveTextContent('Codex')
  })

  it('fails closed for agent controls when capabilities cannot load while effort and timeout stay editable', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(baseView)
    vi.spyOn(adminApi, 'configurationCapabilities').mockRejectedValue(new Error('capabilities down'))

    renderPage()
    expect(await screen.findByText('系统能力加载失败')).toBeInTheDocument()
    for (const name of ['默认 Agent', '开发 Agent', '审查 Agent', '测试 Agent']) {
      expect(trigger(name)).toBeDisabled()
    }
    for (const name of ['默认思考强度', '开发思考强度', '审查思考强度', '测试思考强度']) {
      expect(trigger(name)).toBeEnabled()
    }
    const timeout = screen.getByLabelText('单任务超时（分钟）')
    expect(timeout).toBeEnabled()

    await choose('默认思考强度', '低')
    expect(trigger('默认思考强度')).toHaveTextContent('低')
    fireEvent.change(timeout, { target: { value: '30' } })
    expect(trigger('默认 Agent')).toBeDisabled()
    expect(screen.getByRole('button', { name: '保存设置' })).toBeEnabled()
  })

  it('disables unsupported agent options with reasons and warns when the effective tool is unavailable', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue({
      ...baseView,
      config: {
        ...baseView.config,
        runner: {
          ...baseView.config.runner,
          provider: '',
          role_providers: { developer: 'claude-cli', reviewer: '', tester: '' },
        },
      },
    })
    vi.spyOn(adminApi, 'configurationCapabilities').mockResolvedValue({
      supported_clis: ['pi-cli'],
      cli_reasons: { 'codex-cli': '未配置 openai-responses 槽位', 'claude-cli': '未配置 anthropic-messages 槽位' },
    })

    const { container } = renderPage()
    await screen.findByText('组织默认配置')

    fireEvent.click(trigger('默认 Agent'))
    const listbox = await screen.findByRole('listbox')
    const codex = within(listbox).getByRole('option', { name: /Codex/ })
    expect(codex).toHaveAttribute('aria-disabled', 'true')
    expect(within(codex).getByText(/未配置 openai-responses 槽位/)).toBeInTheDocument()
    const claude = within(listbox).getByRole('option', { name: /Claude Code/ })
    expect(claude).toHaveAttribute('aria-disabled', 'true')
    expect(within(listbox).getByRole('option', { name: 'Pi' })).not.toHaveAttribute('aria-disabled', 'true')
    fireEvent.click(codex)
    expect(trigger('默认 Agent')).toHaveTextContent('跟随系统默认')
    fireEvent.keyDown(trigger('默认 Agent'), { key: 'Escape' })

    const warning = within(effective('developer')).getByText('Claude Code 当前未接入系统')
    expect(warning).toHaveClass('agent-role-effective__warning')
    expect(container.querySelector('.agent-role-effective__warning')).toBeTruthy()
  })

  it('saves runner settings with loaded codehost, im mention maps, empty secrets and expected revision', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(richView)
    const validate = vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockImplementation(async (request: TenantConfigurationUpdateRequest) => ({
      ...richView,
      revision: 4,
      config: request.config,
    }))

    renderPage()
    await screen.findByText('组织默认配置')
    const discard = screen.getByRole('button', { name: '撤销修改' })
    const save = screen.getByRole('button', { name: '保存设置' })
    expect(discard).toBeDisabled()
    expect(save).toBeDisabled()
    expect(validate).not.toHaveBeenCalled()
    expect(update).not.toHaveBeenCalled()

    await choose('默认 Agent', 'Pi')
    expect(save).toBeEnabled()
    expect(discard).toBeEnabled()
    fireEvent.click(save)

    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    const expectedRunner = { ...richView.config.runner, provider: 'pi-cli' }
    const expectedRequest = {
      config: {
        codehost: richView.config.codehost,
        im: richView.config.im,
        runner: expectedRunner,
      },
      secrets: {},
      expected_revision: 3,
    }
    expect(validate).toHaveBeenCalledWith(expectedRequest)
    expect(update).toHaveBeenCalledWith(expectedRequest)
    expect(expectedRequest.config.im.telegram.mention_map).toEqual({ alice: '@alice' })
    expect(expectedRequest.config.im.feishu.mention_map).toEqual({ bob: '@bob' })
    expect(await screen.findByText('智能体设置已保存并生效')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '保存设置' })).toBeDisabled()
  })

  it('keeps save and discard disabled until a change exists and restores loaded values on discard', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(baseView)
    const validate = vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockResolvedValue(baseView)

    renderPage()
    await screen.findByText('组织默认配置')
    const discard = screen.getByRole('button', { name: '撤销修改' })
    const save = screen.getByRole('button', { name: '保存设置' })
    expect(discard).toBeDisabled()
    expect(save).toBeDisabled()
    fireEvent.click(save)
    expect(validate).not.toHaveBeenCalled()
    expect(update).not.toHaveBeenCalled()

    await choose('默认 Agent', 'Pi')
    expect(save).toBeEnabled()
    await choose('默认 Agent', 'Codex')
    expect(save).toBeDisabled()

    await choose('默认 Agent', 'Pi')
    expect(discard).toBeEnabled()
    fireEvent.click(discard)
    expect(trigger('默认 Agent')).toHaveTextContent('Codex')
    expect(discard).toBeDisabled()
    expect(save).toBeDisabled()
    expect(validate).not.toHaveBeenCalled()
    expect(update).not.toHaveBeenCalled()
  })

  it('shows the refresh-and-retry message on a 409 conflict', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(baseView)
    vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockRejectedValue(new AdminApiError(409, 'revision_conflict', 'conflict'))

    renderPage()
    await screen.findByText('组织默认配置')
    await choose('默认 Agent', 'Pi')
    fireEvent.click(screen.getByRole('button', { name: '保存设置' }))

    expect(await screen.findByText('组织配置已被其他管理员更新，请刷新页面后重试')).toBeInTheDocument()
    expect(update).toHaveBeenCalledTimes(1)
    expect(screen.getByRole('button', { name: '保存设置' })).toBeEnabled()
  })

  it('shows field errors returned by a 400 validation failure', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(baseView)
    vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockRejectedValue(new AdminApiError(
      400,
      'validation_failed',
      '组织配置校验失败',
      { 'runner.role_providers.reviewer': '执行 CLI 仅支持 codex-cli、claude-cli 或 pi-cli' },
    ))

    renderPage()
    await screen.findByText('组织默认配置')
    await choose('默认 Agent', 'Pi')
    fireEvent.click(screen.getByRole('button', { name: '保存设置' }))

    expect(await screen.findByText('以下字段未通过校验')).toBeInTheDocument()
    expect(screen.getByText('runner.role_providers.reviewer')).toBeInTheDocument()
    expect(screen.getByText(/执行 CLI 仅支持 codex-cli、claude-cli 或 pi-cli/)).toBeInTheDocument()
    expect(update).toHaveBeenCalledTimes(1)
  })

  it('renders an error state when the initial load fails', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockRejectedValue(new Error('读取组织配置失败'))

    renderPage()
    expect(await screen.findByText('请求失败')).toBeInTheDocument()
  })

  it.each(['1h30m', '90s'])('preserves raw task_timeout %s when only the reviewer agent changes', async (rawTimeout) => {
    const view: TenantConfigurationView = {
      ...richView,
      config: {
        ...richView.config,
        runner: { ...richView.config.runner, task_timeout: rawTimeout },
      },
    }
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)
    vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockImplementation(async (request: TenantConfigurationUpdateRequest) => ({
      ...view,
      revision: 4,
      config: request.config,
    }))

    renderPage()
    await screen.findByText('组织默认配置')
    await choose('审查 Agent', 'Pi')
    fireEvent.click(screen.getByRole('button', { name: '保存设置' }))

    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    const request = update.mock.calls[0][0]
    expect(request.config.runner.task_timeout).toBe(rawTimeout)
    expect(request.config.runner.role_providers?.reviewer).toBe('pi-cli')
  })

  it('submits edited timeout minutes after the timeout input is changed', async () => {
    const view: TenantConfigurationView = {
      ...richView,
      config: {
        ...richView.config,
        runner: { ...richView.config.runner, task_timeout: '1h30m' },
      },
    }
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)
    vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockImplementation(async (request: TenantConfigurationUpdateRequest) => ({
      ...view,
      revision: 4,
      config: request.config,
    }))

    renderPage()
    await screen.findByText('组织默认配置')
    fireEvent.change(screen.getByLabelText('单任务超时（分钟）'), { target: { value: '30' } })
    fireEvent.click(screen.getByRole('button', { name: '保存设置' }))

    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    expect(update.mock.calls[0][0].config.runner.task_timeout).toBe('30m')
  })

  it('restores raw task_timeout and clears the edited marker on discard', async () => {
    const view: TenantConfigurationView = {
      ...richView,
      config: {
        ...richView.config,
        runner: { ...richView.config.runner, task_timeout: '90s' },
      },
    }
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)
    vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockImplementation(async (request: TenantConfigurationUpdateRequest) => ({
      ...view,
      revision: 4,
      config: request.config,
    }))

    renderPage()
    await screen.findByText('组织默认配置')
    const timeout = screen.getByLabelText('单任务超时（分钟）')
    expect(timeout).toHaveValue('2')
    fireEvent.change(timeout, { target: { value: '5' } })
    fireEvent.click(screen.getByRole('button', { name: '撤销修改' }))
    expect(timeout).toHaveValue('2')
    expect(screen.getByRole('button', { name: '保存设置' })).toBeDisabled()

    await choose('审查 Agent', 'Pi')
    fireEvent.click(screen.getByRole('button', { name: '保存设置' }))
    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    expect(update.mock.calls[0][0].config.runner.task_timeout).toBe('90s')
  })
})
