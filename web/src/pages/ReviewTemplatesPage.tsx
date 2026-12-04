import { useRef, useState, type ChangeEvent } from 'react'
import { Button, Form, Input, Modal, Space, Table, Tag, message } from 'antd'
import { PlusOutlined } from '@ant-design/icons'

import { adminApi, AdminApiError } from '../api/client'
import type {
  ReviewTemplateDetail,
  ReviewTemplateFile,
  ReviewTemplateMountedRepository,
  ReviewTemplatePreview,
  ReviewTemplateSummary,
} from '../api/types'
import { ErrorState, LoadingState } from '../components/PageState'
import { PageHeading } from '../components/PageHeading'
import { useRemote } from '../hooks/useRemote'
import {
  compareTemplatePaths,
  readTemplateArchive,
  singleTopLevelPrefix,
  type TemplateImportResult,
} from './reviewTemplateImport'

type EditorDraft = {
  templateID: string
  name: string
  description: string
  baseRevision: number
  files: ReviewTemplateFile[]
}

const codePointCount = (value: string) => [...value].length

const totalCodePoints = (files: ReviewTemplateFile[]) => codePointCount(files.map((file) => file.content).join(''))

function emptyDraft(): EditorDraft {
  return {
    templateID: '',
    name: '',
    description: '',
    baseRevision: 0,
    files: [{ path: 'SKILL.md', content: '# 审查方法\n\n' }],
  }
}

function draftFromDetail(detail: ReviewTemplateDetail): EditorDraft {
  return {
    templateID: detail.template_id,
    name: detail.name,
    description: detail.description,
    baseRevision: detail.current_revision,
    files: detail.files.length > 0 ? detail.files : [{ path: 'SKILL.md', content: '' }],
  }
}

function formatTime(value?: string) {
  if (!value) return '—'
  const parsed = new Date(value)
  if (Number.isNaN(parsed.getTime())) return '—'
  return parsed.toLocaleString('zh-CN', { hour12: false })
}

function templateSourceLabel(source: string) {
  return source === 'builtin' ? '内置' : '自建'
}

export function ReviewTemplatesPage() {
  const templates = useRemote(() => adminApi.listReviewTemplates(), [])
  const [draft, setDraft] = useState<EditorDraft>()
  const [activeFile, setActiveFile] = useState(0)
  const [newFilePath, setNewFilePath] = useState('reference/')
  const [importSummary, setImportSummary] = useState<{ imported: number; skipped: string[] }>()
  const folderInputRef = useRef<HTMLInputElement | null>(null)
  const archiveInputRef = useRef<HTMLInputElement | null>(null)
  const [saving, setSaving] = useState(false)
  const [preview, setPreview] = useState<ReviewTemplatePreview>()
  const [previewTitle, setPreviewTitle] = useState('')
  const [archiveTarget, setArchiveTarget] = useState<ReviewTemplateSummary>()
  const [archiveRows, setArchiveRows] = useState<ReviewTemplateMountedRepository[]>()
  const [archiveLoading, setArchiveLoading] = useState(false)
  const [archiving, setArchiving] = useState(false)
  const [duplicateTarget, setDuplicateTarget] = useState<ReviewTemplateSummary>()
  const [duplicateName, setDuplicateName] = useState('')
  const [duplicating, setDuplicating] = useState(false)

  const totalCount = draft ? totalCodePoints(draft.files) : 0
  const currentFile = draft?.files[activeFile]

  const openCreate = () => {
    setDraft(emptyDraft())
    setActiveFile(0)
    setNewFilePath('reference/')
    setImportSummary(undefined)
  }

  const openEdit = async (summary: ReviewTemplateSummary) => {
    try {
      const detail = await adminApi.getReviewTemplate(summary.template_id)
      setDraft(draftFromDetail(detail))
      setActiveFile(0)
      setNewFilePath('reference/')
      setImportSummary(undefined)
    } catch (error) {
      message.error(error instanceof Error ? error.message : '读取模板失败')
    }
  }

  const applyImport = (result: TemplateImportResult) => {
    if (result.files.length > 0) {
      setDraft((current) => current ? { ...current, files: result.files } : current)
      setActiveFile(0)
    }
    setImportSummary({ imported: result.files.length, skipped: result.skipped })
  }

  const importFolder = async (event: ChangeEvent<HTMLInputElement>) => {
    const input = event.currentTarget
    const selected = Array.from(input.files ?? [])
    input.value = ''
    if (selected.length === 0) return
    const relativePath = (file: File) => (file as File & { webkitRelativePath?: string }).webkitRelativePath || file.name
    const prefix = singleTopLevelPrefix(selected.map(relativePath))
    const imported: ReviewTemplateFile[] = []
    const skipped: string[] = []
    for (const file of selected) {
      const path = relativePath(file).slice(prefix.length)
      if (!path || path.split('/').some((segment) => segment === '' || segment.startsWith('.'))) {
        skipped.push(path || file.name)
        continue
      }
      try {
        const content = new TextDecoder('utf-8', { fatal: true }).decode(await file.arrayBuffer())
        imported.push({ path, content })
      } catch {
        skipped.push(path)
      }
    }
    imported.sort((left, right) => compareTemplatePaths(left.path, right.path))
    applyImport({ files: imported, skipped })
  }

  const importArchive = async (event: ChangeEvent<HTMLInputElement>) => {
    const input = event.currentTarget
    const [file] = Array.from(input.files ?? [])
    input.value = ''
    if (!file) return
    try {
      applyImport(await readTemplateArchive(file))
    } catch (error) {
      message.error(error instanceof Error ? error.message : '读取压缩包失败')
    }
  }

  const updateFile = (index: number, patch: Partial<ReviewTemplateFile>) => {
    setDraft((current) => current ? {
      ...current,
      files: current.files.map((file, position) => position === index ? { ...file, ...patch } : file),
    } : current)
  }

  const addFile = () => {
    const path = newFilePath.trim()
    if (!path) {
      message.error('请输入文件路径')
      return
    }
    if (draft?.files.some((file) => file.path === path)) {
      message.error('文件路径已存在')
      return
    }
    setDraft((current) => current ? { ...current, files: [...current.files, { path, content: '' }] } : current)
    setActiveFile((current) => (draft ? draft.files.length : 0))
    setNewFilePath('reference/')
  }

  const removeFile = () => {
    if (!draft || draft.files.length <= 1) return
    if (currentFile?.path === 'SKILL.md') {
      message.error('入口文件 SKILL.md 不能删除')
      return
    }
    setDraft({ ...draft, files: draft.files.filter((_, index) => index !== activeFile) })
    setActiveFile((current) => Math.max(0, current - 1))
  }

  const save = async () => {
    if (!draft) return
    if (!draft.name.trim()) {
      message.error('请输入模板名称')
      return
    }
    setSaving(true)
    try {
      if (draft.templateID) {
        await adminApi.updateReviewTemplate(draft.templateID, {
          base_revision: draft.baseRevision,
          name: draft.name.trim(),
          description: draft.description,
          files: draft.files,
        })
        message.success('已保存新版本')
      } else {
        await adminApi.createReviewTemplate({
          name: draft.name.trim(),
          description: draft.description,
          files: draft.files,
        })
        message.success('模板已创建')
      }
      setDraft(undefined)
      templates.reload()
    } catch (error) {
      const conflict = error instanceof AdminApiError && error.code === 'revision_conflict'
      message.error(conflict ? '模板已被其他管理员更新，请关闭后重新打开编辑' : (error instanceof Error ? error.message : '保存失败'))
    } finally {
      setSaving(false)
    }
  }

  const openPreview = async (templateID: string, name: string) => {
    try {
      const result = await adminApi.previewReviewTemplate(templateID)
      setPreview(result)
      setPreviewTitle(name)
    } catch (error) {
      message.error(error instanceof Error ? error.message : '预览失败')
    }
  }

  const previewDraft = () => {
    if (!draft?.templateID) {
      message.info('新模板保存后才能预览指针块')
      return
    }
    void openPreview(draft.templateID, draft.name)
  }

  const openArchive = async (summary: ReviewTemplateSummary) => {
    setArchiveTarget(summary)
    setArchiveRows(undefined)
    setArchiveLoading(true)
    try {
      const result = await adminApi.reviewTemplateRepositories(summary.template_id)
      setArchiveRows(result.items)
    } catch (error) {
      message.error(error instanceof Error ? error.message : '读取挂载明细失败')
    } finally {
      setArchiveLoading(false)
    }
  }

  const confirmArchive = async () => {
    if (!archiveTarget) return
    setArchiving(true)
    try {
      await adminApi.archiveReviewTemplate(archiveTarget.template_id)
      message.success('模板已归档')
      setArchiveTarget(undefined)
      templates.reload()
    } catch (error) {
      message.error(error instanceof Error ? error.message : '归档失败')
    } finally {
      setArchiving(false)
    }
  }

  const restore = (summary: ReviewTemplateSummary) => {
    Modal.confirm({
      title: '恢复该模板？',
      content: '恢复后，仍挂着本模板的仓库从下一次新 Run 起可以再次使用；既有 Run 的决定与快照不变。',
      okText: '恢复',
      cancelText: '取消',
      onOk: async () => {
        try {
          await adminApi.restoreReviewTemplate(summary.template_id)
          message.success('模板已恢复')
          templates.reload()
        } catch (error) {
          message.error(error instanceof Error ? error.message : '恢复失败')
        }
      },
    })
  }

  const openDuplicate = (summary: ReviewTemplateSummary) => {
    setDuplicateTarget(summary)
    setDuplicateName(`${summary.name}（副本）`)
  }

  const confirmDuplicate = async () => {
    if (!duplicateTarget || !duplicateName.trim()) {
      message.error('请输入副本名称')
      return
    }
    setDuplicating(true)
    try {
      await adminApi.duplicateReviewTemplate(duplicateTarget.template_id, duplicateName.trim())
      message.success('副本已创建')
      setDuplicateTarget(undefined)
      templates.reload()
    } catch (error) {
      message.error(error instanceof Error ? error.message : '另存失败')
    } finally {
      setDuplicating(false)
    }
  }

  const editorFooter = (
    <Space>
      <Button onClick={() => setDraft(undefined)}>取消</Button>
      <Button onClick={previewDraft}>预览指针</Button>
      <Button type="primary" loading={saving} onClick={save}>保存为新版本</Button>
    </Space>
  )

  return (
    <div>
      <PageHeading
        eyebrow="审查配置"
        title="审查模板"
        action={<Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>新建模板</Button>}
      />
      <section className="surface-panel table-panel">
        {templates.loading ? <LoadingState /> : templates.error ? <ErrorState error={templates.error} onRetry={templates.reload} /> : (
          <Table<ReviewTemplateSummary>
            rowKey="template_id"
            size="middle"
            tableLayout="fixed"
            scroll={{ x: 1080 }}
            pagination={false}
            dataSource={templates.data?.items ?? []}
            columns={[
              {
                title: '名称', width: 260,
                render: (_, row) => <div><strong>{row.name}</strong><small className="table-secondary mono">{row.template_id}</small></div>,
              },
              { title: '来源', width: 90, render: (_, row) => <Tag color={row.source === 'builtin' ? 'blue' : undefined}>{templateSourceLabel(row.source)}</Tag> },
              { title: '状态', width: 90, render: (_, row) => <Tag color={row.status === 'published' ? 'success' : 'warning'}>{row.status === 'published' ? '已发布' : '已归档'}</Tag> },
              { title: '当前版本', width: 90, render: (_, row) => `v${row.current_revision}` },
              { title: '更新时间', width: 150, render: (_, row) => <span className="muted-copy">{formatTime(row.updated_at)}</span> },
              {
                title: '本组织挂载', width: 150,
                render: (_, row) => row.status === 'archived' && row.mounted_repository_count > 0
                  ? <Tag color="warning">仍有 {row.mounted_repository_count} 个仓库挂载</Tag>
                  : `${row.mounted_repository_count} 个仓库`,
              },
              {
                title: '操作', width: 250, fixed: 'right',
                render: (_, row) => <Space wrap size={4}>
                  {row.source === 'tenant' && row.status === 'published' ? <Button size="small" onClick={() => void openEdit(row)}>编辑</Button> : null}
                  <Button size="small" onClick={() => void openPreview(row.template_id, row.name)}>预览</Button>
                  {row.source === 'tenant' && row.status === 'published' ? <Button size="small" onClick={() => void openArchive(row)}>归档</Button> : null}
                  {row.source === 'tenant' && row.status === 'archived' ? <Button size="small" onClick={() => restore(row)}>恢复</Button> : null}
                  {row.status === 'archived' ? <Button size="small" onClick={() => void openArchive(row)}>查看挂载</Button> : null}
                  <Button size="small" onClick={() => openDuplicate(row)}>另存</Button>
                </Space>,
              },
            ]}
          />
        )}
      </section>

      <Modal
        title={draft?.templateID ? `编辑模板 · ${draft.name || '未命名'}` : '新建模板'}
        open={draft !== undefined}
        onCancel={() => setDraft(undefined)}
        footer={editorFooter}
        width={1040}
        destroyOnClose
      >
        {draft ? <div>
          <Form layout="vertical" className="review-template-meta">
            <Form.Item label="模板名称" htmlFor="review-template-name" required><Input id="review-template-name" value={draft.name} maxLength={256} onChange={(event) => setDraft({ ...draft, name: event.target.value })} /></Form.Item>
            <Form.Item label="说明" htmlFor="review-template-description"><Input id="review-template-description" value={draft.description} maxLength={2000} onChange={(event) => setDraft({ ...draft, description: event.target.value })} /></Form.Item>
          </Form>
          <div className="review-template-editor">
            <aside className="review-template-files">
              <div className="review-template-files-title">文件</div>
              <Button size="small" onClick={() => folderInputRef.current?.click()}>导入文件夹</Button>
              <Button size="small" onClick={() => archiveInputRef.current?.click()}>导入压缩包</Button>
              <input
                ref={(node) => {
                  folderInputRef.current = node
                  if (node) {
                    node.setAttribute('webkitdirectory', '')
                    node.setAttribute('directory', '')
                  }
                }}
                type="file"
                multiple
                hidden
                aria-label="导入模板文件夹"
                onChange={(event) => void importFolder(event)}
              />
              <input
                ref={archiveInputRef}
                type="file"
                hidden
                accept=".zip,application/zip"
                aria-label="导入压缩包"
                onChange={(event) => void importArchive(event)}
              />
              {importSummary ? <div className="muted-copy">已导入 {importSummary.imported} 个文件{importSummary.skipped.length > 0 ? `，跳过 ${importSummary.skipped.length} 个：${importSummary.skipped.slice(0, 3).join('、')}${importSummary.skipped.length > 3 ? ' 等' : ''}` : ''}</div> : null}
              {draft.files.map((file, index) => (
                <button
                  key={`${file.path}-${index}`}
                  type="button"
                  className={`review-template-file${index === activeFile ? ' is-active' : ''}`}
                  onClick={() => setActiveFile(index)}
                >
                  {file.path || '（未命名文件）'}
                </button>
              ))}
              <div className="review-template-add-file">
                <Input size="small" value={newFilePath} onChange={(event) => setNewFilePath(event.target.value)} placeholder="reference/new.md" />
                <Button size="small" onClick={addFile}>添加</Button>
              </div>
            </aside>
            <div className="review-template-code">
              <Input
                addonBefore="路径"
                aria-label="文件路径"
                value={currentFile?.path ?? ''}
                onChange={(event) => updateFile(activeFile, { path: event.target.value })}
                className="mono"
              />
              <Input.TextArea
                className="review-template-textarea"
                aria-label="模板正文"
                value={currentFile?.content ?? ''}
                onChange={(event) => updateFile(activeFile, { content: event.target.value })}
                autoSize={{ minRows: 16, maxRows: 24 }}
              />
              <div className={`review-template-counter${totalCount > 100000 ? ' is-warn' : ''}`}>
                <span>当前文件 {codePointCount(currentFile?.content ?? '')} 字符 · 合计 {totalCount} 字符</span>
                <span>{totalCount > 200000 ? '已超过 200,000 上限' : '提醒线 100,000 · 上限 200,000'}</span>
              </div>
              <Space>
                <Button size="small" danger disabled={draft.files.length <= 1 || currentFile?.path === 'SKILL.md'} onClick={removeFile}>删除当前文件</Button>
              </Space>
            </div>
          </div>
        </div> : null}
      </Modal>

      <Modal
        title={`归档模板 · ${archiveTarget?.name ?? ''}`}
        open={archiveTarget !== undefined}
        onCancel={() => setArchiveTarget(undefined)}
        footer={<Space>
          <Button onClick={() => setArchiveTarget(undefined)}>关闭</Button>
          {archiveTarget?.status === 'published' ? <Button danger loading={archiving} onClick={confirmArchive}>确认归档</Button> : null}
        </Space>}
        width={720}
      >
        <p>归档后可随时恢复。归档不会解除已有挂载；这些仓库在新的 Reviewer Run 中会回退到通用审查，并在 Run 上记录原因。</p>
        {archiveTarget && archiveTarget.mounted_repository_count > 0 ? (
          <p><Tag color="warning">当前有 {archiveTarget.mounted_repository_count} 个仓库挂载此模板</Tag></p>
        ) : null}
        {archiveLoading ? <LoadingState /> : (
          <Table<ReviewTemplateMountedRepository>
            rowKey="repository_id"
            size="small"
            pagination={false}
            dataSource={archiveRows ?? []}
            locale={{ emptyText: '没有仓库挂载此模板' }}
            columns={[
              { title: '仓库', dataIndex: 'display_name' },
              { title: '路径', dataIndex: 'path_with_namespace', render: (value: string) => <span className="mono">{value}</span> },
            ]}
          />
        )}
        <p className="form-note">归档确认列的是打开弹窗时的挂载情况；其他管理员此后的并发编辑不在此承诺内。归档本身不会批量解绑。</p>
      </Modal>

      <Modal
        title={`预览 · ${previewTitle}`}
        open={preview !== undefined}
        onCancel={() => setPreview(undefined)}
        footer={<Button type="primary" onClick={() => setPreview(undefined)}>关闭</Button>}
        width={760}
      >
        {preview ? <div>
          <pre className="review-template-preview">{preview.pointer}</pre>
          <div className="review-template-usage">
            <span>内容用量 {preview.code_points} 字符{preview.code_points_warn ? '（超过提醒线）' : ''}</span>
            <span>文件 {preview.files.length} 个</span>
          </div>
          <ul className="review-template-preview-files">
            {preview.files.map((file) => <li key={file.path}><span className="mono">{file.path}</span><span>{file.bytes} bytes</span></li>)}
          </ul>
        </div> : null}
      </Modal>

      <Modal
        title="另存为租户副本"
        open={duplicateTarget !== undefined}
        onCancel={() => setDuplicateTarget(undefined)}
        onOk={confirmDuplicate}
        okText="创建副本"
        cancelText="取消"
        confirmLoading={duplicating}
        width={520}
      >
        <Input value={duplicateName} maxLength={256} onChange={(event) => setDuplicateName(event.target.value)} />
      </Modal>
    </div>
  )
}
