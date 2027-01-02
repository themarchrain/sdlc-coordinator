export function fieldErrorsFrom(details: unknown): Record<string, string> {
  if (!details || typeof details !== 'object') return {}
  const result: Record<string, string> = {}
  for (const [field, detail] of Object.entries(details as Record<string, unknown>)) {
    result[field] = String(detail)
  }
  return result
}

// sameValue 做结构比较并忽略对象键顺序；缺失键与 undefined 等价。
export function sameValue(left: unknown, right: unknown): boolean {
  if (left === right) return true
  if (Array.isArray(left) || Array.isArray(right)) {
    if (!Array.isArray(left) || !Array.isArray(right) || left.length !== right.length) return false
    return left.every((item, index) => sameValue(item, right[index]))
  }
  if (left && right && typeof left === 'object' && typeof right === 'object') {
    const leftRecord = left as Record<string, unknown>
    const rightRecord = right as Record<string, unknown>
    const keys = new Set([...Object.keys(leftRecord), ...Object.keys(rightRecord)])
    return [...keys].every((key) => sameValue(leftRecord[key], rightRecord[key]))
  }
  return false
}

// durationMinutes 把时长字符串换算为分钟；空值或非常规形态回 0（表单空态）。
export function durationMinutes(raw: string): number {
  const match = /^(\d+(?:\.\d+)?)(ms|s|m|h)$/.exec((raw || '').trim())
  if (!match) return 0
  const amount = Number(match[1])
  switch (match[2]) {
    case 'ms': return Math.max(0, Math.round(amount / 60000))
    case 's': return Math.max(0, Math.round(amount / 60))
    case 'h': return Math.round(amount * 60)
    default: return Math.round(amount)
  }
}

// minutesToDuration 把分钟换算回时长字符串；空/非正数返回空串（跟随系统默认）。
export function minutesToDuration(minutes?: number): string {
  const value = Number(minutes)
  return Number.isFinite(value) && value > 0 ? `${Math.round(value)}m` : ''
}
