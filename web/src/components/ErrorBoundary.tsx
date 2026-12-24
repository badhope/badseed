import React from "react"
import { IconRefresh } from "./Icons"
import { BrandMark, BrandWord } from "./Brand"
import { trackRenderError } from "../telemetry"

type State = { hasError: boolean; detail: string; reloading: boolean }

const STALE_CHUNK_RE = /dynamically imported module|Importing a module script failed|Loading chunk|ChunkLoadError/i
const STALE_RELOAD_KEY = "bs_stale_chunk_reload_at"

function isStaleChunk(detail: string) { return STALE_CHUNK_RE.test(detail) }

/** 顶层错误边界：任何渲染异常都不再整页白屏，给出可恢复入口并保留错误摘要 */
export class ErrorBoundary extends React.Component<{ children: React.ReactNode }, State> {
  state: State = { hasError: false, detail: "", reloading: false }

  static getDerivedStateFromError(error: unknown): State {
    const detail = error instanceof Error ? error.message : String(error)
    return { hasError: true, detail, reloading: isStaleChunk(detail) }
  }

  componentDidCatch(error: unknown, info: React.ErrorInfo) {
    console.error("[Badseed] 页面渲染异常", error, info?.componentStack)
    const detail = error instanceof Error ? error.message : String(error)
    trackRenderError(detail)
    // 站点刚发布新版本时，旧页面引用的懒加载分块可能已不存在：自动刷新一次拿新入口，避免停在这张报错页。
    if (!isStaleChunk(detail) || typeof window === "undefined") return
    if (typeof navigator !== "undefined" && navigator.onLine === false) {
      this.setState({ reloading: false })
      return
    }
    try {
      const last = Number(sessionStorage.getItem(STALE_RELOAD_KEY) || "0")
      if (Date.now() - last < 20000) {
        this.setState({ reloading: false })
        return
      }
      sessionStorage.setItem(STALE_RELOAD_KEY, String(Date.now()))
      window.setTimeout(() => window.location.reload(), 80)
    } catch {
      this.setState({ reloading: false })
    }
  }

  render() {
    if (!this.state.hasError) return this.props.children
    if (this.state.reloading) {
      return (
        <div className="login-wrap" role="status">
          <div className="login-card error-card">
            <div className="login-brand">
              <BrandMark size={34} className="brand-mark" />
              <BrandWord />
            </div>
            <h2>正在加载新版本…</h2>
            <p className="muted">页面资源刚更新，正在自动重新打开。</p>
          </div>
        </div>
      )
    }
    const stale = isStaleChunk(this.state.detail)
    return (
      <div className="login-wrap" role="alert">
        <div className="login-card error-card">
          <div className="login-brand">
            <BrandMark size={34} className="brand-mark" />
            <BrandWord />
          </div>
          <h2>{stale ? "页面已更新，需要刷新一下" : "这一页暂时没打开"}</h2>
          <p className="muted">{stale
            ? "你打开的是旧版本页面，它要加载的页面文件已经被新版本替换。点下面按钮会清理旧缓存并打开最新版，对话和资料都保存在服务器上。"
            : "界面遇到了一点异常，你的对话数据仍保存在服务器上。可以先刷新重试，或回到首页继续。"}</p>
          {this.state.detail && <details className="error-detail"><summary>查看错误详情</summary><code>{this.state.detail}</code></details>}
          <div className="row" style={{ marginTop: 18 }}>
            <button
              type="button"
              className="btn primary"
              onClick={() => { if (isStaleChunk(this.state.detail)) window.location.href = "/fresh"; else window.location.reload() }}
            ><IconRefresh size={15} /> {isStaleChunk(this.state.detail) ? "清除旧缓存并更新" : "刷新重试"}</button>
            <a className="btn" href="/">回到首页</a>
          </div>
        </div>
      </div>
    )
  }
}
