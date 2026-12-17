import { useEffect, useMemo, useState } from 'react'
import { AutoComplete, Button, Descriptions, Drawer, Form, Input, Select, Space, Table, Timeline } from 'antd'
import { useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'

import { adminApi } from '../api/client'
import type { StopStatus, TaskSummary } from '../api/types'
import { useWorkspaceSession } from '../app/workspaceSession'
import { patchSearchParams, repositoryFilter } from '../app/searchParams'
import { ErrorState, LoadingState } from '../components/PageState'
import { PageHeading } from '../components/PageHeading'
import { RowTrigger } from '../components/RowTrigger'
import { StatusTag } from '../components/StatusTag'
import { StopControl } from '../components/StopControl'
import { TaskRecoveryControl } from '../components/TaskRecoveryControl'
import { TaskStateMachinePanel } from '../components/TaskStateMachinePanel'
import { AuditJson, TaskContextDetail } from '../components/StructuredDetail'
import type { TimelineSlots } from '../themes/types'
import { useTheme } from '../theme/useTheme'
import { useRemote } from '../hooks/useRemote'
import { uiTextOr, useAppLocale } from '../i18n'
import { formatDateTime } from '../i18n/format'

const roles = ['DeveloperWorker', 'TesterWorker', 'ReviewerWorker']
const taskTypes = ['develop_from_issue', 'review_mr', 'rework_merge_request', 'upstream_fix', 'verify_merge_request', 'generated_from_next_task']
const taskStatuses = ['pending', 'claimed', 'running', 'finalizing', 'waiting_upstream', 'waiting_merge', 'retry_pending', 'human_required', 'blocked', 'succeeded', 'interrupted']
const taskFilterKeys = ['status', 'role', 'type', 'repository'] as const

export function TasksPage() {
  const { t } = useTranslation()
  const { locale } = useAppLocale()
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(10)
  const [searchParams, setSearchParams] = useSearchParams()
  const [form] = Form.useForm()
  const filters = useMemo(() => Object.fromEntries(taskFilterKeys.flatMap((key) => {
    const value = searchParams.get(key)
    return value ? [[key, value]] : []
  })), [searchParams])
  const selectedID = searchParams.get('task_id') || undefined
  const repositoryID = searchParams.get('repository_id') || undefined
  const queryKey = JSON.stringify([page, pageSize, filters, repositoryID])
  const tasks = useRemote(() => adminApi.listTasks({ page, page_size: pageSize, ...filters, ...repositoryFilter(searchParams) }), [queryKey], true, { queryKey })

  useEffect(() => {
    form.setFieldsValue(Object.fromEntries(taskFilterKeys.map((key) => [key, filters[key]])))
  }, [form, filters])

  useEffect(() => {
    setPage(1)
  }, [repositoryID])

  function submitFilters(values: Record<string, unknown>) {
    const cleaned = cleanValues(values)
    setPage(1)
    setSearchParams(patchSearchParams(searchParams, Object.fromEntries(taskFilterKeys.map((key) => [key, cleaned[key]]))))
  }

  function clearFilters() {
    setPage(1)
    form.resetFields()
    setSearchParams(patchSearchParams(searchParams, Object.fromEntries(taskFilterKeys.map((key) => [key, undefined]))))
  }

  return (
    <div>
      <PageHeading eyebrow={t('tasks:page.eyebrow')} title={t('tasks:page.title')} />
      <section className="surface-panel filter-panel">
        <Form form={form} layout="inline" onFinish={submitFilters}>
          <Form.Item name="status"><Select allowClear placeholder={t('tasks:page.filterStatus')} options={taskStatuses.map((value) => ({ value, label: uiTextOr(`tasks:status.${value}`, value) }))} style={{ width: 180 }} /></Form.Item>
          <Form.Item name="role"><Select allowClear placeholder={t('tasks:page.filterRole')} options={roles.map((value) => ({ value }))} style={{ width: 180 }} /></Form.Item>
          <Form.Item name="type"><AutoComplete allowClear placeholder={t('tasks:page.filterType')} options={taskTypes.map((value) => ({ value, label: uiTextOr(`tasks:type.${value}`, value) }))} filterOption={(input, option) => String(option?.value ?? '').includes(input) || String(option?.label ?? '').includes(input)} style={{ width: 220 }} /></Form.Item>
          <Form.Item name="repository"><Input allowClear placeholder={t('tasks:page.filterRepo')} /></Form.Item>
          <Form.Item><Space><Button type="primary" htmlType="submit">{t('tasks:page.search')}</Button><Button onClick={clearFilters}>{t('tasks:page.clear')}</Button></Space></Form.Item>
        </Form>
      </section>

      <section className="surface-panel table-panel">
        {tasks.loading && !tasks.data ? <LoadingState /> : tasks.error && !tasks.data ? <ErrorState error={tasks.error} onRetry={tasks.reload} /> : (
          <>
            {tasks.error ? <div className="mb-3"><ErrorState error={tasks.error} onRetry={tasks.reload} /></div> : null}
            <Table<TaskSummary>
            className="admin-table admin-table--row-click admin-table--wide"
            rowKey="task_id"
            size="middle"
            tableLayout="fixed"
            scroll={{ x: 1620 }}
            loading={tasks.loading}
            dataSource={tasks.data?.items ?? []}
            onRow={(row) => ({ onClick: () => {
              if (window.getSelection()?.toString()) return
              setSearchParams(patchSearchParams(searchParams, { task_id: String(row.task_id) }))
            } })}
            pagination={{ className: 'table-pagination', current: page, pageSize, total: tasks.data?.total ?? 0, showSizeChanger: true, pageSizeOptions: [10, 15, 20, 50], showLessItems: true, showTotal: (total) => t('common:total', { count: total }), onChange: setPage, onShowSizeChange: (_current, size) => { setPageSize(size); setPage(1) } }}
            columns={[
              { title: 'Task', dataIndex: 'task_id', width: 270, render: (value, row) => value ? <RowTrigger label={String(value)} onClick={() => setSearchParams(patchSearchParams(searchParams, { task_id: String(row.task_id) }))} /> : '—' },
              { title: t('tasks:page.columns.status'), dataIndex: 'status', width: 140, render: (value) => <StatusTag status={String(value)} /> },
              { title: t('tasks:page.columns.roleType'), width: 210, render: (_, row) => <div><strong>{row.role}</strong><small className="table-secondary">{row.type}</small></div> },
              { title: t('tasks:page.columns.repo'), width: 280, render: (_, row) => {
                const source = row.source_repo ? String(row.source_repo) : ''
                const target = row.target_repo ? String(row.target_repo) : ''
                if (!source && !target) return <span className="dim">—</span>
                if (!target || source === target) return <span className="mono table-repo table-cell-wrap">{source || target}</span>
                return <div className="mono table-repo table-cell-wrap">{source}<span>→ {target}</span></div>
              } },
              { title: t('tasks:page.columns.currentRun'), dataIndex: 'current_run_id', width: 270, render: (value) => <span className="mono table-cell-wrap">{String(value || '—')}</span> },
              { title: t('tasks:page.columns.error'), dataIndex: 'last_error', width: 270, ellipsis: true, render: (value) => <span className={value ? 'error-copy' : 'muted-copy'}>{String(value || '—')}</span> },
              { title: t('tasks:page.columns.updatedAt'), dataIndex: 'updated_at', width: 180, render: (value) => formatDateTime(value, locale) },
            ]}
            />
          </>
        )}
      </section>
      <TaskDrawer taskID={selectedID} onClose={() => setSearchParams(patchSearchParams(searchParams, { task_id: undefined }))} onRecovered={tasks.reload} />
    </div>
  )
}

function TaskDrawer({ taskID, onClose, onRecovered }: { taskID?: string; onClose: () => void; onRecovered: () => void }) {
  const { t } = useTranslation()
  const { locale } = useAppLocale()
  const { theme } = useTheme()
  const tenantID = useWorkspaceSession().session?.scope.tenant?.id
  const detailRequest = useRemote(async () => ({
    taskID,
    tenantID,
    task: await adminApi.getTask(taskID!),
    loadedAt: new Date().toISOString(),
  }), [taskID, tenantID], Boolean(taskID))
  const timelineRequest = useRemote(async () => ({
    taskID,
    tenantID,
    items: (await adminApi.taskTimeline(taskID!)).items,
  }), [taskID, tenantID], Boolean(taskID), { localeSensitive: true })
  const detailSnapshot = detailRequest.data?.taskID === taskID && detailRequest.data?.tenantID === tenantID ? detailRequest.data : undefined
  const timelineSnapshot = timelineRequest.data?.taskID === taskID && timelineRequest.data?.tenantID === tenantID ? timelineRequest.data : undefined
  const detail = detailSnapshot?.task
  const reload = () => { detailRequest.reload(); timelineRequest.reload() }
  const loading = (detailRequest.loading && !detailSnapshot) || (timelineRequest.loading && !timelineSnapshot)
    || (!detailSnapshot && !detailRequest.error && taskID) || (!timelineSnapshot && !timelineRequest.error && taskID)
  const error = detailRequest.error ?? timelineRequest.error

  return (
    <Drawer title={<span className="mono">{taskID}</span>} width="min(860px, 100vw)" open={Boolean(taskID)} onClose={onClose} destroyOnClose>
      <div className="task-detail-toolbar">
        <Button size="small" onClick={reload}>{t('tasks:drawer.refresh')}</Button>
        {detailSnapshot ? <time dateTime={detailSnapshot.loadedAt}>{t('tasks:drawer.loadedAt', { time: formatDateTime(detailSnapshot.loadedAt, locale) })}</time> : null}
      </div>
      {loading ? <LoadingState /> : error ? <ErrorState error={error} onRetry={reload} /> : detail && timelineSnapshot ? (
        <div className="drawer-stack">
          <StopControl target="task" id={taskID!} canStop={detail.can_stop === true} initialStop={detail.stop as StopStatus | null | undefined} onChanged={reload} />
          <TaskRecoveryControl taskID={taskID!} status={String(detail.status || '')} onRecovered={() => { reload(); onRecovered() }} />
          <Descriptions size="small" column={{ xs: 1, sm: 2 }} bordered items={[
            { key: 'status', label: t('tasks:drawer.status'), children: <StatusTag status={String(detail.status || '')} /> },
            { key: 'role', label: t('tasks:drawer.role'), children: String(detail.role || '—') },
            { key: 'type', label: t('tasks:drawer.type'), children: String(detail.type || '—') },
            { key: 'run', label: t('tasks:drawer.currentRun'), children: <span className="mono">{String(detail.current_run_id || '—')}</span> },
            { key: 'generation', label: t('tasks:drawer.recoveryGeneration'), children: String(detail.recovery_generation ?? 0) },
            { key: 'attempts', label: t('tasks:drawer.attempts'), children: String(detail.attempt_count ?? '—') },
            { key: 'cycle', label: t('tasks:drawer.cycle'), children: `${String(detail.retry_cycle_attempt_count ?? 0)} / ${String(detail.retry_cycle_max_attempts ?? '—')}` },
            { key: 'objective', label: t('tasks:drawer.objective'), span: { xs: 1, sm: 2 }, children: String(detail.objective || '—') },
            { key: 'acceptance', label: t('tasks:drawer.acceptance'), span: { xs: 1, sm: 2 }, children: String(detail.acceptance_criteria || '—') },
            { key: 'error', label: t('tasks:drawer.error'), span: { xs: 1, sm: 2 }, children: <span className="error-copy">{String(detail.last_error || '—')}</span> },
          ]} />
          <TaskStateMachinePanel status={String(detail.status || '')} />
          <TaskContextDetail value={detail.context_json} />
          <section><div className="section-label">{t('tasks:drawer.lifecycle')}</div><Timeline items={timelineSnapshot.items.map((event) => ({
            color: timelineColor(event.status, theme.slots.timeline),
            children: <div className="timeline-entry"><div><strong>{event.title}</strong>{event.status ? <StatusTag status={event.status} /> : null}</div><p>{event.summary || t('tasks:drawer.noSummary')}</p><time>{formatDateTime(event.occurred_at, locale)}</time></div>,
          }))} /></section>
          <AuditJson label={t('tasks:drawer.rawTask')} value={detail} />
        </div>
      ) : null}
    </Drawer>
  )
}

function cleanValues(values: Record<string, unknown>) {
  return Object.fromEntries(Object.entries(values).filter(([, value]) => value).map(([key, value]) => [key, String(value)]))
}

function timelineColor(status: string, slots: TimelineSlots) {
  if (['failed', 'blocked', 'unavailable'].includes(status)) return slots.error
  if (['human_required', 'retry_pending', 'waiting_upstream'].includes(status)) return slots.warning
  if (['succeeded', 'approved'].includes(status)) return slots.success
  return slots.info
}
