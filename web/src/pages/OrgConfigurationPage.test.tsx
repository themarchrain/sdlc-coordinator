import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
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

beforeEach(() => {
  vi.spyOn(adminApi, 'listPeople').mockResolvedValue({
    items: [
      { person_id: 'person-owner', display_name: '负责人', email: 'owner@example.com', enabled: true, identities: [{ identity_id: 'identity-owner', provider: 'github', base_url: 'https://github.com', external_user_id: '42', username: 'owner' }], created_at: '', updated_at: '' },
      { person_id: 'person-reviewer', display_name: '审查人', email: 'reviewer@example.com', enabled: true, identities: [], created_at: '', updated_at: '' },
    ],
    page: 1, page_size: 100, total: 2,
  })
})

describe('OrgConfigurationPage', () => {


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
    expect(screen.queryByText(/此处的平台与地址作为新增仓库表单的默认值/)).not.toBeInTheDocument()
    expect(screen.queryByText(/额外允许人员按平台身份解析/)).not.toBeInTheDocument()
    expect(screen.queryByText(/从人员资产选择；MR 作者、负责人和 Reviewer/)).not.toBeInTheDocument()
    expect(screen.queryByRole('combobox', { name: '执行 CLI' })).not.toBeInTheDocument()
    expect(screen.queryByText('推理强度')).not.toBeInTheDocument()
    expect(screen.queryByText('单任务超时（分钟）')).not.toBeInTheDocument()

    fireEvent.mouseEnter(screen.getByRole('button', { name: '关于 自动合并' }))
    expect(await screen.findByText(/缺一环即回落人工/)).toBeInTheDocument()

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




  it('links to the agent settings page from the summary step', async () => {
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(view)

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))

    expect(screen.getByRole('link', { name: '前往智能体设置' })).toHaveAttribute('href', '/org/settings/agents')
  })

  it('preserves loaded runner settings when saving codehost and notification changes', async () => {
    const runner = {
      provider: 'claude-cli' as const,
      effort: 'high' as const,
      role_providers: { developer: 'codex-cli' as const, reviewer: '' as const, tester: 'pi-cli' as const },
      role_efforts: { developer: 'low' as const, reviewer: 'xhigh' as const, tester: '' as const },
      role_task_timeouts: { developer: '90m', reviewer: '2h', tester: '45m' },
      task_timeout: '30m',
    }
    const withRunner: TenantConfigurationView = {
      ...view,
      config: {
        ...view.config,
        im: {
          ...view.config.im,
          telegram: { ...view.config.im.telegram, mention_map: { alice: '@alice' } },
          feishu: { ...view.config.im.feishu, mention_map: { bob: '@bob' } },
        },
        runner,
      },
    }
    vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue(withRunner)
    vi.spyOn(adminApi, 'validateTenantConfiguration').mockResolvedValue({ valid: true, field_errors: {} })
    const update = vi.spyOn(adminApi, 'updateTenantConfiguration').mockResolvedValue({ ...withRunner, revision: 4 })

    render(<MemoryRouter initialEntries={['/org/settings']}><OrgConfigurationPage /></MemoryRouter>)
    await screen.findByText('保存启用')
    fireEvent.click(screen.getByRole('switch', { name: '自动合并' }))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.mouseDown(screen.getByRole('combobox', { name: 'IM 通知渠道' }))
    fireEvent.click(await screen.findByText('Telegram'))
    fireEvent.click(screen.getByRole('button', { name: '下一步' }))
    fireEvent.click(screen.getByRole('button', { name: /保存并生效/ }))

    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    expect(update).toHaveBeenCalledWith(expect.objectContaining({
      expected_revision: 3,
      config: expect.objectContaining({
        codehost: expect.objectContaining({ auto_merge_enabled: true }),
        im: expect.objectContaining({
          provider: 'telegram',
          telegram: expect.objectContaining({ mention_map: { alice: '@alice' } }),
          feishu: expect.objectContaining({ mention_map: { bob: '@bob' } }),
        }),
        runner,
      }),
    }))
  })
})
