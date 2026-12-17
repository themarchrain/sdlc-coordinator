import { useCallback, useEffect, useState } from 'react'
import { Alert, Button, Input, message, Modal, Space, Spin, Tag } from 'antd'
import { useTranslation } from 'react-i18next'

import { adminApi } from '../api/client'
import type { Connector, ConnectorConfiguration, ConnectorConfigurationSettings } from '../api/types'
import { TermHint } from './TermHint'
import { uiText } from '../i18n'
import { displayRequestError } from '../i18n/requestError'
import { feedback } from '../ui/feedback'

type Props = {
  connector?: Connector
  onClose: () => void
  onSaved: () => void
}

// 连接器配置是插件自定义的不透明 JSON:表单字段由连接器自身语义决定,
// 这里只做 JSON 合法性校验与透传保存。
export function ConnectorConfigurationModal({ connector, onClose, onSaved }: Props) {
  const { t } = useTranslation()
  const [settingsText, setSettingsText] = useState('')
  const [configuration, setConfiguration] = useState<ConnectorConfiguration>()
  const [loading, setLoading] = useState(false)
  const [loadError, setLoadError] = useState<string>()
  const [parseError, setParseError] = useState<string>()
  const [saving, setSaving] = useState(false)
  const connectorID = connector?.connector_id

  const loadConfiguration = useCallback(async () => {
    if (!connectorID) return
    setLoading(true)
    setLoadError(undefined)
    try {
      const remote = await adminApi.connectorConfiguration(connectorID)
      setConfiguration(remote)
      setSettingsText(JSON.stringify(remote.settings ?? {}, null, 2))
    } catch (error) {
      setConfiguration(undefined)
      const text = error instanceof Error ? error.message : uiText('integrations:connectorConfig.loadFailed')
      setLoadError(text)
    } finally {
      setLoading(false)
    }
  }, [connectorID])

  useEffect(() => {
    if (!connectorID) {
      setConfiguration(undefined)
      setLoadError(undefined)
      setParseError(undefined)
      setSettingsText('')
      setLoading(false)
      return
    }
    void loadConfiguration()
  }, [connectorID, loadConfiguration])

  const save = async () => {
    if (!connector) return
    let settings: ConnectorConfigurationSettings | undefined
    try {
      const parsed = JSON.parse(settingsText || '{}') as ConnectorConfigurationSettings
      if (parsed !== null && typeof parsed === 'object' && !Array.isArray(parsed)) settings = parsed
    } catch {
      settings = undefined
    }
    if (!settings) {
      const invalid = uiText('integrations:connectorConfig.invalidJSON')
      setParseError(invalid)
      feedback.message.warning(invalid)
      return
    }
    setParseError(undefined)
    const previousSecrets = new Set(configuration?.secret_fields ?? [])
    const currentKeys = new Set(Object.keys(settings))
    const preserveSecrets = [...previousSecrets].filter((key) => !currentKeys.has(key))
    setSaving(true)
    try {
      await adminApi.updateConnectorConfiguration(connector.connector_id, {
        settings,
        preserve_secrets: preserveSecrets,
      })
      feedback.message.success(uiText('integrations:connectorConfig.saved'))
      onSaved()
    } catch (error) {
      feedback.message.error(displayRequestError(error, 'integrations:connectorConfig.saveFailed'))
    } finally {
      setSaving(false)
    }
  }

  const secretFields = configuration?.secret_fields ?? []

  return <Modal
    width={640}
    open={Boolean(connector)}
    title={t('integrations:connectorConfig.title', { name: connector?.display_name ?? '' })}
    onCancel={onClose}
    footer={<Space>
      <Button onClick={onClose} disabled={saving}>{t('integrations:connectorConfig.cancel')}</Button>
      <Button type="primary" aria-label={t('integrations:connectorConfig.save')} loading={saving} disabled={loading} onClick={() => void save()}>{t('integrations:connectorConfig.save')}</Button>
    </Space>}
    destroyOnClose
  >
    <Spin spinning={loading}>
      {loadError ? (
        <Alert
          type="error"
          showIcon
          message={t('integrations:connectorConfig.loadFailed')}
          description={<>
            <p>{loadError}</p>
            <p className="form-note">{t('integrations:connectorConfig.loadNote')}<TermHint title={t('integrations:connectorConfig.loadHintTitle')} content={t('integrations:connectorConfig.loadHint')} /></p>
            <Button size="small" onClick={() => void loadConfiguration()}>{t('integrations:connectorConfig.retry')}</Button>
          </>}
        />
      ) : (
        <Alert
          type={configuration?.mode === 'setup_pending' ? 'warning' : 'info'}
          showIcon
          style={{ marginBottom: 12 }}
          message={configuration?.mode === 'setup_pending' ? t('integrations:connectorConfig.setupPending') : configuration ? t('integrations:connectorConfig.version', { version: configuration.version }) : t('integrations:connectorConfig.loading')}
          description={<Space size={4}>
            {t('integrations:connectorConfig.passthrough')}
            <TermHint title={t('integrations:connectorConfig.hintTitle')} content={t('integrations:connectorConfig.hint')} />
          </Space>}
        />
      )}
      {secretFields.length > 0 ? (
        <div style={{ marginBottom: 8 }}>
          {secretFields.map((key) => <Tag key={key} color="processing">{t('integrations:connectorConfig.secretField', { key })}</Tag>)}
        </div>
      ) : null}
      <Input.TextArea
        aria-label={t('integrations:connectorConfig.settingsAria')}
        className="mono"
        rows={14}
        value={settingsText}
        onChange={(event) => { setSettingsText(event.target.value); setParseError(undefined) }}
        status={parseError ? 'error' : undefined}
        placeholder='{"api_key": "..."}'
      />
      {parseError ? <Alert type="error" showIcon style={{ marginTop: 8 }} message={t('integrations:connectorConfig.parseFailed')} description={parseError} /> : null}
    </Spin>
  </Modal>
}
