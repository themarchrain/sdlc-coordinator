import { useEffect, useState } from 'react'
import { Alert, Button, Form, InputNumber, message, Modal, Space } from 'antd'
import { EditOutlined, PlayCircleOutlined } from '@ant-design/icons'
import { useTranslation } from 'react-i18next'

import { adminApi } from '../api/client'
import type { TickRequest, TickResult } from '../api/types'
import { ErrorState, LoadingState } from '../components/PageState'
import { PageHeading } from '../components/PageHeading'
import { uiText } from '../i18n'
import { displayRequestError } from '../i18n/requestError'
import { feedback } from '../ui/feedback'

type TickResultGroupKey = 'polled_runs' | 'reconciled_writebacks' | 'finalized_results' | 'recoveries' | 'dispatched_tasks' | 'dispatch_failures' | 'executed_effects'

const resultGroups: Array<{ key: TickResultGroupKey; labelKey: string; noun: string }> = [
  { key: 'polled_runs', labelKey: 'operations:groups.polledRuns', noun: 'Run' },
  { key: 'reconciled_writebacks', labelKey: 'operations:groups.reconciledWritebacks', noun: 'Writeback' },
  { key: 'finalized_results', labelKey: 'operations:groups.finalizedResults', noun: 'Result' },
  { key: 'recoveries', labelKey: 'operations:groups.recoveries', noun: 'Task' },
  { key: 'dispatched_tasks', labelKey: 'operations:groups.dispatchedTasks', noun: 'Task' },
  { key: 'dispatch_failures', labelKey: 'operations:groups.dispatchFailures', noun: 'Task' },
  { key: 'executed_effects', labelKey: 'operations:groups.executedEffects', noun: 'Effect' },
]

const limitFields: Array<{ name: keyof TickRequest; labelKey: string }> = [
  { name: 'dispatch_limit', labelKey: 'operations:dispatch' },
  { name: 'poll_limit', labelKey: 'operations:poll' },
  { name: 'reconciliation_limit', labelKey: 'operations:reconciliation' },
  { name: 'finalization_limit', labelKey: 'operations:finalization' },
  { name: 'recovery_limit', labelKey: 'operations:recovery' },
  { name: 'effect_limit', labelKey: 'operations:effect' },
]

export function OperationsPage() {
  const { t } = useTranslation()
  const [form] = Form.useForm<TickRequest>()
  const [defaultsError, setDefaultsError] = useState<unknown>()
  const [loading, setLoading] = useState(true)
  const [editing, setEditing] = useState(false)
  const [confirmOpen, setConfirmOpen] = useState(false)
  const [running, setRunning] = useState(false)
  const [result, setResult] = useState<TickResult>()

  useEffect(() => {
    adminApi.tickDefaults().then((value) => form.setFieldsValue(value)).catch(setDefaultsError)
      .finally(() => setLoading(false))
  }, [form])

  const runTick = async () => {
    setConfirmOpen(false)
    setRunning(true)
    try {
      const value = await form.validateFields()
      const tickResult = await adminApi.tick(value)
      setResult(tickResult)
      feedback.message.success(uiText('operations:tickDone'))
    } catch (error) {
      feedback.message.error(displayRequestError(error, 'operations:tickFailed'))
    } finally {
      setRunning(false)
    }
  }

  const saveEdit = async () => {
    try {
      await form.validateFields()
      setEditing(false)
      feedback.message.success(uiText('operations:saved'))
    } catch {
      feedback.message.error(uiText('operations:formInvalid'))
    }
  }

  const cancelEdit = () => {
    setEditing(false)
    adminApi.tickDefaults().then((value) => form.setFieldsValue(value)).catch(setDefaultsError)
  }

  return <div>
    <PageHeading eyebrow={t('operations:headingEyebrow')} title={t('operations:headingTitle')} />
    {loading ? <LoadingState /> : <div className="operations-grid">
      <section className="surface-panel operation-console">
        <div className="panel-heading"><div><h2>{t('operations:tickTitle')}</h2></div></div>
        {defaultsError ? <ErrorState error={defaultsError} /> : null}
        <Alert type="warning" showIcon message={t('operations:tickWarning')} />
        <Form form={form} layout="vertical" className="tick-form">
          <div className="limit-grid">
            {limitFields.map((field) => <Form.Item key={field.name} name={field.name} label={t('operations:limitLabel', { label: t(field.labelKey) })}><InputNumber min={0} precision={0} className="full-width" disabled={!editing} /></Form.Item>)}
          </div>
          <div className="tick-form-actions">
            {editing ? (
              <Space>
                <Button onClick={cancelEdit}>{t('operations:cancel')}</Button>
                <Button type="primary" onClick={saveEdit}>{t('operations:save')}</Button>
              </Space>
            ) : (
              <Space>
                <Button type="primary" icon={<PlayCircleOutlined />} loading={running} onClick={() => setConfirmOpen(true)}>{t('operations:runTick')}</Button>
                <Button icon={<EditOutlined />} onClick={() => setEditing(true)}>{t('operations:editParameters')}</Button>
              </Space>
            )}
          </div>
          <p className="form-note">{t('operations:tickNote')}</p>
        </Form>
        {result ? <div className="tick-result"><div className="section-label">{t('operations:tickResult')}</div><div className="metric-matrix">{resultGroups.map((group) => <div key={group.key}><span>{t(group.labelKey)}</span><strong>{t('operations:metric', { count: (result[group.key] ?? []).length, noun: group.noun })}</strong></div>)}</div></div> : null}
      </section>
    </div>}
    <Modal title={t('operations:confirmTitle')} open={confirmOpen} onCancel={() => setConfirmOpen(false)} onOk={runTick} okText={t('operations:confirmOk')} cancelText={t('operations:cancel')}>
      <p>{t('operations:confirmBody')}</p>
    </Modal>
  </div>
}
