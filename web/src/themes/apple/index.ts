import type { ThemeDefinition } from '../types'
import { meta } from './meta'
import { appleAntdTheme } from './antd'
import { appleSlots } from './slots'

/**
 * apple 主题 = Apple 设计语言（design/apple）。
 * CSS 令牌见 themes/css/apple.css；antd 对象见 ./antd.ts；语义槽位见 ./slots.ts。
 * chromeColor 取 apple 源 index.html 的 meta theme-color（珍珠灰）。
 */
export const appleTheme: ThemeDefinition = {
  ...meta,
  antd: appleAntdTheme,
  slots: appleSlots,
}
