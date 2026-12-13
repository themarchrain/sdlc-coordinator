import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { BuildStamp } from './BuildStamp'

describe('BuildStamp', () => {
  it('renders an explicit build commit and time', () => {
    const time = new Date(2026, 11, 13, 12, 6).toISOString()
    render(<BuildStamp build={{ commit: '8e1c634e', time }} />)

    expect(screen.getByText('BUILD 8e1c634e (2026-12-13 12:06)')).toHaveClass('build-stamp')
  })

  it('renders the build info injected at build time', () => {
    render(<BuildStamp />)

    expect(screen.getByText(/^BUILD (?:[0-9a-f]{8}|unknown) \(\d{4}-\d{2}-\d{2} \d{2}:\d{2}\)$/)).toBeInTheDocument()
  })
})
