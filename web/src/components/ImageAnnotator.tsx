import { useCallback, useEffect, useRef, useState } from "react"
import { createPortal } from "react-dom"
import { api } from "../api"

type Shape =
  | { kind: "rect"; x: number; y: number; w: number; h: number; color: string }
  | { kind: "arrow"; x1: number; y1: number; x2: number; y2: number; color: string }
  | { kind: "text"; x: number; y: number; text: string; color: string }

type Tool = "rect" | "arrow" | "text" | "crop"

type Props = {
  src: string
  name?: string
  onClose: () => void
  onSaved?: (res: { id?: string; name?: string }) => void
}

const COLORS = ["#ef4444", "#f59e0b", "#2563eb", "#111827"]

/** 轻量 Canvas 图片标注编辑器：旋转、裁剪、矩形/箭头/文字标注，保存后重新上传为资料库附件。 */
export function ImageAnnotator({ src, name, onClose, onSaved }: Props) {
  const canvasRef = useRef<HTMLCanvasElement | null>(null)
  const baseRef = useRef<HTMLCanvasElement | null>(null)
  const dragStart = useRef<{ x: number; y: number } | null>(null)
  const [ready, setReady] = useState(false)
  const [err, setErr] = useState("")
  const [saving, setSaving] = useState(false)
  const [tool, setTool] = useState<Tool>("rect")
  const [color, setColor] = useState(COLORS[0])
  const [shapes, setShapes] = useState<Shape[]>([])
  const [draft, setDraft] = useState<Shape | null>(null)
  const [crop, setCrop] = useState<{ x: number; y: number; w: number; h: number } | null>(null)
  const [dims, setDims] = useState({ w: 0, h: 0 })

  const redraw = useCallback((shps: Shape[], dr: Shape | null, cropSel: { x: number; y: number; w: number; h: number } | null) => {
    const cv = canvasRef.current
    const base = baseRef.current
    if (!cv || !base) return
    const ctx = cv.getContext("2d")
    if (!ctx) return
    ctx.clearRect(0, 0, cv.width, cv.height)
    ctx.drawImage(base, 0, 0)
    const all = dr ? [...shps, dr] : shps
    for (const s of all) {
      ctx.save()
      ctx.strokeStyle = s.color
      ctx.fillStyle = s.color
      ctx.lineWidth = Math.max(2, Math.round(Math.min(cv.width, cv.height) / 260))
      if (s.kind === "rect") {
        ctx.strokeRect(s.x, s.y, s.w, s.h)
        ctx.fillStyle = s.color + "22"
        ctx.fillRect(s.x, s.y, s.w, s.h)
      } else if (s.kind === "arrow") {
        const dx = s.x2 - s.x1; const dy = s.y2 - s.y1
        const len = Math.hypot(dx, dy) || 1
        const head = Math.min(18, Math.max(7, len * 0.18))
        ctx.beginPath(); ctx.moveTo(s.x1, s.y1); ctx.lineTo(s.x2, s.y2); ctx.stroke()
        const ang = Math.atan2(dy, dx)
        ctx.beginPath()
        ctx.moveTo(s.x2, s.y2)
        ctx.lineTo(s.x2 - head * Math.cos(ang - Math.PI / 6), s.y2 - head * Math.sin(ang - Math.PI / 6))
        ctx.moveTo(s.x2, s.y2)
        ctx.lineTo(s.x2 - head * Math.cos(ang + Math.PI / 6), s.y2 - head * Math.sin(ang + Math.PI / 6))
        ctx.stroke()
      } else if (s.kind === "text") {
        const fs = Math.max(14, Math.round(Math.min(cv.width, cv.height) / 22))
        ctx.font = `600 ${fs}px -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", sans-serif`
        ctx.textBaseline = "top"
        ctx.fillText(s.text, s.x, s.y)
      }
      ctx.restore()
    }
    if (cropSel) {
      ctx.save()
      ctx.fillStyle = "rgba(0,0,0,.35)"
      ctx.fillRect(0, 0, cv.width, cv.height)
      ctx.clearRect(cropSel.x, cropSel.y, cropSel.w, cropSel.h)
      ctx.drawImage(base, cropSel.x, cropSel.y, cropSel.w, cropSel.h, cropSel.x, cropSel.y, cropSel.w, cropSel.h)
      for (const s of shps) {
        // 在裁剪选区中重绘已有标注
        ctx.save(); ctx.beginPath(); ctx.rect(cropSel.x, cropSel.y, cropSel.w, cropSel.h); ctx.clip(); ctx.strokeStyle = s.color; ctx.fillStyle = s.color; ctx.lineWidth = Math.max(2, Math.round(Math.min(cv.width, cv.height) / 260))
        if (s.kind === "rect") ctx.strokeRect(s.x, s.y, s.w, s.h)
        else if (s.kind === "arrow") { ctx.beginPath(); ctx.moveTo(s.x1, s.y1); ctx.lineTo(s.x2, s.y2); ctx.stroke() }
        else if (s.kind === "text") { ctx.font = `600 ${Math.max(14, Math.round(Math.min(cv.width, cv.height) / 22))}px sans-serif`; ctx.fillText(s.text, s.x, s.y) }
        ctx.restore()
      }
      ctx.strokeStyle = "#fff"; ctx.lineWidth = 2; ctx.setLineDash([7, 5]); ctx.strokeRect(cropSel.x, cropSel.y, cropSel.w, cropSel.h); ctx.setLineDash([])
      ctx.restore()
    }
  }, [])

  useEffect(() => {
    let cancelled = false
    const img = new Image()
    img.onload = () => {
      if (cancelled) return
      const bw = img.naturalWidth || 1; const bh = img.naturalHeight || 1
      const base = document.createElement("canvas")
      base.width = bw; base.height = bh
      const bctx = base.getContext("2d")
      if (!bctx) { setErr("当前浏览器不支持 Canvas"); return }
      bctx.drawImage(img, 0, 0, bw, bh)
      baseRef.current = base
      const cv = canvasRef.current
      if (cv) { cv.width = bw; cv.height = bh }
      setDims({ w: bw, h: bh }); setShapes([]); setCrop(null); setDraft(null); setReady(true); setErr("")
    }
    img.onerror = () => { if (!cancelled) setErr("图片加载失败，无法进入标注编辑器") }
    img.src = src
    return () => { cancelled = true }
  }, [src])

  useEffect(() => {
    if (ready) redraw(shapes, draft, crop)
  }, [ready, shapes, draft, crop, redraw])

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") { e.preventDefault(); onClose() } }
    document.addEventListener("keydown", onKey)
    return () => document.removeEventListener("keydown", onKey)
  }, [onClose])

  function pointFromEvent(e: React.PointerEvent<HTMLCanvasElement>) {
    const cv = canvasRef.current!
    const r = cv.getBoundingClientRect()
    const x = Math.max(0, Math.min(cv.width, ((e.clientX - r.left) / r.width) * cv.width))
    const y = Math.max(0, Math.min(cv.height, ((e.clientY - r.top) / r.height) * cv.height))
    return { x, y }
  }

  function onPointerDown(e: React.PointerEvent<HTMLCanvasElement>) {
    if (!ready) return
    e.currentTarget.setPointerCapture(e.pointerId)
    const p = pointFromEvent(e)
    dragStart.current = p
    if (tool === "text") {
      const text = window.prompt("输入标注文字（最多 30 字）", "")
      dragStart.current = null
      if (text && text.trim()) setShapes((prev) => [...prev, { kind: "text", x: p.x, y: p.y, text: text.trim().slice(0, 30), color }])
      return
    }
    if (tool === "crop") setCrop({ x: p.x, y: p.y, w: 0, h: 0 }); else setDraft(null)
  }

  function onPointerMove(e: React.PointerEvent<HTMLCanvasElement>) {
    const start = dragStart.current
    if (!start) return
    const p = pointFromEvent(e)
    const x = Math.min(start.x, p.x); const y = Math.min(start.y, p.y)
    const w = Math.abs(p.x - start.x); const h = Math.abs(p.y - start.y)
    if (tool === "crop") { setCrop({ x, y, w, h }); return }
    if (tool === "rect") setDraft({ kind: "rect", x, y, w, h, color })
    else if (tool === "arrow") setDraft({ kind: "arrow", x1: start.x, y1: start.y, x2: p.x, y2: p.y, color })
  }

  function onPointerUp() {
    if (!dragStart.current) return
    dragStart.current = null
    if (tool === "crop") return
    if (!draft) return
    const minSize = Math.min(dims.w, dims.h) * 0.008
    if (draft.kind === "rect" && (draft.w < minSize || draft.h < minSize)) { setDraft(null); return }
    if (draft.kind === "arrow" && Math.hypot(draft.x2 - draft.x1, draft.y2 - draft.y1) < minSize) { setDraft(null); return }
    setShapes((prev) => [...prev, draft])
    setDraft(null)
  }

  function rotate() {
    const base = baseRef.current
    if (!base) return
    const next = document.createElement("canvas")
    next.width = base.height; next.height = base.width
    const ctx = next.getContext("2d")
    if (!ctx) return
    ctx.translate(next.width / 2, next.height / 2)
    ctx.rotate(Math.PI / 2)
    ctx.drawImage(base, -base.width / 2, -base.height / 2)
    baseRef.current = next
    const cv = canvasRef.current
    if (cv) { cv.width = next.width; cv.height = next.height }
    setDims({ w: next.width, h: next.height }); setShapes([]); setCrop(null); setDraft(null)
  }

  function applyCrop() {
    const base = baseRef.current
    if (!base || !crop) return
    const x = Math.max(0, Math.round(crop.x)); const y = Math.max(0, Math.round(crop.y))
    const w = Math.max(1, Math.round(Math.min(base.width - x, crop.w))); const h = Math.max(1, Math.round(Math.min(base.height - y, crop.h)))
    if (crop.w < 4 || crop.h < 4) { setErr("裁剪区域太小，请在图片上拖动选择一块区域"); return }
    const next = document.createElement("canvas")
    next.width = w; next.height = h
    next.getContext("2d")?.drawImage(base, x, y, w, h, 0, 0, w, h)
    const shifted = shapes.map((s) => {
      if (s.kind === "arrow") return { ...s, x1: s.x1 - x, y1: s.y1 - y, x2: s.x2 - x, y2: s.y2 - y }
      return { ...s, x: s.x - x, y: s.y - y }
    })
    baseRef.current = next
    const cv = canvasRef.current
    if (cv) { cv.width = w; cv.height = h }
    setDims({ w, h }); setShapes(shifted); setCrop(null); setErr("")
  }

  async function save() {
    const base = baseRef.current
    if (!base || saving) return
    setSaving(true); setErr("")
    try {
      const out = document.createElement("canvas")
      out.width = base.width; out.height = base.height
      const ctx = out.getContext("2d")
      if (!ctx) throw new Error("当前浏览器不支持导出图片")
      ctx.drawImage(base, 0, 0)
      for (const s of shapes) {
        ctx.save(); ctx.strokeStyle = s.color; ctx.fillStyle = s.color; ctx.lineWidth = Math.max(2, Math.round(Math.min(out.width, out.height) / 260))
        if (s.kind === "rect") { ctx.strokeRect(s.x, s.y, s.w, s.h); ctx.fillStyle = s.color + "22"; ctx.fillRect(s.x, s.y, s.w, s.h) }
        else if (s.kind === "arrow") {
          const dx = s.x2 - s.x1; const dy = s.y2 - s.y1; const len = Math.hypot(dx, dy) || 1; const head = Math.min(18, Math.max(7, len * 0.18)); const ang = Math.atan2(dy, dx)
          ctx.beginPath(); ctx.moveTo(s.x1, s.y1); ctx.lineTo(s.x2, s.y2); ctx.stroke()
          ctx.beginPath(); ctx.moveTo(s.x2, s.y2); ctx.lineTo(s.x2 - head * Math.cos(ang - Math.PI / 6), s.y2 - head * Math.sin(ang - Math.PI / 6)); ctx.moveTo(s.x2, s.y2); ctx.lineTo(s.x2 - head * Math.cos(ang + Math.PI / 6), s.y2 - head * Math.sin(ang + Math.PI / 6)); ctx.stroke()
        } else if (s.kind === "text") {
          const fs = Math.max(14, Math.round(Math.min(out.width, out.height) / 22)); ctx.font = `600 ${fs}px -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", sans-serif`; ctx.textBaseline = "top"; ctx.fillText(s.text, s.x, s.y)
        }
        ctx.restore()
      }
      const blob = await new Promise<Blob | null>((resolve) => out.toBlob(resolve, "image/png"))
      if (!blob) throw new Error("图片导出失败")
      const baseName = (name || "image").replace(/\.[^.]+$/, "")
      const fd = new FormData()
      fd.append("file", new File([blob], `${baseName}-标注.png`, { type: "image/png" }))
      const d = await api<{ id?: string; name?: string; file?: { id?: string; name?: string } }>("/api/files", { method: "POST", body: fd, timeoutMs: 120000 })
      onSaved?.({ id: d.id || d.file?.id, name: d.name || d.file?.name || `${baseName}-标注.png` })
      onClose()
    } catch (e: any) {
      setErr(e?.message || "保存标注图片失败")
    } finally { setSaving(false) }
  }

  return createPortal(
    <div className="img-editor-mask" role="presentation">
      <div className="img-editor" role="dialog" aria-modal="true" aria-label="图片标注编辑器">
        <div className="img-editor-head">
          <div className="img-editor-title"><b>图片标注与编辑</b><span className="small muted">{name || "图片"}{dims.w ? ` · ${dims.w}×${dims.h}` : ""}</span></div>
          <button type="button" className="btn ghost small" onClick={onClose} aria-label="关闭图片编辑器">关闭</button>
        </div>
        <div className="img-editor-tools" role="toolbar" aria-label="标注工具">
          <button type="button" className={`btn small${tool === "rect" ? " primary" : ""}`} onClick={() => setTool("rect")}>矩形</button>
          <button type="button" className={`btn small${tool === "arrow" ? " primary" : ""}`} onClick={() => setTool("arrow")}>箭头</button>
          <button type="button" className={`btn small${tool === "text" ? " primary" : ""}`} onClick={() => setTool("text")}>文字</button>
          <button type="button" className={`btn small${tool === "crop" ? " primary" : ""}`} onClick={() => setTool("crop")}>裁剪选区</button>
          <span className="img-editor-sep" />
          {COLORS.map((c) => <button type="button" key={c} className={`img-editor-color${color === c ? " on" : ""}`} style={{ background: c }} onClick={() => setColor(c)} aria-label={`标注颜色 ${c}`} title={`标注颜色 ${c}`} />)}
          <span className="img-editor-sep" />
          <button type="button" className="btn small" onClick={rotate}>旋转 90°</button>
          {tool === "crop" && crop && <button type="button" className="btn small primary" onClick={applyCrop}>应用裁剪</button>}
          <button type="button" className="btn small ghost" disabled={shapes.length === 0} onClick={() => setShapes((p) => p.slice(0, -1))}>撤销</button>
          <button type="button" className="btn small ghost" disabled={shapes.length === 0 && !crop} onClick={() => { setShapes([]); setCrop(null) }}>清空</button>
        </div>
        <div className="img-editor-stage">
          {!ready && !err && <div className="small muted img-editor-loading">图片加载中…</div>}
          {err && <div className="img-editor-err" role="alert">{err}</div>}
          <canvas
            ref={canvasRef}
            className="img-editor-canvas"
            style={{ display: ready ? "block" : "none" }}
            onPointerDown={onPointerDown}
            onPointerMove={onPointerMove}
            onPointerUp={onPointerUp}
            onPointerCancel={onPointerUp}
            aria-label="图片编辑画布，选择工具后在图片上拖动或点击"
          />
        </div>
        <div className="img-editor-foot">
          <span className="small muted">选择工具后在图片上拖动；文字工具点击位置后输入内容。保存会生成新的资料库图片，不覆盖原图。</span>
          <button type="button" className="btn primary small" disabled={!ready || saving} onClick={() => void save()}>{saving ? "保存中…" : "保存为附件"}</button>
        </div>
      </div>
    </div>,
    document.body,
  )
}
