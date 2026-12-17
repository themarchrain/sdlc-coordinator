import { useEffect, useMemo, useState } from 'react'
import { Alert, Button, Checkbox, Form, Input, message, Modal, Select, Table, Tag } from 'antd'
import { useTranslation } from 'react-i18next'

import { adminApi } from '../../api/client'
import type { BatchIdentityLookupItem, IdentityLookupCandidate, Person, PersonInput } from '../../api/types'
import { uiText } from '../../i18n'
import { displayRequestError } from '../../i18n/requestError'
import { feedback } from '../../ui/feedback'

type SaveState = { succeeded: number; failed: number }

export function BatchIdentityLookupModal({ open, onClose, onSaved }: { open: boolean; onClose: () => void; onSaved: () => Promise<void> }) {
  const { t } = useTranslation()
  const [baseURLs, setBaseURLs] = useState<string[]>([])
  const [baseURL, setBaseURL] = useState('')
  const [token, setToken] = useState('')
  const [loadingAddresses, setLoadingAddresses] = useState(false)
  const [querying, setQuerying] = useState(false)
  const [saving, setSaving] = useState(false)
  const [items, setItems] = useState<BatchIdentityLookupItem[]>([])
  const [candidateByKey, setCandidateByKey] = useState<Record<string, number>>({})
  const [selectedKeys, setSelectedKeys] = useState<string[]>([])
  const [saveState, setSaveState] = useState<SaveState>()

  useEffect(() => {
    if (!open) {
      setBaseURLs([])
      setBaseURL('')
      setToken('')
      setItems([])
      setCandidateByKey({})
      setSelectedKeys([])
      setSaveState(undefined)
      return
    }
    let active = true
    setLoadingAddresses(true)
    loadAllPeople().then((people) => {
      if (!active) return
      const urls = Array.from(new Set(people.flatMap((person) => person.identities
        .filter((identity) => identity.provider === 'gitlab' && (!identity.username || !identity.external_user_id))
        .map((identity) => identity.base_url)))).sort()
      setBaseURLs(urls)
      setBaseURL((current) => current && urls.includes(current) ? current : (urls[0] || ''))
    }).catch((reason) => {
      if (active) feedback.message.error(displayRequestError(reason, 'configuration:batchLookup.loadFailed'))
    }).finally(() => {
      if (active) setLoadingAddresses(false)
    })
    return () => { active = false }
  }, [open])

  const query = async () => {
    setQuerying(true)
    setSaveState(undefined)
    try {
      const result = await adminApi.lookupCodeHostIdentities({ provider: 'gitlab', base_url: baseURL, token })
      setItems(result.items)
      const choices: Record<string, number> = {}
      const selected: string[] = []
      result.items.forEach((item) => {
        const key = itemKey(item)
        const exact = item.exact_match_index
        if (exact !== null && exact >= 0 && exact < item.candidates.length) {
          choices[key] = exact
          selected.push(key)
        }
      })
      setCandidateByKey(choices)
      setSelectedKeys(selected)
      if (result.items.length === 0) feedback.message.info(uiText('configuration:batchLookup.none'))
    } catch (reason) {
      feedback.message.error(displayRequestError(reason, 'configuration:batchLookup.queryFailed'))
    } finally {
      setQuerying(false)
      setToken('')
    }
  }

  const selectCandidate = (item: BatchIdentityLookupItem, candidateIndex: number) => {
    const key = itemKey(item)
    setCandidateByKey((current) => ({ ...current, [key]: candidateIndex }))
    setSelectedKeys((current) => current.includes(key) ? current : [...current, key])
  }

  const toggleSelected = (item: BatchIdentityLookupItem, checked: boolean) => {
    const key = itemKey(item)
    setSelectedKeys((current) => checked ? Array.from(new Set([...current, key])) : current.filter((value) => value !== key))
  }

  const saveSelected = async () => {
    setSaving(true)
    try {
      const selectedItems = items.filter((item) => selectedKeys.includes(itemKey(item)))
      const results = await Promise.allSettled(selectedItems.map(async (item) => {
        const candidate = item.candidates[candidateByKey[itemKey(item)]]
        if (!candidate) throw new Error(uiText('configuration:batchLookup.missingCandidate', { name: item.display_name }))
        const person = await adminApi.getPerson(item.person_id)
        await adminApi.updatePerson(person.person_id, buildPersonUpdate(person, item.identity_id, candidate))
      }))
      const succeeded = results.filter((result) => result.status === 'fulfilled').length
      const failed = results.length - succeeded
      setSaveState({ succeeded, failed })
      if (succeeded > 0) await onSaved()
      if (failed === 0) {
        feedback.message.success(uiText('configuration:batchLookup.savedCount', { count: succeeded }))
        onClose()
      } else {
        feedback.message.warning(uiText('configuration:batchLookup.partial', { succeeded, failed }))
      }
    } finally {
      setSaving(false)
    }
  }

  const columns = useMemo(() => [
    {
      title: t('configuration:batchLookup.save'), width: 66,
      render: (_: unknown, item: BatchIdentityLookupItem) => {
        const key = itemKey(item)
        return <Checkbox aria-label={t('configuration:batchLookup.saveAria', { name: item.display_name })} checked={selectedKeys.includes(key)} disabled={candidateByKey[key] === undefined} onChange={(event) => toggleSelected(item, event.target.checked)} />
      },
    },
    { title: t('configuration:batchLookup.name'), width: 180, render: (_: unknown, item: BatchIdentityLookupItem) => <div><strong>{item.display_name}</strong><small className="table-secondary">{item.email}</small></div> },
    {
      title: t('configuration:batchLookup.match'),
      render: (_: unknown, item: BatchIdentityLookupItem) => {
        const key = itemKey(item)
        if (item.error_code) return <Tag>{t('configuration:batchLookup.queryError')}</Tag>
        if (item.candidates.length === 0) return <Tag>{t('configuration:batchLookup.notFound')}</Tag>
        return <Select
          aria-label={t('configuration:batchLookup.candidateAria', { name: item.display_name })}
          value={candidateByKey[key]}
          placeholder={t('configuration:batchLookup.candidatePlaceholder')}
          options={item.candidates.map((candidate, index) => ({ value: index, label: `${candidate.username} / ID ${candidate.external_user_id}` }))}
          onChange={(value) => selectCandidate(item, value)}
        />
      },
    },
    {
      title: t('configuration:batchLookup.status'), width: 110,
      render: (_: unknown, item: BatchIdentityLookupItem) => item.error_code
        ? <Tag>{t('configuration:batchLookup.queryError')}</Tag>
        : item.exact_match_index !== null ? <Tag color="processing">{t('configuration:batchLookup.exact')}</Tag> : item.candidates.length > 0 ? <Tag color="warning">{t('configuration:batchLookup.confirm')}</Tag> : <Tag>{t('configuration:batchLookup.notFound')}</Tag>,
    },
  ], [candidateByKey, selectedKeys, t])

  return <Modal title={t('configuration:batchLookup.title')} open={open} width={880} destroyOnClose maskClosable={false} onCancel={onClose} footer={[
    <Button key="cancel" onClick={onClose}>{t('configuration:batchLookup.close')}</Button>,
    <Button key="save" type="primary" loading={saving} disabled={selectedKeys.length === 0} onClick={saveSelected}>{t('configuration:batchLookup.saveSelected')}</Button>,
  ]}>
    <p className="form-note">{t('configuration:batchLookup.hint')}</p>
    <div className="people-batch-controls">
      <Form.Item label={t('configuration:batchLookup.baseUrl')} required>
        <Select aria-label={t('configuration:batchLookup.baseUrl')} loading={loadingAddresses} value={baseURL || undefined} options={baseURLs.map((value) => ({ value, label: value }))} onChange={(value) => { setBaseURL(value); setItems([]); setSelectedKeys([]) }} placeholder={t('configuration:batchLookup.baseUrlPlaceholder')} />
      </Form.Item>
      <Form.Item label={t('configuration:batchLookup.token')} required>
        <Input.Password aria-label={t('configuration:batchLookup.token')} autoComplete="new-password" value={token} onChange={(event) => setToken(event.target.value)} />
      </Form.Item>
      <Button className="people-batch-query" loading={querying} disabled={!baseURL || !token} onClick={query}>{t('configuration:batchLookup.query')}</Button>
    </div>
    {saveState ? <Alert type={saveState.failed > 0 ? 'warning' : 'success'} showIcon message={t('configuration:batchLookup.result', { succeeded: saveState.succeeded, failed: saveState.failed })} /> : null}
    {items.length > 0 ? <Table<BatchIdentityLookupItem> className="people-batch-results" size="small" rowKey={itemKey} dataSource={items} columns={columns} pagination={false} /> : null}
  </Modal>
}

async function loadAllPeople(): Promise<Person[]> {
  const people: Person[] = []
  for (let page = 1; ; page++) {
    const result = await adminApi.listPeople({ provider: 'gitlab', page, page_size: 100 })
    people.push(...result.items)
    if (people.length >= result.total || result.items.length === 0) return people
  }
}

function itemKey(item: BatchIdentityLookupItem) {
  return `${item.person_id}:${item.identity_id}`
}

function buildPersonUpdate(person: Person, identityID: string, candidate: IdentityLookupCandidate): PersonInput {
  return {
    display_name: person.display_name,
    email: person.email,
    enabled: person.enabled,
    identities: person.identities.map(({ identity_id, provider, base_url, external_user_id, username }) => ({
      identity_id,
      provider,
      base_url,
      external_user_id: identity_id === identityID ? candidate.external_user_id : external_user_id,
      username: identity_id === identityID ? candidate.username : username,
    })),
  }
}
