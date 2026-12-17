import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { setLocale } from '../i18n'
import { useRemote } from './useRemote'

afterEach(() => vi.restoreAllMocks())

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((resolvePromise) => { resolve = resolvePromise })
  return { promise, resolve }
}

describe('useRemote', () => {
  it('does not reload when only the locale changes', async () => {
    const loader = vi.fn().mockResolvedValue('value')
    const { result } = renderHook(() => useRemote(loader, []))
    await waitFor(() => expect(result.current.data).toBe('value'))

    await act(async () => { await setLocale('en') })

    expect(loader).toHaveBeenCalledTimes(1)
    expect(result.current.data).toBe('value')
  })

  it('reloads for a locale-sensitive reader and drops the stale response', async () => {
    const first = deferred<string>()
    const second = deferred<string>()
    const loader = vi.fn()
      .mockReturnValueOnce(first.promise)
      .mockReturnValueOnce(second.promise)
    const { result } = renderHook(() => useRemote(loader, [], true, { localeSensitive: true }))
    expect(loader).toHaveBeenCalledTimes(1)

    await act(async () => { await setLocale('en') })
    await waitFor(() => expect(loader).toHaveBeenCalledTimes(2))

    await act(async () => { first.resolve('first') })
    expect(result.current.data).toBeUndefined()

    await act(async () => { second.resolve('second') })
    await waitFor(() => expect(result.current.data).toBe('second'))
  })

  it('hides previous query data when the query key changes', async () => {
    const second = deferred<string>()
    const loader = vi.fn().mockResolvedValueOnce('first').mockReturnValueOnce(second.promise)
    const { result, rerender } = renderHook(
      ({ queryKey }) => useRemote(loader, [queryKey], true, { queryKey }),
      { initialProps: { queryKey: 'runs' } },
    )
    await waitFor(() => expect(result.current.data).toBe('first'))

    rerender({ queryKey: 'effects' })

    expect(result.current.data).toBeUndefined()
    expect(result.current.loading).toBe(true)
    await act(async () => { second.resolve('next') })
    await waitFor(() => expect(result.current.data).toBe('next'))
  })

  it('keeps previous data and exposes the error when a same-query reload fails', async () => {
    const loader = vi.fn().mockResolvedValueOnce('value').mockRejectedValueOnce(new Error('reload failed'))
    const { result } = renderHook(() => useRemote(loader, [], true, { queryKey: 'runs' }))
    await waitFor(() => expect(result.current.data).toBe('value'))

    act(() => result.current.reload())

    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(result.current.data).toBe('value')
    expect(result.current.error).toBeInstanceOf(Error)
  })

  it('drops old data when a different query fails', async () => {
    const loader = vi.fn().mockResolvedValueOnce('first').mockRejectedValueOnce(new Error('query failed'))
    const { result, rerender } = renderHook(
      ({ queryKey }) => useRemote(loader, [queryKey], true, { queryKey }),
      { initialProps: { queryKey: 'runs' } },
    )
    await waitFor(() => expect(result.current.data).toBe('first'))

    rerender({ queryKey: 'effects' })

    await waitFor(() => expect(result.current.error).toBeInstanceOf(Error))
    expect(result.current.data).toBeUndefined()
    expect(result.current.loading).toBe(false)
  })
})
