import type { ThemeDefinition } from '../types'
import { meta } from './meta'
import { claudeAntdTheme } from './antd'
import { claudeSlots } from './slots'

/**
 * claude 主题 = Claude 设计语言（暖调编辑风）。
 * CSS 令牌见 themes/css/claude.css；antd 对象见 ./antd.ts；语义槽位见 ./slots.ts。
 * chromeColor 取 claude 源 index.html 的 meta[name=theme-color]。
 */
export const claudeTheme: ThemeDefinition = {
  ...meta,
  antd: claudeAntdTheme,
  slots: claudeSlots,
}
