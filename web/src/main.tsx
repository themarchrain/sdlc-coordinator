import React from 'react'
import ReactDOM from 'react-dom/client'
import { App as AntdApp, ConfigProvider } from 'antd'
import enUS from 'antd/locale/en_US'
import zhCN from 'antd/locale/zh_CN'
import { BrowserRouter } from 'react-router-dom'

import { App } from './app/App'
import { initWebI18n, useAppLocale } from './i18n'
import { ThemeProvider } from './theme/ThemeProvider'
import { useTheme } from './theme/useTheme'
import { FeedbackBridge } from './ui/feedback'
import './styles/index.css'
// 必须在 index.css 之后引入：主题令牌块以同特异性覆盖 :root 回退令牌。
import './themes/css/themes.css'

function ThemedRoot() {
  const { theme } = useTheme()
  const { locale } = useAppLocale()
  return (
    <ConfigProvider locale={locale === 'zh-CN' ? zhCN : enUS} theme={theme.antd}>
      <AntdApp message={{ maxCount: 3 }}>
        <FeedbackBridge />
        <BrowserRouter basename="/admin"><App /></BrowserRouter>
      </AntdApp>
    </ConfigProvider>
  )
}

async function bootstrap() {
  await initWebI18n()
  ReactDOM.createRoot(document.getElementById('root')!).render(
    <React.StrictMode>
      <ThemeProvider>
        <ThemedRoot />
      </ThemeProvider>
    </React.StrictMode>,
  )
}

void bootstrap()
