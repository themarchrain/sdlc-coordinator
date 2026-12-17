import { useState } from 'react'
import { Button, Divider, Form, Input, message, Modal, Radio, Select, Switch } from 'antd'
import { DeleteOutlined, PlusOutlined } from '@ant-design/icons'
import { useTranslation } from 'react-i18next'

import { adminApi } from '../../api/client'
import type { IdentityLookupCandidate, Person, PersonInput } from '../../api/types'
import { uiText } from '../../i18n'
import { displayRequestError } from '../../i18n/requestError'
import { feedback } from '../../ui/feedback'

type IdentityFormValue = PersonInput['identities'][number]

export function PersonEditor({ person, onClose, onSaved }: { person: Person | 'new'; onClose: () => void; onSaved: () => Promise<void> }) {
  const { t } = useTranslation()
  const [form] = Form.useForm<PersonInput>()
  const [saving, setSaving] = useState(false)
  const [lookupIndex, setLookupIndex] = useState<number>()
  const [lookupToken, setLookupToken] = useState('')
  const [lookupLoading, setLookupLoading] = useState(false)
  const [candidates, setCandidates] = useState<IdentityLookupCandidate[]>([])
  const [selectedCandidate, setSelectedCandidate] = useState<number>()
  const initialValues: PersonInput = person === 'new'
    ? { display_name: '', email: '', enabled: false, identities: [{ provider: 'gitlab', base_url: '', external_user_id: '', username: '' }] }
    : {
        display_name: person.display_name,
        email: person.email,
        enabled: person.enabled,
        identities: person.identities.map(({ provider, base_url, external_user_id, username, identity_id }) => ({ provider, base_url, external_user_id, username, identity_id })),
      }

  const closeLookup = () => {
    setLookupIndex(undefined)
    setLookupToken('')
    setCandidates([])
    setSelectedCandidate(undefined)
  }

  const closeEditor = () => {
    closeLookup()
    onClose()
  }

  const queryIdentity = async () => {
    if (lookupIndex === undefined) return
    const identity = form.getFieldValue(['identities', lookupIndex]) as IdentityFormValue | undefined
    if (!identity) return
    setCandidates([])
    setSelectedCandidate(undefined)
    setLookupLoading(true)
    try {
      const result = await adminApi.lookupCodeHostIdentity({
        provider: 'gitlab', base_url: identity.base_url, token: lookupToken, email: form.getFieldValue('email'),
      })
      setCandidates(result.candidates)
      setSelectedCandidate(result.exact_match_index ?? undefined)
      if (result.candidates.length === 0) feedback.message.warning(uiText('configuration:personEditor.notFound'))
    } catch (reason) {
      feedback.message.error(displayRequestError(reason, 'configuration:personEditor.lookupFailed'))
    } finally {
      setLookupLoading(false)
    }
  }

  const confirmCandidate = () => {
    if (lookupIndex === undefined || selectedCandidate === undefined || !candidates[selectedCandidate]) return
    const identities = [...(form.getFieldValue('identities') || [])]
    identities[lookupIndex] = {
      ...identities[lookupIndex],
      external_user_id: candidates[selectedCandidate].external_user_id,
      username: candidates[selectedCandidate].username,
    }
    form.setFieldValue('identities', identities)
    closeLookup()
    feedback.message.success(uiText('configuration:personEditor.backfilled'))
  }

  const validateIdentityCompleteness = (values: PersonInput) => {
    const identities = values.identities || []
    const incompleteIndexes = identities.flatMap((identity, index) => {
      const hasUsername = Boolean(identity.username?.trim())
      const hasUserID = Boolean(identity.external_user_id?.trim())
      return hasUsername !== hasUserID || (values.enabled && (!hasUsername || !hasUserID)) ? [index] : []
    })
    if (values.enabled && identities.length === 0) {
      feedback.message.error(uiText('configuration:personEditor.needIdentity'))
      return false
    }
    if (incompleteIndexes.length === 0) return true
    form.setFields(incompleteIndexes.flatMap((index) => [
      { name: ['identities', index, 'username'], errors: [uiText('configuration:personEditor.needBoth')] },
      { name: ['identities', index, 'external_user_id'], errors: [uiText('configuration:personEditor.needBoth')] },
    ]))
    feedback.message.error(uiText(values.enabled ? 'configuration:personEditor.needBoth' : 'configuration:personEditor.needBothOrNone'))
    return false
  }

  const save = async () => {
    setSaving(true)
    try {
      const values = await form.validateFields()
      if (!validateIdentityCompleteness(values)) return
      if (person === 'new') await adminApi.createPerson(values)
      else await adminApi.updatePerson(person.person_id, values)
      feedback.message.success(uiText('configuration:personEditor.saved'))
      await onSaved()
    } catch (reason) {
      if (reason && typeof reason === 'object' && 'errorFields' in reason) return
      feedback.message.error(displayRequestError(reason, 'configuration:personEditor.saveFailed'))
    } finally {
      setSaving(false)
    }
  }

  return <>
    <Modal title={person === 'new' ? t('configuration:personEditor.createTitle') : t('configuration:personEditor.editTitle')} open onCancel={closeEditor} onOk={save} okText={t('configuration:personEditor.save')} cancelText={t('configuration:personEditor.cancel')} confirmLoading={saving} width={820} destroyOnClose>
      <Form form={form} layout="vertical" initialValues={initialValues} preserve={false}>
        <Divider orientation="left" plain>{t('configuration:personEditor.assets')}</Divider>
        <div className="configuration-form-grid">
          <Form.Item name="display_name" label={t('configuration:personEditor.name')} rules={[{ required: true, message: t('configuration:personEditor.nameRequired') }]}><Input /></Form.Item>
          <Form.Item name="email" label={t('configuration:personEditor.email')} rules={[{ required: true, message: t('configuration:personEditor.emailRequired') }, { type: 'email', message: t('configuration:personEditor.emailInvalid') }]}><Input /></Form.Item>
        </div>
        <Form.Item name="enabled" label={t('configuration:personEditor.selectable')} valuePropName="checked" className="people-availability-row"><Switch aria-label={t('configuration:personEditor.selectable')} /></Form.Item>
        <Divider plain>{t('configuration:personEditor.identities')}</Divider>
        <Form.List name="identities">{(fields, { add, remove }) => <div className="people-identity-editor">
          {fields.map((field, index) => <div className="people-identity-row" key={field.key}>
            <Form.Item name={[field.name, 'provider']} label={t('configuration:personEditor.provider')} rules={[{ required: true, message: t('configuration:personEditor.providerRequired') }]}><Select options={[{ value: 'gitlab', label: 'GitLab' }, { value: 'gitea', label: 'Gitea' }, { value: 'github', label: 'GitHub' }]} /></Form.Item>
            <Form.Item name={[field.name, 'base_url']} label={t('configuration:personEditor.baseUrl')} rules={[{ required: true, message: t('configuration:personEditor.baseUrlRequired') }, { type: 'url', message: t('configuration:personEditor.baseUrlInvalid') }]}><Input placeholder="https://gitlab.example.com" /></Form.Item>
            <Form.Item name={[field.name, 'username']} label={t('configuration:personEditor.username')}><Input placeholder={t('configuration:personEditor.usernamePlaceholder')} /></Form.Item>
            <Form.Item name={[field.name, 'external_user_id']} label={t('configuration:personEditor.externalId')}><Input placeholder={t('configuration:personEditor.externalIdPlaceholder')} /></Form.Item>
            <div className="people-identity-actions">
              <Form.Item noStyle shouldUpdate={(previous, current) => previous.identities?.[index]?.provider !== current.identities?.[index]?.provider}>{({ getFieldValue }) => <Button disabled={getFieldValue(['identities', index, 'provider']) !== 'gitlab'} onClick={() => setLookupIndex(index)}>{t('configuration:personEditor.lookupGitlab')}</Button>}</Form.Item>
              <Button type="text" danger aria-label={t('configuration:personEditor.removeIdentity', { index: index + 1 })} icon={<DeleteOutlined />} onClick={() => remove(field.name)} />
            </div>
          </div>)}
          <Button icon={<PlusOutlined />} onClick={() => add({ provider: 'gitlab', base_url: '', external_user_id: '', username: '' })}>{t('configuration:personEditor.addIdentity')}</Button>
        </div>}</Form.List>
      </Form>
    </Modal>
    <Modal title={t('configuration:personEditor.lookupTitle')} open={lookupIndex !== undefined} zIndex={1200} maskClosable={false} onCancel={closeLookup} footer={[
      <Button key="cancel" onClick={closeLookup}>{t('configuration:personEditor.cancel')}</Button>,
      <Button key="query" loading={lookupLoading} disabled={!lookupToken} onClick={queryIdentity}>{t('configuration:personEditor.queryIdentity')}</Button>,
      <Button key="confirm" type="primary" disabled={lookupLoading || selectedCandidate === undefined} onClick={confirmCandidate}>{t('configuration:personEditor.confirmBackfill')}</Button>,
    ]}>
      <p className="form-note">{t('configuration:personEditor.lookupPlaceholder')}</p>
      <label className="people-lookup-field">{t('configuration:personEditor.lookupToken')}<Input.Password aria-label={t('configuration:personEditor.lookupToken')} autoComplete="new-password" value={lookupToken} onChange={(event) => setLookupToken(event.target.value)} /></label>
      {candidates.length > 0 ? <Radio.Group className="people-candidates" value={selectedCandidate} onChange={(event) => setSelectedCandidate(event.target.value)}>{candidates.map((candidate, index) => <Radio key={`${candidate.external_user_id}:${candidate.username}`} value={index}><strong>{candidate.username}</strong><span>ID {candidate.external_user_id}{candidate.display_name ? ` / ${candidate.display_name}` : ''}</span></Radio>)}</Radio.Group> : null}
    </Modal>
  </>
}
