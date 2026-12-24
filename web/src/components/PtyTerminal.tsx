import { useEffect, useRef, useState } from "react"
import { api } from "../api"
import "@xterm/xterm/css/xterm.css"

/**
 * 交互式 PTY 终端：xterm.js 渲染 + SSE 实时输出 + POST 原始按键。
 * 断线/刷新后用字节位置 since 续传；服务端回放环不足时发 reset 事件，组件清屏重放。
 */
export default function PtyTerminal({ id, running }: { id: string; running?: boolean }) {
  const hostRef = useRef<HTMLDivElement | null>(null)
  const [phase, setPhase] = useState<"connecting" | "online" | "offline">("connecting")
  const [msg, setMsg] = useState("")
  const [ended, setEnded] = useState(false)
  const runningRef = useRef(!!running)
  useEffect(() => { runningRef.current = !!running }, [running])

  useEffect(() => {
    let disposed = false
    let ended = false
    let seq = -1
    let es: EventSource | null = null
    let retryTimer: number | undefined
    let flushTimer: number | undefined
    let resizeTimer: number | undefined
    let retryAttempt = 0
    let failures = 0
    let pendingInput = ""
    let inputChain: Promise<void> = Promise.resolve()
    let term: any = null
    let fit: any = null
    let dataDisp: { dispose: () => void } | null = null
    let ro: ResizeObserver | null = null
    const host = hostRef.current
    if (!host) return

    const decodeB64 = (raw: string) => {
      const bin = atob(raw)
      const out = new Uint8Array(bin.length)
      for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i)
      return out
    }

    const flushInput = () => {
      if (!pendingInput || disposed || ended) return
      const data = pendingInput
      pendingInput = ""
      inputChain = inputChain.then(async () => {
        if (disposed) return
        // 后端单次上限 64KB，这里按 8KB 分片顺序发送
        for (let i = 0; i < data.length; i += 8000) {
          const piece = data.slice(i, i + 8000)
          try {
            await api("/api/workspace/terminals/write", {
              method: "POST",
              body: JSON.stringify({ id, data: piece }),
              timeoutMs: 10000,
            })
          } catch (e: any) {
            if (!disposed) setMsg(e?.message || "输入发送失败")
          }
        }
      }).catch(() => {})
    }

    const queueInput = (data: string) => {
      if (!data || disposed || ended) return
      pendingInput += data
      if (pendingInput.length >= 512) {
        if (flushTimer) window.clearTimeout(flushTimer)
        flushTimer = undefined
        flushInput()
      } else if (!flushTimer) {
        flushTimer = window.setTimeout(() => { flushTimer = undefined; flushInput() }, 12)
      }
    }

    const sendResize = () => {
      if (disposed || ended || !runningRef.current || !term || !fit) return
      try { fit.fit() } catch { /* 容器暂不可见时忽略 */ }
      if (!term.cols || !term.rows || host.clientWidth === 0) return
      if (resizeTimer) window.clearTimeout(resizeTimer)
      resizeTimer = window.setTimeout(() => {
        resizeTimer = undefined
        if (disposed || ended) return
        void api("/api/workspace/terminals/resize", {
          method: "POST",
          body: JSON.stringify({ id, cols: term.cols, rows: term.rows }),
          timeoutMs: 8000,
        }).catch(() => { /* resize 失败不影响输入输出 */ })
      }, 120)
    }

    let connect = () => {}

    const scheduleReconnect = () => {
      if (disposed || ended) return
      if (retryTimer) window.clearTimeout(retryTimer)
      retryAttempt += 1
      const delay = Math.min(8000, 700 * retryAttempt)
      retryTimer = window.setTimeout(connect, delay)
    }

    const probeExists = async () => {
      try {
        const d = await api<{ terminals: Array<{ id: string }> }>("/api/workspace/terminals", { timeoutMs: 8000 })
        return (d.terminals || []).some((t) => t.id === id)
      } catch {
        return true // 网络/登录异常时继续重试，不误报会话不存在
      }
    }

    ;(async () => {
      let Terminal: any
      let FitAddon: any
      try {
        const mods = await Promise.all([import("@xterm/xterm"), import("@xterm/addon-fit")])
        Terminal = mods[0].Terminal
        FitAddon = mods[1].FitAddon
      } catch {
        if (!disposed) { setPhase("offline"); setMsg("终端组件加载失败，请刷新页面重试") }
        return
      }
      if (disposed || !hostRef.current) return
      const t = new Terminal({
        cursorBlink: true,
        fontSize: 12.5,
        lineHeight: 1.22,
        fontFamily: 'ui-monospace, "SF Mono", "JetBrains Mono", Menlo, Consolas, monospace',
        scrollback: 3000,
        theme: {
          background: "#1b1713",
          foreground: "#f1e8d8",
          cursor: "#e28f6e",
          cursorAccent: "#1b1713",
          selectionBackground: "rgba(226, 143, 110, .34)",
        },
      })
      const f = new FitAddon()
      t.loadAddon(f)
      t.open(hostRef.current)
      term = t
      fit = f
      requestAnimationFrame(() => { try { f.fit() } catch { /* ignore */ } })

      dataDisp = t.onData((data: string) => queueInput(data))
      hostRef.current.addEventListener("mouseup", () => { if (!ended) t.focus() })

      if (typeof ResizeObserver !== "undefined" && hostRef.current) {
        ro = new ResizeObserver(() => {
          if (disposed) return
          try { f.fit() } catch { /* ignore */ }
          sendResize()
        })
        ro.observe(hostRef.current)
      }

      connect = () => {
        if (disposed || ended) return
        if (es) { es.close(); es = null }
        setPhase("connecting")
        const query = `id=${encodeURIComponent(id)}${seq >= 0 ? `&since=${seq}` : ""}`
        const source = new EventSource(`/api/workspace/terminals/stream?${query}`)
        es = source
        source.onopen = () => {
          if (disposed || ended || es !== source) return
          failures = 0
          retryAttempt = 0
          setPhase("online")
          setMsg("")
          sendResize()
          if (!ended) t.focus()
        }
        source.addEventListener("reset", () => {
          if (disposed || es !== source) return
          seq = -1
          t.clear()
          t.reset()
        })
        source.addEventListener("output", (ev: MessageEvent) => {
          if (disposed || ended || es !== source) return
          try {
            const payload = JSON.parse(ev.data) as { seq?: number; data?: string }
            if (typeof payload.seq !== "number" || typeof payload.data !== "string") return
            if (seq >= 0 && payload.seq <= seq) return // 去重：重连时服务端可能从稍早位置重发
            seq = payload.seq
            t.write(decodeB64(payload.data))
          } catch { /* 忽略畸形事件 */ }
        })
        source.addEventListener("status", (ev: MessageEvent) => {
          if (disposed || es !== source) return
          let code = 0
          try { const p = JSON.parse(ev.data) as { exit_code?: number }; code = typeof p.exit_code === "number" ? p.exit_code : 0 } catch { /* ignore */ }
          ended = true
          source.close()
          if (es === source) es = null
          setPhase("offline")
          setEnded(true)
          setMsg("")
          t.write(`\r\n\x1b[2m[终端已结束 · 退出码 ${code}]\x1b[0m\r\n`)
        })
        source.onerror = () => {
          if (disposed || ended || es !== source) return
          source.close()
          if (es === source) es = null
          failures += 1
          setPhase("offline")
          if (failures >= 2) {
            setMsg("连接中断，正在检查终端状态…")
            void probeExists().then((exists) => {
              if (disposed || ended) return
              if (!exists) {
                setMsg("终端会话已不存在（服务可能已重启），请重新打开终端")
                return
              }
              setMsg("连接中断，正在重连…")
              scheduleReconnect()
            })
          } else {
            setMsg("正在重新连接终端…")
            scheduleReconnect()
          }
        }
      }

      if (runningRef.current) connect()
      else connect() // 已结束的终端也连接一次，读取回放和结束状态
    })()

    return () => {
      disposed = true
      if (flushTimer) window.clearTimeout(flushTimer)
      if (resizeTimer) window.clearTimeout(resizeTimer)
      if (retryTimer) window.clearTimeout(retryTimer)
      // 离开页面前尽量把尚未发送的输入带出去
      if (pendingInput) {
        const data = pendingInput
        pendingInput = ""
        try {
          fetch("/api/workspace/terminals/write", {
            method: "POST",
            credentials: "same-origin",
            keepalive: true,
            headers: { "Content-Type": "application/json", Accept: "application/json" },
            body: JSON.stringify({ id, data }),
          }).catch(() => {})
        } catch { /* ignore */ }
      }
      if (es) es.close()
      if (ro) ro.disconnect()
      if (dataDisp) dataDisp.dispose()
      if (term) term.dispose()
    }
  }, [id])

  return (
    <div className="pty-shell">
      <div ref={hostRef} className="pty-host" aria-label={`交互终端 ${id}`} />
      {!ended && phase !== "online" && (
        <div className={`pty-conn-line ${phase}`}>
          <i /> {phase === "connecting" ? "正在连接终端…" : msg || "终端连接已断开"}
        </div>
      )}
      {!ended && phase === "online" && msg && <div className={`pty-conn-line offline`}><i /> {msg}</div>}
    </div>
  )
}
