import { useRef, useState, type ChangeEvent } from 'react'
import { Button, Form, Input, Modal, Space, Table, Tag } from 'antd'
import { PlusOutlined } from '@ant-design/icons'
import { useTranslation } from 'react-i18next'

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
import { uiText, useAppLocale } from '../i18n'
import { formatDateTime } from '../i18n/format'
import { displayRequestError } from '../i18n/requestError'
import {
  readTemplateArchive,
  readTemplateFolder,
  type TemplateImportResult,
} from './reviewTemplateImport'
import { feedback } from '../ui/feedback'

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

export function ReviewTemplatesPage() {
  const { t } = useTranslation()
  const { locale } = useAppLocale()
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
      feedback.message.error(displayRequestError(error, 'reviewTemplates:loadTemplateFailed'))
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
    try {
      applyImport(await readTemplateFolder(selected, relativePath))
    } catch (error) {
      feedback.message.error(error instanceof Error ? error.message : uiText('reviewTemplates:folderFailed'))
    }
  }

  const importArchive = async (event: ChangeEvent<HTMLInputElement>) => {
    const input = event.currentTarget
    const [file] = Array.from(input.files ?? [])
    input.value = ''
    if (!file) return
    try {
      applyImport(await readTemplateArchive(file))
    } catch (error) {
      feedback.message.error(error instanceof Error ? error.message : uiText('reviewTemplates:archiveFailed'))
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
      feedback.message.error(uiText('reviewTemplates:pathRequired'))
      return
    }
    if (draft?.files.some((file) => file.path === path)) {
      feedback.message.error(uiText('reviewTemplates:pathExists'))
      return
    }
    setDraft((current) => current ? { ...current, files: [...current.files, { path, content: '' }] } : current)
    setActiveFile((current) => (draft ? draft.files.length : 0))
    setNewFilePath('reference/')
  }

  const removeFile = () => {
    if (!draft || draft.files.length <= 1) return
    if (currentFile?.path === 'SKILL.md') {
      feedback.message.error(uiText('reviewTemplates:entryCannotDelete'))
      return
    }
    setDraft({ ...draft, files: draft.files.filter((_, index) => index !== activeFile) })
    setActiveFile((current) => Math.max(0, current - 1))
  }

  const save = async () => {
    if (!draft) return
    if (!draft.name.trim()) {
      feedback.message.error(uiText('reviewTemplates:nameRequired'))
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
        feedback.message.success(uiText('reviewTemplates:saved'))
      } else {
        await adminApi.createReviewTemplate({
          name: draft.name.trim(),
          description: draft.description,
          files: draft.files,
        })
        feedback.message.success(uiText('reviewTemplates:created'))
      }
      setDraft(undefined)
      templates.reload()
    } catch (error) {
      const conflict = error instanceof AdminApiError && error.code === 'revision_conflict'
      feedback.message.error(conflict ? uiText('reviewTemplates:conflict') : displayRequestError(error, 'reviewTemplates:saveFailed'))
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
      feedback.message.error(displayRequestError(error, 'reviewTemplates:previewFailed'))
    }
  }

  const previewDraft = () => {
    if (!draft?.templateID) {
      feedback.message.info(uiText('reviewTemplates:previewAfterSave'))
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
      feedback.message.error(displayRequestError(error, 'reviewTemplates:mountDetailFailed'))
    } finally {
      setArchiveLoading(false)
    }
  }

  const confirmArchive = async () => {
    if (!archiveTarget) return
    setArchiving(true)
    try {
      await adminApi.archiveReviewTemplate(archiveTarget.template_id)
      feedback.message.success(uiText('reviewTemplates:archived'))
      setArchiveTarget(undefined)
      templates.reload()
    } catch (error) {
      feedback.message.error(displayRequestError(error, 'reviewTemplates:archiveFailed'))
    } finally {
      setArchiving(false)
    }
  }

  const restore = (summary: ReviewTemplateSummary) => {
    feedback.modal.confirm({
      title: t('reviewTemplates:restoreTitle'),
      content: t('reviewTemplates:restoreBody'),
      okText: t('reviewTemplates:restore'),
      cancelText: t('reviewTemplates:cancel'),
      onOk: async () => {
        try {
          await adminApi.restoreReviewTemplate(summary.template_id)
          feedback.message.success(uiText('reviewTemplates:restored'))
          templates.reload()
        } catch (error) {
          feedback.message.error(displayRequestError(error, 'reviewTemplates:restoreFailed'))
        }
      },
    })
  }

  const openDuplicate = (summary: ReviewTemplateSummary) => {
    setDuplicateTarget(summary)
    setDuplicateName(t('reviewTemplates:duplicateName', { name: summary.name }))
  }

  const confirmDuplicate = async () => {
    if (!duplicateTarget || !duplicateName.trim()) {
      feedback.message.error(uiText('reviewTemplates:duplicateNameRequired'))
      return
    }
    setDuplicating(true)
    try {
      await adminApi.duplicateReviewTemplate(duplicateTarget.template_id, duplicateName.trim())
      feedback.message.success(uiText('reviewTemplates:duplicated'))
      setDuplicateTarget(undefined)
      templates.reload()
    } catch (error) {
      feedback.message.error(displayRequestError(error, 'reviewTemplates:duplicateFailed'))
    } finally {
      setDuplicating(false)
    }
  }

  const editorFooter = (
    <Space>
      <Button onClick={() => setDraft(undefined)}>{t('reviewTemplates:cancel')}</Button>
      <Button onClick={previewDraft}>{t('reviewTemplates:previewPointer')}</Button>
      <Button type="primary" loading={saving} onClick={save}>{t('reviewTemplates:saveVersion')}</Button>
    </Space>
  )

  return (
    <div>
      <PageHeading
        eyebrow={t('reviewTemplates:headingEyebrow')}
        title={t('reviewTemplates:headingTitle')}
        action={<Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>{t('reviewTemplates:newTemplate')}</Button>}
      />
      <section className="surface-panel table-panel">
        {templates.error && !templates.data ? <ErrorState error={templates.error} onRetry={templates.reload} /> : (
          <>
            {templates.error ? <div className="mb-3"><ErrorState error={templates.error} onRetry={templates.reload} /></div> : null}
            <Table<ReviewTemplateSummary>
            rowKey="template_id"
            size="middle"
            tableLayout="fixed"
            scroll={{ x: 1080 }}
            pagination={false}
            loading={templates.loading}
            dataSource={templates.data?.items ?? []}
            columns={[
              {
                title: t('reviewTemplates:name'), width: 260,
                render: (_, row) => <div><strong>{row.name}</strong><small className="table-secondary mono">{row.template_id}</small></div>,
              },
              { title: t('reviewTemplates:source'), width: 90, render: (_, row) => <Tag color={row.source === 'builtin' ? 'blue' : undefined}>{row.source === 'builtin' ? t('reviewTemplates:builtin') : t('reviewTemplates:tenant')}</Tag> },
              { title: t('reviewTemplates:status'), width: 90, render: (_, row) => <Tag color={row.status === 'published' ? 'success' : 'warning'}>{row.status === 'published' ? t('reviewTemplates:published') : t('reviewTemplates:archivedStatus')}</Tag> },
              { title: t('reviewTemplates:currentVersion'), width: 90, render: (_, row) => `v${row.current_revision}` },
              { title: t('reviewTemplates:updatedAt'), width: 150, render: (_, row) => <span className="muted-copy">{formatDateTime(row.updated_at, locale)}</span> },
              {
                title: t('reviewTemplates:mounted'), width: 150,
                render: (_, row) => row.status === 'archived' && row.mounted_repository_count > 0
                  ? <Tag color="warning">{t('reviewTemplates:mountedActive', { count: row.mounted_repository_count })}</Tag>
                  : t('reviewTemplates:mountedCount', { count: row.mounted_repository_count }),
              },
              {
                title: t('reviewTemplates:actions'), width: 250, fixed: 'right',
                render: (_, row) => <Space wrap size={4}>
                  {row.source === 'tenant' && row.status === 'published' ? <Button size="small" onClick={() => void openEdit(row)}>{t('reviewTemplates:edit')}</Button> : null}
                  <Button size="small" onClick={() => void openPreview(row.template_id, row.name)}>{t('reviewTemplates:preview')}</Button>
                  {row.source === 'tenant' && row.status === 'published' ? <Button size="small" onClick={() => void openArchive(row)}>{t('reviewTemplates:archive')}</Button> : null}
                  {row.source === 'tenant' && row.status === 'archived' ? <Button size="small" onClick={() => restore(row)}>{t('reviewTemplates:restore')}</Button> : null}
                  {row.status === 'archived' ? <Button size="small" onClick={() => void openArchive(row)}>{t('reviewTemplates:viewMounts')}</Button> : null}
                  <Button size="small" onClick={() => openDuplicate(row)}>{t('reviewTemplates:saveAs')}</Button>
                </Space>,
              },
            ]}
            />
          </>
        )}
      </section>

      <Modal
        title={draft?.templateID ? t('reviewTemplates:editTitle', { name: draft.name || t('reviewTemplates:untitled') }) : t('reviewTemplates:createTitle')}
        open={draft !== undefined}
        onCancel={() => setDraft(undefined)}
        footer={editorFooter}
        width={1040}
        destroyOnClose
      >
        {draft ? <div>
          <Form layout="vertical" className="review-template-meta">
            <Form.Item label={t('reviewTemplates:nameLabel')} htmlFor="review-template-name" required><Input id="review-template-name" value={draft.name} maxLength={256} onChange={(event) => setDraft({ ...draft, name: event.target.value })} /></Form.Item>
            <Form.Item label={t('reviewTemplates:descriptionLabel')} htmlFor="review-template-description"><Input id="review-template-description" value={draft.description} maxLength={2000} onChange={(event) => setDraft({ ...draft, description: event.target.value })} /></Form.Item>
          </Form>
          <div className="review-template-editor">
            <aside className="review-template-files">
              <div className="review-template-files-title">{t('reviewTemplates:files')}</div>
              <Button size="small" onClick={() => folderInputRef.current?.click()}>{t('reviewTemplates:importFolder')}</Button>
              <Button size="small" onClick={() => archiveInputRef.current?.click()}>{t('reviewTemplates:importArchive')}</Button>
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
                aria-label={t('reviewTemplates:importFolderAria')}
                onChange={(event) => void importFolder(event)}
              />
              <input
                ref={archiveInputRef}
                type="file"
                hidden
                accept=".zip,application/zip"
                aria-label={t('reviewTemplates:importArchiveAria')}
                onChange={(event) => void importArchive(event)}
              />
              {importSummary ? <div className="muted-copy">
                {t('reviewTemplates:imported', { count: importSummary.imported })}
                {importSummary.skipped.length > 0 ? t('reviewTemplates:skipped', {
                  count: importSummary.skipped.length,
                  paths: `${importSummary.skipped.slice(0, 3).join(t('reviewTemplates:skippedSeparator'))}${importSummary.skipped.length > 3 ? t('reviewTemplates:skippedMore') : ''}`,
                }) : ''}
              </div> : null}
              {draft.files.map((file, index) => (
                <button
                  key={`${file.path}-${index}`}
                  type="button"
                  className={`review-template-file${index === activeFile ? ' is-active' : ''}`}
                  onClick={() => setActiveFile(index)}
                >
                  {file.path || t('reviewTemplates:unnamedFile')}
                </button>
              ))}
              <div className="review-template-add-file">
                <Input size="small" value={newFilePath} onChange={(event) => setNewFilePath(event.target.value)} placeholder="reference/new.md" />
                <Button size="small" onClick={addFile}>{t('reviewTemplates:add')}</Button>
              </div>
            </aside>
            <div className="review-template-code">
              <Input
                addonBefore={t('reviewTemplates:path')}
                aria-label={t('reviewTemplates:filePathAria')}
                value={currentFile?.path ?? ''}
                onChange={(event) => updateFile(activeFile, { path: event.target.value })}
                className="mono"
              />
              <Input.TextArea
                className="review-template-textarea"
                aria-label={t('reviewTemplates:contentAria')}
                value={currentFile?.content ?? ''}
                onChange={(event) => updateFile(activeFile, { content: event.target.value })}
                autoSize={{ minRows: 16, maxRows: 24 }}
              />
              <div className={`review-template-counter${totalCount > 100000 ? ' is-warn' : ''}`}>
                <span>{t('reviewTemplates:counter', { current: codePointCount(currentFile?.content ?? ''), total: totalCount })}</span>
                <span>{totalCount > 200000 ? t('reviewTemplates:overLimit') : t('reviewTemplates:limitHint')}</span>
              </div>
              <Space>
                <Button size="small" danger disabled={draft.files.length <= 1 || currentFile?.path === 'SKILL.md'} onClick={removeFile}>{t('reviewTemplates:removeFile')}</Button>
              </Space>
            </div>
          </div>
        </div> : null}
      </Modal>

      <Modal
        title={t('reviewTemplates:archiveTitle', { name: archiveTarget?.name ?? '' })}
        open={archiveTarget !== undefined}
        onCancel={() => setArchiveTarget(undefined)}
        footer={<Space>
          <Button onClick={() => setArchiveTarget(undefined)}>{t('reviewTemplates:close')}</Button>
          {archiveTarget?.status === 'published' ? <Button danger loading={archiving} onClick={confirmArchive}>{t('reviewTemplates:confirmArchive')}</Button> : null}
        </Space>}
        width={720}
      >
        <p>{t('reviewTemplates:archiveBody')}</p>
        {archiveTarget && archiveTarget.mounted_repository_count > 0 ? (
          <p><Tag color="warning">{t('reviewTemplates:archiveMounted', { count: archiveTarget.mounted_repository_count })}</Tag></p>
        ) : null}
        {archiveLoading ? <LoadingState /> : (
          <Table<ReviewTemplateMountedRepository>
            rowKey="repository_id"
            size="small"
            pagination={false}
            dataSource={archiveRows ?? []}
            locale={{ emptyText: t('reviewTemplates:noMounts') }}
            columns={[
              { title: t('reviewTemplates:repository'), dataIndex: 'display_name' },
              { title: t('reviewTemplates:path'), dataIndex: 'path_with_namespace', render: (value: string) => <span className="mono">{value}</span> },
            ]}
          />
        )}
        <p className="form-note">{t('reviewTemplates:archiveNote')}</p>
      </Modal>

      <Modal
        title={t('reviewTemplates:previewTitle', { name: previewTitle })}
        open={preview !== undefined}
        onCancel={() => setPreview(undefined)}
        footer={<Button type="primary" onClick={() => setPreview(undefined)}>{t('reviewTemplates:close')}</Button>}
        width={760}
        zIndex={1200}
      >
        {preview ? <div>
          <pre className="review-template-preview">{preview.pointer}</pre>
          <div className="review-template-usage">
            <span>{t('reviewTemplates:usage', { count: preview.code_points })}{preview.code_points_warn ? t('reviewTemplates:usageWarn') : ''}</span>
            <span>{t('reviewTemplates:fileCount', { count: preview.files.length })}</span>
          </div>
          <ul className="review-template-preview-files">
            {preview.files.map((file) => <li key={file.path}><span className="mono">{file.path}</span><span>{file.bytes} bytes</span></li>)}
          </ul>
        </div> : null}
      </Modal>

      <Modal
        title={t('reviewTemplates:duplicateTitle')}
        open={duplicateTarget !== undefined}
        onCancel={() => setDuplicateTarget(undefined)}
        onOk={confirmDuplicate}
        okText={t('reviewTemplates:duplicateOk')}
        cancelText={t('reviewTemplates:cancel')}
        confirmLoading={duplicating}
        width={520}
      >
        <Input value={duplicateName} maxLength={256} onChange={(event) => setDuplicateName(event.target.value)} />
      </Modal>
    </div>
  )
}
