import type { ThemeDefinition } from '../types'
import { meta } from './meta'
import { voltagentAntdTheme } from './antd'
import { voltagentSlots } from './slots'

/**
 * voltagent 主题 = Voltagent 设计语言（design/voltagent，暗色）。
 * CSS 令牌见 themes/css/voltagent.css；antd 对象见 ./antd.ts；语义槽位见 ./slots.ts。
 * chromeColor 取源 index.html 的 meta theme-color（唯一暗面画布 #101010；
 * index.html 首屏防白闪映射已含同值）。
 */
export const voltagentTheme: ThemeDefinition = {
  ...meta,
  antd: voltagentAntdTheme,
  slots: voltagentSlots,
}
