import { Alert, Button, Form, Input, Modal, Popconfirm, Space, Table, Tag } from 'antd'
import { PlusOutlined } from '@ant-design/icons'
import { useCallback, useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'

import { portalApi, type PortalRunner, type PortalRunnerListPayload } from '../api/portal'
import { PageHeading } from '../components/PageHeading'
import { ErrorState } from '../components/PageState'
import { StatusTag } from '../components/StatusTag'
import { uiText, useAppLocale } from '../i18n'
import { formatDateTime } from '../i18n/format'
import { displayRequestError } from '../i18n/requestError'
import { feedback } from '../ui/feedback'

type RunnerFormValues = { endpointUrl: string; name?: string }
type RenameFormValues = { name: string }

// RunnersPage 是超管后台的平台 Runner 登记池：只登记运维已部署的 Runner 地址，
// 不创建或扩缩容容器；组织绑定通过组织详情页从池中选择。
export function RunnersPage() {
  const navigate = useNavigate()
  const { t } = useTranslation()
  const { locale } = useAppLocale()
  const [pool, setPool] = useState<PortalRunnerListPayload>()
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<unknown>()
  const [createOpen, setCreateOpen] = useState(false)
  const [renaming, setRenaming] = useState<PortalRunner | null>(null)
  const [createForm] = Form.useForm<RunnerFormValues>()
  const [renameForm] = Form.useForm<RenameFormValues>()

  const reload = useCallback(async () => {
    setLoading(true)
    setError(undefined)
    try {
      setPool(await portalApi.superListRunners())
    } catch (reason) {
      setError(reason)
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void reload()
  }, [reload])

  const openCreate = () => {
    createForm.resetFields()
    setCreateOpen(true)
  }

  const create = async (values: RunnerFormValues) => {
    try {
      await portalApi.superCreateRunner(values.endpointUrl.trim(), values.name?.trim() ?? '')
      feedback.message.success(uiText('superadmin:runners.created'))
      setCreateOpen(false)
      createForm.resetFields()
      await reload()
    } catch (reason) {
      feedback.message.error(displayRequestError(reason, 'superadmin:runners.createFailed'))
    }
  }

  const openRename = (runner: PortalRunner) => {
    renameForm.setFieldsValue({ name: runner.name })
    setRenaming(runner)
  }

  const rename = async (values: RenameFormValues) => {
    if (!renaming) return
    try {
      await portalApi.superUpdateRunner(renaming.id, values.name.trim())
      feedback.message.success(uiText('superadmin:runners.renamed'))
      setRenaming(null)
      renameForm.resetFields()
      await reload()
    } catch (reason) {
      feedback.message.error(displayRequestError(reason, 'superadmin:runners.renameFailed'))
    }
  }

  const remove = async (runner: PortalRunner) => {
    try {
      await portalApi.superDeleteRunner(runner.id)
      feedback.message.success(uiText('superadmin:runners.deleted'))
      await reload()
    } catch (reason) {
      feedback.message.error(displayRequestError(reason, 'superadmin:runners.deleteFailed'))
    }
  }

  return (
    <div className="panel-stack">
      <PageHeading eyebrow={t('superadmin:runners.title')} title={t('superadmin:runners.title')} />
      {error ? (
        <section className="surface-panel">
          <ErrorState error={error} onRetry={() => void reload()} />
        </section>
      ) : (
        <>
          <section className="surface-panel">
            <Alert type="info" showIcon message={t('superadmin:runners.boundary')} />
            <div className="mt-4 grid grid-cols-3 gap-6">
              <div>
                <div className="text-sm text-muted">{t('superadmin:runners.total')}</div>
                <div className="mt-1 text-3xl font-semibold">{pool?.summary.total ?? 0}</div>
              </div>
              <div>
                <div className="text-sm text-muted">{t('superadmin:runners.available')}</div>
                <div className="mt-1 text-3xl font-semibold">{pool?.summary.available_count ?? 0}</div>
              </div>
              <div>
                <div className="text-sm text-muted">{t('superadmin:runners.assigned')}</div>
                <div className="mt-1 text-3xl font-semibold">{pool?.summary.assigned_count ?? 0}</div>
              </div>
            </div>
          </section>

          <section className="surface-panel table-panel">
            <div className="table-toolbar">
              <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>{t('superadmin:runners.register')}</Button>
            </div>
            <Table<PortalRunner>
              rowKey="id"
              size="small"
              className="admin-table"
              tableLayout="fixed"
              scroll={{ x: 960 }}
              loading={loading}
              dataSource={pool?.runners ?? []}
              pagination={false}
              locale={{ emptyText: t('superadmin:runners.empty') }}
              columns={[
                {
                  title: t('superadmin:runners.name'),
                  dataIndex: 'name',
                  width: 160,
                  render: (name: string) => name || '—',
                },
                {
                  title: t('superadmin:runners.endpoint'),
                  dataIndex: 'endpoint_url',
                  render: (endpoint: string) => <span className="mono">{endpoint}</span>,
                },
                {
                  title: t('superadmin:runners.status'),
                  key: 'status',
                  width: 240,
                  render: (_, record) => {
                    if (record.tenant_id === null) {
                      return <StatusTag status="available" label={t('superadmin:runners.idle')} />
                    }
                    const owner = record.tenant_display_name || record.tenant_slug || `#${record.tenant_id}`
                    return (
                      <Space size="small" wrap>
                        <Button type="link" size="small" onClick={() => navigate(`/super-admin/tenants/${record.tenant_id}`)}>
                          {t('superadmin:runners.assignedTo', { name: owner })}
                        </Button>
                        {record.tenant_status === 'disabled' ? <Tag color="warning">{t('superadmin:runners.pendingRelease')}</Tag> : null}
                      </Space>
                    )
                  },
                },
                {
                  title: t('superadmin:runners.createdAt'),
                  dataIndex: 'created_at',
                  width: 180,
                  render: (value: string) => formatDateTime(value, locale),
                },
                {
                  title: t('superadmin:runners.actions'),
                  key: 'actions',
                  width: 160,
                  render: (_, record) => {
                    const assigned = record.tenant_id !== null
                    return (
                      <Space>
                        <Button size="small" onClick={() => openRename(record)}>{t('superadmin:runners.rename')}</Button>
                        <Popconfirm
                          title={t('superadmin:runners.deleteConfirm')}
                          disabled={assigned}
                          okText={t('superadmin:runners.deleteConfirmOk')}
                          cancelText={t('superadmin:runners.cancel')}
                          onConfirm={() => void remove(record)}
                        >
                          <Button
                            size="small"
                            danger
                            disabled={assigned}
                            title={assigned ? t('superadmin:runners.deleteAssignedHint') : undefined}
                          >
                            {t('superadmin:runners.delete')}
                          </Button>
                        </Popconfirm>
                      </Space>
                    )
                  },
                },
              ]}
            />
          </section>
        </>
      )}

      <Modal
        title={t('superadmin:runners.registerTitle')}
        open={createOpen}
        onCancel={() => setCreateOpen(false)}
        onOk={() => createForm.submit()}
        okText={t('superadmin:runners.registerOk')}
        cancelText={t('superadmin:runners.cancel')}
      >
        <Form form={createForm} layout="vertical" onFinish={(values) => void create(values)}>
          <Form.Item
            label={t('superadmin:runners.endpointLabel')}
            name="endpointUrl"
            rules={[{ required: true, message: t('superadmin:runners.endpointRequired') }, { validator: validateHTTPURL }]}
          >
            <Input placeholder={t('superadmin:runners.endpointPlaceholder')} />
          </Form.Item>
          <Form.Item label={t('superadmin:runners.nameLabel')} name="name">
            <Input placeholder={t('superadmin:runners.namePlaceholder')} />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        title={t('superadmin:runners.renameTitle')}
        open={renaming !== null}
        onCancel={() => setRenaming(null)}
        onOk={() => renameForm.submit()}
        okText={t('superadmin:runners.renameOk')}
        cancelText={t('superadmin:runners.cancel')}
      >
        <Form form={renameForm} layout="vertical" onFinish={(values) => void rename(values)}>
          <Form.Item label={t('superadmin:runners.renameNameLabel')} name="name">
            <Input />
          </Form.Item>
        </Form>
      </Modal>
    </div>
  )
}

function validateHTTPURL(_: unknown, value?: string) {
  if (!value) return Promise.resolve()
  try {
    const parsed = new URL(value)
    return parsed.protocol === 'http:' || parsed.protocol === 'https:'
      ? Promise.resolve()
      : Promise.reject(new Error(uiText('superadmin:runners.endpointInvalid')))
  } catch {
    return Promise.reject(new Error(uiText('superadmin:runners.endpointInvalid')))
  }
}
