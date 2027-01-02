import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { adminApi } from '../api/client'
import { setLocale } from '../i18n'
import { RepositoriesPage } from './RepositoriesPage'

afterEach(() => vi.restoreAllMocks())

const repositories = [
  {
    repository_id: 'repo_a',
    display_name: 'Coordinator',
provider: 'gitlab',
base_url: 'https://gitlab.example.com',
    codehost_project_id: '24207',
    path_with_namespace: 'group/coordinator',
    token_configured: true,
    webhook_secret_configured: true,
    codehost_issue_labels: [],
    default_branch: 'main',
    status: 'enabled',
    last_configuration_error: '',
    verify_command: 'go test ./...',
  },
  {
    repository_id: 'repo_b',
    display_name: 'Legacy',
provider: 'gitlab',
base_url: 'https://gitlab.example.com',
    codehost_project_id: '9',
    path_with_namespace: 'group/legacy',
    token_configured: true,
    webhook_secret_configured: true,
    codehost_issue_labels: ['developer-agent'],
    default_branch: 'master',
    status: 'configuring',
    last_configuration_error: 'webhook secret is required',
  },
]

function mockConfiguration(codehostProvider: 'gitlab' | 'gitea' | 'github' = 'gitea') {
  vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue({
    config: {
      codehost: { provider: codehostProvider, base_url: 'https://gitea.example.com', rework_allowed_user_ids: [] },
      im: { provider: '', telegram: {}, feishu: {}, reviewer_mentions: [] },
      runner: { provider: '', effort: '', task_timeout: '' },
    },
    secrets: { telegram_bot_token_configured: false, feishu_secret_configured: false },
    revision: 1,
    configured: true,
  })
}

function renderPage(items = repositories, codehostProvider: 'gitlab' | 'gitea' | 'github' = 'gitea') {
  vi.spyOn(adminApi, 'listRepositories').mockResolvedValue({ items })
  mockConfiguration(codehostProvider)
  return render(<MemoryRouter><RepositoriesPage /></MemoryRouter>)
}

describe('RepositoriesPage', () => {
  it('places the latest configuration error after the action column', async () => {
    renderPage()

    const headers = await screen.findAllByRole('columnheader')
    const headerNames = headers.map((header) => header.textContent?.trim())
    expect(headerNames.indexOf('操作')).toBeGreaterThanOrEqual(0)
    expect(headerNames.indexOf('最近配置错误')).toBe(headerNames.indexOf('操作') + 1)
  })

  it('uses a switch to enable a disabled repository', async () => {
    renderPage([{ ...repositories[1], status: 'disabled' }])
    const enable = vi.spyOn(adminApi, 'enableRepository').mockResolvedValue(repositories[1])

    const row = await screen.findByText('Legacy').then((node) => node.closest('tr')!)
    const toggle = within(row).getByRole('switch')
    expect(toggle).not.toBeChecked()
    fireEvent.click(toggle)
    await waitFor(() => expect(enable).toHaveBeenCalledWith('repo_b'))
  })

  it('renders repository list fields and never shows a token', async () => {
    renderPage()

    expect(await screen.findByText('Coordinator')).toBeInTheDocument()
    expect(screen.getByText('group/coordinator')).toBeInTheDocument()
    const coordinatorRow = screen.getByText('Coordinator').closest('tr')!
    expect(within(coordinatorRow).getByText('enabled')).toBeInTheDocument()
    expect(screen.getByText('Legacy')).toBeInTheDocument()
    const legacyRow = screen.getByText('Legacy').closest('tr')!
    expect(within(legacyRow).getByText('configuring')).toBeInTheDocument()
    expect(within(legacyRow).getByText('webhook secret is required')).toBeInTheDocument()
    expect(screen.queryByText('repo-token-value')).not.toBeInTheDocument()
    expect(screen.queryByText(/glpat-/)).not.toBeInTheDocument()
    expect(screen.queryByText('super-secret-token')).not.toBeInTheDocument()
    expect(document.body.textContent).not.toMatch(/"token"\s*:/)
  })

  it('uses an access-token label and hides the attestation for Gitea on the create form', async () => {
    renderPage([])

    fireEvent.click(await screen.findByRole('button', { name: /新增仓库/ }))

    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByLabelText('显示名称')).toBeInTheDocument()
    expect(within(dialog).getByLabelText('平台')).toBeInTheDocument()
    expect(within(dialog).getByLabelText('平台地址')).toBeInTheDocument()
    expect(within(dialog).getByLabelText('仓库路径')).toBeInTheDocument()
    // Gitea 只有账号级 PAT,表单改为“访问令牌”,且不出现项目级确认框。
    expect(within(dialog).getByLabelText('访问令牌')).toBeInTheDocument()
    expect(within(dialog).queryByLabelText('项目级 Token')).not.toBeInTheDocument()
    expect(within(dialog).queryByRole('checkbox', { name: '确认为仓库级 Token' })).not.toBeInTheDocument()
    // 全局 codehost 配置降级为表单默认值:新表单预填配置中的平台与地址。
    await waitFor(() => expect(within(dialog).getByLabelText('平台地址')).toHaveValue('https://gitea.example.com'))
  })

  it('requires a project-scoped token attestation for non-Gitea platforms on the create form', async () => {
    renderPage([], 'gitlab')

    fireEvent.click(await screen.findByRole('button', { name: /新增仓库/ }))

    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByLabelText('项目级 Token')).toBeInTheDocument()
    expect(within(dialog).queryByLabelText('访问令牌')).not.toBeInTheDocument()
    expect(within(dialog).getByRole('checkbox', { name: '确认为仓库级 Token' })).toBeInTheDocument()
  })

  it('requires the project token attestation before creating on non-Gitea platforms', async () => {
    renderPage([], 'gitlab')
    const create = vi.spyOn(adminApi, 'createRepository').mockResolvedValue(repositories[0])

    fireEvent.click(await screen.findByRole('button', { name: /新增仓库/ }))
    const dialog = await screen.findByRole('dialog')
    await waitFor(() => expect(within(dialog).getByLabelText('平台地址')).toHaveValue('https://gitea.example.com'))
    fireEvent.change(within(dialog).getByLabelText('显示名称'), { target: { value: 'GitLab 仓' } })
    fireEvent.change(within(dialog).getByLabelText('仓库路径'), { target: { value: 'group/gitlab-repo' } })
    fireEvent.change(within(dialog).getByLabelText('项目级 Token'), { target: { value: 'token-input' } })
    fireEvent.change(within(dialog).getByLabelText('Webhook Secret'), { target: { value: 'hook-secret' } })
    fireEvent.click(within(dialog).getByRole('button', { name: '保 存' }))

    expect(await within(dialog).findByText('请确认这是仓库级 Token')).toBeInTheDocument()
    expect(create).not.toHaveBeenCalled()
  })

  it('submits per-repository platform identity on create', async () => {
    renderPage([])
    const create = vi.spyOn(adminApi, 'createRepository').mockResolvedValue(repositories[0])

    fireEvent.click(await screen.findByRole('button', { name: /新增仓库/ }))
    const dialog = await screen.findByRole('dialog')
    await waitFor(() => expect(within(dialog).getByLabelText('平台地址')).toHaveValue('https://gitea.example.com'))
    fireEvent.change(within(dialog).getByLabelText('显示名称'), { target: { value: 'Gitea 仓' } })
    fireEvent.change(within(dialog).getByLabelText('仓库路径'), { target: { value: 'group/gitea-repo' } })
    fireEvent.change(within(dialog).getByLabelText('访问令牌'), { target: { value: 'token-input' } })
    fireEvent.change(within(dialog).getByLabelText('Webhook Secret'), { target: { value: 'hook-secret' } })
    fireEvent.click(within(dialog).getByRole('button', { name: '保 存' }))

    await waitFor(() => expect(create).toHaveBeenCalledWith(expect.objectContaining({
      provider: 'gitea',
      base_url: 'https://gitea.example.com',
    })))
  })

  it('submits the verification command on create', async () => {
    renderPage([])
    const create = vi.spyOn(adminApi, 'createRepository').mockResolvedValue(repositories[0])

    fireEvent.click(await screen.findByRole('button', { name: /新增仓库/ }))
    const dialog = await screen.findByRole('dialog')
    await waitFor(() => expect(within(dialog).getByLabelText('平台地址')).toHaveValue('https://gitea.example.com'))
    fireEvent.change(within(dialog).getByLabelText('显示名称'), { target: { value: 'Gitea 仓' } })
    fireEvent.change(within(dialog).getByLabelText('仓库路径'), { target: { value: 'group/gitea-repo' } })
    fireEvent.change(within(dialog).getByLabelText('访问令牌'), { target: { value: 'token-input' } })
    fireEvent.change(within(dialog).getByLabelText('Webhook Secret'), { target: { value: 'hook-secret' } })
    fireEvent.change(within(dialog).getByLabelText('验证命令'), { target: { value: '  go test ./...  ' } })
    fireEvent.click(within(dialog).getByRole('button', { name: '保 存' }))

    await waitFor(() => expect(create).toHaveBeenCalledWith(expect.objectContaining({
      verify_command: '  go test ./...  ',
    })))
  })

  it('prefills and updates the verification command on edit', async () => {
    renderPage()
    const patch = vi.spyOn(adminApi, 'patchRepository').mockResolvedValue(repositories[0])

    const row = await screen.findByText('Coordinator').then((node) => node.closest('tr')!)
    fireEvent.click(within(row).getByRole('button', { name: '编辑仓库' }))

    const dialog = await screen.findByRole('dialog')
    await waitFor(() => expect(within(dialog).getByLabelText('验证命令')).toHaveValue('go test ./...'))
    fireEvent.change(within(dialog).getByLabelText('验证命令'), { target: { value: 'make test' } })
    fireEvent.click(within(dialog).getByRole('button', { name: '保 存' }))
    await waitFor(() => expect(patch).toHaveBeenCalledWith('repo_a', expect.objectContaining({ verify_command: 'make test' })))
  })

  it('keeps the repository form notes in field popovers', async () => {
    renderPage([])

    fireEvent.click(await screen.findByRole('button', { name: /新增仓库/ }))
    const dialog = await screen.findByRole('dialog')

    expect(within(dialog).queryByText(/Webhook Secret 用于验证/)).not.toBeInTheDocument()
    expect(within(dialog).queryByText(/Token 只用于创建或轮换/)).not.toBeInTheDocument()
    expect(within(dialog).queryByText(/验证命令是自动验证的测试面下限/)).not.toBeInTheDocument()
    expect(within(dialog).queryByText(/提交身份成对生效/)).not.toBeInTheDocument()
    expect(within(dialog).queryByText(/启用状态下只读/)).not.toBeInTheDocument()

    fireEvent.mouseEnter(within(dialog).getByRole('button', { name: '关于 Webhook Secret' }))
    expect(await screen.findByText(/平台侧 webhook 的 secret 需与此处一致/)).toBeInTheDocument()

    fireEvent.mouseEnter(within(dialog).getByRole('button', { name: '关于 验证命令' }))
    expect(await screen.findByText(/复放开发记录里登记的测试命令/)).toBeInTheDocument()

    fireEvent.mouseEnter(within(dialog).getByRole('button', { name: '关于 提交身份' }))
    expect(await screen.findByText(/sdlc-coordinator-dev/)).toBeInTheDocument()
  })

  it('explains why the git identity is read-only on an enabled repository', async () => {
    renderPage()

    const row = await screen.findByText('Coordinator').then((node) => node.closest('tr')!)
    fireEvent.click(within(row).getByRole('button', { name: '编辑仓库' }))

    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('启用状态下只读，停用后可修改')).toBeInTheDocument()
  })

  it('renders the repository form as four flat sections without group headings', async () => {
    renderPage([])

    fireEvent.click(await screen.findByRole('button', { name: /新增仓库/ }))
    const dialog = await screen.findByRole('dialog')
    expect(dialog).toHaveStyle({ width: '680px' })
    expect(dialog.querySelectorAll('.repository-form-section')).toHaveLength(4)
    for (const heading of ['基本', '凭证', '策略', '提交身份']) {
      expect(within(dialog).queryByText(heading)).not.toBeInTheDocument()
    }
  })

  it('keeps the table mounted with a spinner on first load', async () => {
    mockConfiguration()
    vi.spyOn(adminApi, 'listRepositories').mockImplementationOnce(() => new Promise(() => {}))
    render(<MemoryRouter><RepositoriesPage /></MemoryRouter>)
    await waitFor(() => expect(document.querySelector('.admin-table .ant-spin-spinning')).toBeInTheDocument())
    expect(document.querySelector('.state-box')).toBeNull()
    expect(screen.queryByLabelText('正在加载')).not.toBeInTheDocument()
  })

  it('keeps old rows while reloading after enabling a repository', async () => {
    let resolveSecond: ((value: Awaited<ReturnType<typeof adminApi.listRepositories>>) => void) | undefined
    mockConfiguration()
    const list = vi.spyOn(adminApi, 'listRepositories')
      .mockResolvedValueOnce({ items: [{ ...repositories[1], status: 'disabled' }] })
      .mockImplementationOnce(() => new Promise((resolve) => { resolveSecond = resolve }))
    vi.spyOn(adminApi, 'enableRepository').mockResolvedValue(repositories[1])
    render(<MemoryRouter><RepositoriesPage /></MemoryRouter>)

    const row = await screen.findByText('Legacy').then((node) => node.closest('tr')!)
    fireEvent.click(within(row).getByRole('switch'))
    await waitFor(() => expect(list).toHaveBeenCalledTimes(2))
    expect(screen.getByText('Legacy')).toBeInTheDocument()
    await waitFor(() => expect(document.querySelector('.admin-table .ant-spin-spinning')).toBeInTheDocument())
    expect(screen.queryByLabelText('正在加载')).not.toBeInTheDocument()

    await act(async () => {
      resolveSecond?.({ items: [{ ...repositories[1], display_name: '启用后的仓库' }] })
    })
    expect(await screen.findByText('启用后的仓库')).toBeInTheDocument()
    expect(screen.queryByText('Legacy')).not.toBeInTheDocument()
  })

  it('keeps old rows and shows an error when a repository reload fails', async () => {
    mockConfiguration()
    const list = vi.spyOn(adminApi, 'listRepositories')
      .mockResolvedValueOnce({ items: [{ ...repositories[1], status: 'disabled' }] })
      .mockRejectedValueOnce(new Error('仓库刷新失败'))
    vi.spyOn(adminApi, 'enableRepository').mockResolvedValue(repositories[1])
    render(<MemoryRouter><RepositoriesPage /></MemoryRouter>)

    const row = await screen.findByText('Legacy').then((node) => node.closest('tr')!)
    fireEvent.click(within(row).getByRole('switch'))
    await waitFor(() => expect(list).toHaveBeenCalledTimes(2))
    expect(await screen.findByText('数据加载失败')).toBeInTheDocument()
    expect(screen.getByText('Legacy')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '重新加载' })).toBeInTheDocument()
  })

  it('opens the edit dialog with repository basic fields', async () => {
    renderPage()
    const patch = vi.spyOn(adminApi, 'patchRepository').mockResolvedValue(repositories[0])

    const row = await screen.findByText('Coordinator').then((node) => node.closest('tr')!)
    fireEvent.click(within(row).getByRole('button', { name: '编辑仓库' }))

    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByLabelText('显示名称')).toBeInTheDocument()
    expect(within(dialog).getByLabelText('仓库路径')).toBeInTheDocument()

    fireEvent.change(within(dialog).getByLabelText('显示名称'), { target: { value: 'Coordinator 2' } })
    fireEvent.click(within(dialog).getByRole('button', { name: '保 存' }))
    await waitFor(() => expect(patch).toHaveBeenCalledWith('repo_a', expect.objectContaining({ display_name: 'Coordinator 2' })))
  })
})

describe('RepositoriesPage git identity', () => {
  it('prefills, edits and submits git identity on a disabled repository', async () => {
    const repo = { ...repositories[1], status: 'disabled', git_author_name: 'Release Bot', git_author_email: 'bot@example.com' }
    renderPage([repo])
    const patch = vi.spyOn(adminApi, 'patchRepository').mockResolvedValue(repo)

    const row = await screen.findByText('Legacy').then((node) => node.closest('tr')!)
    fireEvent.click(within(row).getByRole('button', { name: '编辑仓库' }))

    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByLabelText('Git 作者名')).toHaveValue('Release Bot')
    expect(within(dialog).getByLabelText('Git 作者名')).toBeEnabled()
    expect(within(dialog).getByLabelText('Git 作者邮箱')).toHaveValue('bot@example.com')
    expect(within(dialog).getByLabelText('Git 作者邮箱')).toBeEnabled()
    expect(within(dialog).queryByText(/启用状态下只读/)).not.toBeInTheDocument()
    fireEvent.mouseEnter(within(dialog).getByRole('button', { name: '关于 提交身份' }))
    expect(await screen.findByText(/sdlc-coordinator-dev/)).toBeInTheDocument()
    fireEvent.change(within(dialog).getByLabelText('Git 作者名'), { target: { value: 'Renamed Bot' } })
    fireEvent.change(within(dialog).getByLabelText('Git 作者邮箱'), { target: { value: 'renamed@example.com' } })
    fireEvent.click(within(dialog).getByRole('button', { name: '保 存' }))

    await waitFor(() => expect(patch).toHaveBeenCalledWith('repo_b', expect.objectContaining({
      git_author_name: 'Renamed Bot',
      git_author_email: 'renamed@example.com',
    })))
  })

  it('renders only the switch and edit button for a configuring repository', async () => {
    renderPage()

    const row = await screen.findByText('Legacy').then((node) => node.closest('tr')!)
    expect(within(row).getByRole('switch')).toBeInTheDocument()
    expect(within(row).getByRole('button', { name: '编辑仓库' })).toBeInTheDocument()
    expect(within(row).getAllByRole('button')).toHaveLength(1)
    expect(within(row).queryByRole('button', { name: /停\s*用/ })).not.toBeInTheDocument()
  })

  it('keeps git identity editable while a configuring repository has no active work', async () => {
    const repo = { ...repositories[1], status: 'configuring', git_author_name: 'Release Bot', git_author_email: 'bot@example.com' }
    renderPage([repo])
    const patch = vi.spyOn(adminApi, 'patchRepository').mockResolvedValue(repo)

    const row = await screen.findByText('Legacy').then((node) => node.closest('tr')!)
    fireEvent.click(within(row).getByRole('button', { name: '编辑仓库' }))

    const dialog = await screen.findByRole('dialog')
    const nameInput = within(dialog).getByLabelText('Git 作者名')
    const emailInput = within(dialog).getByLabelText('Git 作者邮箱')
    expect(nameInput).toBeEnabled()
    expect(emailInput).toBeEnabled()
    expect(within(dialog).queryByText(/启用状态下只读/)).not.toBeInTheDocument()
    fireEvent.change(nameInput, { target: { value: 'Renamed Bot' } })
    fireEvent.change(emailInput, { target: { value: 'renamed@example.com' } })
    fireEvent.click(within(dialog).getByRole('button', { name: '保 存' }))

    await waitFor(() => expect(patch).toHaveBeenCalledWith('repo_b', expect.objectContaining({
      git_author_name: 'Renamed Bot',
      git_author_email: 'renamed@example.com',
    })))
  })

  it('keeps git identity read-only while the repository is enabled', async () => {
    renderPage()

    const row = await screen.findByText('Coordinator').then((node) => node.closest('tr')!)
    fireEvent.click(within(row).getByRole('button', { name: '编辑仓库' }))

    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByLabelText('Git 作者名')).toBeDisabled()
    expect(within(dialog).getByLabelText('Git 作者邮箱')).toBeDisabled()
    expect(within(dialog).getByText('启用状态下只读，停用后可修改')).toBeInTheDocument()
  })
})

describe('RepositoriesPage tester checkbox', () => {
  it('keeps automatic verification enabled by default on create', async () => {
    renderPage([])
    const create = vi.spyOn(adminApi, 'createRepository').mockResolvedValue(repositories[0])

    fireEvent.click(await screen.findByRole('button', { name: /新增仓库/ }))
    const dialog = await screen.findByRole('dialog')
    await waitFor(() => expect(within(dialog).getByLabelText('平台地址')).toHaveValue('https://gitea.example.com'))
    expect(within(dialog).getByRole('checkbox', { name: /自动验证/ })).toBeChecked()
    expect(within(dialog).getByLabelText('验证命令')).toBeInTheDocument()
    fireEvent.change(within(dialog).getByLabelText('显示名称'), { target: { value: 'Gitea 仓' } })
    fireEvent.change(within(dialog).getByLabelText('仓库路径'), { target: { value: 'group/gitea-repo' } })
    fireEvent.change(within(dialog).getByLabelText('访问令牌'), { target: { value: 'token-input' } })
    fireEvent.change(within(dialog).getByLabelText('Webhook Secret'), { target: { value: 'hook-secret' } })
    fireEvent.click(within(dialog).getByRole('button', { name: '保 存' }))

    await waitFor(() => expect(create).toHaveBeenCalledWith(expect.objectContaining({ tester_disabled: false })))
  })

  it('hides the verification command when automatic verification is disabled on create', async () => {
    renderPage([])
    const create = vi.spyOn(adminApi, 'createRepository').mockResolvedValue(repositories[0])

    fireEvent.click(await screen.findByRole('button', { name: /新增仓库/ }))
    const dialog = await screen.findByRole('dialog')
    await waitFor(() => expect(within(dialog).getByLabelText('平台地址')).toHaveValue('https://gitea.example.com'))
    fireEvent.click(within(dialog).getByRole('checkbox', { name: /自动验证/ }))
    expect(within(dialog).queryByLabelText('验证命令')).not.toBeInTheDocument()
    fireEvent.change(within(dialog).getByLabelText('显示名称'), { target: { value: 'Gitea 仓' } })
    fireEvent.change(within(dialog).getByLabelText('仓库路径'), { target: { value: 'group/gitea-repo' } })
    fireEvent.change(within(dialog).getByLabelText('访问令牌'), { target: { value: 'token-input' } })
    fireEvent.change(within(dialog).getByLabelText('Webhook Secret'), { target: { value: 'hook-secret' } })
    fireEvent.click(within(dialog).getByRole('button', { name: '保 存' }))

    await waitFor(() => expect(create).toHaveBeenCalledWith(expect.objectContaining({ tester_disabled: true })))
  })

  it('hides the verification command and omits it from patch when disabled on edit', async () => {
    renderPage()
    const patch = vi.spyOn(adminApi, 'patchRepository').mockResolvedValue(repositories[0])

    const row = await screen.findByText('Coordinator').then((node) => node.closest('tr')!)
    fireEvent.click(within(row).getByRole('button', { name: '编辑仓库' }))

    const dialog = await screen.findByRole('dialog')
    await waitFor(() => expect(within(dialog).getByLabelText('验证命令')).toHaveValue('go test ./...'))
    fireEvent.click(within(dialog).getByRole('checkbox', { name: /自动验证/ }))
    expect(within(dialog).queryByLabelText('验证命令')).not.toBeInTheDocument()
    fireEvent.click(within(dialog).getByRole('button', { name: '保 存' }))

    await waitFor(() => expect(patch).toHaveBeenCalledWith('repo_a', expect.objectContaining({ tester_disabled: true })))
    const payload = patch.mock.calls[0][1]
    expect(payload).not.toHaveProperty('verify_command')
  })

  it('shows the stored verification command again when re-enabling on edit', async () => {
    const repo = { ...repositories[0], tester_disabled: true }
    renderPage([repo])

    const row = await screen.findByText('Coordinator').then((node) => node.closest('tr')!)
    fireEvent.click(within(row).getByRole('button', { name: '编辑仓库' }))

    const dialog = await screen.findByRole('dialog')
    const toggle = within(dialog).getByRole('checkbox', { name: /自动验证/ })
    expect(toggle).not.toBeChecked()
    expect(within(dialog).queryByLabelText('验证命令')).not.toBeInTheDocument()
    fireEvent.click(toggle)
    await waitFor(() => expect(within(dialog).getByLabelText('验证命令')).toHaveValue('go test ./...'))
    fireEvent.click(toggle)
    expect(within(dialog).queryByLabelText('验证命令')).not.toBeInTheDocument()
    fireEvent.click(toggle)
    await waitFor(() => expect(within(dialog).getByLabelText('验证命令')).toHaveValue('go test ./...'))
  })
})

describe('RepositoriesPage artifact retention', () => {
  async function fillRequiredCreateFields(dialog: HTMLElement) {
    await waitFor(() => expect(within(dialog).getByLabelText('平台地址')).toHaveValue('https://gitea.example.com'))
    fireEvent.change(within(dialog).getByLabelText('显示名称'), { target: { value: 'Gitea 仓' } })
    fireEvent.change(within(dialog).getByLabelText('仓库路径'), { target: { value: 'group/gitea-repo' } })
    fireEvent.change(within(dialog).getByLabelText('访问令牌'), { target: { value: 'token-input' } })
    fireEvent.change(within(dialog).getByLabelText('Webhook Secret'), { target: { value: 'hook-secret' } })
  }

  async function openEditDialog(repo: (typeof repositories)[number] & { artifact_retention_hours?: number | null }) {
    renderPage([repo])
    const patch = vi.spyOn(adminApi, 'patchRepository').mockResolvedValue(repo)
    const row = await screen.findByText(repo.display_name).then((node) => node.closest('tr')!)
    fireEvent.click(within(row).getByRole('button', { name: '编辑仓库' }))
    const dialog = await screen.findByRole('dialog')
    return { patch, dialog }
  }

  it('omits artifact_retention_hours on create when left blank', async () => {
    renderPage([])
    const create = vi.spyOn(adminApi, 'createRepository').mockResolvedValue(repositories[0])

    fireEvent.click(await screen.findByRole('button', { name: /新增仓库/ }))
    const dialog = await screen.findByRole('dialog')
    await fillRequiredCreateFields(dialog)
    expect(within(dialog).getByLabelText('产物保留时长（小时）')).toHaveValue('')
    expect(within(dialog).getByText('默认 7 天')).toBeInTheDocument()
    fireEvent.click(within(dialog).getByRole('button', { name: '保 存' }))

    await waitFor(() => expect(create).toHaveBeenCalled())
    const payload = create.mock.calls[0][0]
    expect(payload).not.toHaveProperty('artifact_retention_hours')
  })

  it('submits artifact_retention_hours and shows the approximate day conversion on create', async () => {
    renderPage([])
    const create = vi.spyOn(adminApi, 'createRepository').mockResolvedValue(repositories[0])

    fireEvent.click(await screen.findByRole('button', { name: /新增仓库/ }))
    const dialog = await screen.findByRole('dialog')
    await fillRequiredCreateFields(dialog)
    fireEvent.change(within(dialog).getByLabelText('产物保留时长（小时）'), { target: { value: '72' } })
    expect(await within(dialog).findByText('约 3 天')).toBeInTheDocument()
    fireEvent.click(within(dialog).getByRole('button', { name: '保 存' }))

    await waitFor(() => expect(create).toHaveBeenCalledWith(expect.objectContaining({ artifact_retention_hours: 72 })))
  })

  it('does not submit artifact_retention_hours on edit when unchanged', async () => {
    const repo = { ...repositories[0], artifact_retention_hours: 72 }
    const { patch, dialog } = await openEditDialog(repo)
    expect(within(dialog).getByLabelText('产物保留时长（小时）')).toHaveValue('72')
    fireEvent.click(within(dialog).getByRole('button', { name: '保 存' }))

    await waitFor(() => expect(patch).toHaveBeenCalled())
    const payload = patch.mock.calls[0][1]
    expect(payload).not.toHaveProperty('artifact_retention_hours')
  })

  it('submits the updated artifact_retention_hours on edit', async () => {
    const repo = { ...repositories[0], artifact_retention_hours: 72 }
    const { patch, dialog } = await openEditDialog(repo)
    fireEvent.change(within(dialog).getByLabelText('产物保留时长（小时）'), { target: { value: '48' } })
    expect(await within(dialog).findByText('约 2 天')).toBeInTheDocument()
    fireEvent.click(within(dialog).getByRole('button', { name: '保 存' }))

    await waitFor(() => expect(patch).toHaveBeenCalledWith('repo_a', expect.objectContaining({ artifact_retention_hours: 48 })))
  })

  it('submits null when an existing artifact retention value is cleared on edit', async () => {
    const repo = { ...repositories[0], artifact_retention_hours: 72 }
    const { patch, dialog } = await openEditDialog(repo)
    fireEvent.change(within(dialog).getByLabelText('产物保留时长（小时）'), { target: { value: '' } })
    fireEvent.click(within(dialog).getByRole('button', { name: '保 存' }))

    await waitFor(() => expect(patch).toHaveBeenCalledWith('repo_a', expect.objectContaining({ artifact_retention_hours: null })))
  })

  it('shows a range validation message for out-of-range artifact retention hours', async () => {
    renderPage([])

    fireEvent.click(await screen.findByRole('button', { name: /新增仓库/ }))
    const dialog = await screen.findByRole('dialog')
    fireEvent.change(within(dialog).getByLabelText('产物保留时长（小时）'), { target: { value: '23' } })

    expect(await within(dialog).findByText('请输入 24–2160 的整数')).toBeInTheDocument()
  })

  it('renders the retention input as a native antd affix input with suffix and error status', async () => {
    renderPage([])

    fireEvent.click(await screen.findByRole('button', { name: /新增仓库/ }))
    const dialog = await screen.findByRole('dialog')
    const input = within(dialog).getByLabelText('产物保留时长（小时）')
    const wrapper = input.closest('.ant-input-affix-wrapper') as HTMLElement | null
    expect(wrapper).not.toBeNull()
    const affix = wrapper as HTMLElement
    expect(affix).toHaveTextContent('小时')
    expect(affix).not.toHaveClass('repository-retention-input--invalid')
    fireEvent.change(input, { target: { value: '12' } })
    expect(input).toHaveAttribute('aria-invalid', 'true')
    expect(affix).toHaveClass('ant-input-status-error')
  })

  it('keeps invalid artifact retention input intact and blocks saving without silent truncation', async () => {
    renderPage([])
    const create = vi.spyOn(adminApi, 'createRepository').mockResolvedValue(repositories[0])

    fireEvent.click(await screen.findByRole('button', { name: /新增仓库/ }))
    const dialog = await screen.findByRole('dialog')
    await fillRequiredCreateFields(dialog)
    const input = within(dialog).getByLabelText('产物保留时长（小时）')
    for (const invalid of ['12', '24.5', '2161', 'abc']) {
      fireEvent.change(input, { target: { value: invalid } })
      fireEvent.blur(input)
      expect(input).toHaveValue(invalid)
      expect(input).toHaveAttribute('aria-invalid', 'true')
      expect(within(dialog).getByText('请输入 24–2160 的整数')).toBeInTheDocument()
      fireEvent.click(within(dialog).getByRole('button', { name: '保 存' }))
      expect(create).not.toHaveBeenCalled()
    }

    fireEvent.change(input, { target: { value: '48' } })
    fireEvent.blur(input)
    expect(input).not.toHaveAttribute('aria-invalid')
    expect(within(dialog).queryByText('请输入 24–2160 的整数')).not.toBeInTheDocument()
    fireEvent.click(within(dialog).getByRole('button', { name: '保 存' }))
    await waitFor(() => expect(create).toHaveBeenCalledWith(expect.objectContaining({ artifact_retention_hours: 48 })))
  })
})

describe('RepositoriesPage enable label sync toast', () => {
  async function enableAndFindToast(response: Awaited<ReturnType<typeof adminApi.enableRepository>>) {
    renderPage([{ ...repositories[1], status: 'disabled' }])
    vi.spyOn(adminApi, 'enableRepository').mockResolvedValue(response)
    const row = await screen.findByText('Legacy').then((node) => node.closest('tr')!)
    fireEvent.click(within(row).getByRole('switch'))
    await waitFor(() => expect(adminApi.enableRepository).toHaveBeenCalledWith('repo_b'))
  }

  it('reports all newly created labels with dynamic count and names', async () => {
    await enableAndFindToast({
      ...repositories[1],
      label_sync: { created: ['developer-agent', 'reviewer-agent', 'ops-agent'], existing: [] },
    })
    expect(await screen.findByText('仓库已启用，已创建 3 个标签：developer-agent、reviewer-agent、ops-agent')).toBeInTheDocument()
  })

  it('reports mixed created and existing labels with both counts', async () => {
    await enableAndFindToast({
      ...repositories[1],
      label_sync: { created: ['developer-agent', 'reviewer-agent'], existing: ['ops-agent', 'security-agent'] },
    })
    expect(await screen.findByText('仓库已启用，已创建 2 个标签（developer-agent、reviewer-agent），另有 2 个已存在')).toBeInTheDocument()
  })

  it('reports when all required labels already exist', async () => {
    await enableAndFindToast({
      ...repositories[1],
      label_sync: { created: [], existing: ['developer-agent', 'reviewer-agent'] },
    })
    expect(await screen.findByText('仓库已启用，所需标签均已存在，未创建')).toBeInTheDocument()
  })

  it('falls back to the generic enabled toast when label_sync is absent', async () => {
    await enableAndFindToast(repositories[1])
    expect(await screen.findByText('仓库已启用')).toBeInTheDocument()
  })

  it('formats created label names with the English separator and copy', async () => {
    await act(async () => { await setLocale('en') })
    await enableAndFindToast({
      ...repositories[1],
      label_sync: { created: ['developer-agent', 'reviewer-agent'], existing: ['ops-agent'] },
    })
    expect(await screen.findByText('Repository enabled; created 2 labels (developer-agent, reviewer-agent); 1 already existed')).toBeInTheDocument()
  })
})
