import { useEffect, useState } from 'react'
import { Button, Input, Popconfirm, Space, Switch, Table, Tag } from 'antd'
import { DeleteOutlined, EditOutlined, PlusOutlined, SearchOutlined, SyncOutlined } from '@ant-design/icons'
import { useLocation, useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'

import { adminApi } from '../api/client'
import type { Person } from '../api/types'
import { ErrorState } from '../components/PageState'
import { PageHeading } from '../components/PageHeading'
import { uiText, useAppLocale } from '../i18n'
import { formatDateTime } from '../i18n/format'
import { displayRequestError } from '../i18n/requestError'
import { PersonEditor } from './people/PersonEditor'
import { BatchIdentityLookupModal } from './people/BatchIdentityLookupModal'
import { feedback } from '../ui/feedback'

export function PeoplePage() {
  const location = useLocation()
  const navigate = useNavigate()
  const { t } = useTranslation()
  const { locale } = useAppLocale()
  const [items, setItems] = useState<Person[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<unknown>()
  const [query, setQuery] = useState('')
  const [page, setPage] = useState(1)
  const [total, setTotal] = useState(0)
  const [editing, setEditing] = useState<Person | 'new'>()
  const [batchLookupOpen, setBatchLookupOpen] = useState(false)

  const load = async (q = query, nextPage = page) => {
    setLoading(true)
    setError(undefined)
    try {
      const result = await adminApi.listPeople({ q, page: nextPage, page_size: 20 })
      setItems(result.items)
      setPage(result.page)
      setTotal(result.total)
    } catch (reason) {
      setError(reason)
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => { void load('', 1) }, [])

  const remove = async (person: Person) => {
    try {
      await adminApi.deletePerson(person.person_id)
      feedback.message.success(uiText('configuration:people.deleted'))
      await load(query, page)
    } catch (reason) {
      feedback.message.error(displayRequestError(reason, 'configuration:people.deleteFailed'))
    }
  }

  const updateEnabled = async (person: Person, enabled: boolean) => {
    try {
      await adminApi.updatePerson(person.person_id, {
        display_name: person.display_name,
        email: person.email,
        enabled,
        identities: person.identities.map(({ identity_id, provider, base_url, external_user_id, username }) => ({
          identity_id, provider, base_url, external_user_id, username,
        })),
      })
      feedback.message.success(uiText(enabled ? 'configuration:people.enabled' : 'configuration:people.disabled'))
      await load(query, page)
    } catch (reason) {
      feedback.message.error(displayRequestError(reason, 'configuration:people.statusFailed'))
    }
  }

  const returnTo = (location.state as { returnTo?: string } | null)?.returnTo
  return <div className="people-page">
    <PageHeading eyebrow={t('configuration:people.headingEyebrow')} title={t('configuration:people.headingTitle')} />
    <section className="surface-panel table-panel">
      <div className="people-toolbar">
        <Space.Compact><Input value={query} allowClear placeholder={t('configuration:people.searchPlaceholder')} onChange={(event) => setQuery(event.target.value)} onPressEnter={() => void load(query, 1)} /><Button icon={<SearchOutlined />} onClick={() => void load(query, 1)}>{t('configuration:people.search')}</Button></Space.Compact>
        <Space>{returnTo ? <Button onClick={() => navigate(returnTo)}>{t('configuration:people.backToConfig')}</Button> : null}<Button icon={<SyncOutlined />} onClick={() => setBatchLookupOpen(true)}>{t('configuration:people.batchLookup')}</Button><Button type="primary" icon={<PlusOutlined />} onClick={() => setEditing('new')}>{t('configuration:people.create')}</Button></Space>
      </div>
      {error ? <ErrorState error={error} /> : <Table<Person>
        size="small"
        className="admin-table"
        tableLayout="fixed"
        scroll={{ x: 980 }}
        loading={loading}
        rowKey="person_id"
        dataSource={items}
        pagination={{ className: 'table-pagination', current: page, pageSize: 20, total, showSizeChanger: false, onChange: (nextPage) => void load(query, nextPage) }}
        columns={[
          { title: t('configuration:people.name'), width: 240, render: (_, person) => <div><strong>{person.display_name}</strong><small className="table-secondary">{person.email}</small></div> },
          { title: t('configuration:people.identity'), render: (_, person) => <div className="people-identities">{person.identities.length === 0 ? '—' : person.identities.map((identity) => <div key={identity.identity_id || `${identity.provider}:${identity.base_url}:${identity.username}`}><Tag>{{ gitlab: 'GitLab', gitea: 'Gitea', github: 'GitHub' }[identity.provider] || identity.provider}</Tag>{identity.username && identity.external_user_id ? <span>{identity.username} / ID {identity.external_user_id}</span> : <Tag className="people-draft-tag">{t('configuration:people.pending')}</Tag>}<small>{identity.base_url}</small></div>)}</div> },
          { title: t('configuration:people.status'), width: 100, render: (_, person) => <Switch checked={person.enabled} checkedChildren={t('configuration:people.enable')} unCheckedChildren={t('configuration:people.disable')} aria-label={t('configuration:people.toggleAria', { action: person.enabled ? t('configuration:people.disableAction') : t('configuration:people.enable'), name: person.display_name })} onChange={(enabled) => void updateEnabled(person, enabled)} /> },
          { title: t('configuration:people.updatedAt'), width: 180, dataIndex: 'updated_at', render: (value: string) => value ? formatDateTime(value, locale) : '—' },
          { title: t('configuration:people.actions'), width: 150, render: (_, person) => <Space><Button type="text" icon={<EditOutlined />} onClick={() => setEditing(person)}>{t('configuration:people.edit')}</Button><Popconfirm title={t('configuration:people.deleteConfirm')} description={t('configuration:people.deleteDescription')} okText={t('configuration:people.delete')} cancelText={t('configuration:people.cancel')} onConfirm={() => remove(person)}><Button type="text" danger icon={<DeleteOutlined />}>{t('configuration:people.delete')}</Button></Popconfirm></Space> },
        ]}
      />}
    </section>
    {editing ? <PersonEditor person={editing} onClose={() => setEditing(undefined)} onSaved={async () => { setEditing(undefined); await load(query, page) }} /> : null}
    <BatchIdentityLookupModal open={batchLookupOpen} onClose={() => setBatchLookupOpen(false)} onSaved={() => load(query, page)} />
  </div>
}
