import type { ThemeDefinition } from '../types'
import { meta } from './meta'
import { mongodbAntdTheme } from './antd'
import { mongodbSlots } from './slots'

/**
 * mongodb 主题 = MongoDB 设计语言。
 * 双面身份、默认亮面：白文档画布 + 亮 MongoDB 绿 #00ED64 药丸 CTA（绿底深青墨字），
 * deep teal #001E2B 暗英雄带只落在 json 代码面与登录 showcase（规格有暗面变体、默认亮）；
 * 按钮全药丸、卡 12px、Euclid Circular A、标题 500 / 按钮徽标 600；
 * 链接与成功态用 brand-green-dark #00684A（亮绿不做文字色）。
 * 品牌时刻：brand-mark = 深青圆面内的三根亮绿条（暗英雄带上绿药丸的缩影）。
 * CSS 令牌见 themes/css/mongodb.css；antd 对象见 ./antd.ts；语义槽位见 ./slots.ts。
 * chromeColor = #ffffff（默认亮面：白文档画布）。
 */
export const mongodbTheme: ThemeDefinition = {
  ...meta,
  antd: mongodbAntdTheme,
  slots: mongodbSlots,
}
