import type { ThemeDefinition } from '../types'
import { meta } from './meta'
import { supabaseAntdTheme } from './antd'
import { supabaseSlots } from './slots'

/**
 * supabase 主题 = Supabase 设计语言（design/supabase）。
 * CSS 令牌见 themes/css/supabase.css；antd 对象见 ./antd.ts；语义槽位见 ./slots.ts。
 * chromeColor 取 supabase 源 index.html 的 meta theme-color（白）。
 */
export const supabaseTheme: ThemeDefinition = {
  ...meta,
  antd: supabaseAntdTheme,
  slots: supabaseSlots,
}
