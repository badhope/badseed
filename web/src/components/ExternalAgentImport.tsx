import { useEffect, useRef, useState } from "react"
import { Upload, FolderOpen } from "lucide-react"
import { api } from "../api"

type SkillItem = { name: string; content: string }
type CommandItem = { title: string; content: string; example?: string }

function baseName(path: string): string {
  return path.split("/").filter(Boolean).pop() || path
}

function dirName(path: string): string {
  const parts = path.split("/").filter(Boolean)
  return parts.length >= 2 ? parts[parts.length - 2] : ""
}

/** 解析 ZCode / Codex / Claude 风格的配置文件目录，返回可导入的结构。 */
export function parseExternalAgentFiles(files: { path: string; content: string }[]): { agents: string[]; skills: SkillItem[]; commands: CommandItem[]; skipped: number } {
  const agents: string[] = []
  const skills: SkillItem[] = []
  const commands: CommandItem[] = []
  let skipped = 0
  for (const f of files) {
    const path = f.path.replace(/\\/g, "/")
    const lower = path.toLowerCase()
    const base = baseName(path)
    const lowerBase = base.toLowerCase()
    const content = f.content.trim()
    if (!content) { skipped++; continue }
    if (lowerBase === "agents.md" || lowerBase === "claude.md" || lowerBase === "gemini.md") {
      agents.push(content)
      continue
    }
    const parts = lower.split("/")
    if (lowerBase === "skill.md" && (parts.includes("skills") || parts.includes("skill"))) {
      const name = dirName(path) || lowerBase.replace(/\.md$/, "")
      skills.push({ name, content })
      continue
    }
    if (lowerBase.endsWith(".md") && parts.includes("commands")) {
      const filename = base.replace(/\.md$/i, "")
      const heading = content.match(/^#\s+(.+)$/m)?.[1]?.trim()
      const title = (heading || filename).slice(0, 40)
      const example = content.split("\n").map((x) => x.trim()).find((x) => x && !x.startsWith("#") && !x.startsWith("---"))?.slice(0, 80) || ""
      commands.push({ title, content, example })
      continue
    }
    skipped++
  }
  return { agents, skills, commands, skipped }
}

export function ExternalAgentImport() {
  const folderRef = useRef<HTMLInputElement>(null)
  const fileRef = useRef<HTMLInputElement>(null)
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState("")
  const [err, setErr] = useState("")
  const [warnings, setWarnings] = useState<string[]>([])
  const [text, setText] = useState("")

  useEffect(() => {
    const el = folderRef.current
    if (!el) return
    el.setAttribute("webkitdirectory", "")
    el.setAttribute("directory", "")
  }, [])

  async function submit(payload: { source: string; agents_md?: string; skills?: SkillItem[]; commands?: CommandItem[] }): Promise<boolean> {
    setBusy(true); setErr(""); setMsg(""); setWarnings([])
    try {
      const d = await api<{ imported: { agents_md: boolean; skills: number; commands: number }; warnings?: string[] }>("/api/agent/import", { method: "POST", body: JSON.stringify(payload) })
      const im = d.imported
      const parts = [im.agents_md ? "AGENTS.md 已追加" : "", im.skills > 0 ? `${im.skills} 个技能` : "", im.commands > 0 ? `${im.commands} 条快捷指令` : ""].filter(Boolean)
      setMsg(parts.length > 0 ? `导入完成：${parts.join("、")}` : "没有新增内容（可能已在之前导入过，或内容为空）")
      setWarnings(d.warnings || [])
      return true
    } catch (e: unknown) {
      setErr((e as { message?: string })?.message || "导入失败")
      return false
    } finally { setBusy(false) }
  }

  async function onPick(e: React.ChangeEvent<HTMLInputElement>) {
    const list = Array.from(e.target.files || [])
    e.target.value = ""
    if (list.length === 0) return
    setErr(""); setMsg(""); setWarnings([])
    const picked: { path: string; content: string }[] = []
    let skipped = 0
    for (const f of list.slice(0, 300)) {
      if (f.size > 300 * 1024) { skipped++; continue }
      const path = (f as File & { webkitRelativePath?: string }).webkitRelativePath || f.name
      try { picked.push({ path, content: await f.text() }) } catch { skipped++ }
    }
    if (picked.length === 0) { setErr("没有读到可导入的文本配置文件"); return }
    const parsed = parseExternalAgentFiles(picked)
    if (parsed.agents.length === 0 && parsed.skills.length === 0 && parsed.commands.length === 0) {
      setErr("没有识别到 AGENTS.md / CLAUDE.md、skills/*/SKILL.md 或 commands/*.md 配置；已跳过 " + skipped + " 个无关文件")
      return
    }
    await submit({
      source: "folder",
      agents_md: parsed.agents.join("\n\n---\n\n"),
      skills: parsed.skills,
      commands: parsed.commands,
    })
    if (skipped > 0 || parsed.skipped > 0) setWarnings((w) => [...w, `另有 ${skipped + parsed.skipped} 个无关或超大文件已跳过`])
  }

  async function onPasteImport() {
    const t = text.trim()
    if (!t) { setErr("请先粘贴 AGENTS.md / CLAUDE.md 内容，或选择配置文件夹"); return }
    const ok = await submit({ source: "pasted", agents_md: t })
    if (ok) setText("")
  }

  return (
    <div className="card" id="set-external-import">
      <div className="card-head"><h3>外部 Agent 配置导入</h3></div>
      <p className="small muted" style={{ marginTop: 0, lineHeight: 1.6 }}>
        导入 ZCode / Codex / Claude 风格配置：<code>AGENTS.md</code>（追加到当前项目 AGENTS.md，保留原有内容并带来源标记）、<code>skills/&lt;名&gt;/SKILL.md</code>（写入当前项目技能目录）、<code>commands/*.md</code>（保存为账号快捷指令，可在对话里用 <code>/</code> 调用）。只读取文本，不执行任何外部脚本。
      </p>
      <div className="row ext-import-actions">
        <input ref={folderRef} type="file" multiple style={{ display: "none" }} onChange={(e) => void onPick(e)} aria-label="选择配置文件夹" />
        <input ref={fileRef} type="file" multiple accept=".md,.markdown,.txt" style={{ display: "none" }} onChange={(e) => void onPick(e)} aria-label="选择配置文件" />
        <button type="button" className="btn small primary" disabled={busy} onClick={() => folderRef.current?.click()}><FolderOpen size={14} /> 选择配置文件夹</button>
        <button type="button" className="btn small" disabled={busy} onClick={() => fileRef.current?.click()}><Upload size={14} /> 选择 AGENTS.md 文件</button>
      </div>
      <details className="ext-import-paste" open>
        <summary>或粘贴 AGENTS.md / CLAUDE.md 内容</summary>
        <textarea className="input ext-import-textarea" value={text} onChange={(e) => setText(e.target.value)} placeholder="粘贴外部 Agent 的项目约定、编码规范或工作流说明…" aria-label="粘贴 AGENTS.md 内容" />
        <button type="button" className="btn small" disabled={busy || !text.trim()} onClick={() => void onPasteImport()}><Upload size={13} /> {busy ? "导入中…" : "导入粘贴内容"}</button>
      </details>
      {err && <div className="error-bar" role="alert" style={{ marginTop: 8 }}>{err}</div>}
      {msg && <div className="remote-notice" role="status" style={{ marginTop: 8 }}>{msg}</div>}
      {warnings.length > 0 && <ul className="small muted ext-import-warnings">{warnings.map((w, i) => <li key={i}>{w}</li>)}</ul>}
    </div>
  )
}
