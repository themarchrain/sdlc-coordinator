import '@testing-library/jest-dom/vitest'
import '../styles/index.css'
import { act, cleanup } from '@testing-library/react'
import { message, notification } from 'antd'
import { afterEach, beforeAll } from 'vitest'

import { initWebI18n, setLocale } from '../i18n'

beforeAll(async () => {
  await initWebI18n()
})

afterEach(async () => {
  await act(async () => {
    message.destroy()
    notification.destroy()
  })
  cleanup()
  await setLocale('zh-CN')
  localStorage.removeItem('coordinator-locale')
  document.documentElement.lang = 'zh-CN'
})

Object.defineProperty(window, 'matchMedia', {
  writable: true,
  value: (query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addListener: () => undefined,
    removeListener: () => undefined,
    addEventListener: () => undefined,
    removeEventListener: () => undefined,
    dispatchEvent: () => false,
  }),
})

class ResizeObserverMock {
  observe() {}
  unobserve() {}
  disconnect() {}
}

globalThis.ResizeObserver = ResizeObserverMock

const nativeGetComputedStyle = window.getComputedStyle.bind(window)
window.getComputedStyle = (element: Element) => nativeGetComputedStyle(element)
