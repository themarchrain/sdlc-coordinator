import { Button, Card, Form, Input, Modal, Popconfirm, Space, Table, Tag, message } from 'antd'
import { PlusOutlined } from '@ant-design/icons'
import { useCallback, useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'

import { portalApi, type PortalTenantSummary } from '../api/portal'
import { uiText } from '../i18n'
import { displayRequestError } from '../i18n/requestError'
import { feedback } from '../ui/feedback'

// TenantsPage 是超管后台的组织列表：生命周期管理（禁用/恢复，写审计）与
// 带审计支持访问入口。
export function TenantsPage() {
  const navigate = useNavigate()
  const { t } = useTranslation()
  const [tenants, setTenants] = useState<PortalTenantSummary[]>([])
  const [loading, setLoading] = useState(true)
  const [createOpen, setCreateOpen] = useState(false)
  const [supportTenant, setSupportTenant] = useState<PortalTenantSummary | null>(null)
  const [createForm] = Form.useForm<{ slug: string; displayName: string }>()
  const [supportForm] = Form.useForm<{ reason: string }>()

  const reload = useCallback(async () => {
    const payload = await portalApi.superListTenants()
    setTenants(payload.tenants)
    setLoading(false)
  }, [])

  useEffect(() => {
    reload().catch((reason: unknown) => {
      feedback.message.error(displayRequestError(reason, 'superadmin:tenants.loadFailed'))
      setLoading(false)
    })
  }, [reload])

  const create = async (values: { slug: string; displayName: string }) => {
    try {
      await portalApi.superCreateTenant(values.slug, values.displayName)
      feedback.message.success(uiText('superadmin:tenants.created'))
      setCreateOpen(false)
      createForm.resetFields()
      await reload()
    } catch (reason) {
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
    <Card
      title={t('superadmin:tenants.title')}
      extra={<Button type="primary" icon={<PlusOutlined />} onClick={() => setCreateOpen(true)}>{t('superadmin:tenants.create')}</Button>}
    >
      <Table<PortalTenantSummary>
        rowKey="id"
        size="small"
        loading={loading}
        dataSource={tenants}
        pagination={false}
        columns={[
          { title: t('superadmin:tenants.id'), dataIndex: 'id', width: 60 },
          { title: t('superadmin:tenants.slug'), dataIndex: 'slug' },
          { title: t('superadmin:tenants.name'), dataIndex: 'display_name' },
          {
            title: t('superadmin:tenants.status'),
            dataIndex: 'status',
            render: (status: string) => (
              <Tag color={status === 'active' ? 'green' : 'red'}>{status === 'active' ? t('superadmin:tenants.active') : t('superadmin:tenants.disabled')}</Tag>
            ),
          },
          { title: t('superadmin:tenants.memberCount'), dataIndex: 'member_count', width: 90 },
          {
            title: t('superadmin:tenants.actions'),
            key: 'actions',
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

      <Modal
        title={t('superadmin:tenants.createTitle')}
        open={createOpen}
        onCancel={() => setCreateOpen(false)}
        onOk={() => createForm.submit()}
        okText={t('superadmin:tenants.createOk')}
        cancelText={t('superadmin:tenants.cancel')}
      >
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
        <p className="mb-2 text-sm text-[var(--colorTextSecondary,#666)]">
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
    </Card>
  )
}
