import { useCallback, useEffect, useState, type DependencyList } from 'react'

import { getLocaleSnapshot, useAppLocale } from '../i18n'

type RemoteOptions = {
  localeSensitive?: boolean
  queryKey?: string
}

type RemoteState<T> = {
  data?: T
  error?: unknown
  loading: boolean
  queryKey?: string
}

export function useRemote<T>(
  loader: () => Promise<T>,
  dependencies: DependencyList,
  enabled = true,
  options?: RemoteOptions,
) {
  const { revision } = useAppLocale()
  const localeSensitive = options?.localeSensitive === true
  const queryKey = options?.queryKey
  const [state, setState] = useState<RemoteState<T>>({ loading: true, queryKey })
  const [version, setVersion] = useState(0)

  const reload = useCallback(() => setVersion((current) => current + 1), [])

  useEffect(() => {
    if (!enabled) {
      setState((previous) => ({ ...previous, loading: false }))
      return
    }
    let active = true
    const issuedRevision = getLocaleSnapshot().revision
    const current = () => active && (!localeSensitive || getLocaleSnapshot().revision === issuedRevision)
    setState((previous) => {
      const sameQuery = queryKey === undefined || previous.queryKey === queryKey
      return { data: sameQuery ? previous.data : undefined, loading: true, queryKey }
    })
    loader().then((result) => {
      if (current()) setState({ data: result, loading: false, queryKey })
    }).catch((reason) => {
      if (current()) setState((previous) => ({ ...previous, error: reason, loading: false, queryKey }))
    })
    return () => { active = false }
    // Loader is intentionally defined by the caller; dependency identity is explicit.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...dependencies, version, enabled, localeSensitive ? revision : 0, queryKey])

  const sameQuery = queryKey === undefined || state.queryKey === queryKey
  return {
    data: sameQuery ? state.data : undefined,
    error: sameQuery ? state.error : undefined,
    loading: sameQuery ? state.loading : enabled,
    reload,
  }
}
