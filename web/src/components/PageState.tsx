import { Alert, Button, Empty, Skeleton } from 'antd'
import { useTranslation } from 'react-i18next'

import { displayRequestError } from '../i18n/requestError'

export function LoadingState({ rows = 4 }: { rows?: number }) {
  const { t } = useTranslation()
  return <div className="state-box" aria-label={t('common:loading')}><Skeleton active paragraph={{ rows }} /></div>
}

export function ErrorState({ error, onRetry, fallbackKey }: { error: unknown; onRetry?: () => void; fallbackKey?: string }) {
  const { t } = useTranslation()
  return <Alert type="error" showIcon message={t('common:dataLoadFailed')} description={displayRequestError(error, fallbackKey)} action={onRetry ? <Button size="small" onClick={onRetry}>{t('common:reload')}</Button> : undefined} />
}

export function EmptyState({ description }: { description?: string }) {
  const { t } = useTranslation()
  return <div className="state-box"><Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={description ?? t('common:noRecords')} /></div>
}
