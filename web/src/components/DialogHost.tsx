import { useEffect, useRef, useState } from "react"
import * as Dialog from "@radix-ui/react-dialog"

type ConfirmOpts = { title: string; description?: string; confirmText?: string; cancelText?: string; danger?: boolean }
type PromptOpts = { title: string; description?: string; defaultValue?: string; placeholder?: string; confirmText?: string; cancelText?: string; danger?: boolean }
type Req = ({ id: number; kind: "confirm"; opts: ConfirmOpts; resolve: (v: boolean) => void } | { id: number; kind: "prompt"; opts: PromptOpts; resolve: (v: string | null) => void })

let listener: ((req: Req) => void) | null = null
let seq = 0

export function uiConfirm(opts: string | ConfirmOpts): Promise<boolean> {
  const o = typeof opts === "string" ? { title: opts } : opts
  return new Promise((resolve) => {
    const req: Req = { id: ++seq, kind: "confirm", opts: o, resolve }
    if (listener) listener(req)
    else resolve(window.confirm(o.title))
  })
}

export function uiPrompt(opts: string | PromptOpts): Promise<string | null> {
  const o = typeof opts === "string" ? { title: opts } : opts
  return new Promise((resolve) => {
    const req: Req = { id: ++seq, kind: "prompt", opts: o, resolve }
    if (listener) listener(req)
    else resolve(window.prompt(o.title, o.defaultValue || ""))
  })
}

/** 全局无障碍确认/输入对话框：支持 ESC 关闭、焦点圈闭、键盘确认与危险操作标识 */
export function DialogHost() {
  const [req, setReq] = useState<Req | null>(null)
  const [value, setValue] = useState("")
  const inputRef = useRef<HTMLInputElement | null>(null)

  useEffect(() => {
    listener = (r) => { setReq(r); setValue(r.kind === "prompt" ? (r.opts.defaultValue || "") : "") }
    return () => { listener = null }
  }, [])

  const close = (result: boolean) => {
    if (!req) return
    if (req.kind === "confirm") req.resolve(result)
    else req.resolve(result ? value : null)
    setReq(null)
  }

  if (!req) return null
  const o = req.opts
  const danger = !!(o as any).danger
  return (
    <Dialog.Root open onOpenChange={(open) => { if (!open) close(false) }}>
      <Dialog.Portal>
        <Dialog.Overlay className="dlg-overlay" />
        <Dialog.Content className="dlg-content" aria-describedby={o.description ? "dlg-desc" : undefined}
          onOpenAutoFocus={(e) => {
            e.preventDefault()
            setTimeout(() => {
              if (req.kind === "prompt") inputRef.current?.focus()
              else (document.querySelector(".dlg-actions .btn.primary") as HTMLElement | null)?.focus()
            }, 0)
          }}
          onKeyDown={(e) => { if (req.kind === "prompt" && e.key === "Enter" && !e.nativeEvent.isComposing) { e.preventDefault(); close(true) } }}
        >
          <Dialog.Title className="dlg-title">{o.title}</Dialog.Title>
          {o.description && <Dialog.Description id="dlg-desc" className="dlg-desc">{o.description}</Dialog.Description>}
          {req.kind === "prompt" && (
            <input ref={inputRef} className="input dlg-input" value={value} onChange={(e) => setValue(e.target.value)} placeholder={(o as PromptOpts).placeholder || ""} />
          )}
          <div className="dlg-actions">
            <Dialog.Close asChild><button type="button" className="btn">{o.cancelText || "取消"}</button></Dialog.Close>
            <button type="button" className={`btn ${danger ? "danger" : "primary"}`} onClick={() => close(true)}>{o.confirmText || "确定"}</button>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  )
}
