import type { ThemeDefinition } from '../types'
import { meta } from './meta'
import { vercelAntdTheme } from './antd'
import { vercelSlots } from './slots'

/**
 * vercel 主题 = Geist (Vercel) 设计语言（design/vercel）。
 * CSS 令牌见 themes/css/vercel.css；antd 对象见 ./antd.ts；语义槽位见 ./slots.ts。
 * chromeColor 取 vercel 源 index.html 的 meta theme-color（ink 黑）。
 */
export const vercelTheme: ThemeDefinition = {
  ...meta,
  antd: vercelAntdTheme,
  slots: vercelSlots,
}
