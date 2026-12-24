import { useEffect, useRef, useState } from "react"
import { BookOpen, Globe } from "lucide-react"
import { chatStream, type ChatEvent, type Model } from "../api"
import { Markdown } from "../components/Markdown"
import { IconSend } from "../components/Icons"
import { BrandMark } from "../components/Brand"
import { copyText } from "../utils"
import { createSmoothStream, type SmoothStream } from "../smoothStream"
import { useLeaveGuard } from "../hooks/useLeaveGuard"

type Side = { model: string; content: string; reasoning: string; error: string; running: boolean; ms?: number; cost?: number }
const ls = {
  get(k: string, fb: string) {
    try { return localStorage.getItem(k) ?? fb } catch { return fb }
  },
  set(k: string, v: string) {
    try { localStorage.setItem(k, v) } catch { /* 忽略 */ }
  },
}

export function Compare({ models, hidden, onUsage, onNav }: { models: Model[]; hidden: boolean; onUsage: () => void; onNav?: (v: string) => void }) {
  const availModels = models.filter((m) => m.available !== false)
  const ids = availModels.map((m) => m.id)
  const idsKey = ids.join(",")
  const [left, setLeft] = useState(() => {
    const saved = ls.get("bs_cmp_left", "")
    return ids.includes(saved) ? saved : ids[0] || ""
  })
  const [right, setRight] = useState(() => {
    const saved = ls.get("bs_cmp_right", "")
    return ids.includes(saved) ? saved : ids[1] || ids[0] || ""
  })
  const [web, setWeb] = useState(() => ls.get("bs_cmp_web", "0") === "1")
  const [useKb, setUseKb] = useState(() => ls.get("bs_cmp_kb", "0") === "1")
  const [copied, setCopied] = useState<number | null>(null)
  const [judgeModel, setJudgeModel] = useState(() => ls.get("bs_cmp_judge", ""))
  const [judge, setJudge] = useState<{ content: string; running: boolean; error: string; ms?: number; cost?: number }>({ content: "", running: false, error: "" })
  const [lastQuestion, setLastQuestion] = useState("")
  const [input, setInput] = useState("")
  const [sides, setSides] = useState<Side[] | null>(null)
  const [running, setRunning] = useState(false)
  useLeaveGuard(running || judge.running)
  const abortRef = useRef<AbortController | null>(null)
  const judgeCtrlRef = useRef<AbortController | null>(null)
  const seqRef = useRef(0)
  const judgeSeqRef = useRef(0)
  const taRef = useRef<HTMLTextAreaElement | null>(null)
  const revealRef = useRef<(SmoothStream | null)[]>([null, null])
  const judgeRevealRef = useRef<SmoothStream | null>(null)

  useEffect(() => {
    if (!left && ids.length) setLeft(ids[0])
    if (!right && ids.length) setRight(ids[1] || ids[0])
    // 之前记住的模型已经不存在（被删了）就回退到可用模型
    if (left && ids.length && !ids.includes(left)) setLeft(ids[0])
    if (right && ids.length && !ids.includes(right)) setRight(ids[1] || ids[0])
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [idsKey])

  useEffect(() => () => {
    seqRef.current++
    judgeSeqRef.current++
    abortRef.current?.abort()
    judgeCtrlRef.current?.abort()
    revealRef.current.forEach((r) => r?.dispose())
    judgeRevealRef.current?.dispose()
  }, [])

  function copySide(s: Side, i: number) {
    void copyText(s.content).then((ok) => {
      if (!ok) return
      setCopied(i); setTimeout(() => setCopied((c) => (c === i ? null : c)), 1500)
    })
  }

  const nameOf = (id: string) => models.find((m) => m.id === id)?.name || id
  const priceOf = (id: string) => models.find((m) => m.id === id)?.price_per_k

  function autosize() {
    const ta = taRef.current
    if (!ta) return
    ta.style.height = "auto"
    ta.style.height = Math.min(ta.scrollHeight, 180) + "px"
  }

  function patch(idx: number, fn: (s: Side) => Partial<Side>) {
    setSides((prev) => (prev ? prev.map((s, i) => (i === idx ? { ...s, ...fn(s) } : s)) : prev))
  }

  async function runOne(idx: number, modelId: string, text: string, ctrl: AbortController) {
    const t0 = Date.now()
    let finished = false
    const stream = createSmoothStream((content, reasoning) => patch(idx, () => ({ content, reasoning })))
    revealRef.current[idx]?.dispose()
    revealRef.current[idx] = stream
    try {
      for await (const ev of chatStream({ message: text, model: modelId, web, use_files: useKb }, ctrl.signal) as AsyncGenerator<ChatEvent>) {
        if (ev.type === "reasoning") stream.pushReasoning(ev.text)
        else if (ev.type === "delta") stream.pushContent(ev.text)
        else if (ev.type === "done") {
          finished = true
          const finalText = ev.content || ""
          const ms = Date.now() - t0
          const cost = ev.cost_micro || 0
          stream.finish(finalText, () => {
            if (revealRef.current[idx] === stream) revealRef.current[idx] = null
            patch(idx, () => ({ running: false, content: finalText, ms, cost }))
          })
        } else if (ev.type === "error") {
          finished = true
          stream.flush(false)
          if (revealRef.current[idx] === stream) revealRef.current[idx] = null
          patch(idx, (s) => ({ running: false, error: ev.message, content: s.content, ms: Date.now() - t0 }))
        }
      }
      if (!finished && !ctrl.signal.aborted) {
        stream.flush(false)
        if (revealRef.current[idx] === stream) revealRef.current[idx] = null
        patch(idx, (s) => ({ running: false, error: s.content ? "连接意外中断，回答可能不完整" : "连接意外中断，没有收到回答", ms: Date.now() - t0 }))
      }
    } catch (e: any) {
      stream.flush(false)
      if (revealRef.current[idx] === stream) revealRef.current[idx] = null
      if (e?.name === "AbortError") patch(idx, () => ({ running: false, ms: Date.now() - t0 }))
      else patch(idx, (s) => ({ running: false, error: s.content ? "网络断开了一下，已保留写好的部分" : (e.message || "请求失败"), ms: Date.now() - t0 }))
    }
  }

  async function runJudge() {
    if (!sides || running || judge.running) return
    const jm = judgeModel || left
    if (!jm) return
    judgeCtrlRef.current?.abort()
    const myJudge = ++judgeSeqRef.current
    const jctrl = new AbortController()
    judgeCtrlRef.current = jctrl
    setJudge({ content: "", running: true, error: "" })
    const t0 = Date.now()
    let judgeFinished = false
    const prompt = `请作为评审，比较下面两个模型对同一问题的回答，指出各自优点与不足，然后合并两方优点给出一个更完整、准确、简洁的最终回答。\n\n问题：${lastQuestion}\n\n【模型 A：${nameOf(sides[0].model)}】\n${sides[0].content}\n\n【模型 B：${nameOf(sides[1].model)}】\n${sides[1].content}`
    const jstream = createSmoothStream((content) => {
      if (judgeSeqRef.current === myJudge) setJudge((j) => ({ ...j, content }))
    })
    judgeRevealRef.current?.dispose()
    judgeRevealRef.current = jstream
    try {
      for await (const ev of chatStream({ message: prompt, model: jm }, jctrl.signal) as AsyncGenerator<ChatEvent>) {
        if (judgeSeqRef.current !== myJudge) return
        if (ev.type === "delta") jstream.pushContent(ev.text)
        else if (ev.type === "done") {
          judgeFinished = true
          const finalText = ev.content || ""
          const ms = Date.now() - t0
          const cost = ev.cost_micro || 0
          jstream.finish(finalText, () => {
            if (judgeRevealRef.current === jstream) judgeRevealRef.current = null
            if (judgeSeqRef.current === myJudge) setJudge({ content: finalText, running: false, error: "", ms, cost })
          })
        } else if (ev.type === "error") {
          judgeFinished = true
          jstream.flush(false)
          if (judgeRevealRef.current === jstream) judgeRevealRef.current = null
          setJudge((j) => ({ ...j, running: false, error: ev.message }))
        }
      }
      if (judgeSeqRef.current !== myJudge) return
      if (!judgeFinished && !jctrl.signal.aborted) {
        jstream.flush(false)
        if (judgeRevealRef.current === jstream) judgeRevealRef.current = null
        setJudge((j) => ({ ...j, running: false, error: "连接意外中断，评审可能不完整" }))
      }
    } catch (e: any) {
      jstream.flush(false)
      if (judgeRevealRef.current === jstream) judgeRevealRef.current = null
      if (judgeSeqRef.current !== myJudge || e?.name === "AbortError") return
      setJudge((j) => ({ ...j, running: false, error: e.message || "评审失败" }))
    } finally {
      if (judgeCtrlRef.current === jctrl) judgeCtrlRef.current = null
    }
    onUsage()
  }

  async function send() {
    const text = input.trim()
    if (!text || running || !left || !right) return
    setInput("")
    setLastQuestion(text)
    judgeCtrlRef.current?.abort()
    judgeSeqRef.current++
    setJudge({ content: "", running: false, error: "" })
    setTimeout(autosize, 0)
    setRunning(true)
    setSides([
      { model: left, content: "", reasoning: "", error: "", running: true },
      { model: right, content: "", reasoning: "", error: "", running: true },
    ])
    const mySeq = ++seqRef.current
    const ctrl = new AbortController()
    abortRef.current = ctrl
    await Promise.allSettled([runOne(0, left, text, ctrl), runOne(1, right, text, ctrl)])
    if (seqRef.current === mySeq) {
      abortRef.current = null
      setRunning(false)
    }
    onUsage()
  }

  function stop() {
    seqRef.current++
    judgeSeqRef.current++
    abortRef.current?.abort()
    judgeCtrlRef.current?.abort()
    abortRef.current = null
    judgeCtrlRef.current = null
    revealRef.current.forEach((r) => r?.flush(false))
    revealRef.current = [null, null]
    judgeRevealRef.current?.flush(false)
    judgeRevealRef.current = null
    setRunning(false)
    setSides((prev) => (prev ? prev.map((s) => ({ ...s, running: false })) : prev))
    setJudge((j) => (j.running ? { ...j, running: false, error: "已停止评审" } : j))
  }

  function picker(value: string, onChange: (v: string) => void, label: string, key: string) {
    return (
      <label className="compare-pick">
        <span className="small muted">{label}</span>
        <select className="input" value={value} onChange={(e) => { onChange(e.target.value); ls.set(key, e.target.value) }} disabled={running || ids.length === 0}>
          {ids.length === 0 && <option value="">暂无可用模型</option>}
          {models.map((m) => (
            <option key={m.id} value={m.id} disabled={m.available === false}>
              {m.name}{m.available === false ? `（${m.unavailable_reason || "暂不可用"}）` : (m.price_per_k > 0 ? ` · 约 ¥${m.price_per_k}/千字` : "")}
            </option>
          ))}
        </select>
      </label>
    )
  }

  return (
    <div className="compare" style={{ display: hidden ? "none" : "flex" }}>
      <div className="compare-head">
        <div>
          <div className="title">多模型对比</div>
          <div className="small muted">同一个问题同时问两个模型，左右并排看差别。每次对比会分别在各自模型下新建一条会话。</div>
        </div>
        <div className="row" style={{ marginLeft: "auto", flex: "none" }}>
          <button
            className={`chip ${web ? "on" : ""}`}
            disabled={running}
            onClick={() => { const n = !web; setWeb(n); ls.set("bs_cmp_web", n ? "1" : "0") }}
            title="两个模型都带联网搜索"
          ><Globe size={15} aria-hidden="true" /> 联网</button>
          <button
            className={`chip ${useKb ? "on" : ""}`}
            disabled={running}
            onClick={() => { const n = !useKb; setUseKb(n); ls.set("bs_cmp_kb", n ? "1" : "0") }}
            title="两个模型都检索我的资料库"
          ><BookOpen size={15} aria-hidden="true" /> 资料库</button>
        </div>
      </div>

      <div className="compare-scroll">
        {!sides ? (
          <div className="compare-empty">
            <BrandMark size={46} className="compare-mark" />
            <p>在下方输入一个问题，同时发给两个模型。</p>
          </div>
        ) : (
          <div className="compare-grid">
            {sides.map((s, i) => (
              <div className="compare-col" key={i}>
                <div className="compare-col-head">
                  <BrandMark size={20} className="brand-mark-sm" />
                  <b>{nameOf(s.model)}</b>
                  {priceOf(s.model) !== undefined && <span className="badge accent">约 ¥{priceOf(s.model)}/千字</span>}
                  {s.running && <span className="small muted" style={{ marginLeft: "auto" }}>回答中…</span>}
                  {!s.running && s.ms !== undefined && <span className="small muted" style={{ marginLeft: "auto" }}>{(s.ms / 1000).toFixed(1)}s{s.cost ? ` · ¥${(s.cost / 1e6).toFixed(4)}` : ""}</span>}
                </div>
                {!!s.reasoning && (
                  <details className="think" open={s.running && !s.content}>
                    <summary>{s.running && !s.content ? "正在深度思考…" : "思考过程"}</summary>
                    <div className="think-body">{s.reasoning}</div>
                  </details>
                )}
                <div className={`body${s.running && s.content ? " streaming" : ""}`}>
                  {s.content ? <Markdown text={s.content} /> : s.running ? (
                    <div className="thinking-indicator" role="status" aria-label="正在思考">
                      <span className="thinking-orb" aria-hidden="true" />
                      <span>正在思考</span>
                      <span className="thinking-dots" aria-hidden="true"><i /><i /><i /></span>
                    </div>
                  ) : null}
                </div>
                {s.error && <div className="error-bar">{s.error}</div>}
                {!s.running && s.content && (
                  <div className="msg-actions" style={{ marginTop: 8 }}>
                    <button onClick={() => copySide(s, i)} title="复制这个模型的回答">{copied === i ? "已复制" : "复制回答"}</button>
                  </div>
                )}
              </div>
            ))}
            <div className="compare-col judge-col">
              <div className="compare-col-head">
                <BrandMark size={20} className="brand-mark-sm" />
                <b>裁判 / 合并</b>
                {judge.running && <span className="small muted" style={{ marginLeft: "auto" }}>评审中… <button className="btn ghost small" onClick={stop}>停止</button></span>}
                {!judge.running && judge.ms !== undefined && <span className="small muted" style={{ marginLeft: "auto" }}>{(judge.ms / 1000).toFixed(1)}s{judge.cost ? ` · ¥${(judge.cost / 1e6).toFixed(4)}` : ""}</span>}
              </div>
              {!!judge.content && <div className={`body${judge.running ? " streaming" : ""}`}><Markdown text={judge.content} /></div>}
              {!judge.content && !judge.running && (
                <div className="body small muted" style={{ padding: "8px 0" }}>
                  <div className="row" style={{ marginBottom: 8 }}>
                    <select className="input" value={ids.includes(judgeModel) ? judgeModel : left} onChange={(e) => { setJudgeModel(e.target.value); ls.set("bs_cmp_judge", e.target.value) }} disabled={running || judge.running || ids.length === 0}>
                      {ids.length === 0 && <option value="">暂无可用模型</option>}
                      {models.map((m) => <option key={m.id} value={m.id} disabled={m.available === false}>{m.name}{m.available === false ? `（${m.unavailable_reason || "暂不可用"}）` : ""}</option>)}
                    </select>
                  </div>
                  <button className="btn primary small" disabled={!sides || running || sides.some((x) => x.running || !x.content)} onClick={() => void runJudge()}>评审双方并合并优点</button>
                  <p style={{ marginTop: 8 }}>两个模型都回答后，让裁判模型指出优缺点并给出一份合并后的最终回答。</p>
                </div>
              )}
              {judge.running && !judge.content && (
                <div className="thinking-indicator" role="status" aria-label="正在评审">
                  <span className="thinking-orb" aria-hidden="true" />
                  <span>正在比较双方回答</span>
                  <span className="thinking-dots" aria-hidden="true"><i /><i /><i /></span>
                </div>
              )}
              {judge.error && <div className="error-bar">{judge.error}</div>}
              {!judge.running && !!judge.content && (
                <div className="msg-actions" style={{ marginTop: 8 }}>
                  <button onClick={() => { void copyText(judge.content).then((ok) => { if (!ok) return; setCopied(9); setTimeout(() => setCopied(null), 1500) }) }}>{copied === 9 ? "已复制" : "复制合并回答"}</button>
                  <button onClick={() => void runJudge()}>重新评审</button>
                </div>
              )}
            </div>
          </div>
        )}
      </div>

      <div className="chat-bottom">
        {availModels.length < 2 && (
          <div className="compare-hint small muted">
            {models.length === 0
              ? "还没有可用模型。"
              : availModels.length === 0
                ? "当前平台模型暂不可用，可稍后重试，或在设置里添加自己的模型参与对比。"
                : `当前只有 ${availModels.length} 个可用模型，在设置里添加自己的模型即可左右对比。`}
            {onNav && <button type="button" className="link-btn" onClick={() => onNav("settings")}>去设置添加模型</button>}
          </div>
        )}
        <div className="compare-pickers">
          {picker(left, setLeft, "左侧", "bs_cmp_left")}
          <button className="chip compare-swap" onClick={() => { const t = left; setLeft(right); setRight(t); ls.set("bs_cmp_left", right); ls.set("bs_cmp_right", left) }} disabled={running || ids.length === 0} title="交换左右">⇄</button>
          {picker(right, setRight, "右侧", "bs_cmp_right")}
        </div>
        <div className="composer">
          <textarea
            ref={taRef}
            rows={1}
            placeholder="输入问题，同时问两个模型…"
            title="Enter 发送，Shift+Enter 换行"
            value={input}
            onChange={(e) => { setInput(e.target.value); autosize() }}
            onKeyDown={(e) => { if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) { e.preventDefault(); void send() } }}
          />
          <div className="composer-bar" style={{ marginTop: 4 }}>
            <span className="small muted" style={!left || !right ? { color: "var(--warn)" } : undefined}>
              {!left || !right ? "暂无可用模型，请到设置里添加自己的模型" : "两个模型会同时开始回答，互不影响"}
            </span>
            {running ? (
              <button className="chip send" onClick={stop} title="停止"><span style={{ width: 10, height: 10, background: "#fff", borderRadius: 2, display: "block" }} /></button>
            ) : (
              <button className="chip send" onClick={() => void send()} disabled={!input.trim() || !left || !right} title={!left || !right ? "暂无可用模型" : "同时发送"}><IconSend /></button>
            )}
          </div>
        </div>
      </div>
    </div>
  )
}
