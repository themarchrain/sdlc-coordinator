import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { StatusTag } from './StatusTag'

describe('StatusTag', () => {
  it.each([
    ['finished', 'ant-tag-success'],
    ['running', 'ant-tag-processing'],
    ['paused', 'ant-tag-warning'],
    ['waiting_for_confirmation', 'ant-tag-warning'],
    ['error', 'ant-tag-error'],
    ['stuck', 'ant-tag-error'],
    ['skipped', 'ant-tag-default'],
  ])('renders %s with its operational color', (status, className) => {
    render(<StatusTag status={status} />)

    expect(screen.getByText(status)).toHaveClass(className)
  })

  it.each([
    ['queued', 'ant-tag-warning'],
    ['published', 'ant-tag-processing'],
    ['done', 'ant-tag-success'],
    ['cancelled', 'ant-tag-default'],
    ['active', 'ant-tag-success'],
    ['disabled', 'ant-tag-default'],
    ['revoked', 'ant-tag-error'],
    ['expired', 'ant-tag-warning'],
    ['exhausted', 'ant-tag-warning'],
    ['available', 'ant-tag-success'],
    ['tenant_admin', 'ant-tag-processing'],
    ['member', 'ant-tag-default'],
  ])('maps %s to the shared status palette', (status, className) => {
    render(<StatusTag status={status} />)

    const tag = screen.getByText(status)
    expect(tag).toHaveClass('status-tag', className)
  })

  it('renders an optional label while keeping the status color', () => {
    render(<StatusTag status="done" label="已完成" />)

    expect(screen.getByText('已完成')).toHaveClass('status-tag', 'ant-tag-success')
    expect(screen.queryByText('done')).not.toBeInTheDocument()
  })
})
