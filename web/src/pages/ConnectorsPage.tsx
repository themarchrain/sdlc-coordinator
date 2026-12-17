import { useEffect, useRef, useState } from 'react'
import { Button, Descriptions, Drawer, Form, Input, Modal, Popconfirm, Space, Switch, Table, Tag } from 'antd'
import { ApiOutlined, DeleteOutlined, EditOutlined, LoginOutlined, PlusOutlined, RadarChartOutlined } from '@ant-design/icons'
import { useTranslation } from 'react-i18next'

import { adminApi } from '../api/client'
import type { Connector } from '../api/types'
import { ErrorState, LoadingState } from '../components/PageState'
import { PageHeading } from '../components/PageHeading'
import { StatusTag } from '../components/StatusTag'
import { ConnectorConfigurationModal } from '../components/ConnectorConfigurationModal'
import { useRemote } from '../hooks/useRemote'
import { uiText } from '../i18n'
import { displayRequestError } from '../i18n/requestError'
import { feedback } from '../ui/feedback'

export function ConnectorsPage() {
  const { t } = useTranslation()
  const connectors = useRemote(() => adminApi.listConnectors({ page: 1, page_size: 100 }), [])
  const [editing, setEditing] = useState<Connector | 'new'>()
  const [selected, setSelected] = useState<Connector>()
  const [busyID, setBusyID] = useState<string>()
  const [removingID, setRemovingID] = useState<string>()
  const [configuring, setConfiguring] = useState<Connector>()
  const removingRef = useRef<string>()
  const reloadTimer = useRef<number | undefined>(undefined)

  useEffect(() => () => {
    if (reloadTimer.current !== undefined) window.clearTimeout(reloadTimer.current)
  }, [])

  const scheduleReload = () => {
    if (reloadTimer.current !== undefined) window.clearTimeout(reloadTimer.current)
    reloadTimer.current = window.setTimeout(() => {
      reloadTimer.current = undefined
      connectors.reload()
    }, 1200)
  }

  const probe = async (connector: Connector) => {
    setBusyID(connector.connector_id)
    try {
      await adminApi.probeConnector(connector.connector_id)
      feedback.message.success(uiText('integrations:connectors.checkDone'))
      connectors.reload()
    } catch (error) {
      feedback.message.error(displayRequestError(error, 'integrations:connectors.checkFailed'))
    } finally {
      setBusyID(undefined)
    }
  }

  const remove = async (connector: Connector) => {
    if (removingRef.current) return
    removingRef.current = connector.connector_id
    setRemovingID(connector.connector_id)
    try {
      await adminApi.deleteConnector(connector.connector_id)
      feedback.message.success(uiText('integrations:connectors.removed'))
      connectors.reload()
    } catch (error) {
      feedback.message.error(displayRequestError(error, 'integrations:connectors.deleteFailed'))
    } finally {
      removingRef.current = undefined
      setRemovingID(undefined)
    }
  }

  return (
    <div>
      <PageHeading eyebrow={t('integrations:connectors.headingEyebrow')} title={t('integrations:connectors.headingTitle')} action={<Button type="primary" icon={<PlusOutlined />} onClick={() => setEditing('new')}>{t('integrations:connectors.register')}</Button>} />
      <section className="surface-panel table-panel">
        {connectors.loading && !connectors.data ? <LoadingState /> : connectors.error && !connectors.data ? <ErrorState error={connectors.error} onRetry={connectors.reload} /> : (
          <>
            {connectors.error ? <div className="mb-3"><ErrorState error={connectors.error} onRetry={connectors.reload} /></div> : null}
            <Table<Connector>
            rowKey="connector_id"
            className="admin-table"
            tableLayout="fixed"
            scroll={{ x: 1140 }}
            loading={connectors.loading}
            dataSource={connectors.data?.items ?? []}
            pagination={false}
            columns={[
              { title: t('integrations:connectors.columnConnector'), width: 200, render: (_, row) => <Button type="link" className="connector-name" onClick={() => setSelected(row)}><ApiOutlined /> {row.display_name}</Button> },
              { title: t('integrations:connectors.columnKind'), width: 150, render: (_, row) => <span className="mono">{row.kind}</span> },
              { title: t('integrations:connectors.columnHealth'), width: 180, render: (_, row) => <div><StatusTag status={row.last_health_status} /><small className="table-secondary">{row.last_health_message || t('integrations:connectors.notProbed')}</small></div> },
              { title: t('integrations:connectors.columnCapabilities'), width: 200, render: (_, row) => <Space size={[4, 4]} wrap>{row.capabilities.length ? row.capabilities.map((item) => <Tag key={item}>{item}</Tag>) : <span className="muted-copy">{t('integrations:connectors.waitingProbe')}</span>}</Space> },
              { title: t('integrations:connectors.columnStatus'), dataIndex: 'enabled', width: 90, render: (value) => value ? <Tag color="processing">{t('integrations:connectors.enabled')}</Tag> : <Tag>{t('integrations:connectors.disabled')}</Tag> },
              { title: t('integrations:connectors.columnActions'), width: 320, render: (_, row) => <Space>
                <Button icon={<LoginOutlined />} onClick={() => setConfiguring(row)}>{t('integrations:connectors.instanceConfig')}</Button>
                <Button loading={busyID === row.connector_id} icon={<RadarChartOutlined />} onClick={() => probe(row)}>{t('integrations:connectors.probe')}</Button>
                <Button aria-label={t('integrations:connectors.editAria', { name: row.display_name })} icon={<EditOutlined />} onClick={() => setEditing(row)} />
                <Popconfirm title={t('integrations:connectors.deleteConfirm')} description={t('integrations:connectors.deleteDescription')} onConfirm={() => remove(row)} okText={t('integrations:connectors.delete')} cancelText={t('integrations:connectors.cancel')}>
                  <Button danger loading={removingID === row.connector_id} aria-label={t('integrations:connectors.deleteAria', { name: row.display_name })} icon={<DeleteOutlined />} />
                </Popconfirm>
              </Space> },
            ]}
            />
          </>
        )}
      </section>
      {editing ? <ConnectorForm connector={editing} onClose={() => setEditing(undefined)} onSaved={() => { setEditing(undefined); connectors.reload() }} /> : null}
      <ConnectorConfigurationModal connector={configuring} onClose={() => setConfiguring(undefined)} onSaved={() => { setConfiguring(undefined); scheduleReload() }} />
      <ConnectorDrawer connector={selected} onClose={() => setSelected(undefined)} />
    </div>
  )
}

function ConnectorForm({ connector, onClose, onSaved }: { connector: Connector | 'new'; onClose: () => void; onSaved: () => void }) {
  const { t } = useTranslation()
  const [form] = Form.useForm()
  const [saving, setSaving] = useState(false)
  const initialValues: Partial<Connector> = connector === 'new' ? { enabled: true } : connector
  const save = async () => {
    const value = await form.validateFields()
    setSaving(true)
    try {
      if (connector === 'new') await adminApi.createConnector(value)
      else await adminApi.updateConnector(connector.connector_id, value)
      feedback.message.success(uiText(connector === 'new' ? 'integrations:connectors.registered' : 'integrations:connectors.updated'))
      onSaved()
    } catch (error) {
      feedback.message.error(displayRequestError(error, 'integrations:connectors.saveFailed'))
    } finally {
      setSaving(false)
    }
  }
  return <Modal title={connector === 'new' ? t('integrations:connectors.registerTitle') : t('integrations:connectors.editTitle')} open onCancel={onClose} onOk={save} okText={t('integrations:connectors.save')} cancelText={t('integrations:connectors.cancel')} confirmLoading={saving} destroyOnClose>
    <Form form={form} layout="vertical" preserve={false} initialValues={initialValues}>
      <Form.Item name="display_name" label={t('integrations:connectors.nameLabel')} rules={[{ required: true, message: t('integrations:connectors.nameRequired') }]}><Input placeholder={t('integrations:connectors.namePlaceholder')} /></Form.Item>
      <Form.Item name="kind" label={t('integrations:connectors.kindLabel')} rules={[{ required: true, message: t('integrations:connectors.kindRequired') }]}><Input className="mono" placeholder="my_state_source_sync" /></Form.Item>
      <Form.Item name="base_url" label={t('integrations:connectors.baseUrlLabel')} rules={[{ required: true, message: t('integrations:connectors.baseUrlRequired') }, { type: 'url', message: t('integrations:connectors.baseUrlInvalid') }]}><Input className="mono" placeholder="http://connector:8989" /></Form.Item>
      <Form.Item name="enabled" label={t('integrations:connectors.allowManage')} valuePropName="checked"><Switch /></Form.Item>
      <p className="form-note">{t('integrations:connectors.note')}</p>
    </Form>
  </Modal>
}

function ConnectorDrawer({ connector, onClose }: { connector?: Connector; onClose: () => void }) {
  const { t } = useTranslation()
  return <Drawer width={640} open={Boolean(connector)} onClose={onClose} title={connector?.display_name} destroyOnClose>
    {connector ? <div className="drawer-stack">
      <Descriptions bordered size="small" column={2} items={[
        { key: 'health', label: t('integrations:connectors.health'), children: <StatusTag status={connector.last_health_status} /> },
        { key: 'enabled', label: t('integrations:connectors.manageStatus'), children: connector.enabled ? t('integrations:connectors.enabled') : t('integrations:connectors.disabled') },
        { key: 'kind', label: t('integrations:connectors.kind'), span: 2, children: <span className="mono">{connector.kind}</span> },
        { key: 'url', label: t('integrations:connectors.url'), span: 2, children: <span className="mono">{connector.base_url}</span> },
        { key: 'message', label: t('integrations:connectors.healthMessage'), span: 2, children: connector.last_health_message || t('integrations:connectors.notProbed') },
      ]} />
    </div> : null}
  </Drawer>
}
