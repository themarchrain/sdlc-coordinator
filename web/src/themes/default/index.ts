import type { ThemeDefinition } from '../types'
import { meta } from './meta'
import { defaultAntdTheme } from './antd'
import { defaultSlots } from './slots'

/**
 * default 主题 = develop 现行视觉，像素级不变。
 * CSS 令牌见 themes/css/default.css；antd 对象见 ./antd.ts；语义槽位见 ./slots.ts。
 */
export const defaultTheme: ThemeDefinition = {
  ...meta,
  antd: defaultAntdTheme,
  slots: defaultSlots,
}
