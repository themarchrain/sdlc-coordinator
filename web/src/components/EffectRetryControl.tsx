import { useRef, useState } from 'react'
import { Button } from 'antd'
import { useTranslation } from 'react-i18next'

import { adminApi } from '../api/client'
import { useWorkspaceSession } from '../app/workspaceSession'
import { uiText } from '../i18n'
import { displayRequestError } from '../i18n/requestError'
import { feedback } from '../ui/feedback'

export interface EffectRetryControlProps {
  effectId: string
  status: string
  createdAt?: unknown
  onChanged?: () => void
}

export function EffectRetryControl({ effectId, status, createdAt, onChanged }: EffectRetryControlProps) {
  const { role, session, superAdmin } = useWorkspaceSession()
  const { t } = useTranslation()
  const [busy, setBusy] = useState(false)
  const sending = useRef(false)

  const permitted = role === 'tenant_admin' || ((superAdmin || role === 'super_admin') && Boolean(session?.support?.active && session.scope.tenant))
  if (!permitted) return null
  if (status !== 'failed' && status !== 'delivery_unverified') return null

  const retry = async () => {
    if (sending.current) return
    sending.current = true
    setBusy(true)
    try {
      await adminApi.retryEffect(effectId)
      feedback.message.success(uiText('operations:effectRestored'))
      onChanged?.()
    } catch (error) {
      feedback.message.error(displayRequestError(error, 'operations:effectRetryFailed'))
    } finally {
      sending.current = false
      setBusy(false)
    }
  }

  if (status === 'delivery_unverified') {
    return (
      <section className="drawer-stack">
        <Button disabled title={t('operations:requeueHint')}>{t('operations:requeue')}</Button>
        <p>{t('operations:requeueHint')}</p>
      </section>
    )
  }

  const created = createdAt ? new Date(String(createdAt)).getTime() : NaN
  const expired = Number.isFinite(created) && Date.now() - created > 24 * 60 * 60 * 1000
  return (
    <section className="drawer-stack">
      <Button type="primary" loading={busy} disabled={busy} onClick={retry}>{t('operations:requeue')}</Button>
      {expired ? <p>{t('operations:requeueExpiredHint')}</p> : null}
    </section>
  )
}
