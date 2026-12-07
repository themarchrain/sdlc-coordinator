import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { adminApi } from '../api/client'
import type { RegisteredRepository, ReviewTemplateSummary } from '../api/types'
import { ConfigurationStatusProvider } from '../app/configurationStatus'
import { RepositoriesPage } from './RepositoriesPage'

afterEach(() => vi.restoreAllMocks())

const archivedRepository: RegisteredRepository = {
  repository_id: 'repo_archived',
  display_name: '库存服务',
  provider: 'gitlab',
  base_url: 'https://gitlab.example.com',
  codehost_project_id: '9',
  path_with_namespace: 'acme/inventory',
  token_configured: true,
  webhook_secret_configured: true,
  codehost_issue_labels: [],
  default_branch: 'main',
  status: 'enabled',
  last_configuration_error: '',
  review_template_id: 'rtpl_archived',
}

const templates: ReviewTemplateSummary[] = [
  {
    template_id: 'rtpl_archived',
    name: '旧版安全审查',
    slug: 'legacy-m7c318',
    source: 'tenant',
    status: 'archived',
    current_revision: 2,
    mounted_repository_count: 1,
  },
  {
    template_id: 'rtpl_live',
    name: 'Go 服务审查',
    slug: 'go-service-k2f9a1',
    source: 'tenant',
    status: 'published',
    current_revision: 3,
    mounted_repository_count: 3,
  },
]

function renderPage(enabled = true, templateError?: Error) {
  vi.spyOn(adminApi, 'listRepositories').mockResolvedValue({ items: [archivedRepository] })
  vi.spyOn(adminApi, 'tenantConfiguration').mockResolvedValue({
    config: {
      codehost: { provider: 'gitlab', base_url: 'https://gitlab.example.com', rework_allowed_user_ids: [] },
      im: { provider: '', telegram: {}, feishu: {}, reviewer_mentions: [] },
      runner: { provider: '', effort: '', task_timeout: '' },
    },
    secrets: { telegram_bot_token_configured: false, feishu_secret_configured: false },
    revision: 1,
    configured: true,
  })
  const templateCalls = templateError
    ? vi.spyOn(adminApi, 'listReviewTemplates').mockRejectedValue(templateError)
    : vi.spyOn(adminApi, 'listReviewTemplates').mockResolvedValue({ items: templates })
  render(
    <ConfigurationStatusProvider value={{ status: { mode: 'ready', revision: 1, review_templates_enabled: enabled }, sync: () => undefined }}>
      <MemoryRouter><RepositoriesPage /></MemoryRouter>
    </ConfigurationStatusProvider>,
  )
  return templateCalls
}

async function openEditor() {
  const row = await screen.findByText('库存服务').then((node) => node.closest('tr')!)
  fireEvent.click(within(row).getByRole('button', { name: '编辑仓库' }))
  return screen.findByRole('dialog')
}

describe('RepositoriesPage review template mount', () => {
  it('shows the archived mount warning and preserves the mount when untouched', async () => {
    renderPage()
    const patch = vi.spyOn(adminApi, 'patchRepository').mockResolvedValue(archivedRepository)

    const dialog = await openEditor()
    expect(within(dialog).getByRole('button', { name: '关于 审查模板' })).toBeInTheDocument()
    expect(await within(dialog).findByText(/当前挂载的模板已归档/)).toBeInTheDocument()
    expect(within(dialog).getByText(/旧版安全审查 · v2（已归档）/)).toBeInTheDocument()

    fireEvent.change(within(dialog).getByLabelText('显示名称'), { target: { value: '库存服务 2' } })
    fireEvent.click(within(dialog).getByRole('button', { name: '保 存' }))

    await waitFor(() => expect(patch).toHaveBeenCalled())
    expect(patch.mock.calls[0][1]).not.toHaveProperty('review_template_id')
  })

  it('sends a new mount id', async () => {
    renderPage()
    const patch = vi.spyOn(adminApi, 'patchRepository').mockResolvedValue(archivedRepository)

    const dialog = await openEditor()
    const select = within(dialog).getByLabelText('审查模板')
    fireEvent.mouseDown(select)
    fireEvent.click(await screen.findByText('Go 服务审查 · v3'))
    fireEvent.click(within(dialog).getByRole('button', { name: '保 存' }))
    await waitFor(() => expect(patch).toHaveBeenCalledWith('repo_archived', expect.objectContaining({ review_template_id: 'rtpl_live' })))
  })

  it('sends an explicit unbind when selecting no template', async () => {
    renderPage()
    const patch = vi.spyOn(adminApi, 'patchRepository').mockResolvedValue(archivedRepository)

    const dialog = await openEditor()
    const select = within(dialog).getByLabelText('审查模板')
    fireEvent.mouseDown(select)
    fireEvent.click(await screen.findByText('不挂载（使用通用审查）'))
    fireEvent.click(within(dialog).getByRole('button', { name: '保 存' }))
    await waitFor(() => expect(patch).toHaveBeenCalledWith('repo_archived', expect.objectContaining({ review_template_id: '' })))
  })

  it('separates template read failures from missing templates', async () => {
    renderPage(true, new Error('读取失败'))

    const row = await screen.findByText('库存服务').then((node) => node.closest('tr')!)
    expect(await within(row).findByText('读取失败')).toBeInTheDocument()
    expect(within(row).queryByText('挂载已失效')).not.toBeInTheDocument()
  })

  it('hides the mount selector and stops loading templates when the switch is off', async () => {
    const templateCalls = renderPage(false)
    const patch = vi.spyOn(adminApi, 'patchRepository').mockResolvedValue(archivedRepository)

    const row = await screen.findByText('库存服务').then((node) => node.closest('tr')!)
    expect(within(row).getByText(/已挂载（模板功能未开启）/)).toBeInTheDocument()
    fireEvent.click(within(row).getByRole('button', { name: '编辑仓库' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).queryByLabelText('审查模板')).not.toBeInTheDocument()
    expect(templateCalls).not.toHaveBeenCalled()

    fireEvent.change(within(dialog).getByLabelText('显示名称'), { target: { value: '库存服务 3' } })
    fireEvent.click(within(dialog).getByRole('button', { name: '保 存' }))
    await waitFor(() => expect(patch).toHaveBeenCalled())
    expect(patch.mock.calls[0][1]).not.toHaveProperty('review_template_id')
  })
})
