import { Select } from 'antd'
import { useTranslation } from 'react-i18next'

import { setLocale, useAppLocale, type AppLocale } from '../i18n'

export function LocaleSwitch({ className }: { className?: string }) {
  const { locale } = useAppLocale()
  const { t } = useTranslation()
  const options: { value: AppLocale; label: string }[] = [
    { value: 'zh-CN', label: t('common:localeZhCN') },
    { value: 'en', label: t('common:localeEn') },
  ]
  return (
    <Select<AppLocale>
      className={className}
      aria-label={t('common:language')}
      value={locale}
      options={options}
      popupMatchSelectWidth={false}
      onChange={(next) => {
        void setLocale(next)
      }}
    />
  )
}
