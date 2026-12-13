import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { REPOSITORY_URL } from '../app/buildInfo'
import { BuildStamp } from './BuildStamp'

describe('BuildStamp', () => {
  it('links the build commit to the public repository', () => {
    const time = new Date(2026, 11, 13, 12, 6).toISOString()
    render(<BuildStamp build={{ commit: '8e1c634e', time }} />)

    const footer = screen.getByText(/^BUILD /)
    expect(footer).toHaveClass('build-stamp')
    expect(footer).toHaveTextContent('BUILD 8e1c634e (2026-12-13 12:06)')

    const link = screen.getByRole('link', { name: '8e1c634e' })
    expect(link).toHaveAttribute('href', `${REPOSITORY_URL}/commit/8e1c634e`)
    expect(link).toHaveAttribute('target', '_blank')
    expect(link).toHaveAttribute('rel', 'noopener noreferrer')
  })

  it('renders unknown without a link when the commit is missing', () => {
    const time = new Date(2026, 11, 13, 12, 6).toISOString()
    render(<BuildStamp build={{ commit: null, time }} />)

    expect(screen.getByText(/^BUILD /)).toHaveTextContent('BUILD unknown (2026-12-13 12:06)')
    expect(screen.queryByRole('link')).not.toBeInTheDocument()
  })

  it('renders the build info injected at build time', () => {
    render(<BuildStamp />)

    expect(document.querySelector('.build-stamp')).toHaveTextContent(
      /^BUILD (?:[0-9a-f]{8}|unknown) \(\d{4}-\d{2}-\d{2} \d{2}:\d{2}\)$/,
    )
  })
})
