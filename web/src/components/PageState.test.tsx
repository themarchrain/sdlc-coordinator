import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { ErrorState } from './PageState'

describe('ErrorState', () => {
  it('renders the localized caller fallback when no server message is available', () => {
    render(<ErrorState error={undefined} fallbackKey="configuration:save.incomplete" />)
    expect(screen.getByText('配置状态不完整')).toBeInTheDocument()
  })
})
