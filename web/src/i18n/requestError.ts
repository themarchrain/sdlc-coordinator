import { getLocaleSnapshot, uiText, type AppLocale } from './index'

type LocalizedRequestError = {
  message: string
  locale?: AppLocale
  localeRevision?: number
}

function hasServerMessage(error: unknown): error is LocalizedRequestError {
  if (typeof error !== 'object' || error === null) return false
  const candidate = error as { message?: unknown; locale?: unknown }
  return (
    typeof candidate.message === 'string' &&
    candidate.message !== '' &&
    (candidate.locale === 'zh-CN' || candidate.locale === 'en')
  )
}

export function displayRequestError(error: unknown, fallbackKey = 'common:requestFailed'): string {
  const current = getLocaleSnapshot()
  if (hasServerMessage(error) && error.locale === current.locale) {
    return error.message
  }
  return uiText(fallbackKey)
}
