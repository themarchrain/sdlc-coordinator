import { useEffect, useRef, useState } from 'react'
import { Alert, Button, Checkbox, Descriptions, Input, Modal, Space } from 'antd'
import { useTranslation } from 'react-i18next'

import { adminApi, AdminApiError } from '../api/client'
import type { ExecutionExitConfirmation, RecoverTaskResponse, RecoveryAssessment, UnconfirmedExecution } from '../api/types'
import { useWorkspaceSession } from '../app/workspaceSession'
import { getLocaleSnapshot, uiText, useAppLocale } from '../i18n'
import { formatDateTime } from '../i18n/format'
import { displayRequestError } from '../i18n/requestError'

export interface TaskRecoveryControlProps {
  taskID: string
  status: string
  onRecovered: () => void
}

let requestSequence = 0

type RecoveryFailureKind = 'stale' | 'unavailable' | 'unknown' | 'refused' | 'missing'

interface RecoveryFailure {
  kind: RecoveryFailureKind
  message: string
  refresh?: boolean
}

// describeRecoveryFailure maps a server answer to what the operator can do next.
// Only a network error or a server failure leaves the outcome unknown.
function describeRecoveryFailure(cause: unknown): RecoveryFailure {
  if (!(cause instanceof AdminApiError)) {
    return { kind: 'unknown', message: uiText('tasks:recovery.failure.unknown') }
  }
  switch (cause.status) {
    case 400:
      if (cause.code === 'recovery_risk_confirmation_required') {
        return { kind: 'stale', message: uiText('tasks:recovery.failure.riskChanged'), refresh: true }
      }
      return { kind: 'refused', message: uiText('tasks:recovery.failure.invalidRequest') }
    case 403:
      return { kind: 'refused', message: uiText('tasks:recovery.failure.forbidden') }
    case 404:
      return { kind: 'missing', message: uiText('tasks:recovery.failure.missing') }
    case 409:
      if (cause.code === 'execution_still_running') return { kind: 'refused', message: uiText('tasks:recovery.failure.stillRunning') }
      if (cause.code === 'execution_exit_not_required') return { kind: 'stale', message: uiText('tasks:recovery.failure.exitNotRequired'), refresh: true }
      if (cause.code === 'execution_status_unknown') return { kind: 'refused', message: uiText('tasks:recovery.failure.statusUnknown') }
      if (cause.code === 'execution_not_found') return { kind: 'stale', message: uiText('tasks:recovery.failure.executionMissing'), refresh: true }
      if (cause.code === 'execution_evidence_changed') return { kind: 'stale', message: uiText('tasks:recovery.failure.evidenceChanged'), refresh: true }
      if (cause.code === 'recovery_request_conflict') return { kind: 'stale', message: uiText('tasks:recovery.failure.requestConflict'), refresh: true }
      return { kind: 'stale', message: uiText('tasks:recovery.failure.stateChanged'), refresh: true }
    case 503:
      return { kind: 'unavailable', message: uiText('tasks:recovery.failure.checkUnavailable') }
    default:
      return { kind: 'unknown', message: uiText('tasks:recovery.failure.unknown') }
  }
}

// isRequestConflict reports the one answer that retires a request id: the
// server already tied that id to another confirmation.
function isRequestConflict(cause: unknown) {
  return cause instanceof AdminApiError && cause.status === 409 && cause.code === 'recovery_request_conflict'
}

function newRequestID() {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') return crypto.randomUUID()
  requestSequence += 1
  return `recovery-${Date.now()}-${requestSequence}`
}

type ExecutionExitFeedback = { kind: 'success' | 'info'; message: string }

export function TaskRecoveryControl(props: TaskRecoveryControlProps) {
  const { session, role, superAdmin } = useWorkspaceSession()
  const tenantID = session?.scope.tenant?.id
  const permitted = Boolean(session && tenantID) && (role === 'member' || role === 'tenant_admin' || (superAdmin && Boolean(session?.support?.active)))
  const canConfirmExit = Boolean(session && tenantID) && (role === 'tenant_admin' || (superAdmin && Boolean(session?.support?.active)))
  const identity = `${session?.user.id ?? ''}:${tenantID ?? ''}:${role}:${superAdmin}:${props.taskID}:${props.status}`
  return <TaskRecoveryControlBody key={identity} {...props} permitted={permitted} canConfirmExit={canConfirmExit} />
}

function TaskRecoveryControlBody({ taskID, status, onRecovered, permitted, canConfirmExit }: TaskRecoveryControlProps & { permitted: boolean; canConfirmExit: boolean }) {
  const { t } = useTranslation()
  const { locale, revision } = useAppLocale()
  const [assessment, setAssessment] = useState<RecoveryAssessment>()
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string>()
  const [errorKind, setErrorKind] = useState<RecoveryFailureKind>()
  const [reloadVersion, setReloadVersion] = useState(0)
  const [riskOpen, setRiskOpen] = useState(false)
  const [riskAcknowledged, setRiskAcknowledged] = useState(false)
  const [reason, setReason] = useState('')
  const [formError, setFormError] = useState<string>()
  const [submitting, setSubmitting] = useState(false)
  const [adopted, setAdopted] = useState<RecoverTaskResponse>()
  const [exitFeedback, setExitFeedback] = useState<ExecutionExitFeedback>()
  const sending = useRef(false)
  const mounted = useRef(true)
  const requestID = useRef('')
  const lastRevision = useRef('')
  const scopeRef = useRef('')

  useEffect(() => {
    mounted.current = true
    return () => { mounted.current = false }
  }, [])

  useEffect(() => {
    scopeRef.current = `${taskID}:${assessment?.block_revision ?? ''}`
  }, [taskID, assessment?.block_revision])

  useEffect(() => {
    if (!permitted || status !== 'blocked') {
      setLoading(false)
      return
    }
    let current = true
    const controller = new AbortController()
    const issuedRevision = getLocaleSnapshot().revision
    const isCurrent = () => current && getLocaleSnapshot().revision === issuedRevision
    setLoading(true)
    setError(undefined)
    adminApi.taskRecovery(taskID, controller.signal).then((next) => {
      if (!isCurrent()) return
      if (lastRevision.current && lastRevision.current !== next.block_revision) {
        requestID.current = ''
        setRiskOpen(false)
        setRiskAcknowledged(false)
        setReason('')
        setFormError(undefined)
      }
      lastRevision.current = next.block_revision
      setAssessment(next)
      setLoading(false)
    }).catch((cause) => {
      if (!isCurrent() || controller.signal.aborted) return
      setError(displayRequestError(cause, 'tasks:recovery.failure.loadFailed'))
      setLoading(false)
    })
    return () => { current = false; controller.abort() }
  }, [taskID, status, permitted, reloadVersion, revision])

  useEffect(() => {
    if (!riskOpen || !assessment) return
    if (assessment.eligible && (assessment.safety_blockers ?? []).length === 0) return
    setRiskOpen(false)
    setRiskAcknowledged(false)
    setReason('')
    setFormError(undefined)
  }, [riskOpen, assessment])

  if (!permitted || status !== 'blocked') return null
  if (loading && !assessment) return <Alert type="info" message={t('tasks:recovery.loading')} />
  if (error && !assessment) {
    return <Alert type="error" message={error} action={<Button size="small" onClick={() => setReloadVersion((value) => value + 1)}>{t('tasks:recovery.retryCheck')}</Button>} />
  }
  if (!assessment) return null

  const safetyBlockers = assessment.safety_blockers ?? []
  const canRecover = !loading && !error && assessment.eligible && safetyBlockers.length === 0
  const buttonLabel = assessment.requires_risk_confirmation ? t('tasks:recovery.button.risk') : t('tasks:recovery.button.recover')

  const openRisk = () => {
    setRiskAcknowledged(false)
    setReason('')
    setFormError(undefined)
    setRiskOpen(true)
  }

  const closeRisk = () => {
    setRiskOpen(false)
    setRiskAcknowledged(false)
    setReason('')
    setFormError(undefined)
  }

  const submit = async () => {
    if (sending.current || !assessment) return
    if (!assessment.eligible || safetyBlockers.length > 0) {
      closeRisk()
      setError(t('tasks:recovery.cannotRecover'))
      setErrorKind('refused')
      return
    }
    if (assessment.requires_risk_confirmation && (!riskAcknowledged || !reason.trim())) {
      setFormError(t('tasks:recovery.form.confirmRisk'))
      return
    }
    sending.current = true
    setSubmitting(true)
    setFormError(undefined)
    if (!requestID.current) requestID.current = newRequestID()
    const scopeAtStart = scopeRef.current
    try {
      const result = await adminApi.recoverTask(taskID, {
        request_id: requestID.current,
        block_revision: assessment.block_revision,
        reason: reason.trim(),
        acknowledge_unknown_risk: assessment.requires_risk_confirmation && riskAcknowledged,
      })
      if (!mounted.current || scopeRef.current !== scopeAtStart) return
      setAdopted(result)
      setRiskOpen(false)
      onRecovered()
    } catch (cause) {
      if (!mounted.current || scopeRef.current !== scopeAtStart) return
      const failure = describeRecoveryFailure(cause)
      setError(failure.message)
      setErrorKind(failure.kind)
      if (failure.refresh) setReloadVersion((value) => value + 1)
    } finally {
      sending.current = false
      setSubmitting(false)
    }
  }

  return <section className="drawer-stack" aria-label={t('tasks:recovery.sectionAria')}>
    {adopted ? <Alert type="success" message={t('tasks:recovery.recoveryAccepted')} description={t('tasks:recovery.generationLine', { from: adopted.recovery.source_generation, to: adopted.recovery.target_generation })} /> : null}
    {exitFeedback ? <Alert type={exitFeedback.kind} message={exitFeedback.message} /> : null}
    <Descriptions size="small" bordered column={1} items={[
      { key: 'classification', label: t('tasks:recovery.labels.classification'), children: assessment.classification === 'transient' || assessment.classification === 'prerequisite' || assessment.classification === 'fatal' || assessment.classification === 'unknown' ? t(`tasks:recovery.classification.${assessment.classification}`) : assessment.classification },
      { key: 'reason', label: t('tasks:recovery.labels.reason'), children: assessment.reason_summary || '—' },
      { key: 'stage', label: t('tasks:recovery.labels.stage'), children: assessment.failure_stage || '—' },
      { key: 'source_run', label: t('tasks:recovery.labels.sourceRun'), children: assessment.source_run_id || '—' },
      { key: 'checked_at', label: t('tasks:recovery.labels.checkedAt'), children: formatDateTime(assessment.checked_at, locale) },
      { key: 'failure', label: t('tasks:recovery.labels.failure'), children: <span className="error-copy">{assessment.failure_summary || '—'}</span> },
    ]} />
    {safetyBlockers.length > 0 ? <Alert type="warning" message={t('tasks:recovery.blockersTitle')} description={<>
      <ul>{safetyBlockers.map((blocker) => <li key={blocker.code}>{blocker.remediation ? t('tasks:recovery.blockerLine', { summary: blocker.summary, remediation: blocker.remediation }) : blocker.summary}</li>)}</ul>
      {canConfirmExit && safetyBlockers.some((blocker) => blocker.code === 'execution_unconfirmed')
        ? <ExecutionExitConfirm taskID={taskID} executions={assessment.unconfirmed_executions ?? []}
          onPick={() => setExitFeedback(undefined)}
          onConfirmed={(feedback) => { if (feedback) setExitFeedback(feedback); setReloadVersion((value) => value + 1) }} />
        : null}
    </>} /> : null}
    {!canRecover && safetyBlockers.length === 0 ? <Alert type="warning" message={assessment.reason_summary || t('tasks:recovery.cannotRecover')} /> : null}
    {error ? <Alert type="error" message={error} action={errorKind === 'stale' || errorKind === 'unavailable' || errorKind === 'unknown' ? <Button size="small" onClick={() => {
      if (errorKind === 'unavailable') {
        setError(undefined)
        setErrorKind(undefined)
        void submit()
      } else {
        setReloadVersion((value) => value + 1)
      }
    }}>{errorKind === 'unavailable' ? t('tasks:recovery.action.retry') : errorKind === 'stale' ? t('tasks:recovery.action.refreshEligibility') : t('tasks:recovery.action.refreshTask')}</Button> : undefined} /> : null}
    {canRecover && !adopted ? <Space>
      <Button type={assessment.requires_risk_confirmation ? 'default' : 'primary'} danger={assessment.requires_risk_confirmation} loading={submitting} disabled={submitting} onClick={assessment.requires_risk_confirmation ? openRisk : submit}>{buttonLabel}</Button>
    </Space> : null}
    <Modal open={riskOpen} title={t('tasks:recovery.modal.title')} okText={t('tasks:recovery.modal.ok')} cancelText={t('tasks:recovery.modal.cancel')} confirmLoading={submitting} okButtonProps={{ disabled: !riskAcknowledged || !reason.trim() || submitting }} onCancel={closeRisk} onOk={submit}>
      <Space direction="vertical" size="middle" style={{ width: '100%' }}>
        <Alert type="warning" message={t('tasks:recovery.riskCopy')} />
        <Checkbox checked={riskAcknowledged} onChange={(event) => setRiskAcknowledged(event.target.checked)}>{t('tasks:recovery.form.ack')}</Checkbox>
        <Input.TextArea aria-label={t('tasks:recovery.form.reasonAria')} value={reason} onChange={(event) => setReason(event.target.value)} maxLength={1000} showCount rows={4} placeholder={t('tasks:recovery.form.reasonPlaceholder')} />
        {formError ? <span className="error-copy">{formError}</span> : null}
      </Space>
    </Modal>
  </section>
}

function ExecutionExitConfirm({ taskID, executions, onPick, onConfirmed }: { taskID: string; executions: UnconfirmedExecution[]; onPick: () => void; onConfirmed: (feedback?: ExecutionExitFeedback) => void }) {
  const { t } = useTranslation()
  const [target, setTarget] = useState<UnconfirmedExecution>()
  const [acknowledged, setAcknowledged] = useState(false)
  const [reason, setReason] = useState('')
  const [error, setError] = useState<string>()
  const [submitting, setSubmitting] = useState(false)
  const sending = useRef(false)
  const pending = useRef({ id: '', key: '' })

  const close = () => {
    setTarget(undefined)
    setAcknowledged(false)
    setReason('')
    setError(undefined)
  }

  const submit = async () => {
    if (!target || sending.current || !acknowledged || !reason.trim()) return
    sending.current = true
    setSubmitting(true)
    setError(undefined)
    // 请求编号绑定实际发送的完整确认内容：同一内容重试复用编号，
    // 换任务、执行、指纹或说明都算新请求。
    const confirmation = {
      execution_id: target.execution_id, expected_fingerprint: target.fingerprint, reason: reason.trim(),
    }
    const key = JSON.stringify([taskID, confirmation.execution_id, confirmation.expected_fingerprint, confirmation.reason])
    if (!pending.current.id || pending.current.key !== key) pending.current = { id: newRequestID(), key }
    try {
      const stored = await adminApi.confirmExecutionExit(taskID, { request_id: pending.current.id, ...confirmation })
      pending.current = { id: '', key: '' }
      close()
      onConfirmed({ kind: 'success', message: remoteOutcomeCopy(stored) })
    } catch (cause) {
      if (isRequestConflict(cause)) {
        // 服务端已判定该编号属于另一份确认：废弃它，人工再确认时换新编号。
        pending.current = { id: '', key: '' }
      }
      const failure = describeRecoveryFailure(cause)
      if (failure.refresh) {
        // 证据已变化：关窗刷新，但把原因交给父组件留在页面上，
        // 否则阻断一解除子组件就卸载，操作员不知道为何被拒。
        close()
        onConfirmed({ kind: 'info', message: failure.message })
        return
      }
      setError(failure.message)
    } finally {
      sending.current = false
      setSubmitting(false)
    }
  }

  if (executions.length === 0) return null

  return <>
    <ul>
      {executions.map((execution) => <li key={execution.execution_id}>
        <code>{execution.execution_id}</code>{t('tasks:recovery.exit.line', { run: execution.run_id, status: execution.status })}
        {' '}<Button size="small" onClick={() => { onPick(); setTarget(execution) }}>{t('tasks:recovery.exit.confirmedButton')}</Button>
      </li>)}
    </ul>
    <Modal open={Boolean(target)} title={t('tasks:recovery.exit.modalTitle')} okText={t('tasks:recovery.exit.modalOk')} cancelText={t('tasks:recovery.exit.cancel')} confirmLoading={submitting} okButtonProps={{ disabled: !acknowledged || !reason.trim() || submitting }} onCancel={close} onOk={submit}>
      <Space direction="vertical" size="middle" style={{ width: '100%' }}>
        <Alert type="warning" message={t('tasks:recovery.exit.warning')} />
        {target ? <span>{t('tasks:recovery.exit.target')}<code>{target.execution_id}</code>{t('tasks:recovery.exit.line', { run: target.run_id, status: target.status })}</span> : null}
        <Checkbox checked={acknowledged} onChange={(event) => setAcknowledged(event.target.checked)}>{t('tasks:recovery.exit.ack')}</Checkbox>
        <Input.TextArea aria-label={t('tasks:recovery.exit.reasonAria')} value={reason} onChange={(event) => setReason(event.target.value)} maxLength={1000} showCount rows={3} placeholder={t('tasks:recovery.exit.reasonPlaceholder')} />
        {error ? <span className="error-copy">{error}</span> : null}
      </Space>
    </Modal>
  </>
}

// remoteOutcomeCopy reports what the runner answered, so the operator can tell
// an attested exit from one the runner confirmed.
function remoteOutcomeCopy(stored: ExecutionExitConfirmation) {
  const detail = stored.remote_message ? uiText('tasks:recovery.exit.detailSuffix', { message: stored.remote_message }) : ''
  switch (stored.remote_state) {
    case 'terminal':
      return uiText('tasks:recovery.exit.outcomeTerminal', { detail })
    case 'not_found':
      return uiText('tasks:recovery.exit.outcomeNotFound', { detail })
    default:
      return uiText('tasks:recovery.exit.outcomeUnknown', { detail })
  }
}
