import { useEffect, useRef, useState } from 'react'
import { Alert, Button, Descriptions } from 'antd'
import { useTranslation } from 'react-i18next'
import { adminApi } from '../api/client'
import type { StopStatus, StopTarget } from '../api/types'
import { useWorkspaceSession } from '../app/workspaceSession'
import { useAppLocale } from '../i18n'
import { formatDateTime } from '../i18n/format'
import { displayRequestError } from '../i18n/requestError'

export interface StopControlProps {
  target: StopTarget
  id: string
  canStop: boolean
  initialStop?: StopStatus | null
  onChanged?: () => void
}

function isConfirmed(stop?: StopStatus | null) {
  return stop?.delivery_status === 'confirmed' && (stop.confirmation_kind === 'no_remote_target' || stop.confirmation_kind === 'create_blocked' || (stop.confirmation_kind === 'execution_exited' && stop.exit_confirmed))
}

export function StopControl(props: StopControlProps) {
  const { role, session, superAdmin } = useWorkspaceSession()
  const permitted = role === 'tenant_admin' || ((superAdmin || role === 'super_admin') && Boolean(session?.support?.active && session.scope.tenant))
  const identity = `${session?.user.id ?? ''}:${session?.scope.tenant?.id ?? ''}:${role}:${props.target}:${props.id}`
  return <StopControlBody key={identity} {...props} permitted={permitted} />
}

function StopControlBody({ target, id, canStop, initialStop, onChanged, permitted }: StopControlProps & { permitted: boolean }) {
  const { t } = useTranslation()
  const { locale } = useAppLocale()
  const [stop, setStop] = useState(initialStop)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()
  const sending = useRef(false)
  const active = useRef(true)

  useEffect(() => { active.current = true; return () => { active.current = false } }, [])
  useEffect(() => { if (initialStop) setStop(initialStop) }, [initialStop])

  useEffect(() => {
    if (!stop || isConfirmed(stop)) return
    let current = true
    let timer: ReturnType<typeof setTimeout>
    const controller = new AbortController()
    const poll = async () => {
      try {
        const detail = await adminApi.getTask(stop.task_id, controller.signal)
        if (!current) return
        const next = detail.stop as StopStatus | undefined
        if (next?.stop_id === stop.stop_id && next.task_id === stop.task_id) {
          setStop(next)
          if (isConfirmed(next)) { onChanged?.(); return }
        }
      } catch (reason) {
        if (!current) return
        setError(displayRequestError(reason, 'tasks:stop.loadFailed'))
      }
      if (current) timer = setTimeout(poll, 2000)
    }
    timer = setTimeout(poll, 2000)
    return () => { current = false; clearTimeout(timer); controller.abort() }
  }, [stop, onChanged])

  const stopNow = async () => {
    if (sending.current) return
    sending.current = true
    setBusy(true)
    setError(undefined)
    try {
      const result = await adminApi.stopTarget(target, id)
      if (!active.current) return
      setStop(result)
      onChanged?.()
    } catch (reason) {
      if (active.current) setError(displayRequestError(reason, 'tasks:stop.requestFailed'))
    } finally {
      sending.current = false
      if (active.current) setBusy(false)
    }
  }

  const label = stop?.confirmation_kind === 'no_remote_target' ? t('tasks:stop.state.noRemoteTarget')
    : stop?.confirmation_kind === 'create_blocked' ? t('tasks:stop.state.createBlocked')
      : stop?.confirmation_kind === 'execution_exited' && stop.exit_confirmed ? t('tasks:stop.state.executionExited')
        : stop?.scope === 'execution_cleanup' ? t('tasks:stop.state.executionCleanup') : t('tasks:stop.state.waiting')

  if (!stop && !error && (!permitted || !canStop)) return null
  return <section className="drawer-stack" aria-label={t('tasks:stop.aria')}>
    {permitted && canStop && !stop ? <Button danger loading={busy} disabled={busy} onClick={stopNow}>{t('tasks:stop.stop')}</Button> : null}
    {error ? <Alert type="error" message={error} /> : null}
    {stop ? <>
      <Alert type={isConfirmed(stop) ? 'info' : 'warning'} message={label} />
      {stop.scope === 'execution_cleanup' ? <p>{t('tasks:stop.cleanupNote')}</p> : null}
      <Descriptions size="small" bordered column={1} items={[
        { key: 'actor', label: t('tasks:stop.actor'), children: stop.requested_by },
        { key: 'time', label: t('tasks:stop.time'), children: formatDateTime(stop.requested_at, locale) },
        { key: 'reason', label: t('tasks:stop.reason'), children: stop.reason || '—' },
      ]} />
      {(stop.unknown_writebacks || stop.unknown_messages) ? <p>{t('tasks:stop.unknownActions', { writebacks: stop.unknown_writebacks || 0, messages: stop.unknown_messages || 0 })}</p> : null}
    </> : null}
  </section>
}
