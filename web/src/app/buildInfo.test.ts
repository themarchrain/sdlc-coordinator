import { describe, expect, it } from 'vitest'

import { formatBuildTime } from './buildInfo'

describe('formatBuildTime', () => {
  it('renders a local 24-hour timestamp', () => {
    const time = new Date(2026, 11, 13, 12, 6).toISOString()
    expect(formatBuildTime(time)).toBe('2026-12-13 12:06')
  })

  it('pads month, day, hour and minute to two digits', () => {
    const time = new Date(2026, 0, 2, 4, 5).toISOString()
    expect(formatBuildTime(time)).toBe('2026-01-02 04:05')
  })
})
