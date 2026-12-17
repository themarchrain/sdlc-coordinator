import { useEffect, useMemo, useState } from 'react'
import { AutoComplete, Button, Drawer, Dropdown, Form, Input, Select, Space, Table } from 'antd'
import { CheckOutlined, DownOutlined } from '@ant-design/icons'
import { useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'

import { adminApi } from '../api/client'
import type { EntityKey, StopStatus } from '../api/types'
import { useWorkspaceSession } from '../app/workspaceSession'
import { StopControl } from '../components/StopControl'
import { EffectRetryControl } from '../components/EffectRetryControl'
import { patchSearchParams, repositoryFilter } from '../app/searchParams'
import { EntityDetail } from '../components/StructuredDetail'
import { ErrorState, LoadingState } from '../components/PageState'
import { PageHeading } from '../components/PageHeading'
import { RowTrigger } from '../components/RowTrigger'
import { StatusTag } from '../components/StatusTag'
import { TermHint } from '../components/TermHint'
import { termHint, type TermID } from '../content/term-hints'
import { useRemote } from '../hooks/useRemote'
import { uiText, uiTextOr, useAppLocale } from '../i18n'
import { formatDateTime } from '../i18n/format'

interface FilterConfig {
  key: string
  kind: 'input' | 'select' | 'autocomplete'
  placeholderKey: string
  options?: string[]
  width?: number
}

interface EntityConfig {
  key: EntityKey
  labelKey: string
  titleKey: string
  termID: TermID
  id: string
  columns: string[]
  filters: FilterConfig[]
}

const workerRoles = ['DeveloperWorker', 'TesterWorker', 'ReviewerWorker']
const runStatuses = ['pending', 'running', 'finalizing', 'succeeded', 'failed', 'blocked', 'interrupted']
const dependencyStatuses = ['pending', 'ready', 'blocked', 'resolved']
const writebackStatuses = ['pending', 'running', 'succeeded', 'failed', 'unknown']
const effectStatuses = ['pending', 'running', 'succeeded', 'failed', 'skipped', 'delivery_unverified']
const inboundEventStatuses = ['received', 'normalized', 'ignored', 'task_created', 'failed']
const resultSubmissionStatuses = ['processing', 'succeeded', 'failed', 'unknown']

const entities: EntityConfig[] = [
  {
    key: 'runs', labelKey: 'observability:entities.runs.label', titleKey: 'observability:entities.runs.title', termID: 'runs',
    id: 'run_id', columns: ['task_id', 'worker_role', 'status', 'external_system', 'created_at'],
    filters: [
      { key: 'task_id', kind: 'input', placeholderKey: 'observability:filters.taskId', width: 260 },
      { key: 'worker_role', kind: 'select', placeholderKey: 'observability:filters.workerRole', options: workerRoles, width: 190 },
      { key: 'status', kind: 'select', placeholderKey: 'observability:filters.runStatus', options: runStatuses, width: 180 },
    ],
  },
  {
    key: 'artifacts', labelKey: 'observability:entities.artifacts.label', titleKey: 'observability:entities.artifacts.title', termID: 'artifacts',
    id: 'artifact_id', columns: ['task_id', 'run_id', 'kind', 'name', 'created_at'],
    filters: [
      { key: 'task_id', kind: 'input', placeholderKey: 'observability:filters.taskId', width: 260 },
      { key: 'run_id', kind: 'input', placeholderKey: 'observability:filters.runId', width: 260 },
      { key: 'kind', kind: 'select', placeholderKey: 'observability:filters.artifactKind', options: ['merge_request', 'issue', 'branch', 'diff', 'test_result', 'commit', 'generic'], width: 190 },
    ],
  },
  {
    key: 'dependencies', labelKey: 'observability:entities.dependencies.label', titleKey: 'observability:entities.dependencies.title', termID: 'dependencies',
    id: 'dependency_id', columns: ['parent_task_id', 'child_task_id', 'relation', 'status', 'created_at'],
    filters: [
      { key: 'parent_task_id', kind: 'input', placeholderKey: 'observability:filters.upstreamTask', width: 260 },
      { key: 'child_task_id', kind: 'input', placeholderKey: 'observability:filters.downstreamTask', width: 260 },
      { key: 'relation', kind: 'autocomplete', placeholderKey: 'observability:filters.relation', options: ['upstream_fix', 'blocks', 'depends_on', 'verify_after_dependency'], width: 210 },
      { key: 'status', kind: 'select', placeholderKey: 'observability:filters.dependencyStatus', options: dependencyStatuses, width: 180 },
    ],
  },
  {
    key: 'writebacks', labelKey: 'observability:entities.writebacks.label', titleKey: 'observability:entities.writebacks.title', termID: 'writebacks',
    id: 'writeback_id', columns: ['task_id', 'kind', 'project_id', 'status', 'created_at'],
    filters: [
      { key: 'task_id', kind: 'input', placeholderKey: 'observability:filters.taskId', width: 260 },
      { key: 'run_id', kind: 'input', placeholderKey: 'observability:filters.runId', width: 260 },
      { key: 'kind', kind: 'select', placeholderKey: 'observability:filters.writebackKind', options: ['create_issue', 'create_merge_request', 'create_issue_note', 'create_merge_request_note', 'set_issue_labels', 'set_merge_request_labels', 'add_merge_request_labels'], width: 230 },
      { key: 'status', kind: 'select', placeholderKey: 'observability:filters.writebackStatus', options: writebackStatuses, width: 180 },
    ],
  },
  {
    key: 'effects', labelKey: 'observability:entities.effects.label', titleKey: 'observability:entities.effects.title', termID: 'effects',
    id: 'effect_id', columns: ['task_id', 'kind', 'target', 'status', 'created_at'],
    filters: [
      { key: 'task_id', kind: 'input', placeholderKey: 'observability:filters.taskId', width: 260 },
      { key: 'run_id', kind: 'input', placeholderKey: 'observability:filters.runId', width: 260 },
      { key: 'kind', kind: 'select', placeholderKey: 'observability:filters.effectKind', options: ['send_im_message'], width: 190 },
      { key: 'status', kind: 'select', placeholderKey: 'observability:filters.runStatus', options: effectStatuses, width: 180 },
    ],
  },
  {
    key: 'inbound-events', labelKey: 'observability:entities.inbound-events.label', titleKey: 'observability:entities.inbound-events.title', termID: 'inbound-events',
    id: 'event_id', columns: ['source', 'event_type', 'event_action', 'status', 'received_at'],
    filters: [
      { key: 'source', kind: 'select', placeholderKey: 'observability:filters.eventSource', options: ['gitlab'], width: 170 },
      { key: 'type', kind: 'select', placeholderKey: 'observability:filters.eventType', options: ['issue', 'merge_request', 'note', 'push'], width: 190 },
      { key: 'status', kind: 'select', placeholderKey: 'observability:filters.inboundStatus', options: inboundEventStatuses, width: 180 },
    ],
  },
  {
    key: 'result-submissions', labelKey: 'observability:entities.result-submissions.label', titleKey: 'observability:entities.result-submissions.title', termID: 'result-submissions',
    id: 'submission_id', columns: ['task_id', 'run_id', 'source', 'role', 'status'],
    filters: [
      { key: 'task_id', kind: 'input', placeholderKey: 'observability:filters.taskId', width: 260 },
      { key: 'run_id', kind: 'input', placeholderKey: 'observability:filters.runId', width: 260 },
      { key: 'source', kind: 'autocomplete', placeholderKey: 'observability:filters.source', options: ['mcp', 'http_callback', 'polling'], width: 220 },
      { key: 'role', kind: 'select', placeholderKey: 'observability:filters.role', options: workerRoles, width: 190 },
      { key: 'status', kind: 'select', placeholderKey: 'observability:filters.submissionStatus', options: resultSubmissionStatuses, width: 180 },
    ],
  },
]

const entityKeys = new Set(entities.map(({ key }) => key))
const explorerParamKeys = [...new Set(entities.flatMap(({ id, filters }) => [id, ...filters.map(({ key }) => key)]))]

export function DataExplorerPage() {
  const { t } = useTranslation()
  const { locale } = useAppLocale()
  const [form] = Form.useForm()
  const [searchParams, setSearchParams] = useSearchParams()
  const requestedEntity = searchParams.get('entity')
  const entity = entityKeys.has(requestedEntity as EntityKey) ? requestedEntity as EntityKey : 'runs'
  useEffect(() => {
    if (requestedEntity !== null && !entityKeys.has(requestedEntity as EntityKey)) {
      setSearchParams(patchSearchParams(searchParams, { entity: 'runs' }))
    }
  }, [requestedEntity, searchParams, setSearchParams])
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(10)
  const config = entities.find((item) => item.key === entity)!
  const filters = useMemo(() => Object.fromEntries(config.filters.flatMap(({ key }) => {
    const value = searchParams.get(key)
    return value ? [[key, value]] : []
  })), [config, searchParams])
  const selectedID = searchParams.get(config.id) || undefined
  const repositoryID = searchParams.get('repository_id') || undefined
  const query = JSON.stringify([entity, filters, page, pageSize, repositoryID])
  const data = useRemote(() => adminApi.listEntities(entity, { page, page_size: pageSize, ...filters, ...repositoryFilter(searchParams) }), [query], true, { queryKey: entity })

  useEffect(() => {
    form.resetFields()
    form.setFieldsValue(filters)
  }, [entity, filters, form])

  useEffect(() => {
    setPage(1)
  }, [repositoryID])

  const switchEntity = (key: string) => {
    setPage(1)
    form.resetFields()
    setSearchParams(patchSearchParams(searchParams, {
      ...Object.fromEntries(explorerParamKeys.map((param) => [param, undefined])),
      entity: key,
    }))
  }

  const submitFilters = (values: Record<string, unknown>) => {
    const cleaned = cleanValues(values)
    setPage(1)
    setSearchParams(patchSearchParams(searchParams, Object.fromEntries(config.filters.map(({ key }) => [key, cleaned[key]]))))
  }

  const clearFilters = () => {
    setPage(1)
    form.resetFields()
    setSearchParams(patchSearchParams(searchParams, Object.fromEntries(config.filters.map(({ key }) => [key, undefined]))))
  }

  const openDetail = (id: string) => setSearchParams(patchSearchParams(searchParams, { [config.id]: id }))

  const hint = termHint(config.termID)

  return (
    <div>
      <PageHeading eyebrow={t('observability:explorer.eyebrow')} title={t(config.titleKey)} />
      <section className="surface-panel explorer-tabs">
        <div className="explorer-nav">
          <div className="explorer-nav__tabs" role="tablist" aria-label={t('observability:explorer.navAria')}>
            <button type="button" role="tab" aria-selected={entity === 'runs'} className={entity === 'runs' ? 'explorer-tab is-active' : 'explorer-tab'} onClick={() => switchEntity('runs')}>{t('observability:explorer.runs')}</button>
            {entity !== 'runs' ? <button type="button" role="tab" aria-selected className="explorer-tab is-active">{t(config.labelKey)}</button> : null}
          </div>
          {hint ? <TermHint title={t(config.labelKey)} content={hint} /> : null}
          <Dropdown
            trigger={['click']}
            menu={{
              items: entities.filter(({ key }) => key !== 'runs').map(({ key, labelKey }) => ({ key, label: t(labelKey), icon: entity === key ? <CheckOutlined /> : undefined })),
              onClick: ({ key }) => switchEntity(key),
              selectable: true,
              selectedKeys: entity === 'runs' ? [] : [entity],
            }}
          >
            <button type="button" className="explorer-more">{t('observability:explorer.more')} <DownOutlined /></button>
          </Dropdown>
        </div>
        <Form form={form} layout="inline" onFinish={submitFilters}>
          {config.filters.map((filter) => (
            <Form.Item name={filter.key} key={filter.key}>
              {filter.kind === 'select' ? (
                <Select allowClear showSearch optionFilterProp="label" placeholder={t(filter.placeholderKey)} options={filter.options?.map((value) => ({ value, label: optionLabel(value) }))} style={{ width: filter.width }} />
              ) : filter.kind === 'autocomplete' ? (
                <AutoComplete allowClear placeholder={t(filter.placeholderKey)} options={filter.options?.map((value) => ({ value, label: optionLabel(value) }))} filterOption={(input, option) => String(option?.value ?? '').includes(input) || String(option?.label ?? '').includes(input)} style={{ width: filter.width }} />
              ) : <Input allowClear placeholder={t(filter.placeholderKey)} style={{ width: filter.width }} />}
            </Form.Item>
          ))}
          <Form.Item><Space><Button type="primary" htmlType="submit">{t('observability:explorer.query')}</Button><Button onClick={clearFilters}>{t('observability:explorer.clear')}</Button></Space></Form.Item>
        </Form>
      </section>
      <section className="surface-panel table-panel">
        {data.loading && !data.data ? <LoadingState /> : data.error && !data.data ? <ErrorState error={data.error} onRetry={data.reload} /> : (
          <>
            {data.error ? <div className="mb-3"><ErrorState error={data.error} onRetry={data.reload} /></div> : null}
            <Table
            className="admin-table admin-table--row-click admin-table--wide"
            rowKey={(row) => String(row[config.id])}
            size="middle"
            tableLayout="fixed"
            scroll={{ x: Math.max(1180, 260 + config.columns.length * 200) }}
            loading={data.loading}
            dataSource={data.data?.items ?? []}
            onRow={(row) => ({ onClick: () => {
              if (window.getSelection()?.toString()) return
              openDetail(String(row[config.id]))
            } })}
            locale={config.key === 'runs' ? { emptyText: t('observability:explorer.emptyRuns') } : undefined}
            pagination={{ className: 'table-pagination', current: page, pageSize, total: data.data?.total ?? 0, showSizeChanger: true, pageSizeOptions: [10, 15, 20, 50], showLessItems: true, showTotal: (total) => t('common:total', { count: total }), onChange: setPage, onShowSizeChange: (_current, size) => { setPageSize(size); setPage(1) } }}
            columns={entity === 'runs'
              ? [
                { title: <span className="explorer-column-head">{t('observability:explorer.columns.role')}{termHint('role') ? <TermHint title={t('observability:explorer.columns.role')} content={termHint('role')} /> : null}</span>, dataIndex: 'worker_role', width: 160, render: (value: unknown) => <span className="mono">{String(value || '—')}</span> },
                { title: t('observability:explorer.columns.status'), dataIndex: 'status', width: 120, render: (value: unknown) => <StatusTag status={String(value)} /> },
                { title: t('observability:explorer.columns.task'), dataIndex: 'task_id', width: 240, ellipsis: true, render: (value: unknown, row) => value ? <RowTrigger label={String(value)} onClick={() => openDetail(String(row[config.id]))} /> : <span className="dim">—</span> },
                { title: t('observability:explorer.columns.session'), dataIndex: 'external_id', width: 220, ellipsis: true, render: (value: unknown, row) => sessionLink(value, row) },
                { title: t('observability:explorer.columns.startedAt'), dataIndex: 'started_at', width: 180, render: (value: unknown) => formatTime(value, locale) },
                { title: t('observability:explorer.columns.duration'), key: 'duration', width: 110, render: (_: unknown, row) => formatDuration(row.started_at, row.completed_at) },
              ]
              : [
                { title: columnLabel(config.id), dataIndex: config.id, width: 260, render: (value: unknown, row) => value ? <RowTrigger label={String(value)} onClick={() => openDetail(String(row[config.id]))} /> : <span className="dim">—</span> },
                ...config.columns.map((key) => ({
                  title: columnLabel(key), dataIndex: key, width: key.endsWith('_at') ? 190 : 200, ellipsis: true,
                  render: (value: unknown) => key === 'status' ? <StatusTag status={String(value)} /> : key.endsWith('_at') ? formatTime(value, locale) : <span className={key.endsWith('_id') ? 'mono' : ''}>{String(value ?? '—')}</span>,
                })),
              ]}
            />
          </>
        )}
      </section>
      <EntityDrawer config={config} title={t(config.titleKey)} id={selectedID} onClose={() => setSearchParams(patchSearchParams(searchParams, { [config.id]: undefined }))} />
    </div>
  )
}

function EntityDrawer({ config, title, id, onClose }: { config: EntityConfig; title: string; id?: string; onClose: () => void }) {
  const tenantID = useWorkspaceSession().session?.scope.tenant?.id
  const request = useRemote(async () => ({ id, entity: config.key, tenantID, detail: await adminApi.getEntity(config.key, id!) }), [config.key, id, tenantID], Boolean(id))
  const detail = request.data?.id === id && request.data?.entity === config.key && request.data?.tenantID === tenantID ? request.data.detail : undefined
  return <Drawer width="min(860px, 100vw)" title={<div><span>{title}</span><small className="drawer-title-id mono">{id}</small></div>} open={Boolean(id)} onClose={onClose} destroyOnClose>
    {request.loading ? <LoadingState /> : request.error ? <ErrorState error={request.error} onRetry={request.reload} /> : detail ? (
      <div className="drawer-stack">
        {config.key === 'runs' ? <StopControl target="run" id={id!} canStop={detail.can_stop === true} initialStop={detail.stop as StopStatus | null | undefined} onChanged={request.reload} /> : null}
        {config.key === 'runs' ? <RunSummary detail={detail} /> : null}
        {config.key === 'effects' ? <EffectRetryControl effectId={id!} status={String(detail.status ?? '')} createdAt={detail.created_at} onChanged={request.reload} /> : null}
        <EntityDetail entity={config.key} detail={detail} />
      </div>
    ) : null}
  </Drawer>
}

function cleanValues(values: Record<string, unknown>) {
  return Object.fromEntries(Object.entries(values).filter(([, value]) => value).map(([key, value]) => [key, String(value)]))
}

function sessionLink(value: unknown, row: Record<string, unknown>) {
  if (row.external_url) {
    return <a className="mono" href={String(row.external_url)} target="_blank" rel="noreferrer">{value ? String(value) : uiText('observability:explorer.openSession')}</a>
  }
  return value ? <span className="mono">{String(value)}</span> : <span className="dim">—</span>
}

function formatDuration(started?: unknown, completed?: unknown) {
  if (!started || !completed) return '—'
  const start = new Date(String(started)).getTime()
  const end = new Date(String(completed)).getTime()
  if (!Number.isFinite(start) || !Number.isFinite(end) || end < start) return '—'
  const ms = end - start
  if (ms < 60000) return uiText('common:durationSeconds', { value: (ms / 1000).toFixed(1) })
  return uiText('common:durationMinutes', { value: (ms / 60000).toFixed(1) })
}

function RunSummary({ detail }: { detail: Record<string, unknown> }) {
  const { t } = useTranslation()
  const { locale } = useAppLocale()
  return <div className="run-summary">
    <span><StatusTag status={String(detail.status ?? '')} /></span>
    <span>{t('observability:explorer.runSummary.role')} {String(detail.worker_role ?? '—')}</span>
    <span>{t('observability:explorer.runSummary.system')} {String(detail.external_system ?? '—')}</span>
    {detail.started_at ? <span>{formatTime(detail.started_at, locale)} → {formatTime(detail.completed_at, locale)}</span> : null}
    <span className="run-summary__duration">{t('observability:explorer.runSummary.duration')} {formatDuration(detail.started_at, detail.completed_at)}</span>
  </div>
}

function columnLabel(key: string) {
  return uiTextOr(`observability:columns.${key}`, humanize(key))
}

function humanize(value: string) {
  return value.replaceAll('_', ' ').replace(/\b\w/g, (letter) => letter.toUpperCase())
}

function formatTime(value: unknown, locale: 'zh-CN' | 'en') {
  return formatDateTime(value, locale)
}

function optionLabel(value: string) {
  return uiTextOr(`observability:option.${value}`, value)
}
