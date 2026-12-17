import { App as AntdApp, Modal as StaticModal, message as staticMessage } from 'antd'
import { useEffect } from 'react'

type AppFeedback = ReturnType<typeof AntdApp.useApp>
type MessageApi = AppFeedback['message']
type ModalApi = AppFeedback['modal']

let messageApi: MessageApi | null = null
let modalApi: ModalApi | null = null

export function FeedbackBridge() {
  const { message, modal } = AntdApp.useApp()
  useEffect(() => {
    messageApi = message
    modalApi = modal
    return () => {
      if (messageApi === message) messageApi = null
      if (modalApi === modal) modalApi = null
    }
  }, [message, modal])
  return null
}

export const feedback = {
  message: {
    success: (...args: Parameters<MessageApi['success']>) => (messageApi ?? staticMessage).success(...args),
    error: (...args: Parameters<MessageApi['error']>) => (messageApi ?? staticMessage).error(...args),
    warning: (...args: Parameters<MessageApi['warning']>) => (messageApi ?? staticMessage).warning(...args),
    info: (...args: Parameters<MessageApi['info']>) => (messageApi ?? staticMessage).info(...args),
  },
  modal: {
    confirm: (...args: Parameters<ModalApi['confirm']>) => (modalApi ? modalApi.confirm(...args) : StaticModal.confirm(...args)),
    info: (...args: Parameters<ModalApi['info']>) => (modalApi ? modalApi.info(...args) : StaticModal.info(...args)),
  },
}
