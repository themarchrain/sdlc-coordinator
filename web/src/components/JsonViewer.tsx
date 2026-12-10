import { Button, Tooltip } from 'antd'
import { CopyOutlined } from '@ant-design/icons'
import { useTranslation } from 'react-i18next'

function formatted(value: unknown): string {
  if (typeof value === 'string' && !value.trim()) return '—'
  return JSON.stringify(normalizeJSON(value), null, 2)
}

function normalizeJSON(value: unknown, key = ''): unknown {
  if (typeof value === 'string' && (key.endsWith('_json') || key === '')) {
    try {
      return normalizeJSON(JSON.parse(value))
    } catch {
      return value
    }
  }
  if (Array.isArray(value)) return value.map((item) => normalizeJSON(item))
  if (value && typeof value === 'object') {
    return Object.fromEntries(Object.entries(value).map(([childKey, childValue]) => [childKey, normalizeJSON(childValue, childKey)]))
  }
  return value ?? null
}

export function JsonViewer({ value, label }: { value: unknown; label?: string }) {
  const { t } = useTranslation()
  const text = formatted(value)
  const resolvedLabel = label ?? t('common:rawData')
  return (
    <section className="json-viewer">
      <div className="json-viewer__bar">
        <span>{resolvedLabel}</span>
        <Tooltip title={t('common:copy')}>
          <Button type="text" size="small" aria-label={t('common:copyAria', { label: resolvedLabel })} icon={<CopyOutlined />} onClick={() => navigator.clipboard?.writeText(text)} />
        </Tooltip>
      </div>
      <pre>{text}</pre>
    </section>
  )
}
