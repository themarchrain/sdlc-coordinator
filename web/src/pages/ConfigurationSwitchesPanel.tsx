import { useCallback, useEffect, useState } from 'react'
import { Alert, Button, Divider, InputNumber, message, Space, Switch, Tag } from 'antd'
import { useTranslation } from 'react-i18next'

import { adminApi } from '../api/client'
import type { SettingView } from '../api/types'
import { uiText } from '../i18n'
import { displayRequestError } from '../i18n/requestError'
import { feedback } from '../ui/feedback'

const settingLabels: Record<string, string> = {
  'scheduler.paused': 'configuration:switches.schedulerPaused',
  'orchestrator.artifact_retention': 'configuration:switches.artifactRetention',
}

function byTopic(a: SettingView, b: SettingView): number {
  const keys = Object.keys(settingLabels)
  const rank = (key: string) => (keys.includes(key) ? keys.indexOf(key) : keys.length)
  return rank(a.key) - rank(b.key)
}

const durationPart = /^(\d+(?:\.\d+)?)(ns|us|µs|ms|s|m|h)/
const hourTolerance = 0.0001

function unitHours(unit: string): number {
  switch (unit) {
    case 'h': return 1
    case 'm': return 1 / 60
    case 's': return 1 / 3600
    case 'ms': return 1 / 3_600_000
    case 'us':
    case 'µs': return 1 / 3_600_000_000
    default: return 1 / 3_600_000_000_000
  }
}

function toHours(value: string): number | null {
  const raw = value.trim().replace(/^\+/, '')
  if (raw === '') return null
  if (raw === '0') return 0
  let rest = raw
  let hours = 0
  while (rest !== '') {
    const match = durationPart.exec(rest)
    if (match === null) return null
    hours += Number(match[1]) * unitHours(match[2])
    rest = rest.slice(match[0].length)
  }
  return hours
}

function roundHours(hours: number | null): number | null {
  return hours === null ? null : Math.round(hours * 10000) / 10000
}

type ConfigurationSwitchesPanelProps = {
  reviewTemplatesEnabled: boolean
  switchingReviewTemplates: boolean
  onToggleReviewTemplates: (enabled: boolean) => void
}

export function ConfigurationSwitchesPanel({
  reviewTemplatesEnabled,
  switchingReviewTemplates,
  onToggleReviewTemplates,
}: ConfigurationSwitchesPanelProps) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [items, setItems] = useState<SettingView[]>([])
  const [failed, setFailed] = useState(false)

  const load = useCallback(async () => {
    try {
      const result = await adminApi.listSettings()
      setItems(result.items)
      setFailed(false)
    } catch {
      setFailed(true)
    }
  }, [])

  useEffect(() => {
    if (open) void load()
  }, [open, load])

  if (!open) {
    return <div className="surface-panel configuration-history-entry">
      <Button onClick={() => setOpen(true)}>{t('configuration:switches.entry')}</Button>
      <span>{t('configuration:switches.entryDescription')}</span>
    </div>
  }

  return <section className="surface-panel configuration-switch-card">
    <div className="configuration-inline-title">
      <div className="configuration-switch-head">
        <h3>{t('configuration:switches.title')}</h3>
        <Tag color="success">{t('configuration:switches.immediate')}</Tag>
      </div>
      <Button onClick={() => setOpen(false)}>{t('configuration:switches.collapse')}</Button>
    </div>

    <div className="configuration-switch-head"><strong>{t('configuration:switches.featureGroup')}</strong></div>
    <div className="configuration-switch-row">
      <div>
        <strong>{t('configuration:switches.reviewTemplates')}</strong>
      </div>
      <Switch
        checked={reviewTemplatesEnabled}
        loading={switchingReviewTemplates}
        checkedChildren={t('configuration:switches.on')}
        unCheckedChildren={t('configuration:switches.off')}
        aria-label={t('configuration:switches.reviewTemplatesAria')}
        onChange={(checked) => onToggleReviewTemplates(checked)}
      />
    </div>

    <Divider />

    <div className="configuration-switch-head"><strong>{t('configuration:switches.runtimeGroup')}</strong></div>
    {failed
      ? <Alert
        className="configuration-alert"
        type="error"
        showIcon
        message={t('configuration:switches.loadFailed')}
        action={<Button size="small" onClick={() => void load()}>{t('configuration:switches.retry')}</Button>}
      />
      : null}
    {[...items].sort(byTopic).map((item) => <RuntimeSettingRow key={item.key} item={item} onSaved={load} />)}
  </section>
}

function RuntimeSettingRow({ item, onSaved }: { item: SettingView; onSaved: () => Promise<void> }) {
  const { t } = useTranslation()
  const [busy, setBusy] = useState(false)
  const [input, setInput] = useState<number | null>(() => roundHours(toHours(item.value)))
  const labelKey = settingLabels[item.key]
  const label = labelKey ? t(labelKey) : item.key

  useEffect(() => {
    setInput(roundHours(toHours(item.value)))
  }, [item])

  const write = async (run: () => Promise<unknown>, doneKey: string) => {
    setBusy(true)
    try {
      await run()
      feedback.message.success(uiText(doneKey))
      await onSaved()
    } catch (reason) {
      feedback.message.error(displayRequestError(reason, 'configuration:switches.saveFailed'))
    } finally {
      setBusy(false)
    }
  }

  const storedHours = item.kind === 'duration' ? toHours(item.value) : null
  const next = item.kind === 'duration' && input !== null ? `${input}h` : undefined
  const dirty = input !== null && (storedHours === null || Math.abs(input - storedHours) > hourTolerance)

  return <div className="configuration-switch-row">
    <div>
      <strong>{label}</strong>
      {item.source === 'invalid' ? <Tag color="error">{t('configuration:switches.invalidStored', { value: item.value })}</Tag> : null}
      {item.source === 'stored' && item.updated_by ? <p className="form-note">{t('configuration:switches.updatedBy', { user: item.updated_by })}</p> : null}
    </div>
    <Space>
      {item.source !== 'default'
        ? <Button type="link" loading={busy} onClick={() => void write(() => adminApi.resetSetting(item.key), 'configuration:switches.defaultRestored')}>{t('configuration:switches.resetDefault')}</Button>
        : null}
      {item.kind === 'bool'
        ? <Switch
          checked={item.source !== 'invalid' && item.value === 'true'}
          loading={busy}
          disabled={item.source === 'invalid'}
          checkedChildren={t('configuration:switches.on')}
          unCheckedChildren={t('configuration:switches.off')}
          aria-label={label}
          onChange={(checked) => void write(() => adminApi.updateSetting(item.key, checked ? 'true' : 'false'), 'configuration:switches.saved')}
        />
        : <>
          <InputNumber aria-label={label} value={input} onChange={(value) => setInput(typeof value === 'number' ? value : null)} />
          <Button
            disabled={!dirty}
            loading={busy}
            onClick={() => void write(() => adminApi.updateSetting(item.key, next ?? item.value), 'configuration:switches.saved')}
          >{t('configuration:switches.save')}</Button>
        </>}
    </Space>
  </div>
}
