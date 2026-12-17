import type { ThemeDefinition } from '../types'
import { meta } from './meta'
import { minimaxAntdTheme } from './antd'
import { minimaxSlots } from './slots'

/**
 * MiniMax 主题 = 白画布 + 近黑主色药丸 + 灰阶文字链 + 品牌渐变身份面。
 * CSS 令牌见 themes/css/minimax.css；antd 对象见 ./antd.ts；语义槽位见 ./slots.ts。
 */
export const minimaxTheme: ThemeDefinition = {
  ...meta,
  antd: minimaxAntdTheme,
  slots: minimaxSlots,
}
