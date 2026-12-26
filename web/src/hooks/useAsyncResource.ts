import { useCallback, useEffect, useRef, useState, type DependencyList } from "react"

type Options<T> = {
  /** 是否挂载后立即加载，默认 true */
  immediate?: boolean
  /** 初始数据（首帧即可展示旧数据时使用） */
  initialData?: T | null
  onSuccess?: (data: T) => void
  onError?: (message: string) => void
}

type AsyncResource<T> = {
  data: T | null
  loading: boolean
  error: string
  reload: (opts?: { quiet?: boolean }) => Promise<T | null>
  setData: (next: T | null | ((prev: T | null) => T | null)) => void
  setError: (message: string) => void
  clearError: () => void
}

/**
 * 全站统一的异步资源 hook：
 * - 重新加载或卸载时中止旧请求，旧响应不会覆盖新状态；
 * - quiet 刷新保留现有内容，避免页面闪白；
 * - 错误统一为可读文案，由 PageState 展示与重试。
 */
export function useAsyncResource<T>(
  loader: (signal: AbortSignal) => Promise<T>,
  deps: DependencyList,
  opts: Options<T> = {},
): AsyncResource<T> {
  const [data, setDataState] = useState<T | null>(opts.initialData ?? null)
  const [loading, setLoading] = useState(opts.immediate !== false)
  const [error, setError] = useState("")

  const loaderRef = useRef(loader)
  loaderRef.current = loader
  const optsRef = useRef(opts)
  optsRef.current = opts

  const seqRef = useRef(0)
  const ctrlRef = useRef<AbortController | null>(null)

  const setData = useCallback<AsyncResource<T>["setData"]>((next) => {
    setDataState((prev) => (typeof next === "function" ? (next as (p: T | null) => T | null)(prev) : next))
  }, [])

  const reload = useCallback(async (runOpts?: { quiet?: boolean }): Promise<T | null> => {
    const seq = ++seqRef.current
    ctrlRef.current?.abort()
    const ctrl = new AbortController()
    ctrlRef.current = ctrl
    if (!runOpts?.quiet) setError("")
    setLoading(true)
    try {
      const next = await loaderRef.current(ctrl.signal)
      if (seq !== seqRef.current || ctrl.signal.aborted) return null
      setDataState(next)
      setError("")
      optsRef.current.onSuccess?.(next)
      return next
    } catch (e: any) {
      if (seq !== seqRef.current || ctrl.signal.aborted || e?.name === "AbortError") return null
      const msg = e?.message || "加载失败，请稍后重试"
      setError(msg)
      optsRef.current.onError?.(msg)
      return null
    } finally {
      if (seq === seqRef.current) setLoading(false)
    }
  }, [])

  useEffect(() => {
    // 捕获 ref 对象本身（不是当前值），清理时递增最新序号并中止当前请求。
    const seq = seqRef
    const ctrl = ctrlRef
    if (opts.immediate === false) return
    void reload()
    return () => {
      seq.current++
      ctrl.current?.abort()
      ctrl.current = null
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps)

  return {
    data,
    loading,
    error,
    reload,
    setData,
    setError,
    clearError: () => setError(""),
  }
}