import { Alert, Button, Form, Input, Modal, Popconfirm, Select, Space, Spin, Table, Tag } from 'antd'
import { PlusOutlined } from '@ant-design/icons'
import { useCallback, useEffect, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'

import { PortalApiError, portalApi, type PortalRunnerListPayload, type PortalTenantSummary } from '../api/portal'
import { PageHeading } from '../components/PageHeading'
import { StatusTag } from '../components/StatusTag'
import { uiText } from '../i18n'
import { displayRequestError } from '../i18n/requestError'
import { feedback } from '../ui/feedback'

type CreateFormValues = { slug: string; displayName: string; runnerId?: number }

// TenantsPage 是超管后台的组织列表：生命周期管理（禁用/恢复，写审计）与
// 带审计支持访问入口。
export function TenantsPage() {
  const navigate = useNavigate()
  const { t } = useTranslation()
  const [tenants, setTenants] = useState<PortalTenantSummary[]>([])
  const [loading, setLoading] = useState(true)
  const [createOpen, setCreateOpen] = useState(false)
  const [pool, setPool] = useState<PortalRunnerListPayload | null>(null)
  const [poolLoading, setPoolLoading] = useState(false)
  const [poolError, setPoolError] = useState<unknown>()
  const [supportTenant, setSupportTenant] = useState<PortalTenantSummary | null>(null)
  const [createForm] = Form.useForm<CreateFormValues>()
  const [supportForm] = Form.useForm<{ reason: string }>()

  const reload = useCallback(async () => {
    const payload = await portalApi.superListTenants()
    setTenants(payload.tenants)
    setLoading(false)
  }, [])

  const loadRunnerPool = useCallback(async () => {
    setPool(null)
    setPoolError(undefined)
    setPoolLoading(true)
    try {
      setPool(await portalApi.superListRunners())
    } catch (reason) {
      setPoolError(reason)
    } finally {
      setPoolLoading(false)
    }
  }, [])

  useEffect(() => {
    reload().catch((reason: unknown) => {
      feedback.message.error(displayRequestError(reason, 'superadmin:tenants.loadFailed'))
      setLoading(false)
    })
  }, [reload])

  const openCreate = () => {
    createForm.resetFields()
    setCreateOpen(true)
    void loadRunnerPool()
  }

  const create = async (values: CreateFormValues) => {
    const runnerId = values.runnerId && values.runnerId > 0 ? values.runnerId : undefined
    try {
      if (runnerId === undefined) {
        await portalApi.superCreateTenant(values.slug, values.displayName)
      } else {
        await portalApi.superCreateTenant(values.slug, values.displayName, runnerId)
      }
      feedback.message.success(uiText('superadmin:tenants.created'))
      setCreateOpen(false)
      createForm.resetFields()
      await reload()
    } catch (reason) {
      if (reason instanceof PortalApiError && (reason.code === 'no_available_runner' || reason.code === 'runner_endpoint_assigned')) {
        if (reason.code === 'no_available_runner') {
          feedback.message.error(uiText('superadmin:tenants.createNoRunner'))
        } else {
          feedback.message.error(displayRequestError(reason, 'superadmin:tenants.createFailed'))
        }
        createForm.setFieldValue('runnerId', 0)
        void loadRunnerPool()
        return
      }
      feedback.message.error(displayRequestError(reason, 'superadmin:tenants.createFailed'))
    }
  }

  const toggleStatus = async (tenant: PortalTenantSummary) => {
    try {
      if (tenant.status === 'active') {
        await portalApi.superDisableTenant(tenant.id)
        feedback.message.success(uiText('superadmin:tenants.disabledMessage'))
      } else {
        await portalApi.superRestoreTenant(tenant.id)
        feedback.message.success(uiText('superadmin:tenants.restored'))
      }
      await reload()
    } catch (reason) {
      if (reason instanceof PortalApiError && reason.code === 'no_available_runner') {
        feedback.message.error(uiText('superadmin:tenants.restoreNoRunner'))
        return
      }
      feedback.message.error(displayRequestError(reason, 'superadmin:tenants.actionFailed'))
    }
  }

  const enterSupport = async (values: { reason: string }) => {
    if (!supportTenant) return
    try {
      await portalApi.superEnterSupportAccess(supportTenant.id, values.reason)
      feedback.message.success(uiText('superadmin:tenants.supportEntered'))
      setSupportTenant(null)
      supportForm.resetFields()
      navigate('/org')
    } catch (reason) {
      feedback.message.error(displayRequestError(reason, 'superadmin:tenants.supportFailed'))
    }
  }

  return (
    <>
      <PageHeading eyebrow={t('superadmin:tenants.title')} title={t('superadmin:tenants.title')} />
      <section className="surface-panel table-panel">
        <div className="table-toolbar">
          <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>{t('superadmin:tenants.create')}</Button>
        </div>
        <Table<PortalTenantSummary>
          rowKey="id"
          size="small"
          className="admin-table"
          tableLayout="fixed"
          scroll={{ x: 1000 }}
          loading={loading}
          dataSource={tenants}
          pagination={false}
          columns={[
            { title: t('superadmin:tenants.id'), dataIndex: 'id', width: 60 },
            { title: t('superadmin:tenants.slug'), dataIndex: 'slug', width: 150 },
            { title: t('superadmin:tenants.name'), dataIndex: 'display_name' },
            {
              title: t('superadmin:tenants.status'),
              dataIndex: 'status',
              width: 100,
              render: (status: string) => (
                <StatusTag status={status} label={status === 'active' ? t('superadmin:tenants.active') : t('superadmin:tenants.disabled')} />
              ),
            },
            { title: t('superadmin:tenants.memberCount'), dataIndex: 'member_count', width: 90 },
            {
              title: t('superadmin:tenants.runnerCount'),
              dataIndex: 'runner_count',
              width: 100,
              render: (count: number) => count > 0 ? count : <Tag color="warning">{t('superadmin:tenants.unassigned')}</Tag>,
            },
            {
              title: t('superadmin:tenants.actions'),
              key: 'actions',
              width: 260,
              render: (_, record) => (
                <Space>
                  <Button size="small" onClick={() => navigate(`/super-admin/tenants/${record.id}`)}>{t('superadmin:tenants.details')}</Button>
                  {record.status === 'active' ? (
                    <Popconfirm title={t('superadmin:tenants.disableConfirm')} onConfirm={() => void toggleStatus(record)}>
                      <Button size="small" danger>{t('superadmin:tenants.disable')}</Button>
                    </Popconfirm>
                  ) : (
                    <Button size="small" onClick={() => void toggleStatus(record)}>{t('superadmin:tenants.restore')}</Button>
                  )}
                  {/* 不用 ghost：antd 幽灵按钮文字/描边取 colorPrimary，在浅色主色的
                      亮底主题和深色主色的暗底主题下都会低于可读对比度；默认按钮全主题可读 */}
                  <Button size="small" onClick={() => setSupportTenant(record)}>{t('superadmin:tenants.support')}</Button>
                </Space>
              ),
            },
          ]}
        />
      </section>

      <Modal
        title={t('superadmin:tenants.createTitle')}
        open={createOpen}
        onCancel={() => setCreateOpen(false)}
        onOk={() => createForm.submit()}
        okText={t('superadmin:tenants.createOk')}
        cancelText={t('superadmin:tenants.cancel')}
        okButtonProps={{ disabled: poolLoading || poolError !== undefined || !pool || pool.summary.available_count === 0 }}
      >
        {poolLoading ? <div className="mb-3"><Spin size="small" /></div> : null}
        {poolError ? <Alert className="mb-3" type="error" showIcon message={t('superadmin:tenants.runnerPoolLoadFailed')} /> : null}
        {pool && pool.summary.available_count === 0 ? (
          <Alert
            className="mb-3"
            type="warning"
            showIcon
            message={t('superadmin:tenants.noAvailableRunner')}
            description={<Link to="/super-admin/runners" onClick={() => setCreateOpen(false)}>{t('superadmin:tenants.goRunnerPool')}</Link>}
          />
        ) : null}
        <Form form={createForm} layout="vertical" onFinish={(values) => void create(values)}>
          <Form.Item
            label={t('superadmin:tenants.slugLabel')}
            name="slug"
            rules={[
              { required: true, message: t('superadmin:tenants.slugRequired') },
              { pattern: /^[a-z0-9]([a-z0-9-]{1,30}[a-z0-9])$/, message: t('superadmin:tenants.slugPattern') },
            ]}
            extra={t('superadmin:tenants.slugExtra')}
          >
            <Input placeholder={t('superadmin:tenants.slugPlaceholder')} />
          </Form.Item>
          <Form.Item label={t('superadmin:tenants.nameLabel')} name="displayName" rules={[{ required: true, message: t('superadmin:tenants.nameRequired') }]}>
            <Input placeholder={t('superadmin:tenants.namePlaceholder')} />
          </Form.Item>
          {pool && pool.summary.available_count > 0 ? (
            <>
              <p className="mb-2 text-sm text-muted">
                {t('superadmin:tenants.availableRunners', { available: pool.summary.available_count })}
              </p>
              <Form.Item label={t('superadmin:tenants.runnerSelectLabel')} name="runnerId" initialValue={0}>
                <Select
                  aria-label={t('superadmin:tenants.runnerSelectLabel')}
                  options={[
                    { value: 0, label: t('superadmin:tenants.autoBindRunner') },
                    ...pool.runners.filter((runner) => runner.tenant_id === null).map((runner) => ({
                      value: runner.id,
                      label: runner.name ? `${runner.name} · ${runner.endpoint_url}` : runner.endpoint_url,
                    })),
                  ]}
                />
              </Form.Item>
            </>
          ) : null}
        </Form>
      </Modal>

      <Modal
        title={t('superadmin:tenants.supportTitle', { name: supportTenant?.display_name ?? '' })}
        open={supportTenant !== null}
        onCancel={() => setSupportTenant(null)}
        onOk={() => supportForm.submit()}
        okText={t('superadmin:tenants.enter')}
        cancelText={t('superadmin:tenants.cancel')}
      >
        <p className="mb-2 text-sm text-muted">
          {t('superadmin:tenants.supportBody')}
        </p>
        <Form form={supportForm} layout="vertical" onFinish={(values) => void enterSupport(values)}>
          <Form.Item
            label={t('superadmin:tenants.supportReason')}
            name="reason"
            rules={[
              { required: true, message: t('superadmin:tenants.supportReasonRequired') },
              { max: 500, message: t('superadmin:tenants.supportReasonTooLong') },
            ]}
          >
            <Input.TextArea rows={3} placeholder={t('superadmin:tenants.supportPlaceholder')} />
          </Form.Item>
        </Form>
      </Modal>
    </>
  )
}
