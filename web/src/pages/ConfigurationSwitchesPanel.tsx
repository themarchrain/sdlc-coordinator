import { useCallback, useEffect, useState } from 'react'
import { Alert, Button, Divider, InputNumber, message, Space, Switch, Tag } from 'antd'

import { adminApi } from '../api/client'
import type { SettingView } from '../api/types'

const settingLabels: Record<string, string> = {
  'scheduler.paused': '暂停自动调度',
  'orchestrator.artifact_retention': '产物保留时长（小时）',
}

function byTopic(a: SettingView, b: SettingView): number {
  const keys = Object.keys(settingLabels)
  const rank = (key: string) => (keys.includes(key) ? keys.indexOf(key) : keys.length)
  return rank(a.key) - rank(b.key)
}

function toHours(item: SettingView): number | null {
  const parsed = Number.parseInt(item.value, 10)
  return Number.isNaN(parsed) ? null : parsed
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
      <Button onClick={() => setOpen(true)}>功能开关与运行参数</Button>
      <span>审查模板开关与即时生效的运行参数。</span>
    </div>
  }

  return <section className="surface-panel configuration-switch-card">
    <div className="configuration-inline-title">
      <div className="configuration-switch-head">
        <h3>功能开关与运行参数</h3>
        <Tag color="success">即时生效 · 不重启</Tag>
      </div>
      <Button onClick={() => setOpen(false)}>收起</Button>
    </div>

    <div className="configuration-switch-head"><strong>功能开关</strong></div>
    <p className="form-note configuration-switch-note">只影响功能入口和新的 Reviewer Run；已有 Run 使用自己的快照。</p>
    <div className="configuration-switch-row">
      <div>
        <strong>审查模板</strong>
        <p className="form-note">允许组织管理员管理审查模板并给仓库挂载。</p>
      </div>
      <Switch
        checked={reviewTemplatesEnabled}
        loading={switchingReviewTemplates}
        checkedChildren="开启"
        unCheckedChildren="关闭"
        aria-label="审查模板全站开关"
        onChange={(checked) => onToggleReviewTemplates(checked)}
      />
    </div>

    <Divider />

    <div className="configuration-switch-head"><strong>运行参数</strong></div>
    <p className="form-note configuration-switch-note">下一轮调度读到新值，不重启。</p>
    {failed
      ? <Alert
        className="configuration-alert"
        type="error"
        showIcon
        message="运行参数暂不可读，请稍后重试"
        action={<Button size="small" onClick={() => void load()}>重试</Button>}
      />
      : null}
    {[...items].sort(byTopic).map((item) => <RuntimeSettingRow key={item.key} item={item} onSaved={load} />)}
    <p className="form-note configuration-switch-foot">写入共享控制面并记录审计；不进入运行配置 revision 历史。</p>
  </section>
}

function RuntimeSettingRow({ item, onSaved }: { item: SettingView; onSaved: () => Promise<void> }) {
  const [busy, setBusy] = useState(false)
  const [input, setInput] = useState<number | null>(() => toHours(item))
  const label = settingLabels[item.key] ?? item.key

  useEffect(() => {
    setInput(toHours(item))
  }, [item])

  const write = async (run: () => Promise<unknown>, done: string) => {
    setBusy(true)
    try {
      await run()
      message.success(done)
      await onSaved()
    } catch (reason) {
      message.error(reason instanceof Error ? reason.message : '运行参数保存失败')
    } finally {
      setBusy(false)
    }
  }

  const next = item.kind === 'duration' && input !== null ? `${input}h` : undefined
  const dirty = next !== undefined && next !== item.value

  return <div className="configuration-switch-row">
    <div>
      <strong>{label}</strong>
      <p className="form-note">{item.description}</p>
      {item.source === 'invalid' ? <Tag color="error">存储值非法：{item.value}</Tag> : null}
      {item.source === 'stored' && item.updated_by ? <p className="form-note">最近由 {item.updated_by} 设置</p> : null}
    </div>
    <Space>
      {item.kind === 'bool'
        ? <Switch
          checked={item.source !== 'invalid' && item.value === 'true'}
          loading={busy}
          disabled={item.source === 'invalid'}
          checkedChildren="开启"
          unCheckedChildren="关闭"
          aria-label={label}
          onChange={(checked) => void write(() => adminApi.updateSetting(item.key, checked ? 'true' : 'false'), '运行参数已保存')}
        />
        : <>
          <InputNumber aria-label={label} value={input} onChange={(value) => setInput(typeof value === 'number' ? value : null)} />
          <Button
            disabled={!dirty}
            loading={busy}
            onClick={() => void write(() => adminApi.updateSetting(item.key, next ?? item.value), '运行参数已保存')}
          >保存</Button>
        </>}
      {item.source !== 'default'
        ? <Button type="link" loading={busy} onClick={() => void write(() => adminApi.resetSetting(item.key), '已恢复默认值')}>恢复默认</Button>
        : null}
    </Space>
  </div>
}
