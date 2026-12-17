import { useEffect, useRef, useState } from 'react'
import { Button, Form, Input, Modal, Popconfirm, Select, Space, Table } from 'antd'
import { CheckOutlined, PlusOutlined, StopOutlined, SyncOutlined } from '@ant-design/icons'
import { useTranslation } from 'react-i18next'

import { adminApi } from '../api/client'
import type { RegisteredRepository, Requirement } from '../api/types'
import { ErrorState } from '../components/PageState'
import { PageHeading } from '../components/PageHeading'
import { StatusTag } from '../components/StatusTag'
import { useCanWrite } from '../app/workspaceSession'
import { uiText, useAppLocale } from '../i18n'
import { formatDateTime } from '../i18n/format'
import { displayRequestError } from '../i18n/requestError'
import { feedback } from '../ui/feedback'

const statusLabelKeys: Record<Requirement['status'], string> = {
  queued: 'integrations:requirements.statusQueued',
  published: 'integrations:requirements.statusPublished',
  done: 'integrations:requirements.statusDone',
  failed: 'integrations:requirements.statusFailed',
  cancelled: 'integrations:requirements.statusCancelled',
}

const priorityKeys: Record<string, string> = {
  high: 'integrations:requirements.priorityHigh',
  medium: 'integrations:requirements.priorityMedium',
  low: 'integrations:requirements.priorityLow',
}

type RequirementAction = 'retry' | 'complete' | 'cancel'

export function RequirementsPage() {
  const { t } = useTranslation()
  const { locale } = useAppLocale()
  const canWrite = useCanWrite()
  const [items, setItems] = useState<Requirement[]>([])
  const [repositories, setRepositories] = useState<RegisteredRepository[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<unknown>()
  const [page, setPage] = useState(1)
  const [total, setTotal] = useState(0)
  const [editorOpen, setEditorOpen] = useState(false)
  const [editing, setEditing] = useState<Requirement | null>(null)
  const [saving, setSaving] = useState(false)
  const [syncing, setSyncing] = useState(false)
  const [acting, setActing] = useState<{ id: string; action: RequirementAction }>()
  const savingRef = useRef(false)
  const syncingRef = useRef(false)
  const actingRef = useRef(false)
  const [form] = Form.useForm()

  const load = async (nextPage = page) => {
    setLoading(true)
    setError(undefined)
    try {
      const result = await adminApi.listRequirements({ page: nextPage, page_size: 20 })
      setItems(result.items)
      setPage(result.page)
      setTotal(result.total)
    } catch (reason) {
      setError(reason)
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    void load(1)
    void adminApi.listRepositories()
      .then((result) => setRepositories(result.items.filter((item) => item.status === 'enabled')))
      .catch(() => setRepositories([]))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const openCreate = () => {
    setEditing(null)
    form.resetFields()
    setEditorOpen(true)
  }

  const openEdit = (requirement: Requirement) => {
    setEditing(requirement)
    form.setFieldsValue({
      title: requirement.title,
      description: requirement.description,
      repository_id: requirement.repository_id,
      labels: requirement.labels,
      priority: requirement.priority,
    })
    setEditorOpen(true)
  }

  const submit = async () => {
    if (savingRef.current) return
    savingRef.current = true
    setSaving(true)
    try {
      const values = await form.validateFields()
      if (editing) {
        await adminApi.patchRequirement(editing.requirement_id, values)
        feedback.message.success(uiText('integrations:requirements.updated'))
      } else {
        await adminApi.createRequirement(values)
        feedback.message.success(uiText('integrations:requirements.created'))
      }
      setEditorOpen(false)
      await load(page)
    } catch (reason) {
      if (!(reason && typeof reason === 'object' && 'errorFields' in reason)) {
        feedback.message.error(displayRequestError(reason, 'integrations:requirements.failed'))
      }
    } finally {
      savingRef.current = false
      setSaving(false)
    }
  }

  const act = async (requirementID: string, actionKind: RequirementAction, action: () => Promise<unknown>, successKey: string) => {
    if (actingRef.current) return
    actingRef.current = true
    setActing({ id: requirementID, action: actionKind })
    try {
      await action()
      feedback.message.success(uiText(successKey))
      await load(page)
    } catch (reason) {
      feedback.message.error(displayRequestError(reason, 'integrations:requirements.failed'))
    } finally {
      actingRef.current = false
      setActing(undefined)
    }
  }

  const runSync = async () => {
    if (syncingRef.current) return
    syncingRef.current = true
    setSyncing(true)
    try {
      const { result } = await adminApi.triggerRequirementSync()
      feedback.message.success(uiText('integrations:requirements.syncDone', {
        created: result.created, recovered: result.recovered, failed: result.failed, mirrored: result.mirrored,
      }))
      await load(page)
    } catch (reason) {
      feedback.message.error(displayRequestError(reason, 'integrations:requirements.syncFailed'))
    } finally {
      syncingRef.current = false
      setSyncing(false)
    }
  }

  const editable = (requirement: Requirement) => requirement.status === 'queued' || requirement.status === 'failed'

  return <div className="requirements-page">
    <PageHeading eyebrow={t('integrations:requirements.headingEyebrow')} title={t('integrations:requirements.headingTitle')} />
    <section className="surface-panel table-panel">
      {canWrite ? (
        <div className="table-toolbar table-toolbar--start">
          <Space>
            <Button icon={<SyncOutlined />} loading={syncing} onClick={() => void runSync()}>{t('integrations:requirements.syncNow')}</Button>
            <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>{t('integrations:requirements.create')}</Button>
          </Space>
        </div>
      ) : null}
      {error ? <ErrorState error={error} /> : <Table<Requirement>
        size="small"
        className="admin-table"
        tableLayout="fixed"
        scroll={{ x: canWrite ? 1320 : 1080 }}
        loading={loading}
        rowKey="requirement_id"
        dataSource={items}
        pagination={{ className: 'table-pagination', current: page, pageSize: 20, total, showSizeChanger: false, onChange: (nextPage) => void load(nextPage) }}
        columns={[
          { title: t('integrations:requirements.columnRequirement'), width: 260, render: (_, requirement) => <div><strong>{requirement.title}</strong><small className="table-secondary">{requirement.description}</small></div> },
          { title: t('integrations:requirements.columnStatus'), width: 100, render: (_, requirement) => <StatusTag status={requirement.status} label={t(statusLabelKeys[requirement.status])} /> },
          { title: t('integrations:requirements.columnPriority'), width: 80, render: (_, requirement) => priorityKeys[requirement.priority] ? t(priorityKeys[requirement.priority]) : '—' },
          { title: t('integrations:requirements.columnRepo'), width: 160, dataIndex: 'repository_id' },
          { title: 'Issue', width: 90, render: (_, requirement) => requirement.issue_url ? <a href={requirement.issue_url} target="_blank" rel="noreferrer">#{requirement.issue_iid}</a> : '—' },
          { title: t('integrations:requirements.columnError'), width: 220, render: (_, requirement) => requirement.last_error ? <small className="table-secondary">{requirement.last_error}</small> : '—' },
          { title: t('integrations:requirements.columnCreated'), width: 170, dataIndex: 'created_at', render: (value: string) => value ? formatDateTime(value, locale) : '—' },
          ...(canWrite ? [{
            title: t('integrations:requirements.columnActions'),
            width: 240,
            render: (_: unknown, requirement: Requirement) => {
              const busy = acting?.id === requirement.requirement_id
              const busyAction = busy ? acting.action : undefined
              return <Space size={0}>
                {editable(requirement) ? <Button type="text" size="small" disabled={Boolean(acting)} onClick={() => openEdit(requirement)}>{t('integrations:requirements.edit')}</Button> : null}
                {requirement.status === 'failed' ? <Button type="text" size="small" disabled={Boolean(acting)} loading={busyAction === 'retry'} onClick={() => void act(requirement.requirement_id, 'retry', () => adminApi.publishRequirement(requirement.requirement_id), 'integrations:requirements.requeued')}>{t('integrations:requirements.retryPublish')}</Button> : null}
                {requirement.status === 'published' ? <Popconfirm title={t('integrations:requirements.completeConfirm')} okText={t('integrations:requirements.completeOk')} cancelText={t('integrations:requirements.cancel')} onConfirm={() => void act(requirement.requirement_id, 'complete', () => adminApi.completeRequirement(requirement.requirement_id), 'integrations:requirements.markedDone')}><Button type="text" size="small" disabled={Boolean(acting)} loading={busyAction === 'complete'} icon={<CheckOutlined />}>{t('integrations:requirements.complete')}</Button></Popconfirm> : null}
                {editable(requirement) ? <Popconfirm title={t('integrations:requirements.cancelConfirm')} okText={t('integrations:requirements.cancelOk')} cancelText={t('integrations:requirements.back')} onConfirm={() => void act(requirement.requirement_id, 'cancel', () => adminApi.cancelRequirement(requirement.requirement_id), 'integrations:requirements.cancelled')}><Button type="text" size="small" disabled={Boolean(acting)} loading={busyAction === 'cancel'} danger icon={<StopOutlined />}>{t('integrations:requirements.cancel')}</Button></Popconfirm> : null}
              </Space>
            },
          }] : []),
        ]}
      />}
    </section>
    <Modal
      open={editorOpen}
      title={editing ? t('integrations:requirements.editTitle') : t('integrations:requirements.createTitle')}
      okText={t('integrations:requirements.save')}
      confirmLoading={saving}
      okButtonProps={{ disabled: saving }}
      cancelText={t('integrations:requirements.cancel')}
      onOk={() => void submit()}
      onCancel={() => setEditorOpen(false)}
      destroyOnClose
    >
      <Form form={form} layout="vertical" initialValues={{ priority: '', labels: [] }}>
        <Form.Item name="title" label={t('integrations:requirements.titleLabel')} rules={[{ required: true, message: t('integrations:requirements.titleRequired') }]}>
          <Input placeholder={t('integrations:requirements.titlePlaceholder')} />
        </Form.Item>
        <Form.Item name="repository_id" label={t('integrations:requirements.repoLabel')} rules={[{ required: true, message: t('integrations:requirements.repoRequired') }]}>
          <Select placeholder={t('integrations:requirements.repoPlaceholder')} options={repositories.map((item) => ({ value: item.repository_id, label: item.display_name || item.path_with_namespace }))} />
        </Form.Item>
        <Form.Item name="priority" label={t('integrations:requirements.priorityLabel')}>
          <Select options={[{ value: '', label: t('integrations:requirements.none') }, ...['high', 'medium', 'low'].map((value) => ({ value, label: t(priorityKeys[value]) }))]} />
        </Form.Item>
        <Form.Item name="labels" label={t('integrations:requirements.labelsLabel')}>
          <Select mode="tags" placeholder={t('integrations:requirements.labelsPlaceholder')} />
        </Form.Item>
        <Form.Item name="description" label={t('integrations:requirements.descriptionLabel')}>
          <Input.TextArea rows={6} placeholder={t('integrations:requirements.descriptionPlaceholder')} />
        </Form.Item>
      </Form>
    </Modal>
  </div>
}
