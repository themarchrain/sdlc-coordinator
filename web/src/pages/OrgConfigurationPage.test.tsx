import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { AdminApiError, adminApi } from '../api/client'
import type { TenantConfigurationView } from '../api/types'
import { setLocale } from '../i18n'
import { OrgConfigurationPage } from './OrgConfigurationPage'

afterEach(() => {
  vi.restoreAllMocks()
  // antd message 渲染在 React 树外的 body 门户，不随组件卸载清理：残留的
  // 提示会让后续用例的按文本查询命中多个元素。
  document.body.querySelectorAll('.ant-message-notice').forEach(node => node.remove())
})

const view: TenantConfigurationView = {
  config: {
    codehost: { provider: 'github', base_url: 'https://github.com', rework_allowed_user_ids: ['42'] },
    im: { provider: '', telegram: {}, feishu: {}, reviewer_mentions: [] },
    runner: { provider: '', effort: '', task_timeout: '' },
  },
  secrets: { telegram_bot_token_configured: false, feishu_secret_configured: false },
  revision: 3,
  configured: true,
}

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: unknown) => void
  const promise = new Promise<T>((resolvePromise, rejectPromise) => {
    resolve = resolvePromise
    reject = rejectPromise
  })
  return { promise, resolve, reject }
}

async function selectOption(comboboxName: string, optionLabel: string) {
  fireEvent.mouseDown(screen.getByRole('combobox', { name: comboboxName }))
  await waitFor(() => {
    const option = Array.from(document.querySelectorAll('.ant-select-item-option')).find((element) =>
      element.textContent?.trim() === optionLabel
      && !element.closest('.ant-select-dropdown')?.classList.contains('ant-select-dropdown-hidden'))
    expect(option).toBeTruthy()
    fireEvent.click(option as HTMLElement)
  })
}

function clearSelect(comboboxName: string) {
  const select = screen.getByRole('combobox', { name: comboboxName }).closest('.ant-select') as HTMLElement
  const clear = select.querySelector('.ant-select-clear') as HTMLElement
  expect(clear).toBeTruthy()
  fireEvent.mouseDown(clear)
}

beforeEach(() => {
  vi.spyOn(adminApi, 'listPeople').mockResolvedValue({
    items: [
      { person_id: 'person-owner', display_name: '负责人', email: 'owner@example.com', enabled: true, identities: [{ identity_id: 'identity-owner', provider: 'github', base_url: 'https://github.com', external_user_id: '42', username: 'owner' }], created_at: '', updated_at: '' },
      { person_id: 'person-reviewer', display_name: '审查人', email: 'reviewer@example.com', enabled: true, identities: [], created_at: '', updated_at: '' },
    ],
    page: 1, page_size: 100, total: 2,
  })
  // 默认系统能力：三个 CLI 全部可用（具体置灰行为在专门用例覆盖）。
  vi.spyOn(adminApi, 'configurationCapabilities').mockResolvedValue({
    supported_clis: ['codex-cli', 'claude-cli', 'pi-cli'],
    cli_reasons: {},
  })
})

describe('OrgConfigurationPage', () => {
  it('disables unsupported cli options with reasons', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)
    vi.spyOn(adminApi, 'configurationCapabilities').mockResolvedValue({
      supported_clis: ['pi-cli'],
      cli_reasons: { 'codex-cli': '未配置 openai-responses 槽位', 'claude-cli': '未配置 anthropic-messages 槽位' },
    })
    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')

    fireEvent.mouseDown(screen.getByRole('combobox', { name: '执行 CLI' }))
    const codexOption = (await screen.findAllByText('Codex')).find((element) => element.closest('.ant-select-item-option'))!.closest('.ant-select-item-option') as HTMLElement
    expect(codexOption).toHaveClass('ant-select-item-option-disabled')
    expect(within(codexOption).getByText(/未配置 openai-responses 槽位/)).toBeInTheDocument()
    const claudeOption = (await screen.findAllByText('Claude Code')).find((element) => element.closest('.ant-select-item-option'))!.closest('.ant-select-item-option') as HTMLElement
    expect(claudeOption).toHaveClass('ant-select-item-option-disabled')
    expect(within(claudeOption).getByText(/未配置 anthropic-messages 槽位/)).toBeInTheDocument()
    const piOption = (await screen.findAllByText('Pi')).find((element) => element.closest('.ant-select-item-option'))!.closest('.ant-select-item-option') as HTMLElement
    expect(piOption).not.toHaveClass('ant-select-item-option-disabled')
  })

  it('fails closed when capabilities cannot load', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)
    vi.spyOn(adminApi, 'configurationCapabilities').mockRejectedValue(new Error('capabilities down'))
    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)

    expect(await screen.findByText('系统能力加载失败')).toBeInTheDocument()
    const cliSelect = screen.getByRole('combobox', { name: '执行 CLI' }).closest('.ant-select') as HTMLElement
    // fail closed：下拉整体禁用，不展示可选状态。
    expect(cliSelect).toHaveClass('ant-select-disabled')
  })

  it('renders the three org-scoped wizard steps', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)

    expect(await screen.findByText('保存启用')).toBeInTheDocument()
    expect(screen.getAllByText('代码仓库').length).toBeGreaterThan(0)
    expect(screen.getAllByText('通知').length).toBeGreaterThan(0)
    expect(screen.getByText('保存启用')).toBeInTheDocument()
    expect(screen.queryByText('Agent Runner')).not.toBeInTheDocument()
    expect(screen.queryByText('调度')).not.toBeInTheDocument()
  })

  it('resolves the stored allowlist into a person selection', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')

    expect(await screen.findByText('负责人 / owner / owner@example.com')).toBeInTheDocument()
    expect(adminApi.listPeople).toHaveBeenCalledWith({ page: 1, page_size: 100 })
  })

  it('shows telegram settings after selecting the telegram provider', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))

    expect(screen.getByText('IM 通知渠道')).toBeInTheDocument()
    fireEvent.mouseDown(screen.getByRole('combobox', { name: 'IM 通知渠道' }))
    fireEvent.click(await screen.findByText('Telegram'))

    expect(await screen.findByText('Telegram Bot Token')).toBeInTheDocument()
    expect(screen.getByText('默认 Chat ID')).toBeInTheDocument()
  })

  it('moves the organization setting help into field hints', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)
    const { container } = render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')

    expect(screen.queryByText(/开启后，审查与验证证据全绿的 MR/)).not.toBeInTheDocument()
    expect(screen.queryByText(/CLI 的思考深度档位/)).not.toBeInTheDocument()
    expect(screen.queryByText(/此处的平台与地址作为新增仓库表单的默认值/)).not.toBeInTheDocument()
    expect(screen.queryByText(/额外允许人员按平台身份解析/)).not.toBeInTheDocument()
    expect(screen.queryByText(/组织任务用哪个命令行 Agent 执行/)).not.toBeInTheDocument()
    expect(screen.queryByText(/从人员资产选择；MR 作者、负责人和 Reviewer/)).not.toBeInTheDocument()

    fireEvent.mouseEnter(screen.getByRole('button', { name: '关于 自动合并' }))
    expect(await screen.findByText(/缺一环即回落人工/)).toBeInTheDocument()

    fireEvent.mouseEnter(screen.getByRole('button', { name: '关于 推理强度' }))
    expect(await screen.findByText(/CLI 的思考深度档位/)).toBeInTheDocument()

    fireEvent.mouseEnter(screen.getByRole('button', { name: '关于 平台地址' }))
    expect(await screen.findByText(/此处的平台与地址作为新增仓库表单的默认值/)).toBeInTheDocument()

    fireEvent.mouseEnter(screen.getByRole('button', { name: '关于 额外允许接续开发的人员' }))
    expect(await screen.findByText(/接续开发授权退化为作者/)).toBeInTheDocument()

    // 管理入口单独成行并靠右。
    expect(screen.getByRole('button', { name: /管理人员资产/ })).toBeInTheDocument()
    expect(container.querySelector('.configuration-inline-title--end')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    expect(screen.queryByText(/不配置则跳过所有 IM 通知/)).not.toBeInTheDocument()
  })

  it('validates, saves, and hot-applies the org configuration', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)
    vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockResolvedValue({ ...view, revision: 4 })

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')
    // 新行为：未改动不保存。先制造一次有效改动，再验证原有保存路径。
    fireEvent.click(screen.getByRole('switch', { name: '自动合并' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并生效/ }))

    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    expect(adminApi.validateTenantConfiguration).toHaveBeenCalledTimes(1)
    expect(update).toHaveBeenCalledWith(expect.objectContaining({
      expected_revision: 3,
      config: expect.objectContaining({
        codehost: expect.objectContaining({ provider: 'github', base_url: 'https://github.com', rework_allowed_user_ids: ['42'] }),
        im: expect.objectContaining({ provider: '' }),
      }),
    }))
    expect(await screen.findByText('组织配置已保存并生效')).toBeInTheDocument()
  })

  it('carries the auto merge switch in the saved payload', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)
    vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockResolvedValue({ ...view, revision: 5 })

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')
    fireEvent.click(screen.getByRole('switch', { name: '自动合并' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并生效/ }))

    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    expect(update).toHaveBeenCalledWith(expect.objectContaining({
      config: expect.objectContaining({
        codehost: expect.objectContaining({ auto_merge_enabled: true }),
      }),
    }))
  })

  it('preserves api-managed im mention maps when saving', async () => {
    const withMentions = {
      ...view,
      config: {
        ...view.config,
        im: {
          ...view.config.im,
          telegram: { ...view.config.im.telegram, mention_map: { alice: '@alice' } },
          feishu: { ...view.config.im.feishu, mention_map: { bob: '@bob' } },
        },
      },
    }
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(withMentions)
    vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockResolvedValue(withMentions)

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')
    fireEvent.click(screen.getByRole('switch', { name: '自动合并' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并生效/ }))

    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    expect(update).toHaveBeenCalledWith(expect.objectContaining({
      config: expect.objectContaining({
        im: expect.objectContaining({
          telegram: expect.objectContaining({ mention_map: { alice: '@alice' } }),
          feishu: expect.objectContaining({ mention_map: { bob: '@bob' } }),
        }),
      }),
    }))
  })

  it('surfaces the conflict message when a concurrent save wins', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)
    vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockRejectedValue(new Error('配置已被他人更新，请刷新后重试'))

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')
    fireEvent.click(screen.getByRole('switch', { name: '自动合并' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并生效/ }))

    expect(await screen.findByText('保存组织配置失败')).toBeInTheDocument()
    expect(update).toHaveBeenCalledWith(expect.objectContaining({ expected_revision: 3 }))
  })

  it('renders an error state when the initial load fails', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockRejectedValue(new Error('读取组织配置失败'))

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)

    expect(await screen.findByText('请求失败')).toBeInTheDocument()
  })

  it('rejects a save that sets both a clear flag and a replacement token', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue({ ...view, secrets: { telegram_bot_token_configured: true, feishu_secret_configured: false } })
    vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockResolvedValue(view)

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.mouseDown(screen.getByRole('combobox', { name: 'IM 通知渠道' }))
    fireEvent.click(await screen.findByText('Telegram'))
    fireEvent.change(screen.getByPlaceholderText('留空保留当前值；输入新值进行替换'), { target: { value: 'new-token' } })
    fireEvent.click(screen.getByRole('checkbox'))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并生效/ }))

    expect(await screen.findByText('「明确清除」与新值不能同时提交：请取消勾选或清空新值')).toBeInTheDocument()
    expect(update).not.toHaveBeenCalled()
  })

  it('clears the secret subform after a successful save', async () => {
    const configured: TenantConfigurationView = {
      ...view,
      config: { ...view.config, im: { ...view.config.im, provider: 'telegram', telegram: {} } },
      secrets: { telegram_bot_token_configured: true, feishu_secret_configured: false },
    }
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(configured)
    vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    vi.spyOn(adminApi, 'updateTenantConfiguration').mockResolvedValue(configured)

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(await screen.findByRole('checkbox'))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并生效/ }))

    expect(await screen.findByText('组织配置已保存并生效')).toBeInTheDocument()
    await waitFor(() => expect(screen.getByRole('checkbox', { hidden: true })).not.toBeChecked())
  })

  it('surfaces field errors when validation rejects the payload', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)
    vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: false, field_errors: { 'codehost.base_url': '必须是完整的 http 或 https 地址' } })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockResolvedValue(view)

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')
    fireEvent.click(screen.getByRole('switch', { name: '自动合并' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并生效/ }))

    expect(await screen.findByText('以下字段未通过校验')).toBeInTheDocument()
    expect(screen.getByText(/必须是完整的 http 或 https 地址/)).toBeInTheDocument()
    expect(update).not.toHaveBeenCalled()
  })

  it('selects the runner CLI on the first step and saves it', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)
    vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockResolvedValue({ ...view, revision: 4 })

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')

    expect(screen.getAllByText('执行 CLI').length).toBeGreaterThan(0)
    fireEvent.mouseDown(screen.getByRole('combobox', { name: '执行 CLI' }))
    fireEvent.click(await screen.findByText('Codex'))

    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并生效/ }))

    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    expect(update).toHaveBeenCalledWith(expect.objectContaining({
      expected_revision: 3,
      config: expect.objectContaining({
        // effort/超时无表单改动时空值原样往返（跟随系统默认）。
        runner: { provider: 'codex-cli', effort: '', role_efforts: { developer: '', reviewer: '', tester: '' }, task_timeout: '' },
      }),
    }))
    // antd message 门户跨测试残留,用 All 变体容忍先前用例的未过期提示。
    expect((await screen.findAllByText('组织配置已保存并生效')).length).toBeGreaterThan(0)
  })

  it('sets the task timeout on the first step and saves it', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)
    vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockResolvedValue({ ...view, revision: 4 })

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')

    fireEvent.change(screen.getByLabelText('单任务超时（分钟）'), { target: { value: '45' } })

    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并生效/ }))

    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    expect(update).toHaveBeenCalledWith(expect.objectContaining({
      config: expect.objectContaining({
        runner: { provider: '', effort: '', role_efforts: { developer: '', reviewer: '', tester: '' }, task_timeout: '45m' },
      }),
    }))
  })

  it('selects the effort level on the first step and saves it', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)
    vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockResolvedValue({ ...view, revision: 4 })

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')

    expect(screen.getAllByText('推理强度').length).toBeGreaterThan(0)
    fireEvent.mouseDown(screen.getByRole('combobox', { name: '推理强度' }))
    fireEvent.click(await screen.findByText('xhigh'))

    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并生效/ }))

    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    expect(update).toHaveBeenCalledWith(expect.objectContaining({
      config: expect.objectContaining({
        runner: { provider: '', effort: 'xhigh', role_efforts: { developer: '', reviewer: '', tester: '' }, task_timeout: '' },
      }),
    }))
  })

  describe.each([
    { label: 'Codex', provider: 'codex-cli', icon: '.agent-icon--codex' },
    { label: 'Claude Code', provider: 'claude-cli', icon: '.agent-icon--claude' },
    { label: 'Pi', provider: 'pi-cli', icon: '.agent-icon--pi' },
  ])('runner CLI $label', ({ label, provider, icon }) => {
    it('shows the CLI brand icon in options, selection and summary', async () => {
      vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)
      render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
      await screen.findByText('保存启用')

      fireEvent.mouseDown(screen.getByRole('combobox', { name: '执行 CLI' }))
      const chosen = (await screen.findAllByText(label)).find((element) => element.closest('.ant-select-item-option'))!.closest('.ant-select-item-option') as HTMLElement
      expect(chosen.querySelector(icon)).toBeInTheDocument()
      expect(within(chosen).getByText(label)).toBeInTheDocument()

      fireEvent.click(within(chosen).getByText(label))
      const cliSelect = screen.getByRole('combobox', { name: '执行 CLI' }).closest('.ant-select') as HTMLElement
      const selection = cliSelect.querySelector('.ant-select-selection-item')!
      expect(selection.querySelector(icon)).toBeInTheDocument()
      expect(selection).toHaveTextContent(label)

      fireEvent.click(screen.getByRole('button', { name: '下一步' }))
      fireEvent.click(screen.getByRole('button', { name: '下一步' }))
      const summaryRow = within(document.querySelector('.configuration-summary-grid') as HTMLElement).getByText('执行 CLI').closest('div')!
      expect(summaryRow.querySelector(icon)).toBeInTheDocument()
      expect(summaryRow.querySelector('strong')).toHaveTextContent(label)
      expect(summaryRow.querySelector('strong')).not.toHaveTextContent(provider)
    })

    it('saves the raw CLI value without changing other runner fields', async () => {
      vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)
      vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
      const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockResolvedValue({ ...view, revision: 4 })

      render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
      await screen.findByText('保存启用')

      fireEvent.mouseDown(screen.getByRole('combobox', { name: '执行 CLI' }))
      fireEvent.click(await screen.findByText(label))
      fireEvent.click(screen.getByRole('button', { name: '下一步' }))
      fireEvent.click(screen.getByRole('button', { name: '下一步' }))
      fireEvent.click(screen.getByRole('button', { name: /保存并生效/ }))

      await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
      expect(update).toHaveBeenCalledWith(expect.objectContaining({
        config: expect.objectContaining({
          runner: { provider, effort: '', role_efforts: { developer: '', reviewer: '', tester: '' }, task_timeout: '' },
        }),
      }))
    })
  })

  it('renders the product name for a stored provider code', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue({
      ...view,
      config: { ...view.config, runner: { ...view.config.runner, provider: 'claude-cli' } },
    })
    vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockResolvedValue({ ...view, revision: 4 })

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')

    const cliSelect = screen.getByRole('combobox', { name: '执行 CLI' }).closest('.ant-select') as HTMLElement
    const selection = cliSelect.querySelector('.ant-select-selection-item')!
    expect(selection).toHaveTextContent('Claude Code')
    expect(selection.querySelector('.agent-icon--claude')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('switch', { name: '自动合并' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并生效/ }))

    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    expect(update).toHaveBeenCalledWith(expect.objectContaining({
      config: expect.objectContaining({ runner: { provider: 'claude-cli', effort: '', role_efforts: { developer: '', reviewer: '', tester: '' }, task_timeout: '' } }),
    }))
  })

  it('preserves inherit-default presentation and empty provider on save', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)
    vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockResolvedValue({ ...view, revision: 4 })

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')

    // 仅改回原值不算变更，这里额外切换自动合并，确保按钮走真实保存路径。
    fireEvent.click(screen.getByRole('switch', { name: '自动合并' }))

    const cliSelect = screen.getByRole('combobox', { name: '执行 CLI' }).closest('.ant-select') as HTMLElement
    expect(within(cliSelect).getByText('跟随系统默认')).toBeInTheDocument()
    expect(cliSelect.querySelector('.agent-icon')).toBeNull()

    fireEvent.mouseDown(screen.getByRole('combobox', { name: '执行 CLI' }))
    fireEvent.click(await screen.findByText('Claude Code'))
    expect(cliSelect.querySelector('.agent-icon--claude')).toBeInTheDocument()

    fireEvent.mouseDown(screen.getByRole('combobox', { name: '执行 CLI' }))
    fireEvent.click(screen.getAllByText('跟随系统默认').find((element) => element.closest('.ant-select-item-option'))!)
    expect(cliSelect.querySelector('.agent-icon')).toBeNull()

    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    const summaryRow = within(document.querySelector('.configuration-summary-grid') as HTMLElement).getByText('执行 CLI').closest('div')!
    expect(summaryRow.querySelector('strong')).toHaveTextContent('跟随系统默认')
    expect(summaryRow.querySelector('.agent-icon')).toBeNull()

    fireEvent.click(screen.getByRole('button', { name: /保存并生效/ }))
    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    expect(update).toHaveBeenCalledWith(expect.objectContaining({
      config: expect.objectContaining({ runner: { provider: '', effort: '', role_efforts: { developer: '', reviewer: '', tester: '' }, task_timeout: '' } }),
    }))
  })

  it('skips validation and save when the form matches the loaded configuration', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)
    const validate = vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockResolvedValue({ ...view, revision: 4 })

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    const saveButton = screen.getByRole('button', { name: /保存并生效/ })
    fireEvent.click(saveButton)

    expect(await screen.findByText('没有需要保存的改动')).toBeInTheDocument()
    expect(validate).not.toHaveBeenCalled()
    expect(update).not.toHaveBeenCalled()
    expect(screen.queryByText('组织配置已保存并生效')).not.toBeInTheDocument()
    expect(saveButton).toBeEnabled()
  })

  it('treats an edit that is reverted to the loaded value as unchanged', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)
    const validate = vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockResolvedValue({ ...view, revision: 4 })

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')

    const baseURL = screen.getByDisplayValue('https://github.com')
    fireEvent.change(baseURL, { target: { value: 'https://gitlab.example.com' } })
    fireEvent.change(baseURL, { target: { value: 'https://github.com' } })

    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并生效/ }))

    expect(await screen.findByText('没有需要保存的改动')).toBeInTheDocument()
    expect(validate).not.toHaveBeenCalled()
    expect(update).not.toHaveBeenCalled()
  })

  it('saves a newly entered secret through the normal validate and save path', async () => {
    const telegramView: TenantConfigurationView = {
      ...view,
      config: { ...view.config, im: { ...view.config.im, provider: 'telegram', telegram: {} } },
    }
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(telegramView)
    const validate = vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockResolvedValue({ ...telegramView, revision: 4 })

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.change(screen.getByPlaceholderText('输入新值'), { target: { value: 'new-token' } })
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并生效/ }))

    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    expect(validate).toHaveBeenCalledTimes(1)
    expect(update).toHaveBeenCalledWith(expect.objectContaining({ secrets: { telegram_bot_token: 'new-token' } }))
    expect(await screen.findByText('组织配置已保存并生效')).toBeInTheDocument()
  })

  it('saves a clear flag on a configured secret through the normal validate and save path', async () => {
    const configured: TenantConfigurationView = {
      ...view,
      config: { ...view.config, im: { ...view.config.im, provider: 'telegram', telegram: {} } },
      secrets: { telegram_bot_token_configured: true, feishu_secret_configured: false },
    }
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(configured)
    const validate = vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockResolvedValue({ ...configured, revision: 4 })

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(await screen.findByRole('checkbox'))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并生效/ }))

    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    expect(validate).toHaveBeenCalledTimes(1)
    expect(update).toHaveBeenCalledWith(expect.objectContaining({ secrets: { clear_telegram_bot_token: true } }))
    expect(await screen.findByText('组织配置已保存并生效')).toBeInTheDocument()
  })

  it('drops a cross-language 422 without replaying the save', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)
    vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const delayed = deferred<never>()
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockReturnValueOnce(delayed.promise)

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')
    fireEvent.click(screen.getByRole('switch', { name: '自动合并' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并生效/ }))
    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))

    await act(async () => { await setLocale('en') })
    await act(async () => {
      delayed.reject(new AdminApiError(422, 'validation_failed', '组织配置校验失败', { 'codehost.base_url': '必须是完整的 http 或 https 地址' }))
    })

    expect(screen.queryByText(/必须是完整的 http 或 https 地址/)).not.toBeInTheDocument()
    expect(update).toHaveBeenCalledTimes(1)
    expect(screen.getByDisplayValue('https://github.com')).toBeInTheDocument()
  })

  it('keeps same-locale 422 field errors after a language round trip', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)
    vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const delayed = deferred<never>()
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockReturnValueOnce(delayed.promise)

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')
    fireEvent.click(screen.getByRole('switch', { name: '自动合并' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并生效/ }))
    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))

    await act(async () => { await setLocale('en') })
    await act(async () => { await setLocale('zh-CN') })
    await act(async () => {
      delayed.reject(new AdminApiError(422, 'validation_failed', '组织配置校验失败', { 'codehost.base_url': '必须是完整的 http 或 https 地址' }))
    })

    expect(await screen.findByText(/必须是完整的 http 或 https 地址/)).toBeInTheDocument()
    expect(update).toHaveBeenCalledTimes(1)
  })

  it('loads a configuration without role efforts as unchanged', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)
    const validate = vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockResolvedValue({ ...view, revision: 4 })

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')

    for (const label of ['开发推理强度', '审查推理强度', '验证推理强度']) {
      const select = screen.getByRole('combobox', { name: label }).closest('.ant-select') as HTMLElement
      expect(within(select).getByText('跟随组织默认')).toBeInTheDocument()
    }

    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并生效/ }))

    expect(await screen.findByText('没有需要保存的改动')).toBeInTheDocument()
    expect(validate).not.toHaveBeenCalled()
    expect(update).not.toHaveBeenCalled()
  })

  it('saves distinct per-role efforts selected on the first step', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)
    vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockResolvedValue({ ...view, revision: 4 })

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')

    await selectOption('开发推理强度', 'high')
    await selectOption('审查推理强度', 'xhigh')
    await selectOption('验证推理强度', 'low')

    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并生效/ }))

    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    expect(update).toHaveBeenCalledWith(expect.objectContaining({
      config: expect.objectContaining({
        runner: {
          provider: '',
          effort: '',
          role_efforts: { developer: 'high', reviewer: 'xhigh', tester: 'low' },
          task_timeout: '',
        },
      }),
    }))
  })

  it('clears a role effort back to the org default on save', async () => {
    const withRoleEfforts: TenantConfigurationView = {
      ...view,
      config: {
        ...view.config,
        runner: {
          provider: '',
          effort: 'medium',
          role_efforts: { developer: 'high', reviewer: 'xhigh', tester: 'low' },
          task_timeout: '',
        },
      },
    }
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(withRoleEfforts)
    vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockResolvedValue({ ...withRoleEfforts, revision: 4 })

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')

    clearSelect('开发推理强度')

    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并生效/ }))

    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    expect(update).toHaveBeenCalledWith(expect.objectContaining({
      config: expect.objectContaining({
        runner: {
          provider: '',
          effort: 'medium',
          role_efforts: { developer: '', reviewer: 'xhigh', tester: 'low' },
          task_timeout: '',
        },
      }),
    }))
  })

  it('shows per-role efforts in the summary with org default fallback', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue({
      ...view,
      config: {
        ...view.config,
        runner: {
          provider: '',
          effort: '',
          role_efforts: { developer: 'high', reviewer: '', tester: 'max' },
          task_timeout: '',
        },
      },
    })

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')

    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))

    const grid = document.querySelector('.configuration-summary-grid') as HTMLElement
    expect(within(grid).getByText('开发推理强度').closest('div')!.querySelector('strong')).toHaveTextContent('high')
    expect(within(grid).getByText('审查推理强度').closest('div')!.querySelector('strong')).toHaveTextContent('跟随组织默认（实际通用档位或跟随系统默认）')
    expect(within(grid).getByText('验证推理强度').closest('div')!.querySelector('strong')).toHaveTextContent('max')
  })
})
