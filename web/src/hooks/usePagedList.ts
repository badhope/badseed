import { useCallback, useEffect, useMemo, useState } from "react"

type PagedListOptions = {
  /** 每批展示的数量，默认 30 */
  pageSize?: number
  /** 筛选/搜索/切换视图时重置已展示数量（变化即重置） */
  resetKey?: string
  /** 需要保证可见的条目下标（如 URL 定位、从检索结果跳转），自动展开到该条目 */
  revealIndex?: number
}

/**
 * 长列表渐进展示：首屏只渲染前 pageSize 条，点击「显示更多」再追加，
 * 避免数百条 DOM 一次性绘制；筛选条件或视图变化时自动收回到首批。
 */
export function usePagedList<T>(items: T[], opts: PagedListOptions = {}) {
  const pageSize = opts.pageSize ?? 30
  const resetKey = opts.resetKey ?? ""
  const [limit, setLimit] = useState(pageSize)

  useEffect(() => {
    setLimit(pageSize)
  }, [resetKey, pageSize])

  useEffect(() => {
    if (opts.revealIndex === undefined || opts.revealIndex < 0) return
    setLimit((n) => Math.max(n, opts.revealIndex! + 1))
  }, [opts.revealIndex])

  const visible = useMemo(() => (items.length > limit ? items.slice(0, limit) : items), [items, limit])
  const hidden = Math.max(0, items.length - visible.length)
  const loadMore = useCallback(() => setLimit((n) => n + pageSize), [pageSize])
  const reset = useCallback(() => setLimit(pageSize), [pageSize])

  return { visible, total: items.length, hidden, hasMore: hidden > 0, loadMore, reset }
}
