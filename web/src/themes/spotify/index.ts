import type { ThemeDefinition } from '../types'
import { meta } from './meta'
import { spotifyAntdTheme } from './antd'
import { spotifySlots } from './slots'

/**
 * spotify 主题 = Spotify 设计语言（暗色）。
 * 近黑画布提升阶梯 #121212/#181818/#1f1f1f + 品牌绿（#1db954 基 / #1ed760 hover）
 * + 粗字重排版 + 药丸按钮；绿只用于 play/激活/主 CTA，绿底黑字。
 * CSS 令牌见 themes/css/spotify.css；antd 对象见 ./antd.ts；语义槽位见 ./slots.ts。
 * chromeColor 取 --canvas（#121212；首屏防白闪映射同值）。
 */
export const spotifyTheme: ThemeDefinition = {
  ...meta,
  antd: spotifyAntdTheme,
  slots: spotifySlots,
}
