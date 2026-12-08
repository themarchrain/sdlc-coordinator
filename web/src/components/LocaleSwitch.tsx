import { Select } from 'antd'
import { useTranslation } from 'react-i18next'

import { setLocale, useAppLocale, type AppLocale } from '../i18n'

const LOCALE_OPTIONS: { value: AppLocale; label: string }[] = [
  { value: 'zh-CN', label: '简体中文' },
  { value: 'en', label: 'English' },
]

export function LocaleSwitch({ className }: { className?: string }) {
  const { locale } = useAppLocale()
  const { t } = useTranslation()
  return (
    <Select<AppLocale>
      className={className}
      aria-label={t('common:language')}
      value={locale}
      options={LOCALE_OPTIONS}
      popupMatchSelectWidth={false}
      onChange={(next) => {
        void setLocale(next)
      }}
    />
  )
}