import { describe, expect, it } from 'vitest'

import { formatBuildLabel } from './buildInfo'

describe('formatBuildLabel', () => {
  it('renders the build commit and local time', () => {
    const time = new Date(2026, 11, 13, 12, 6).toISOString()
    expect(formatBuildLabel({ commit: '8e1c634e', time })).toBe('BUILD 8e1c634e (2026-12-13 12:06)')
  })

  it('marks a missing commit as unknown', () => {
    const time = new Date(2026, 11, 13, 12, 6).toISOString()
    expect(formatBuildLabel({ commit: null, time })).toBe('BUILD unknown (2026-12-13 12:06)')
  })

  it('pads month, day, hour and minute to two digits', () => {
    const time = new Date(2026, 0, 2, 4, 5).toISOString()
    expect(formatBuildLabel({ commit: 'abc12345', time })).toBe('BUILD abc12345 (2026-01-02 04:05)')
  })
})
