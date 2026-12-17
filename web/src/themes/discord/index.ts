import type { ThemeDefinition } from '../types'
import { meta } from './meta'
import { discordAntdTheme } from './antd'
import { discordSlots } from './slots'

/**
 * discord 主题 = Discord 设计语言（暗色）。
 * 深靛蓝画布 #0a0d3a + Blurple #5865f2 主操作 + green #35ed7e 高意向 CTA +
 * magenta #ec48bd 渐变强调（品牌渐变见 css/discord.css 作用域片段）；
 * 重全大写展示字（字重 800）+ 圆润药丸形态（pill 50px / 面板 40px）。
 * CSS 令牌见 themes/css/discord.css；antd 对象见 ./antd.ts；语义槽位见 ./slots.ts。
 * chromeColor 取页面画布深靛蓝（首屏防白闪映射同值）。
 */
export const discordTheme: ThemeDefinition = {
  ...meta,
  antd: discordAntdTheme,
  slots: discordSlots,
}
