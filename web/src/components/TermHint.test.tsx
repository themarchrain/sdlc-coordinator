import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { TermHint } from './TermHint'

describe('TermHint', () => {
  it('exposes a labelled trigger and reveals the term copy on hover', async () => {
    render(<TermHint title="运行记录" content="一次运行 = 一次 Worker 执行。" />)

    const trigger = screen.getByRole('button', { name: '关于 运行记录' })
    expect(screen.queryByText('一次运行 = 一次 Worker 执行。')).not.toBeInTheDocument()

    fireEvent.mouseEnter(trigger)

    expect(await screen.findByText('一次运行 = 一次 Worker 执行。')).toBeInTheDocument()
    expect(screen.getByText('运行记录')).toBeInTheDocument()
  })

  it('also opens from the keyboard focus', async () => {
    render(<TermHint title="运行记录" content="一次运行 = 一次 Worker 执行。" />)

    fireEvent.focus(screen.getByRole('button', { name: '关于 运行记录' }))

    expect(await screen.findByText('一次运行 = 一次 Worker 执行。')).toBeInTheDocument()
  })
})
