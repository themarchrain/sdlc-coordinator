import { useEffect, useMemo, useState } from 'react'
import { Alert, Button, Checkbox, Form, Input, Modal, Select, Space, Switch, Table, Tag, message } from 'antd'
import { PlusOutlined } from '@ant-design/icons'

import { adminApi } from '../api/client'
import type { RegisteredRepository, RepositoryCreateInput, RepositoryPatchInput } from '../api/types'
import { ErrorState, LoadingState } from '../components/PageState'
import { PageHeading } from '../components/PageHeading'
import { StatusTag } from '../components/StatusTag'
import { TermHint } from '../components/TermHint'
import { useReviewTemplatesEnabled } from '../app/configurationStatus'
import { useRemote } from '../hooks/useRemote'

export function RepositoriesPage() {
  const repositories = useRemote(() => adminApi.listRepositories(), [])
  const reviewTemplatesEnabled = useReviewTemplatesEnabled()
  const templates = useRemote(() => adminApi.listReviewTemplates(), [reviewTemplatesEnabled], reviewTemplatesEnabled)
  const templatesByID = useMemo(() => new Map((templates.data?.items ?? []).map((template) => [template.template_id, template])), [templates.data])
  const [editing, setEditing] = useState<RegisteredRepository | 'new'>()
  const [busyID, setBusyID] = useState<string>()

  const enable = async (repo: RegisteredRepository) => {
    setBusyID(repo.repository_id)
    try {
      await adminApi.enableRepository(repo.repository_id)
      message.success('仓库已启用')
      repositories.reload()
    } catch (error) {
      message.error(error instanceof Error ? error.message : '启用失败')
    } finally {
      setBusyID(undefined)
    }
  }

  const disable = async (repo: RegisteredRepository) => {
    setBusyID(repo.repository_id)
    try {
      await adminApi.disableRepository(repo.repository_id)
      message.success('仓库已停用')
      repositories.reload()
    } catch (error) {
      message.error(error instanceof Error ? error.message : '停用失败')
    } finally {
      setBusyID(undefined)
    }
  }

  const confirmDisable = (repo: RegisteredRepository) => {
    Modal.confirm({ title: '停用该仓库？', content: '活动任务未结束时会拒绝停用。', okText: '停用', cancelText: '取消', onOk: () => disable(repo) })
  }

  return (
    <div>
      <PageHeading eyebrow="仓库配置" title="仓库管理" action={<Button type="primary" icon={<PlusOutlined />} onClick={() => setEditing('new')}>新增仓库</Button>} />
      <section className="surface-panel table-panel">
        {repositories.loading ? <LoadingState /> : repositories.error ? <ErrorState error={repositories.error} onRetry={repositories.reload} /> : (
          <Table<RegisteredRepository>
            className="admin-table admin-table--wide"
            rowKey="repository_id"
            size="middle"
            tableLayout="fixed"
            scroll={{ x: 1300 }}
            pagination={false}
            dataSource={repositories.data?.items ?? []}
            columns={[
              { title: '仓库', width: 280, render: (_, row) => <div><strong>{row.display_name}</strong><small className="table-secondary mono">{row.path_with_namespace}</small></div> },
              { title: '平台', width: 200, render: (_, row) => <div><Tag>{row.provider.toUpperCase()}</Tag><small className="table-secondary mono">{row.base_url}</small></div> },
              { title: '状态', dataIndex: 'status', width: 130, render: (value: string) => <StatusTag status={value} /> },
              { title: 'Token', dataIndex: 'token_configured', width: 110, render: (value: boolean) => value ? '已配置' : '未配置' },
              { title: 'Webhook Secret', dataIndex: 'webhook_secret_configured', width: 140, render: (value: boolean) => value ? '已配置' : '未配置' },
              { title: '审查模板', width: 220, render: (_, row) => {
                if (!row.review_template_id) return <span className="muted-copy">未挂载</span>
                if (!reviewTemplatesEnabled) return <Tag>已挂载（模板功能未开启）</Tag>
                const template = templatesByID.get(row.review_template_id)
                if (!template) {
                  if (templates.loading) return <span className="muted-copy">读取中</span>
                  if (templates.error) return <Tag color="warning">读取失败</Tag>
                  return <Tag color="error">挂载已失效</Tag>
                }
                return <Space size={4} wrap>
                  <Tag color={template.status === 'archived' ? 'warning' : 'blue'}>{template.name} · v{template.current_revision}</Tag>
                  {template.status === 'archived' ? <Tag color="warning">已归档</Tag> : null}
                </Space>
              } },
              { title: 'Issue 标签', dataIndex: 'codehost_issue_labels', width: 200, ellipsis: true, render: (values?: string[]) => values?.length ? <Space size={4} wrap>{values.map((value) => <Tag key={value}>{value}</Tag>)}</Space> : '—' },
              { title: '操作', width: 160, render: (_, row) => {
                const enabled = row.status !== 'disabled' && row.status !== 'configuring'
                return <Space wrap>
                  <Switch
                    checked={enabled}
                    checkedChildren="启用"
                    unCheckedChildren="停用"
                    aria-label={`${enabled ? '停用' : '启用'} ${row.display_name}`}
                    loading={busyID === row.repository_id}
                    onChange={(checked) => {
                      if (checked) {
                        void enable(row)
                        return
                      }
                      confirmDisable(row)
                    }}
                  />
                  {row.status === 'configuring' ? <Button onClick={() => confirmDisable(row)}>停用</Button> : null}
                  <Button aria-label="编辑仓库" onClick={() => setEditing(row)}>编辑</Button>
                </Space>
              } },
              { title: '最近配置错误', dataIndex: 'last_configuration_error', width: 260, ellipsis: true, render: (value: string) => <span className={value ? 'error-copy' : 'muted-copy'}>{value || '—'}</span> },
            ]}
          />
        )}
      </section>
      {editing ? <RepositoryForm repository={editing} onClose={() => setEditing(undefined)} onSaved={() => { setEditing(undefined); repositories.reload() }} /> : null}
    </div>
  )
}

function SecretConfiguredLabel({ label, configured, optional = false }: { label: string; configured: boolean; optional?: boolean }) {
  return (
    <Space size={4}>
      <span>{label}{optional ? '（可选）' : ''}</span>
      {configured ? <Tag color="success">已配置</Tag> : null}
    </Space>
  )
}

const platformOptions = [
  { value: 'gitlab', label: 'GitLab' },
  { value: 'gitea', label: 'Gitea' },
  { value: 'github', label: 'GitHub' },
]

const platformBaseURLPlaceholder: Record<string, string> = {
  gitlab: 'https://gitlab.example.com',
  gitea: 'https://gitea.example.com',
  github: 'https://github.example.com',
}

async function validateBaseURL(_rule: unknown, value: string) {
  if (!value) {
    return
  }
  try {
    const parsed = new URL(value)
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
      throw new Error('protocol')
    }
  } catch {
    throw new Error('平台地址必须是 http(s) 地址')
  }
}

function RepositoryForm({ repository, onClose, onSaved }: { repository: RegisteredRepository | 'new'; onClose: () => void; onSaved: () => void }) {
  const [form] = Form.useForm<RepositoryCreateInput>()
  const [saving, setSaving] = useState(false)
  const creating = repository === 'new'
  const configuration = useRemote(() => adminApi.tenantConfiguration(), [])
  const reviewTemplatesEnabled = useReviewTemplatesEnabled()
  const templates = useRemote(() => adminApi.listReviewTemplates(), [reviewTemplatesEnabled], reviewTemplatesEnabled)
  const currentMount = creating ? '' : (repository.review_template_id ?? '')
  const archivedMount = templates.data?.items.some((template) => template.template_id === currentMount && template.status === 'archived') ?? false
  const templateOptions = useMemo(() => {
    const options = [{ value: '', label: '不挂载（使用通用审查）' }]
    for (const template of templates.data?.items ?? []) {
      if (template.status === 'archived' && template.template_id !== currentMount) continue
      const source = template.source === 'builtin' ? ' · 内置' : ''
      const archived = template.status === 'archived' ? '（已归档）' : ''
      options.push({ value: template.template_id, label: `${template.name} · v${template.current_revision}${source}${archived}` })
    }
    if (currentMount && !options.some((option) => option.value === currentMount)) {
      options.push({ value: currentMount, label: '当前挂载（状态未知）' })
    }
    return options
  }, [templates.data, currentMount])
  const provider = Form.useWatch('provider', form) || 'gitlab'
  const initialValues = creating
    ? { display_name: '', path_with_namespace: '', provider: 'gitlab', base_url: '', token: '', token_scope_attested: false, webhook_secret: '', verify_command: '', git_author_name: '', git_author_email: '', review_template_id: '' }
    : { display_name: repository.display_name, path_with_namespace: repository.path_with_namespace, provider: repository.provider, base_url: repository.base_url, token: '', token_scope_attested: false, webhook_secret: '', verify_command: repository.verify_command ?? '', git_author_name: repository.git_author_name ?? '', git_author_email: repository.git_author_email ?? '', review_template_id: currentMount }

  // 组织段 codehost 配置作为注册表单默认值:仅创建时注入,运行时不再消费。
  useEffect(() => {
    if (creating && configuration.data?.config?.codehost) {
      form.setFieldsValue({
        provider: configuration.data.config.codehost.provider,
        base_url: configuration.data.config.codehost.base_url,
      })
    }
  }, [creating, configuration.data, form])

  const save = async () => {
    const values = await form.validateFields()
    setSaving(true)
    try {
      if (creating) {
        await adminApi.createRepository(values)
        message.success('仓库已登记')
      } else {
        const patch: RepositoryPatchInput = {
          display_name: values.display_name,
          path_with_namespace: values.path_with_namespace,
          provider: values.provider,
          base_url: values.base_url,
        }
        if (values.token) {
          patch.token = values.token
          patch.token_scope_attested = values.token_scope_attested
        }
        if (values.webhook_secret) {
          patch.webhook_secret = values.webhook_secret
        }
        patch.verify_command = values.verify_command
        patch.git_author_name = values.git_author_name
        patch.git_author_email = values.git_author_email
        const nextMount = values.review_template_id ?? ''
        if (reviewTemplatesEnabled && nextMount !== currentMount) {
          patch.review_template_id = nextMount
        }
        await adminApi.patchRepository(repository.repository_id, patch)
        message.success('仓库已更新')
      }
      onSaved()
    } catch (error) {
      message.error(error instanceof Error ? error.message : '保存失败')
    } finally {
      setSaving(false)
    }
  }

  return (
    <Modal title={creating ? '新增仓库' : '编辑仓库'} open onCancel={onClose} onOk={save} okText="保存" cancelText="取消" confirmLoading={saving} destroyOnClose width={640}>
      <Form form={form} layout="vertical" preserve={false} initialValues={initialValues}>
        <Form.Item name="display_name" label="显示名称" rules={[{ required: true, message: '请输入显示名称' }]}><Input /></Form.Item>
        <Form.Item name="provider" label="平台" rules={[{ required: true, message: '请选择平台' }]}>
          <Select options={platformOptions} />
        </Form.Item>
        <Form.Item name="base_url" label="平台地址" rules={[{ required: true, message: '请输入平台地址' }, { validator: validateBaseURL }]}>
          <Input className="mono" placeholder={platformBaseURLPlaceholder[provider] ?? 'https://gitlab.example.com'} />
        </Form.Item>
        <Form.Item name="path_with_namespace" label="仓库路径" rules={[{ required: true, message: '请输入仓库路径（owner/repo）' }]}><Input className="mono" placeholder="group/repository" /></Form.Item>
        {reviewTemplatesEnabled ? <>
          <Form.Item name="review_template_id" label={<span>审查模板<TermHint title="审查模板" content="只影响新的 Reviewer Run；已有 Run 使用自己的快照" /></span>}>
            <Select options={templateOptions} />
          </Form.Item>
          {archivedMount ? <Alert
            type="warning"
            showIcon
            style={{ marginBottom: 16 }}
            message="当前挂载的模板已归档，新的 Run 会回退到通用审查"
            description="可以保持当前挂载不动并保存其他字段；如果改了下拉框，就必须选择可用模板或“不挂载”。表单不会把旧模板 ID 重新提交为一次新挂载。"
          /> : null}
        </> : null}
        <Form.Item
          name="token"
          label={<SecretConfiguredLabel label={provider === 'gitea' ? '访问令牌' : '项目级 Token'} configured={!creating && repository.token_configured} />}
          rules={creating ? [{ required: true, message: provider === 'gitea' ? '请输入该仓库的访问令牌' : '请输入该平台的项目级 Token' }] : undefined}
        >
          <Input.Password autoComplete="new-password" placeholder={creating ? '' : '留空表示保持已配置 token'} />
        </Form.Item>
        <Form.Item
          name="webhook_secret"
          label={<SecretConfiguredLabel label="Webhook Secret" configured={!creating && repository.webhook_secret_configured} />}
          rules={creating ? [{ required: true, message: '请输入该仓库的 Webhook Secret' }] : undefined}
        >
          <Input.Password autoComplete="new-password" placeholder={creating ? '平台侧 webhook 配置的签名密钥' : '留空表示保持已配置 secret'} />
        </Form.Item>
        <p className="form-note">Webhook Secret 用于验证此仓库的 webhook 事件（按仓持有、可按仓轮换，改动保存后即时生效）；列表只展示是否已配置，不会回显原值。平台侧 webhook 的 secret 需与此处一致。</p>
        {provider === 'gitea' ? null : (
          <Form.Item
            name="token_scope_attested"
            valuePropName="checked"
            rules={[{
              validator: async (_, value) => {
                if (creating || form.getFieldValue('token')) {
                  if (!value) throw new Error('请确认这是项目级 token')
                }
              },
            }]}
          >
            <Checkbox>
              操作者确认这是该平台项目级（repository 级）token，不是用户/组/实例 token。
            </Checkbox>
          </Form.Item>
        )}
        <p className="form-note">Token 只用于创建或轮换，列表和详情只展示是否已配置，不会回显原值。</p>
        <Form.Item name="verify_command" label={<span>验证命令<TermHint title="验证命令" content="仓库级验证命令下限：自动验证任务会在 MR 工作区执行它；留空表示本仓库未声明下限" /></span>}>
          <Input className="mono" placeholder="例如 go test ./..." maxLength={512} />
        </Form.Item>
        <p className="form-note">验证命令是自动验证的测试面下限（一条测试或构建命令）；除它之外，验证任务还会复放开发记录里登记的测试命令。</p>
        <Form.Item name="git_author_name" label={<span>提交作者姓名<TermHint title="提交作者姓名" content="Developer 交付时 Git commit 的作者与提交者姓名，进入公开提交历史" /></span>} rules={[{ max: 128, message: '姓名不能超过 128 个字符' }]}>
          <Input maxLength={128} disabled={!creating && repository.status !== 'disabled'} />
        </Form.Item>
        <Form.Item name="git_author_email" label={<span>提交作者邮箱<TermHint title="提交作者邮箱" content="Developer 交付时 Git commit 的作者与提交者邮箱，进入公开提交历史" /></span>} rules={[{ max: 254, message: '邮箱不能超过 254 个字符' }]}>
          <Input className="mono" maxLength={254} disabled={!creating && repository.status !== 'disabled'} />
        </Form.Item>
        <p className="form-note">提交身份成对生效、会公开出现在 Git 提交历史，请使用经授权的机器人或 no-reply 邮箱；两项留空时使用内置身份 sdlc-coordinator-dev &lt;dev@sdlc-coordinator.local&gt;。修改或清除必须先停用仓库，保存后重新启用即可。</p>
      </Form>
    </Modal>
  )
}
