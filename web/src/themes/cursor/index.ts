import type { ThemeDefinition } from '../types'
import { meta } from './meta'
import { cursorAntdTheme } from './antd'
import { cursorSlots } from './slots'

/**
 * cursor 主题 = Cursor 设计语言（design/cursor）。
 * CSS 令牌见 themes/css/cursor.css；antd 对象见 ./antd.ts；语义槽位见 ./slots.ts。
 * chromeColor 取 cursor 源 index.html 的 meta theme-color（奶油画布）。
 */
export const cursorTheme: ThemeDefinition = {
  ...meta,
  antd: cursorAntdTheme,
  slots: cursorSlots,
}
