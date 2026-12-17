import React from 'react'
import ReactDOM from 'react-dom/client'
import { App as AntdApp, ConfigProvider } from 'antd'
import enUS from 'antd/locale/en_US'
import zhCN from 'antd/locale/zh_CN'
import { BrowserRouter } from 'react-router-dom'

import { App } from './app/App'
import { initWebI18n, useAppLocale } from './i18n'
import { applyThemeToDocument, ThemeProvider } from './theme/ThemeProvider'
import { useTheme } from './theme/useTheme'
import { loadInitialTheme } from './themes/registry'
import { FeedbackBridge } from './ui/feedback'
import './styles/index.css'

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
  const initialTheme = await loadInitialTheme()
  applyThemeToDocument(initialTheme)
  ReactDOM.createRoot(document.getElementById('root')!).render(
    <React.StrictMode>
      <ThemeProvider initialTheme={initialTheme}>
        <ThemedRoot />
      </ThemeProvider>
    </React.StrictMode>,
  )
}

void bootstrap()
