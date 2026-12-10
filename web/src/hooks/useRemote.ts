import { useCallback, useEffect, useState, type DependencyList } from 'react'

import { getLocaleSnapshot, useAppLocale } from '../i18n'

type RemoteOptions = {
  localeSensitive?: boolean
}

export function useRemote<T>(
  loader: () => Promise<T>,
  dependencies: DependencyList,
  enabled = true,
  options?: RemoteOptions,
) {
  const { revision } = useAppLocale()
  const localeSensitive = options?.localeSensitive === true
  const [data, setData] = useState<T>()
  const [error, setError] = useState<unknown>()
  const [loading, setLoading] = useState(true)
  const [version, setVersion] = useState(0)

  const reload = useCallback(() => setVersion((current) => current + 1), [])

  useEffect(() => {
    if (!enabled) {
      setLoading(false)
      return
    }
    let active = true
    const issuedRevision = getLocaleSnapshot().revision
    const current = () => active && (!localeSensitive || getLocaleSnapshot().revision === issuedRevision)
    setLoading(true)
    setError(undefined)
    loader().then((result) => {
      if (current()) setData(result)
    }).catch((reason) => {
      if (current()) setError(reason)
    }).finally(() => {
      if (current()) setLoading(false)
    })
    return () => { active = false }
    // Loader is intentionally defined by the caller; dependency identity is explicit.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...dependencies, version, enabled, localeSensitive ? revision : 0])

  return { data, error, loading, reload }
}
