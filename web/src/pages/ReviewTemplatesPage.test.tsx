import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { strToU8, zipSync } from 'fflate'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { adminApi } from '../api/client'
import type { ReviewTemplateDetail, ReviewTemplateSummary } from '../api/types'
import { setLocale } from '../i18n'
import { ReviewTemplatesPage } from './ReviewTemplatesPage'

afterEach(() => vi.restoreAllMocks())

const summaries: ReviewTemplateSummary[] = [
  {
    template_id: 'builtin:go-code-review',
    name: 'Go 语言代码审查样例',
    slug: 'go-code-review',
    source: 'builtin',
    status: 'published',
    current_revision: 1,
    mounted_repository_count: 0,
  },
  {
    template_id: 'rtpl_k2f9a1',
    name: 'Go 服务审查',
    slug: 'go-service-k2f9a1',
    source: 'tenant',
    status: 'published',
    current_revision: 3,
    updated_at: '2026-12-02T10:20:00Z',
    mounted_repository_count: 3,
  },
  {
    template_id: 'rtpl_m7c318',
    name: '旧版安全审查',
    slug: 'legacy-m7c318',
    source: 'tenant',
    status: 'archived',
    current_revision: 2,
    updated_at: '2026-11-18T01:05:00Z',
    mounted_repository_count: 1,
  },
]

const tenantDetail: ReviewTemplateDetail = {
  template_id: 'rtpl_k2f9a1',
  name: 'Go 服务审查',
  slug: 'go-service-k2f9a1',
  description: '服务端 Go 仓库的审查方法',
  source: 'tenant',
  status: 'published',
  current_revision: 3,
  files: [
    { path: 'SKILL.md', content: '# Go 服务审查\n\n审查次序' },
    { path: 'reference/checklist.md', content: '# 清单' },
  ],
}

function renderPage(items: ReviewTemplateSummary[] = summaries) {
  vi.spyOn(adminApi, 'listReviewTemplates').mockResolvedValue({ items })
  return render(<MemoryRouter><ReviewTemplatesPage /></MemoryRouter>)
}

function folderFile(path: string, content: string) {
  const file = new File([content], path.split('/').pop() ?? path, { type: 'text/markdown' })
  Object.defineProperty(file, 'webkitRelativePath', { value: path })
  if (typeof file.arrayBuffer !== 'function') {
    Object.defineProperty(file, 'arrayBuffer', { value: () => Promise.resolve(new TextEncoder().encode(content).buffer) })
  }
  return file
}

function archiveFile(entries: Record<string, string>) {
  const bytes = zipSync(Object.fromEntries(Object.entries(entries).map(([path, content]) => [path, strToU8(content)])))
  return new File([bytes], 'template.zip', { type: 'application/zip' })
}

describe('ReviewTemplatesPage', () => {
  it('lists source, status, revision and tenant mount counts', async () => {
    renderPage()

    expect(await screen.findByText('Go 语言代码审查样例')).toBeInTheDocument()
    expect(screen.getByText('Go 服务审查')).toBeInTheDocument()
    expect(screen.getByText('旧版安全审查')).toBeInTheDocument()
    expect(screen.getByText('内置')).toBeInTheDocument()
    expect(screen.getAllByText('自建')).toHaveLength(2)
    expect(screen.getByText('v3')).toBeInTheDocument()
    expect(screen.getByText('3 个仓库')).toBeInTheDocument()
    expect(screen.getByText('仍有 1 个仓库挂载')).toBeInTheDocument()
    const archivedRow = screen.getByText('旧版安全审查').closest('tr')!
    expect(within(archivedRow).getByText('已归档')).toBeInTheDocument()
    expect(within(archivedRow).getByRole('button', { name: /恢\s*复/ })).toBeInTheDocument()
    const builtinRow = screen.getByText('Go 语言代码审查样例').closest('tr')!
    expect(within(builtinRow).getByText('—')).toBeInTheDocument()
    expect(within(builtinRow).queryByRole('button', { name: /编\s*辑/ })).not.toBeInTheDocument()
    expect(within(builtinRow).queryByRole('button', { name: /归\s*档/ })).not.toBeInTheDocument()
    expect(screen.queryByText(/归档是可恢复的停用/)).not.toBeInTheDocument()
  })

  it('loads the mounted repositories when opening the archive dialog', async () => {
    renderPage()
    vi.spyOn(adminApi, 'reviewTemplateRepositories').mockResolvedValue({
      items: [
        { repository_id: 'repo_a', display_name: '订单服务', path_with_namespace: 'acme/order-service' },
        { repository_id: 'repo_b', display_name: '支付网关', path_with_namespace: 'acme/payment-gateway' },
      ],
    })
    const archive = vi.spyOn(adminApi, 'archiveReviewTemplate').mockResolvedValue(tenantDetail)

    const row = (await screen.findByText('Go 服务审查')).closest('tr')!
    fireEvent.click(within(row).getByRole('button', { name: /归\s*档/ }))

    expect(await screen.findByText('订单服务')).toBeInTheDocument()
    expect(screen.getByText('支付网关')).toBeInTheDocument()
    expect(screen.getByText(/当前有 3 个仓库挂载此模板/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '确认归档' }))
    await waitFor(() => expect(archive).toHaveBeenCalledWith('rtpl_k2f9a1'))
  })

  it('edits an existing template and saves a new revision', async () => {
    renderPage()
    vi.spyOn(adminApi, 'getReviewTemplate').mockResolvedValue(tenantDetail)
    const update = vi.spyOn(adminApi, 'updateReviewTemplate').mockResolvedValue(tenantDetail)

    const row = (await screen.findByText('Go 服务审查')).closest('tr')!
    fireEvent.click(within(row).getByRole('button', { name: /编\s*辑/ }))

    const name = await screen.findByLabelText('模板名称')
    await waitFor(() => expect(name).toHaveValue('Go 服务审查'))
    fireEvent.change(name, { target: { value: 'Go 服务审查 v4' } })
    fireEvent.change(screen.getByLabelText('模板正文'), { target: { value: '# 新正文\n' } })
    expect(screen.getByText(/合计 \d+ 字符/)).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '保存为新版本' }))
    await waitFor(() => expect(update).toHaveBeenCalledWith('rtpl_k2f9a1', expect.objectContaining({
      base_revision: 3,
      name: 'Go 服务审查 v4',
      files: [
        { path: 'SKILL.md', content: '# 新正文\n' },
        { path: 'reference/checklist.md', content: '# 清单' },
      ],
    })))
  })

  it('keeps the editor draft and open modal across a language change', async () => {
    renderPage()
    vi.spyOn(adminApi, 'getReviewTemplate').mockResolvedValue(tenantDetail)

    const row = (await screen.findByText('Go 服务审查')).closest('tr')!
    fireEvent.click(within(row).getByRole('button', { name: /编\s*辑/ }))

    const name = await screen.findByLabelText('模板名称')
    await waitFor(() => expect(name).toHaveValue('Go 服务审查'))
    fireEvent.change(screen.getByLabelText('文件路径'), { target: { value: 'reference/renamed.md' } })
    fireEvent.change(screen.getByLabelText('模板正文'), { target: { value: '# 合成正文\n' } })

    await act(async () => {
      await setLocale('en')
    })

    expect(screen.getByText(/Edit template · Go 服务审查/)).toBeInTheDocument()
    expect(screen.getByLabelText('Template name')).toHaveValue('Go 服务审查')
    expect(screen.getByLabelText('File path')).toHaveValue('reference/renamed.md')
    expect(screen.getByLabelText('Template body')).toHaveValue('# 合成正文\n')
  })

  it('creates a new template with the entry file', async () => {
    renderPage([])
    const create = vi.spyOn(adminApi, 'createReviewTemplate').mockResolvedValue(tenantDetail)

    fireEvent.click(await screen.findByRole('button', { name: /新建模板/ }))
    const name = await screen.findByLabelText('模板名称')
    fireEvent.change(name, { target: { value: '新模板' } })
    fireEvent.change(screen.getByLabelText('模板正文'), { target: { value: '# 入口\n' } })
    fireEvent.click(screen.getByRole('button', { name: '保存为新版本' }))

    await waitFor(() => expect(create).toHaveBeenCalledWith({
      name: '新模板',
      description: '',
      files: [{ path: 'SKILL.md', content: '# 入口\n' }],
    }))
  })

  it('duplicates a builtin template into a tenant copy', async () => {
    renderPage()
    const duplicate = vi.spyOn(adminApi, 'duplicateReviewTemplate').mockResolvedValue(tenantDetail)

    const row = (await screen.findByText('Go 语言代码审查样例')).closest('tr')!
    fireEvent.click(within(row).getByRole('button', { name: /另\s*存/ }))
    const name = await screen.findByDisplayValue('Go 语言代码审查样例（副本）')
    fireEvent.change(name, { target: { value: '我的 Go 审查' } })
    fireEvent.click(screen.getByRole('button', { name: '创建副本' }))

    await waitFor(() => expect(duplicate).toHaveBeenCalledWith('builtin:go-code-review', '我的 Go 审查'))
    expect(screen.queryByText(/复制当前版本的文件内容/)).not.toBeInTheDocument()
  })

  it('imports a folder, strips the common top level and reports skips', async () => {
    renderPage([])
    fireEvent.click(await screen.findByRole('button', { name: /新建模板/ }))
    const input = screen.getByLabelText('导入模板文件夹')
    fireEvent.change(input, {
      target: {
        files: [
          folderFile('pkg/SKILL.md', '# 入口\n'),
          folderFile('pkg/reference/guide.md', '# 指南\n'),
          folderFile('pkg/.hidden.md', 'hidden'),
        ],
      },
    })

    expect(await screen.findByText('已导入 2 个文件，跳过 1 个：pkg/.hidden.md')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'SKILL.md' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'reference/guide.md' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '.hidden.md' })).not.toBeInTheDocument()
  })

  it('imports a skill folder with references, agents and scripts', async () => {
    renderPage([])
    fireEvent.click(await screen.findByRole('button', { name: /新建模板/ }))
    const input = screen.getByLabelText('导入模板文件夹')
    fireEvent.change(input, {
      target: {
        files: [
          folderFile('robustness-review/SKILL.md', '# 入口\n'),
          folderFile('robustness-review/references/chain-tracing.md', '# 链路\n'),
          folderFile('robustness-review/agents/openai.yaml', 'interface: {}\n'),
          folderFile('robustness-review/scripts/run.sh', 'echo hi\n'),
        ],
      },
    })

    expect(await screen.findByText('已导入 4 个文件')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'SKILL.md' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'agents/openai.yaml' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'references/chain-tracing.md' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'scripts/run.sh' })).toBeInTheDocument()
  })

  it('rejects a folder without SKILL.md', async () => {
    renderPage([])
    fireEvent.click(await screen.findByRole('button', { name: /新建模板/ }))
    const input = screen.getByLabelText('导入模板文件夹')
    fireEvent.change(input, {
      target: { files: [folderFile('pkg/notes.md', '# 笔记\n')] },
    })

    expect(await screen.findByText('未在根目录或第一层目录中找到 SKILL.md')).toBeInTheDocument()
  })

  it('keeps the current draft when an imported file exceeds the size limit', async () => {
    renderPage()
    vi.spyOn(adminApi, 'getReviewTemplate').mockResolvedValue(tenantDetail)

    const row = (await screen.findByText('Go 服务审查')).closest('tr')!
    fireEvent.click(within(row).getByRole('button', { name: /编\s*辑/ }))
    const name = await screen.findByLabelText('模板名称')
    await waitFor(() => expect(name).toHaveValue('Go 服务审查'))

    const input = screen.getByLabelText('导入模板文件夹')
    fireEvent.change(input, {
      target: {
        files: [
          folderFile('pkg/SKILL.md', '# 入口\n'),
          folderFile('pkg/big.md', 'a'.repeat((1 << 20) + 1)),
        ],
      },
    })

    expect(await screen.findByText(/超过 1 MiB 上限/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'SKILL.md' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'reference/checklist.md' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'big.md' })).not.toBeInTheDocument()
  })

  it('imports a .zip archive and strips a single wrapper folder', async () => {
    renderPage([])
    fireEvent.click(await screen.findByRole('button', { name: /新建模板/ }))
    const input = screen.getByLabelText('导入压缩包')
    fireEvent.change(input, {
      target: {
        files: [archiveFile({
          'go-review/SKILL.md': '# 入口\n',
          'go-review/reference/guide.md': '# 指南\n',
        })],
      },
    })

    expect(await screen.findByText('已导入 2 个文件')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'SKILL.md' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'reference/guide.md' })).toBeInTheDocument()
  })

  it('rejects a .zip archive whose bytes are not a zip', async () => {
    renderPage([])
    fireEvent.click(await screen.findByRole('button', { name: /新建模板/ }))
    const input = screen.getByLabelText('导入压缩包')
    fireEvent.change(input, {
      target: { files: [new File(['not a zip'], 'template.zip', { type: 'application/zip' })] },
    })

    expect(await screen.findByText('文件内容不是有效的 ZIP 压缩包')).toBeInTheDocument()
    expect(screen.queryByText(/已导入/)).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'SKILL.md' })).toBeInTheDocument()
  })

  it('previews the rendered pointer and usage estimate', async () => {
    renderPage()
    vi.spyOn(adminApi, 'previewReviewTemplate').mockResolvedValue({
      pointer: '审查方法模板：\n- 入口：review-skills/go-service-k2f9a1/SKILL.md',
      files: [{ path: 'review-skills/go-service-k2f9a1/SKILL.md', bytes: 120 }],
      code_points: 3214,
      code_points_warn: false,
    })

    const row = (await screen.findByText('Go 服务审查')).closest('tr')!
    fireEvent.click(within(row).getByRole('button', { name: /预\s*览/ }))

    expect(await screen.findByText(/审查方法模板/)).toBeInTheDocument()
    expect(screen.getByText('内容用量 3214 字符')).toBeInTheDocument()
    expect(screen.queryByText(/以下内容会插入提示词/)).not.toBeInTheDocument()
  })

  it('keeps the table mounted with a spinner on first load', async () => {
    vi.spyOn(adminApi, 'listReviewTemplates').mockImplementationOnce(() => new Promise(() => {}))
    render(<MemoryRouter><ReviewTemplatesPage /></MemoryRouter>)
    await waitFor(() => expect(document.querySelector('.table-panel .ant-spin-spinning')).toBeInTheDocument())
    expect(document.querySelector('.state-box')).toBeNull()
    expect(screen.queryByLabelText('正在加载')).not.toBeInTheDocument()
  })

  it('keeps old rows and shows an error when refreshing the list after archive fails', async () => {
    let rejectSecond: ((reason: Error) => void) | undefined
    const list = vi.spyOn(adminApi, 'listReviewTemplates')
      .mockResolvedValueOnce({ items: summaries })
      .mockImplementationOnce(() => new Promise((_, reject) => { rejectSecond = reject }))
    vi.spyOn(adminApi, 'reviewTemplateRepositories').mockResolvedValue({ items: [] })
    vi.spyOn(adminApi, 'archiveReviewTemplate').mockResolvedValue(tenantDetail)
    render(<MemoryRouter><ReviewTemplatesPage /></MemoryRouter>)

    const row = (await screen.findByText('Go 服务审查')).closest('tr')!
    fireEvent.click(within(row).getByRole('button', { name: /归\s*档/ }))
    await screen.findByText(/当前有 3 个仓库挂载此模板/)
    fireEvent.click(screen.getByRole('button', { name: '确认归档' }))
    await waitFor(() => expect(list).toHaveBeenCalledTimes(2))
    expect(screen.getByText('Go 服务审查')).toBeInTheDocument()
    await waitFor(() => expect(document.querySelector('.table-panel .ant-spin-spinning')).toBeInTheDocument())
    expect(screen.queryByLabelText('正在加载')).not.toBeInTheDocument()

    await act(async () => {
      rejectSecond?.(new Error('模板刷新失败'))
    })
    expect(await screen.findByText('数据加载失败')).toBeInTheDocument()
    expect(screen.getByText('Go 服务审查')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '重新加载' })).toBeInTheDocument()
  })

  it('stacks the pointer preview above the editor when opened from the editor', async () => {
    renderPage()
    vi.spyOn(adminApi, 'getReviewTemplate').mockResolvedValue(tenantDetail)
    vi.spyOn(adminApi, 'previewReviewTemplate').mockResolvedValue({
      pointer: '审查方法模板：\n- 入口：review-skills/go-service-k2f9a1/SKILL.md',
      files: [{ path: 'review-skills/go-service-k2f9a1/SKILL.md', bytes: 120 }],
      code_points: 3214,
      code_points_warn: false,
    })

    const row = (await screen.findByText('Go 服务审查')).closest('tr')!
    fireEvent.click(within(row).getByRole('button', { name: /预\s*览/ }))
    expect(await screen.findByText(/审查方法模板/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /关\s*闭/ }))

    fireEvent.click(within(row).getByRole('button', { name: /编\s*辑/ }))
    const name = await screen.findByLabelText('模板名称')
    await waitFor(() => expect(name).toHaveValue('Go 服务审查'))
    fireEvent.click(screen.getByRole('button', { name: '预览指针' }))
    expect(await screen.findByText(/审查方法模板/)).toBeInTheDocument()

    const previewWrap = screen.getByText(/预览 · Go 服务审查/).closest('.ant-modal-wrap') as HTMLElement
    const editWrap = screen.getByText(/编辑模板 · Go 服务审查/).closest('.ant-modal-wrap') as HTMLElement
    const previewZIndex = Number(previewWrap.style.zIndex)
    const editZIndex = Number(editWrap.style.zIndex)
    const previewAfterEdit = Boolean(editWrap.compareDocumentPosition(previewWrap) & Node.DOCUMENT_POSITION_FOLLOWING)
    expect(previewZIndex > editZIndex || (previewZIndex === editZIndex && previewAfterEdit)).toBe(true)
  })
})
