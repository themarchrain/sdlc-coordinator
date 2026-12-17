import type { ThemeDefinition } from '../types'
import { meta } from './meta'
import { xaiAntdTheme } from './antd'
import { xaiSlots } from './slots'

/**
 * xai 主题 = xAI 设计语言（design/xai，暗色）。
 * CSS 令牌见 themes/css/xai.css；antd 对象见 ./antd.ts；语义槽位见 ./slots.ts。
 * chromeColor 取源 :root --canvas（近黑 #0a0a0a；index.html 首屏防白闪映射同值）。
 */
export const xaiTheme: ThemeDefinition = {
  ...meta,
  antd: xaiAntdTheme,
  slots: xaiSlots,
}
