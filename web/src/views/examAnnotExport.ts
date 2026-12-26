import { apiBlob } from "../api"

export type ExportScoreItem = {
  no: string
  score: number
  max_score: number
  bbox?: number[]
  page_index?: number
}

export type ExportAnnotation = {
  id?: string
  page_index: number
  type: string
  x?: number
  y?: number
  text?: string
  color?: string
  points?: number[]
}

const COLOR_HEX: Record<string, string> = {
  red: "#dc2626",
  amber: "#d97706",
  blue: "#2563eb",
  green: "#16a34a",
}

function clamp(v: number, lo: number, hi: number): number {
  return Math.max(lo, Math.min(hi, v))
}

function fmtScore(v: number): string {
  const n = Number(v) || 0
  return Math.abs(n - Math.round(n)) < 0.001 ? String(Math.round(n)) : n.toFixed(1)
}

function toneColor(score: number, max: number): string {
  if (score <= 0.001) return "#dc2626"
  if (max > 0 && score >= max - 0.001) return "#16a34a"
  return "#d97706"
}

function roundRect(ctx: CanvasRenderingContext2D, x: number, y: number, w: number, h: number, r: number) {
  const rr = Math.max(0, Math.min(r, Math.min(w, h) / 2))
  ctx.beginPath()
  ctx.moveTo(x + rr, y)
  ctx.lineTo(x + w - rr, y)
  ctx.quadraticCurveTo(x + w, y, x + w, y + rr)
  ctx.lineTo(x + w, y + h - rr)
  ctx.quadraticCurveTo(x + w, y + h, x + w - rr, y + h)
  ctx.lineTo(x + rr, y + h)
  ctx.quadraticCurveTo(x, y + h, x, y + h - rr)
  ctx.lineTo(x, y + rr)
  ctx.quadraticCurveTo(x, y, x + rr, y)
  ctx.closePath()
}

async function loadImageBitmap(url: string): Promise<{ bmp: ImageBitmap | HTMLImageElement; width: number; height: number; cleanup: () => void }> {
  const blob = await apiBlob(url)
  if (typeof createImageBitmap === "function") {
    const bmp = await createImageBitmap(blob)
    return { bmp, width: bmp.width, height: bmp.height, cleanup: () => bmp.close?.() }
  }
  const objUrl = URL.createObjectURL(blob)
  const img = new Image()
  await new Promise<void>((resolve, reject) => {
    img.onload = () => resolve()
    img.onerror = () => reject(new Error("解码原卷图片失败"))
    img.src = objUrl
  })
  return { bmp: img, width: img.naturalWidth, height: img.naturalHeight, cleanup: () => URL.revokeObjectURL(objUrl) }
}

function wrapCanvasText(ctx: CanvasRenderingContext2D, text: string, maxWidth: number, maxLines = 5): string[] {
  const out: string[] = []
  for (const para of String(text || "").split(/\n/)) {
    let line = ""
    for (const ch of Array.from(para)) {
      if (line && ctx.measureText(line + ch).width > maxWidth) {
        out.push(line)
        line = ch
      } else {
        line += ch
      }
      if (out.length >= maxLines) break
    }
    if (out.length >= maxLines) break
    if (line) out.push(line)
  }
  return out.length ? out.slice(0, maxLines) : [""]
}

// renderAnnotatedPage 把原图、题框、分数徽标和老师红笔批注合成为一张图片（返回 PNG 与 JPEG 数据）。
export async function renderAnnotatedPage(
  imageUrl: string,
  pageIndex: number,
  items: ExportScoreItem[],
  annotations: ExportAnnotation[],
): Promise<{ jpeg: Uint8Array; png: Blob; width: number; height: number }> {
  const loaded = await loadImageBitmap(imageUrl)
  try {
    const maxSide = 2000
    const scale = Math.min(1, maxSide / Math.max(loaded.width, loaded.height))
    const W = Math.max(1, Math.round(loaded.width * scale))
    const H = Math.max(1, Math.round(loaded.height * scale))
    const canvas = document.createElement("canvas")
    canvas.width = W
    canvas.height = H
    const ctx = canvas.getContext("2d")
    if (!ctx) throw new Error("浏览器不支持画布导出")
    ctx.fillStyle = "#ffffff"
    ctx.fillRect(0, 0, W, H)
    ctx.drawImage(loaded.bmp, 0, 0, W, H)
    const family = '"PingFang SC","Microsoft YaHei","Noto Sans CJK SC",-apple-system,sans-serif'
    const px = (x: number) => (x / 1000) * W
    const py = (y: number) => (y / 1000) * H

    // 题框与分数徽标
    const pageItems = (items || []).filter((it) => Array.isArray(it.bbox) && it.bbox.length === 4 && (Number(it.page_index) || 0) === pageIndex)
    const boxLw = Math.max(3, W * 0.0055)
    for (const it of pageItems) {
      const [x1, y1, x2, y2] = it.bbox as number[]
      const bx = px(Math.min(x1, x2))
      const by = py(Math.min(y1, y2))
      const bw = Math.max(2, px(Math.abs(x2 - x1)))
      const bh = Math.max(2, py(Math.abs(y2 - y1)))
      const color = toneColor(Number(it.score) || 0, Number(it.max_score) || 0)
      ctx.save()
      ctx.globalAlpha = 0.09
      ctx.fillStyle = color
      roundRect(ctx, bx, by, bw, bh, Math.max(4, W * 0.006))
      ctx.fill()
      ctx.restore()
      ctx.strokeStyle = color
      ctx.lineWidth = boxLw
      roundRect(ctx, bx, by, bw, bh, Math.max(4, W * 0.006))
      ctx.stroke()

      const label = `第${it.no || "?"}题 ${fmtScore(Number(it.score) || 0)}/${fmtScore(Number(it.max_score) || 0)}`
      const fontPx = clamp(Math.round(H * 0.021), 18, 42)
      ctx.font = `600 ${fontPx}px ${family}`
      const tw = ctx.measureText(label).width
      const padX = fontPx * 0.55
      const badgeH = fontPx * 1.75
      const badgeW = Math.min(W - 8, tw + padX * 2)
      const inside = y1 < 52
      let tx = bx
      let ty = inside ? by + 4 : by - badgeH - 4
      tx = clamp(tx, 4, Math.max(4, W - badgeW - 4))
      ty = clamp(ty, 4, Math.max(4, H - badgeH - 4))
      ctx.fillStyle = color
      roundRect(ctx, tx, ty, badgeW, badgeH, Math.max(4, badgeH * 0.2))
      ctx.fill()
      ctx.fillStyle = "#ffffff"
      ctx.textBaseline = "middle"
      ctx.fillText(label, tx + padX, ty + badgeH / 2 + 1, badgeW - padX * 2)
    }

    // 老师批注：勾、叉、文字、手写线
    const pageAnnos = (annotations || []).filter((an) => (Number(an.page_index) || 0) === pageIndex)
    for (const an of pageAnnos) {
      const color = COLOR_HEX[an.color || "red"] || COLOR_HEX.red
      const cx = px(Number(an.x) || 0)
      const cy = py(Number(an.y) || 0)
      const type = String(an.type || "")
      if (type === "check") {
        const s = W * 0.075
        ctx.strokeStyle = color
        ctx.lineWidth = Math.max(5, W * 0.009)
        ctx.lineCap = "round"
        ctx.lineJoin = "round"
        ctx.beginPath()
        ctx.moveTo(cx - s * 0.75, cy - s * 0.05)
        ctx.lineTo(cx - s * 0.2, cy + s * 0.5)
        ctx.lineTo(cx + s * 0.85, cy - s * 0.62)
        ctx.stroke()
      } else if (type === "cross") {
        const s = W * 0.06
        ctx.strokeStyle = color
        ctx.lineWidth = Math.max(5, W * 0.009)
        ctx.lineCap = "round"
        ctx.beginPath()
        ctx.moveTo(cx - s, cy - s)
        ctx.lineTo(cx + s, cy + s)
        ctx.moveTo(cx + s, cy - s)
        ctx.lineTo(cx - s, cy + s)
        ctx.stroke()
      } else if (type === "ink") {
        const pts = Array.isArray(an.points) ? an.points : []
        if (pts.length >= 4) {
          ctx.strokeStyle = color
          ctx.lineWidth = Math.max(4, W * 0.007)
          ctx.lineCap = "round"
          ctx.lineJoin = "round"
          ctx.beginPath()
          ctx.moveTo(px(pts[0]), py(pts[1]))
          for (let i = 2; i + 1 < pts.length; i += 2) ctx.lineTo(px(pts[i]), py(pts[i + 1]))
          ctx.stroke()
        }
      } else if (type === "text") {
        const text = String(an.text || "").trim()
        if (!text) continue
        const fontPx = clamp(Math.round(W * 0.03), 18, 46)
        ctx.font = `600 ${fontPx}px ${family}`
        const maxW = W * 0.48
        const lines = wrapCanvasText(ctx, text, maxW)
        const lineH = fontPx * 1.32
        const textW = Math.max(...lines.map((l) => ctx.measureText(l).width), fontPx)
        const boxW = textW + fontPx * 1.1
        const boxH = lineH * lines.length + fontPx * 0.7
        const tx = clamp(cx, 4, Math.max(4, W - boxW - 4))
        const ty = clamp(cy, 4, Math.max(4, H - boxH - 4))
        ctx.fillStyle = "rgba(255,255,255,.93)"
        roundRect(ctx, tx, ty, boxW, boxH, Math.max(5, W * 0.008))
        ctx.fill()
        ctx.strokeStyle = color
        ctx.lineWidth = Math.max(2, W * 0.003)
        roundRect(ctx, tx, ty, boxW, boxH, Math.max(5, W * 0.008))
        ctx.stroke()
        ctx.fillStyle = color
        ctx.textBaseline = "top"
        lines.forEach((line, i) => ctx.fillText(line, tx + fontPx * 0.55, ty + fontPx * 0.38 + i * lineH))
      }
    }

    const png = await new Promise<Blob>((resolve, reject) => {
      canvas.toBlob((b) => (b ? resolve(b) : reject(new Error("生成 PNG 失败"))), "image/png")
    })
    const jpegBlob = await new Promise<Blob>((resolve, reject) => {
      canvas.toBlob((b) => (b ? resolve(b) : reject(new Error("生成 JPEG 失败"))), "image/jpeg", 0.9)
    })
    return { jpeg: new Uint8Array(await jpegBlob.arrayBuffer()), png, width: W, height: H }
  } finally {
    loaded.cleanup()
  }
}

// buildPdfFromJpegs 用纯前端生成 A4 PDF（每页嵌入一张 JPEG，不依赖外部库）。
export function buildPdfFromJpegs(images: { jpeg: Uint8Array; width: number; height: number }[]): Blob {
  if (!images.length) throw new Error("没有可导出的页面")
  const enc = new TextEncoder()
  const chunks: Uint8Array[] = []
  let length = 0
  const push = (part: Uint8Array | string) => {
    const bytes = typeof part === "string" ? enc.encode(part) : part
    chunks.push(bytes)
    length += bytes.length
  }
  const offsets: number[] = []
  const maxObj = 2 + images.length * 3
  const writeObj = (id: number, parts: Array<Uint8Array | string>) => {
    offsets[id] = length
    push(`${id} 0 obj\n`)
    for (const p of parts) push(p)
    push("\nendobj\n")
  }
  push("%PDF-1.4\n%\xE2\xE3\xCF\xD3\n")
  writeObj(1, ["<< /Type /Catalog /Pages 2 0 R >>"])
  const kids = images.map((_, i) => `${3 + i * 3} 0 R`).join(" ")
  writeObj(2, [`<< /Type /Pages /Kids [${kids}] /Count ${images.length} >>`])
  const pageW = 595.28
  const pageH = 841.89
  const margin = 18
  images.forEach((img, i) => {
    const pageId = 3 + i * 3
    const contentId = pageId + 1
    const imageId = pageId + 2
    writeObj(pageId, [`<< /Type /Page /Parent 2 0 R /MediaBox [0 0 ${pageW.toFixed(2)} ${pageH.toFixed(2)}] /Resources << /XObject << /Im0 ${imageId} 0 R >> >> /Contents ${contentId} 0 R >>`])
    const scale = Math.min((pageW - margin * 2) / img.width, (pageH - margin * 2) / img.height)
    const dw = img.width * scale
    const dh = img.height * scale
    const dx = (pageW - dw) / 2
    const dy = (pageH - dh) / 2
    const content = `q ${dw.toFixed(2)} 0 0 ${dh.toFixed(2)} ${dx.toFixed(2)} ${dy.toFixed(2)} cm /Im0 Do Q`
    writeObj(contentId, [`<< /Length ${content.length} >>\nstream\n${content}\nendstream`])
    writeObj(imageId, [
      `<< /Type /XObject /Subtype /Image /Width ${img.width} /Height ${img.height} /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length ${img.jpeg.length} >>\nstream\n`,
      img.jpeg,
      "\nendstream",
    ])
  })
  const xref = length
  push(`xref\n0 ${maxObj + 1}\n0000000000 65535 f \n`)
  for (let id = 1; id <= maxObj; id++) push(`${String(offsets[id] || 0).padStart(10, "0")} 00000 n \n`)
  push(`trailer\n<< /Size ${maxObj + 1} /Root 1 0 R >>\nstartxref\n${xref}\n%%EOF\n`)
  const out = new Uint8Array(length)
  let at = 0
  for (const c of chunks) {
    out.set(c, at)
    at += c.length
  }
  return new Blob([out], { type: "application/pdf" })
}

