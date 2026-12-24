/**
 * 流式文本“接收缓冲 → 屏幕显示”双指针。
 * 网络返回的块先进入 target，requestAnimationFrame 每帧按积压量自适应追赶，
 * 让上游无论是一次性整段返回还是零碎返回，屏幕上都表现为连续自然的书写。
 */
export type SmoothStream = {
  pushContent(text: string): void
  pushReasoning(text: string): void
  /** 上游已给出最终正文：先追平显示，再执行 onDone 切完成态。 */
  finish(content: string, onDone: () => void): void
  /** 立即把已接收内容显示完；runFinal 为真时同时执行挂起的 finish 回调。 */
  flush(runFinal?: boolean): void
  /** 丢弃并停止后续更新（卸载/切换会话时用）。 */
  dispose(): void
}

export function createSmoothStream(onChange: (content: string, reasoning: string) => void): SmoothStream {
  let targetContent = ""
  let targetReasoning = ""
  let revealed = 0
  let revealedReasoning = 0
  let lastContent = ""
  let lastReasoning = ""
  let raf = 0
  let pendingFinal: (() => void) | null = null
  let disposed = false

  const stop = () => {
    if (raf) { cancelAnimationFrame(raf); raf = 0 }
  }
  const emit = () => {
    const c = targetContent.slice(0, revealed)
    const r = targetReasoning.slice(0, revealedReasoning)
    if (c !== lastContent || r !== lastReasoning) {
      lastContent = c
      lastReasoning = r
      onChange(c, r)
    }
  }
  const tick = () => {
    raf = 0
    if (disposed) return
    const tc = targetContent.length
    const tr = targetReasoning.length
    if (revealed < tc) {
      const backlog = tc - revealed
      const step = Math.min(180, Math.max(2, Math.ceil(backlog * 0.14) + 1))
      revealed = Math.min(tc, revealed + step)
    }
    if (revealedReasoning < tr) {
      const rb = tr - revealedReasoning
      revealedReasoning = Math.min(tr, revealedReasoning + Math.min(140, Math.max(3, Math.ceil(rb * 0.2) + 1)))
    }
    emit()
    if (revealed >= tc && revealedReasoning >= tr) {
      if (pendingFinal) {
        const fin = pendingFinal
        pendingFinal = null
        fin()
      }
      return
    }
    raf = requestAnimationFrame(tick)
  }
  const ensure = () => {
    if (disposed || raf) return
    raf = requestAnimationFrame(tick)
  }
  const flush = (runFinal = true) => {
    stop()
    disposed = true
    revealed = targetContent.length
    revealedReasoning = targetReasoning.length
    emit()
    if (runFinal && pendingFinal) {
      const fin = pendingFinal
      pendingFinal = null
      fin()
    }
  }

  return {
    pushContent(text) { targetContent += text; ensure() },
    pushReasoning(text) { targetReasoning += text; ensure() },
    finish(content, onDone) {
      if (content && content.length >= targetContent.length) targetContent = content
      pendingFinal = onDone
      if (typeof document !== "undefined" && document.hidden) flush(true)
      else ensure()
    },
    flush,
    dispose() {
      stop()
      disposed = true
      pendingFinal = null
    },
  }
}
