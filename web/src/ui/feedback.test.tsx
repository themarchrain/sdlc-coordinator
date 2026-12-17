import { App as AntdApp, ConfigProvider, Modal, message as staticMessage } from 'antd'
import { fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { FeedbackBridge, feedback } from './feedback'

afterEach(() => vi.restoreAllMocks())

function MessageTrigger() {
  return <button type="button" onClick={() => feedback.message.success('保存成功')}>show message</button>
}

function ModalTrigger() {
  return (
    <button
      type="button"
      onClick={() => feedback.modal.confirm({ title: '确认停用', onOk: () => undefined })}
    >
      show modal
    </button>
  )
}

describe('feedback bridge', () => {
  it('uses the mounted App message instance instead of the static API', async () => {
    const staticSuccess = vi.spyOn(staticMessage, 'success')
    render(
      <ConfigProvider>
        <AntdApp>
          <FeedbackBridge />
          <MessageTrigger />
        </AntdApp>
      </ConfigProvider>,
    )

    fireEvent.click(screen.getByRole('button', { name: 'show message' }))

    expect(await screen.findByText('保存成功')).toBeInTheDocument()
    expect(staticSuccess).not.toHaveBeenCalled()
  })

  it('uses the mounted App modal instance instead of the static API', async () => {
    const staticConfirm = vi.spyOn(Modal, 'confirm')
    render(
      <ConfigProvider>
        <AntdApp>
          <FeedbackBridge />
          <ModalTrigger />
        </AntdApp>
      </ConfigProvider>,
    )

    fireEvent.click(screen.getByRole('button', { name: 'show modal' }))

    expect(await screen.findByText('确认停用')).toBeInTheDocument()
    expect(staticConfirm).not.toHaveBeenCalled()
  })

  it('falls back to the static API when no bridge is mounted', () => {
    const staticSuccess = vi.spyOn(staticMessage, 'success')
    render(<MessageTrigger />)

    fireEvent.click(screen.getByRole('button', { name: 'show message' }))

    expect(staticSuccess).toHaveBeenCalledWith('保存成功')
  })
})
