import { useState } from 'react'
import { SettingOutlined } from '@ant-design/icons'
import { Button, Drawer } from 'antd'
import { useTranslation } from 'react-i18next'

import { AppearancePanel } from './AppearancePanel'
import { BuildStamp } from './BuildStamp'
import { LocaleSwitch } from './LocaleSwitch'

/**
 * 偏好设置入口（全局外壳用）：齿轮按钮 + 右侧抽屉承载语言与外观主题。
 * 两项都是本地浏览器偏好，不写入服务端配置。
 */
export function AppearanceDrawerButton() {
  const [open, setOpen] = useState(false)
  const { t } = useTranslation()

  return (
    <>
      <Button
        className="appearance-trigger"
        type="text"
        icon={<SettingOutlined />}
        aria-label={t('shell:preferences.title')}
        title={t('shell:preferences.title')}
        onClick={() => setOpen(true)}
      />
      <Drawer
        className="appearance-drawer"
        title={t('shell:preferences.title')}
        placement="right"
        width={480}
        open={open}
        onClose={() => setOpen(false)}
        destroyOnClose
        extra={
          <div className="appearance-drawer__locale">
            <span className="appearance-drawer__locale-label" aria-hidden="true">{t('common:language')}</span>
            <LocaleSwitch className="locale-switch" />
          </div>
        }
      >
        <AppearancePanel />
        <BuildStamp />
      </Drawer>
    </>
  )
}
