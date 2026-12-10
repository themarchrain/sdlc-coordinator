import { render } from '@testing-library/react'
import { beforeEach, describe, expect, it } from 'vitest'

import { THEME_STORAGE_KEY } from '../themes/registry'
import { ThemeProvider } from '../theme/ThemeProvider'
import { BrandIcon } from './BrandIcon'

describe('BrandIcon', () => {
  beforeEach(() => localStorage.clear())

  it('uses the ink mark on light themes', () => {
    const { container } = render(<ThemeProvider><BrandIcon /></ThemeProvider>)

    const image = container.querySelector('img.brand-icon')
    expect(image?.getAttribute('src')).toMatch(/\/brand\/coordinator-mark-on-light\.svg$/)
  })

  it('uses the white mark on dark themes', () => {
    localStorage.setItem(THEME_STORAGE_KEY, 'discord')

    const { container } = render(<ThemeProvider><BrandIcon /></ThemeProvider>)

    const image = container.querySelector('img.brand-icon')
    expect(image?.getAttribute('src')).toMatch(/\/brand\/coordinator-mark-on-dark\.svg$/)
  })
})
