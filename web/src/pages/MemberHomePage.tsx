import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'

import { PageHeading } from '../components/PageHeading'

export function MemberHomePage() {
  const { t } = useTranslation()
  return (
    <div>
      <PageHeading eyebrow={t('observability:memberHome.eyebrow')} title={t('observability:memberHome.title')} />
      <section className="surface-panel">
        <p>{t('observability:memberHome.body')}</p>
        <ul className="mt-4 flex flex-col gap-2">
          <li><Link to="/tasks">{t('observability:memberHome.tasks')}</Link></li>
          <li><Link to="/explorer">{t('observability:memberHome.explorer')}</Link></li>
          <li><Link to="/agents">{t('observability:memberHome.agents')}</Link></li>
          <li><Link to="/requirements">{t('observability:memberHome.requirements')}</Link></li>
        </ul>
      </section>
    </div>
  )
}
