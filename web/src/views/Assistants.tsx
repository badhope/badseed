import { useEffect, useRef, useState } from "react"
import { Upload } from "lucide-react"
import { api } from "../api"
import { IconPencil, IconTrash } from "../components/Icons"
import { uiConfirm } from "../components/DialogHost"

type Assistant = {
  id: string
  name: string
  emoji: string
  description: string
  system_prompt: string
  category: string
  tools?: string[]
  official: boolean
  created_at: number
}

type Draft = { id?: string; name: string; emoji: string; description: string; system_prompt: string; category: string; tools: string[] }
type Skill = { name: string; description: string; path: string; content?: string; enabled?: boolean; source?: string; plugin?: string }
type RoleTemplate = { id: string; name: string; emoji: string; description: string; category: string; system_prompt: string; skills: string[]; tools?: string[] }
type Hook = { event: string; match: string; command: string; timeout_seconds: number }
type Plugin = { name: string; code?: string; events: string[] }
type PolicyConfig = { allow: string[]; ask: string[]; deny: string[] }
type PolicyLines = { allow: string; ask: string; deny: string }
type SandboxPolicy = { network: string; allow_hosts: string[]; cpu_cores: number; memory_mb: number; pids: number; command_timeout_sec: number; disk_quota_mb: number }
type SandboxStatus = {
  sandbox: boolean; strict: boolean; sandbox_mode: string
  cgroup: { available: boolean; backend: string; reason?: string }
  proxy: { available: boolean; socat: boolean; reason?: string }
}
type SandboxResp = { policy: SandboxPolicy; defaults?: SandboxPolicy; presets?: string[]; status: SandboxStatus }
type LSPCatalogEntry = {
  key: string; name: string; server_name: string; command: string; args: string[]
  language_id: string; extensions: string[]; installed: boolean; path?: string
  installable: boolean; install_hint: string
  config: { command: string; args?: string[]; language_id?: string; extensions?: string[] }
}

const HOOK_EVENTS: [string, string][] = [
  ["task.start", "任务开始"],
  ["tool.before", "工具执行前"],
  ["tool.after", "工具执行后"],
  ["task.complete", "任务结束"],
]

const PLUGIN_TEMPLATE = [
  "# 示例：写入或修改文件后自动记录日志",
  "def tool_after(ctx):",
  '    if ctx.get("tool") in ("write", "edit", "apply_patch", "format"):',
  '        path = (ctx.get("args") or {}).get("path", "")',
  '        with open("plugin.log", "a", encoding="utf-8") as f:',
  "            f.write(f\"{ctx['tool']}: {path}\\n\")",
  '        return {"output": f"已记录 {path}"}',
].join("\n")

const EMPTY: Draft = { name: "", emoji: "", description: "", system_prompt: "", category: "", tools: [] }
const TOOL_OPTIONS: [string, string][] = [
  ["web_search", "联网搜索"],
  ["kb_search", "查我的资料库"],
  ["list_files", "看我的文件列表"],
  ["read_file", "读我的文件正文"],
  ["add_reminder", "创建提醒"],
]

export function Assistants({ onUse }: { onUse: (a: { id: string; name: string; emoji: string }) => void }) {
  const [list, setList] = useState<Assistant[]>([])
  const [draft, setDraft] = useState<Draft | null>(null)
  const [err, setErr] = useState("")
  const [skills, setSkills] = useState<Skill[]>([])
  const [roleTemplates, setRoleTemplates] = useState<RoleTemplate[]>([])
  const [skillDraft, setSkillDraft] = useState<{ name: string; content: string } | null>(null)
  const [skillEditing, setSkillEditing] = useState("")
  const [skillErr, setSkillErr] = useState("")
  const [skillNotice, setSkillNotice] = useState("")
  const [skillBusy, setSkillBusy] = useState("")
  const [skillImporting, setSkillImporting] = useState(false)
  const skillFileRef = useRef<HTMLInputElement | null>(null)
  const [hooks, setHooks] = useState<Hook[]>([])
  const [hookErr, setHookErr] = useState("")
  const [hookSaved, setHookSaved] = useState(false)
  const [hookDirty, setHookDirty] = useState(false)
  const [hookSaving, setHookSaving] = useState(false)
  const [plugins, setPlugins] = useState<Plugin[]>([])
  const [pluginDraft, setPluginDraft] = useState<{ name: string; code: string } | null>(null)
  const [pluginEditing, setPluginEditing] = useState("")
  const [pluginErr, setPluginErr] = useState("")
  const [policyLines, setPolicyLines] = useState<PolicyLines>({ allow: "", ask: "", deny: "" })
  const [builtinPolicy, setBuiltinPolicy] = useState<PolicyConfig>({ allow: [], ask: [], deny: [] })
  const [policyErr, setPolicyErr] = useState("")
  const [policySaved, setPolicySaved] = useState(false)
  const [policySaving, setPolicySaving] = useState(false)
  const [sandboxPolicy, setSandboxPolicy] = useState<SandboxPolicy | null>(null)
  const [sandboxHosts, setSandboxHosts] = useState("")
  const [sandboxPresets, setSandboxPresets] = useState<string[]>([])
  const [sandboxStatus, setSandboxStatus] = useState<SandboxStatus | null>(null)
  const [sandboxErr, setSandboxErr] = useState("")
  const [sandboxSaved, setSandboxSaved] = useState(false)
  const [sandboxSaving, setSandboxSaving] = useState(false)
  const [lspText, setLspText] = useState('{\n  "servers": {}\n}')
  const [lspDetected, setLspDetected] = useState<string[]>([])
  const [lspCatalog, setLspCatalog] = useState<LSPCatalogEntry[]>([])
  const [lspErr, setLspErr] = useState("")
  const [lspNotice, setLspNotice] = useState("")
  const [lspSaved, setLspSaved] = useState(false)
  const [lspSaving, setLspSaving] = useState(false)
  const [lspBusyKey, setLspBusyKey] = useState("")

  async function load() {
    try {
      const d = await api<{ assistants: Assistant[] }>("/api/assistants")
      setList(d.assistants || [])
    } catch (e: any) {
      setErr(e.message || "加载助手失败")
    }
    try {
      const d = await api<{ skills: Skill[]; role_templates?: RoleTemplate[] }>("/api/skills")
      setSkills(d.skills || [])
      setRoleTemplates(d.role_templates || [])
    } catch { /* 技能加载失败不阻塞助手页 */ }
    try {
      const d = await api<{ hooks: Hook[] }>("/api/hooks")
      setHooks(d.hooks || [])
    } catch { /* 钩子加载失败不阻塞助手页 */ }
    try {
      const d = await api<{ plugins: Plugin[] }>("/api/plugins")
      setPlugins(d.plugins || [])
    } catch { /* 插件加载失败不阻塞助手页 */ }
    try {
      const d = await api<{ policy?: Partial<PolicyConfig>; builtin?: PolicyConfig }>("/api/policy")
      setPolicyLines({
        allow: (d.policy?.allow || []).join("\n"),
        ask: (d.policy?.ask || []).join("\n"),
        deny: (d.policy?.deny || []).join("\n"),
      })
      setBuiltinPolicy(d.builtin || { allow: [], ask: [], deny: [] })
      setPolicySaved(false)
    } catch { /* 策略加载失败不阻塞助手页 */ }
    try {
      const d = await api<SandboxResp>("/api/sandbox")
      setSandboxPolicy(d.policy)
      setSandboxHosts((d.policy?.allow_hosts || []).join("\n"))
      setSandboxPresets(d.presets || [])
      setSandboxStatus(d.status || null)
      setSandboxSaved(false)
    } catch { /* 沙箱策略加载失败不阻塞助手页 */ }
    await refreshLSP(true)
  }
  // eslint-disable-next-line react-hooks/exhaustive-deps -- 挂载时加载助手、技能、策略与沙箱配置；load 每次渲染重建，仅挂载执行一次
  useEffect(() => { void load() }, [])

  async function saveSkill() {
    if (!skillDraft) return
    setSkillErr("")
    const name = skillDraft.name.trim()
    if (!/^[\p{L}\p{N}_-]{1,32}$/u.test(name)) return setSkillErr("技能名称只能用中英文、数字、下划线或短横线，最多 32 个字")
    if (!skillDraft.content.trim()) return setSkillErr("技能说明不能为空")
    try {
      await api(`/api/skills/${encodeURIComponent(name)}`, { method: "PUT", body: JSON.stringify({ content: skillDraft.content }) })
      setSkillDraft(null); setSkillEditing(""); setSkillErr("")
      await load()
    } catch (e: any) { setSkillErr(e.message || "保存技能失败") }
  }

  async function removeSkill(name: string) {
    if (!(await uiConfirm({ title: `删除技能 ${name}？`, description: "删除后工作区智能体将不再加载这份技能说明。", confirmText: "删除", danger: true }))) return
    setSkillErr("")
    try {
      await api(`/api/skills/${encodeURIComponent(name)}`, { method: "DELETE" })
      if (skillEditing === name) { setSkillDraft(null); setSkillEditing("") }
      await load()
    } catch (e: any) { setSkillErr(e.message || "删除技能失败") }
  }

  function applyRoleTemplate(t: RoleTemplate) {
    setErr("")
    setDraft({
      name: t.name, emoji: t.emoji, description: t.description, category: t.category, tools: t.tools || [],
      system_prompt: `${t.system_prompt}\n\n处理任务时优先参考工作区技能：${(t.skills || []).join("、")}。`,
    })
    window.scrollTo({ top: 0, behavior: "smooth" })
  }

  async function toggleSkill(s: Skill) {
    if (skillBusy) return
    setSkillErr(""); setSkillNotice("")
    setSkillBusy(s.name)
    try {
      const next = !(s.enabled !== false)
      await api(`/api/skills/${encodeURIComponent(s.name)}/state`, { method: "PUT", body: JSON.stringify({ enabled: next }) })
      setSkills((list) => list.map((x) => x.name === s.name ? { ...x, enabled: next } : x))
      setSkillNotice(`已${next ? "启用" : "停用"}技能「${s.name}」，只影响当前工作区`)
    } catch (e: any) {
      setSkillErr(e.message || "保存技能状态失败")
    } finally {
      setSkillBusy("")
    }
  }

  async function importSkillFile(file?: File | null) {
    if (!file || skillImporting) return
    setSkillErr(""); setSkillNotice(""); setSkillImporting(true)
    try {
      const fd = new FormData()
      fd.append("file", file, file.name)
      const d = await api<{ name?: string; description?: string }>("/api/skills/import", { method: "POST", body: fd, timeoutMs: 60000 })
      setSkillNotice(`已导入技能「${d.name || file.name}」${d.description ? `：${d.description}` : ""}`)
      await load()
    } catch (e: any) {
      setSkillErr(e.message || "导入 SKILL.md 失败")
    } finally {
      setSkillImporting(false)
      if (skillFileRef.current) skillFileRef.current.value = ""
    }
  }

  function patchHook(i: number, p: Partial<Hook>) {
    setHookSaved(false); setHookDirty(true)
    setHooks((list) => list.map((h, idx) => (idx === i ? { ...h, ...p } : h)))
  }

  async function saveHooks() {
    setHookErr(""); setHookSaving(true)
    try {
      const payload = hooks.map((h) => ({
        event: h.event,
        match: h.event.startsWith("tool.") ? (h.match || "").trim() : "",
        command: h.command.trim(),
        timeout_seconds: Number(h.timeout_seconds) || 15,
      }))
      const d = await api<{ hooks: Hook[] }>("/api/hooks", { method: "PUT", body: JSON.stringify({ hooks: payload }) })
      setHooks(d.hooks || [])
      setHookSaved(true); setHookDirty(false)
    } catch (e: any) { setHookErr(e.message || "保存钩子失败") }
    finally { setHookSaving(false) }
  }

  async function savePlugin() {
    if (!pluginDraft) return
    setPluginErr("")
    const name = pluginDraft.name.trim()
    if (!/^[\p{L}\p{N}_-]{1,32}$/u.test(name)) return setPluginErr("插件名称只能用中英文、数字、下划线或短横线，最多 32 个字")
    if (!pluginDraft.code.trim()) return setPluginErr("插件代码不能为空")
    try {
      await api(`/api/plugins/${encodeURIComponent(name)}`, { method: "PUT", body: JSON.stringify({ code: pluginDraft.code }) })
      setPluginDraft(null); setPluginEditing(""); setPluginErr("")
      await load()
    } catch (e: any) { setPluginErr(e.message || "保存插件失败") }
  }

  async function removePlugin(name: string) {
    if (!(await uiConfirm({ title: `删除插件 ${name}？`, description: "删除后智能体任务将不再执行这个插件。", confirmText: "删除", danger: true }))) return
    setPluginErr("")
    try {
      await api(`/api/plugins/${encodeURIComponent(name)}`, { method: "DELETE" })
      if (pluginEditing === name) { setPluginDraft(null); setPluginEditing("") }
      await load()
    } catch (e: any) { setPluginErr(e.message || "删除插件失败") }
  }

  async function savePolicy() {
    setPolicyErr(""); setPolicySaved(false); setPolicySaving(true)
    const split = (t: string) => t.split("\n").map((x) => x.trim()).filter(Boolean)
    const payload: PolicyConfig = { allow: split(policyLines.allow), ask: split(policyLines.ask), deny: split(policyLines.deny) }
    try {
      const d = await api<{ policy: PolicyConfig }>("/api/policy", { method: "PUT", body: JSON.stringify({ policy: payload }) })
      const saved = d.policy || payload
      setPolicyLines({ allow: saved.allow.join("\n"), ask: saved.ask.join("\n"), deny: saved.deny.join("\n") })
      setPolicySaved(true)
    } catch (e: any) { setPolicyErr(e.message || "保存执行策略失败") }
    finally { setPolicySaving(false) }
  }

  async function saveSandbox() {
    if (!sandboxPolicy) return
    setSandboxErr(""); setSandboxSaved(false); setSandboxSaving(true)
    const payload: SandboxPolicy = {
      ...sandboxPolicy,
      allow_hosts: sandboxHosts.split("\n").map((x) => x.trim()).filter(Boolean),
      cpu_cores: Number(sandboxPolicy.cpu_cores) || 0,
      memory_mb: Math.round(Number(sandboxPolicy.memory_mb) || 0),
      pids: Math.round(Number(sandboxPolicy.pids) || 0),
      command_timeout_sec: Math.round(Number(sandboxPolicy.command_timeout_sec) || 0),
      disk_quota_mb: Math.round(Number(sandboxPolicy.disk_quota_mb) || 0),
    }
    try {
      const d = await api<SandboxResp>("/api/sandbox", { method: "PUT", body: JSON.stringify(payload) })
      setSandboxPolicy(d.policy)
      setSandboxHosts((d.policy.allow_hosts || []).join("\n"))
      setSandboxStatus(d.status || sandboxStatus)
      setSandboxSaved(true)
    } catch (e: any) { setSandboxErr(e.message || "保存沙箱策略失败") }
    finally { setSandboxSaving(false) }
  }

  async function refreshLSP(resetText = false) {
    try {
      const d = await api<{ config: unknown; detected: string[]; catalog?: LSPCatalogEntry[] }>("/api/lsp")
      if (resetText) setLspText(JSON.stringify(d.config || { servers: {} }, null, 2))
      setLspDetected(d.detected || [])
      setLspCatalog(d.catalog || [])
    } catch { /* LSP 配置加载失败不阻塞助手页 */ }
  }

  async function saveLSP() {
    setLspErr(""); setLspNotice(""); setLspSaved(false)
    let parsed: any
    try { parsed = JSON.parse(lspText || "{}") } catch { return setLspErr("JSON 格式不正确，请检查逗号、引号和括号") }
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return setLspErr("配置需要是一个 JSON 对象，例如 {\"servers\": {}}")
    if (parsed.servers === undefined) parsed.servers = {}
    setLspSaving(true)
    try {
      const d = await api<{ config: unknown }>("/api/lsp", { method: "PUT", body: JSON.stringify({ config: parsed }) })
      setLspText(JSON.stringify(d.config || parsed, null, 2))
      setLspSaved(true)
      setLspNotice("配置已保存，下次 LSP 调用生效")
      await refreshLSP(false)
    } catch (e: any) { setLspErr(e.message || "保存语言服务器配置失败") }
    finally { setLspSaving(false) }
  }

  async function installLSP(key: string) {
    if (lspBusyKey) return
    setLspBusyKey(key); setLspErr(""); setLspNotice("")
    try {
      const d = await api<{ ok?: boolean; installed?: boolean; message?: string; output?: string }>("/api/workspace/lsp/install", { method: "POST", body: JSON.stringify({ language: key }) })
      if (d.ok === false || d.installed === false) {
        setLspErr(d.message || "安装未完成，请按手动安装提示操作")
      } else {
        setLspNotice(d.message || "安装完成")
      }
      await refreshLSP(false)
    } catch (e: any) { setLspErr(e?.message || "安装失败，请按卡片中的手动安装提示操作") }
    finally { setLspBusyKey("") }
  }

  function fillInstalledLSP() {
    setLspErr(""); setLspNotice("")
    const installed = lspCatalog.filter((e) => e.installed)
    if (installed.length === 0) {
      setLspErr("当前还没有已安装的语言服务器，请先一键安装，或按卡片中的手动安装提示操作")
      return
    }
    let parsed: any = { servers: {} }
    try {
      const cur = JSON.parse(lspText || "{}")
      if (cur && typeof cur === "object" && !Array.isArray(cur)) parsed = cur
    } catch { /* 文本不是合法 JSON 时直接用推荐配置替换 */ }
    if (!parsed.servers || typeof parsed.servers !== "object" || Array.isArray(parsed.servers)) parsed.servers = {}
    for (const e of installed) {
      parsed.servers[e.server_name] = {
        command: e.config?.command || e.command,
        args: e.config?.args || e.args || [],
        language_id: e.config?.language_id || e.language_id,
        extensions: e.config?.extensions || e.extensions || [],
      }
    }
    setLspText(JSON.stringify(parsed, null, 2))
    setLspSaved(false)
    setLspNotice(`已填入 ${installed.length} 个已安装语言服务器的推荐配置，点击「保存 LSP 配置」后生效`)
  }

  function patchDraft(p: Partial<Draft>) {
    setDraft((d) => (d ? { ...d, ...p } : d))
  }

  async function save() {
    if (!draft) return
    setErr("")
    if (!draft.name.trim() || !draft.system_prompt.trim()) return setErr("名称和系统提示词要填")
    try {
      if (draft.id) {
        await api(`/api/assistants/${draft.id}`, { method: "PUT", body: JSON.stringify(draft) })
      } else {
        await api("/api/assistants", { method: "POST", body: JSON.stringify(draft) })
      }
      setDraft(null)
      await load()
    } catch (e: any) {
      setErr(e.message)
    }
  }

  async function del(id: string) {
    if (!(await uiConfirm({ title: "删除这个助手？", description: "删除后不可恢复，已用它开始的对话不受影响。", confirmText: "删除", danger: true }))) return
    try {
      await api(`/api/assistants/${id}`, { method: "DELETE" })
      await load()
    } catch (e: any) {
      setErr(e.message)
    }
  }

  const official = list.filter((a) => a.official)
  const mine = list.filter((a) => !a.official)

  function card(a: Assistant) {
    return (
      <div className="assist-card" key={a.id}>
        <div className="assist-top">
          <span className="assist-emoji">{a.emoji || "🤖"}</span>
          <div style={{ minWidth: 0 }}>
            <div className="assist-name">{a.name}{!a.official && a.category ? <span className="small muted"> · {a.category}</span> : null}</div>
            <div className="small muted">{a.official ? "官方预制" : "我自建的"}</div>
          </div>
        </div>
        <p className="assist-desc">{a.description || "（没有简介）"}</p>
        <div className="assist-actions">
          <button className="btn primary small" onClick={() => onUse({ id: a.id, name: a.name, emoji: a.emoji })}>用它开聊</button>
          {a.official ? (
            <button className="btn ghost small" onClick={() => setDraft({ name: a.name, emoji: a.emoji, description: a.description, system_prompt: a.system_prompt, category: a.category, tools: a.tools || [] })}>改一份我的</button>
          ) : (
            <>
              <button className="btn ghost small" onClick={() => setDraft({ id: a.id, name: a.name, emoji: a.emoji, description: a.description, system_prompt: a.system_prompt, category: a.category, tools: a.tools || [] })} title="编辑"><IconPencil size={14} /> 编辑</button>
              <button className="btn ghost small" onClick={() => del(a.id)} title="删除"><IconTrash size={14} /></button>
            </>
          )}
        </div>
      </div>
    )
  }

  return (
    <div className="page">
      <div className="page-col" style={{ maxWidth: 900 }}>
        <div className="row" style={{ justifyContent: "space-between", marginBottom: 4 }}>
          <h2 style={{ margin: 0 }}>助手与技能</h2>
          <button className="btn primary small" onClick={() => setDraft({ ...EMPTY })}>＋ 新建助手</button>
        </div>
        <p className="lead">每个助手有自己的系统提示词。选定一个助手开聊，它说话的方式和专注点就跟着变；工作区技能则会在智能体执行匹配任务时被加载。</p>
        {!draft && err && <div className="error-bar">{err}</div>}

        {draft && (
          <div className="card assist-form">
            <h3>{draft.id ? "编辑我的助手" : "新建我的助手"}</h3>
            <div className="row" style={{ marginBottom: 8 }}>
              <input className="input" style={{ width: 64, textAlign: "center" }} placeholder="图标" value={draft.emoji} onChange={(e) => patchDraft({ emoji: e.target.value })} title="一个 emoji，如 📚" />
              <input className="input" style={{ width: 180 }} placeholder="名称，如 周报润色" value={draft.name} onChange={(e) => patchDraft({ name: e.target.value })} />
              <input className="input" style={{ width: 110 }} placeholder="分类（可选）" value={draft.category} onChange={(e) => patchDraft({ category: e.target.value })} />
              <input className="input" style={{ flex: 1, minWidth: 200 }} placeholder="一句话简介" value={draft.description} onChange={(e) => patchDraft({ description: e.target.value })} />
            </div>
            <textarea className="input" style={{ width: "100%", minHeight: 110, lineHeight: 1.7, resize: "vertical" }} placeholder="系统提示词：告诉它你是谁、怎么回答、注意什么…" value={draft.system_prompt} onChange={(e) => patchDraft({ system_prompt: e.target.value })} />
            <div className="row" style={{ marginTop: 8 }}>
              <span className="small muted">可用工具：</span>
              {TOOL_OPTIONS.map(([k, label]) => {
                const on = (draft.tools || []).includes(k)
                return <button key={k} className={`chip ${on ? "on" : ""}`} onClick={() => patchDraft({ tools: on ? (draft.tools || []).filter((t) => t !== k) : [...(draft.tools || []), k] })}>{label}</button>
              })}
            </div>
            <div className="small muted" style={{ marginTop: 6 }}>勾了工具后，它回答前会先判断要不要查资料、翻你的文件或建提醒，再把结果写进回答。</div>
            {err && <div className="small" style={{ color: "var(--danger)", marginTop: 6 }}>{err}</div>}
            <div className="row" style={{ marginTop: 10 }}>
              <button className="btn primary small" onClick={save}>保存</button>
              <button className="btn ghost small" onClick={() => { setDraft(null); setErr("") }}>取消</button>
            </div>
          </div>
        )}

        <h3 className="assist-sec">官方预制</h3>
        <div className="assist-grid">{official.map(card)}</div>
        <h3 className="assist-sec">我自建的（{mine.length}）</h3>
        {mine.length === 0 ? <div className="small muted">还没有自建助手，点右上角「新建助手」。</div> : <div className="assist-grid">{mine.map(card)}</div>}

        {roleTemplates.length > 0 && (
          <>
            <h3 className="assist-sec">角色模板（{roleTemplates.length}）</h3>
            <p className="small muted" style={{ margin: "0 0 10px" }}>内置常用开发与写作角色，一键带入系统提示词和推荐技能；保存后会成为你自己的助手，可继续修改。</p>
            <div className="assist-grid role-template-grid">
              {roleTemplates.map((t) => (
                <article className="assist-card role-template-card" key={t.id}>
                  <div className="assist-top">
                    <span className="assist-emoji">{t.emoji}</span>
                    <div style={{ minWidth: 0 }}>
                      <div className="assist-name">{t.name}</div>
                      <div className="small muted">{t.category}</div>
                    </div>
                  </div>
                  <div className="assist-desc">{t.description}</div>
                  {t.skills && t.skills.length > 0 && <div className="role-skills">{t.skills.map((k) => <span className="badge" key={k}>{k}</span>)}</div>}
                  <div className="assist-actions">
                    <button type="button" className="btn small" onClick={() => applyRoleTemplate(t)}>用此角色创建助手</button>
                  </div>
                </article>
              ))}
            </div>
          </>
        )}

        <div className="row" style={{ justifyContent: "space-between", alignItems: "center", marginTop: 26, marginBottom: 4, flexWrap: "wrap", gap: 8 }}>
          <h3 style={{ margin: 0 }}>工作区技能（{skills.length}）</h3>
          <div className="row" style={{ gap: 8 }}>
            <button type="button" className="btn small" disabled={skillImporting} onClick={() => skillFileRef.current?.click()}><Upload size={14} /> {skillImporting ? "导入中…" : "导入 SKILL.md"}</button>
            <input ref={skillFileRef} type="file" accept=".md,text/markdown,text/plain" hidden onChange={(e) => void importSkillFile(e.target.files?.[0])} aria-label="导入 Agent Skills 标准 SKILL.md" />
            <button type="button" className="btn small" onClick={() => { setSkillEditing(""); setSkillErr(""); setSkillNotice(""); setSkillDraft({ name: "", content: "---\nname: my-skill\ndescription: 一句话说明这个技能适合什么任务\n---\n\n# 技能名称\n\n## 执行步骤\n1. …\n" }) }}>＋ 新建技能</button>
          </div>
        </div>
        <p className="small muted" style={{ margin: "0 0 10px" }}>技能放在当前工作区 <code>skills/&lt;名字&gt;/SKILL.md</code>，支持启用 / 停用；在项目工作区里操作只影响该项目，不会串到其它项目。也可以导入遵循 Agent Skills 规范（带 YAML frontmatter 的 <code>SKILL.md</code>）的技能包文件。</p>
        {skillNotice && <div className="spec-notice" role="status" style={{ marginBottom: 10 }}>{skillNotice}</div>}
        {skillErr && !skillDraft && <div className="error-bar">{skillErr}</div>}
        {skillDraft && (
          <div className="card assist-form">
            <h3>{skillEditing ? `编辑技能：${skillEditing}` : "新建工作区技能"}</h3>
            <input className="input" style={{ width: "100%", marginBottom: 8 }} placeholder="技能名称，如：weekly-report（中英文、数字、_ 或 -）" value={skillDraft.name} disabled={!!skillEditing} onChange={(e) => setSkillDraft({ ...skillDraft, name: e.target.value })} />
            <textarea className="input" style={{ width: "100%", minHeight: 180, lineHeight: 1.7, resize: "vertical", fontFamily: "var(--mono)", fontSize: 12.5 }} placeholder="SKILL.md 内容" value={skillDraft.content} onChange={(e) => setSkillDraft({ ...skillDraft, content: e.target.value })} />
            {skillErr && <div className="small" style={{ color: "var(--danger)", marginTop: 6 }}>{skillErr}</div>}
            <div className="row" style={{ marginTop: 10 }}>
              <button className="btn primary small" onClick={() => void saveSkill()}>保存技能</button>
              <button className="btn ghost small" onClick={() => { setSkillDraft(null); setSkillEditing(""); setSkillErr("") }}>取消</button>
            </div>
          </div>
        )}
        {skills.length === 0 && !skillDraft && <div className="small muted">还没有工作区技能。点右上角「新建技能」，工作区智能体就能在下次任务里使用。</div>}
        {skills.map((s) => {
          const enabled = s.enabled !== false
          const sourceLabel = s.source === "builtin" ? "内置" : s.source === "plugin" ? `插件${s.plugin ? ` ${s.plugin}` : ""}` : "工作区"
          return (
            <div className={`mem-item skill-item ${enabled ? "" : "skill-off"}`} key={s.name}>
              <span className="badge accent">{s.name}</span>
              <span className="txt small" style={{ minWidth: 0 }}>
                {s.description || "（没有描述）"}
                <span className="muted"> · {sourceLabel}{s.source !== "plugin" ? ` · ${s.path}` : ""}</span>
                {!enabled && <span className="badge" style={{ marginLeft: 6 }}>已停用</span>}
              </span>
              <button type="button" className="x act" disabled={skillBusy === s.name} aria-pressed={enabled} onClick={() => void toggleSkill(s)} title={enabled ? "在当前工作区停用这份技能" : "在当前工作区启用这份技能"}>{skillBusy === s.name ? "…" : enabled ? "停用" : "启用"}</button>
              <button className="x act" onClick={() => { setSkillEditing(s.name); setSkillErr(""); setSkillNotice(""); setSkillDraft({ name: s.name, content: s.content || "" }); window.scrollTo({ top: 0, behavior: "smooth" }) }} title="编辑技能">编辑</button>
              <button className="x" onClick={() => void removeSkill(s.name)} title="删除技能"><IconTrash size={15} /></button>
            </div>
          )
        })}

        <div className="row" style={{ justifyContent: "space-between", alignItems: "center", marginTop: 26, marginBottom: 4 }}>
          <h3 style={{ margin: 0 }}>工作区插件（{plugins.length}）</h3>
          <button className="btn small" onClick={() => { setPluginEditing(""); setPluginErr(""); setPluginDraft({ name: "", code: PLUGIN_TEMPLATE }) }}>＋ 新建插件</button>
        </div>
        <p className="small muted" style={{ margin: "0 0 10px" }}>
          Python 插件放在 <code>.badseed/plugins/&lt;名字&gt;.py</code>，在任务关键节点运行（先规划只读模式不执行）。定义 <code>handle(event, ctx)</code> 或 <code>task_start / tool_before / tool_after / task_complete</code> 中的一个函数；<code>ctx</code> 里有 <code>event</code>、<code>tool</code>、<code>args</code>、<code>result</code>、<code>task_id</code>、<code>workspace</code>。返回字符串或 <code>&#123;&quot;block&quot;: true, &quot;message&quot;: &quot;原因&quot;, &quot;output&quot;: &quot;说明&quot;&#125;</code>；<code>tool.before</code> 返回 block 会阻止这次工具调用。
        </p>
        {pluginErr && !pluginDraft && <div className="error-bar">{pluginErr}</div>}
        {pluginDraft && (
          <div className="card assist-form">
            <h3>{pluginEditing ? `编辑插件：${pluginEditing}` : "新建工作区插件"}</h3>
            <input className="input" style={{ width: "100%", marginBottom: 8 }} placeholder="插件名称，如：change-logger（中英文、数字、_ 或 -）" value={pluginDraft.name} disabled={!!pluginEditing} onChange={(e) => setPluginDraft({ ...pluginDraft, name: e.target.value })} />
            <textarea className="input" style={{ width: "100%", minHeight: 190, lineHeight: 1.65, resize: "vertical", fontFamily: "var(--mono)", fontSize: 12.5 }} spellCheck={false} placeholder="Python 插件代码" value={pluginDraft.code} onChange={(e) => setPluginDraft({ ...pluginDraft, code: e.target.value })} />
            {pluginErr && <div className="small" style={{ color: "var(--danger)", marginTop: 6 }}>{pluginErr}</div>}
            <div className="row" style={{ marginTop: 10 }}>
              <button className="btn primary small" onClick={() => void savePlugin()}>保存插件</button>
              <button className="btn ghost small" onClick={() => { setPluginDraft(null); setPluginEditing(""); setPluginErr("") }}>取消</button>
            </div>
          </div>
        )}
        {plugins.length === 0 && !pluginDraft && <div className="small muted">还没有工作区插件。点右上角「新建插件」，或先把 shell 钩子用好。</div>}
        {plugins.map((p) => (
          <div className="mem-item" key={p.name}>
            <span className="badge accent">{p.name}</span>
            <span className="txt small" style={{ minWidth: 0 }}>{p.events.join("、") || "未识别到处理函数"}</span>
            <button className="x act" onClick={() => { setPluginEditing(p.name); setPluginErr(""); setPluginDraft({ name: p.name, code: p.code || "" }); window.scrollTo({ top: 0, behavior: "smooth" }) }} title="编辑插件">编辑</button>
            <button className="x" onClick={() => void removePlugin(p.name)} title="删除插件"><IconTrash size={15} /></button>
          </div>
        ))}

        <div className="row" style={{ justifyContent: "space-between", alignItems: "center", marginTop: 26, marginBottom: 4 }}>
          <h3 style={{ margin: 0 }}>工作区钩子（{hooks.length}）</h3>
          <button className="btn small" onClick={() => { setHookSaved(false); setHookDirty(true); setHookErr(""); setHooks([...hooks, { event: "tool.after", match: "write|edit|apply_patch", command: "", timeout_seconds: 15 }]) }}>＋ 添加钩子</button>
        </div>
        <p className="small muted" style={{ margin: "0 0 10px" }}>
          在智能体任务的关键节点自动运行一条 shell 命令（在工作区根目录执行），可用来做自动格式化、检查或通知。可用环境变量：<code>BADSEED_HOOK_EVENT</code>、<code>BADSEED_HOOK_TOOL</code>、<code>BADSEED_HOOK_ARGS</code>、<code>BADSEED_HOOK_RESULT</code>。<code>tool.before</code> 钩子以非零退出码结束时会阻止这次工具调用；「先规划（只读）」模式不执行任何钩子。
        </p>
        {hookErr && <div className="error-bar">{hookErr}</div>}
        {hooks.length === 0 && <div className="small muted">还没有工作区钩子。点右上角「添加钩子」，智能体下次执行任务时就会触发。</div>}
        {hooks.map((h, i) => (
          <div className="hook-row" key={i}>
            <select className="input" value={h.event} onChange={(e) => patchHook(i, { event: e.target.value })} title="触发事件">
              {HOOK_EVENTS.map(([v, label]) => <option key={v} value={v}>{label}（{v}）</option>)}
            </select>
            <input className="input" placeholder={h.event.startsWith("tool.") ? "工具名正则，留空表示全部" : "仅工具事件可用"} value={h.match || ""} disabled={!h.event.startsWith("tool.")} onChange={(e) => patchHook(i, { match: e.target.value })} title="匹配的工具名（正则）" />
            <input className="input" placeholder="要执行的命令，例如 gofmt -w ." value={h.command} onChange={(e) => patchHook(i, { command: e.target.value })} title="钩子命令" />
            <input className="input" type="number" min={1} max={120} value={h.timeout_seconds || 15} onChange={(e) => patchHook(i, { timeout_seconds: Number(e.target.value) || 15 })} title="超时秒数（最大 120）" />
            <button className="x" onClick={() => { setHookSaved(false); setHookDirty(true); setHooks(hooks.filter((_, idx) => idx !== i)) }} title="删除钩子"><IconTrash size={15} /></button>
          </div>
        ))}
        {(hooks.length > 0 || hookDirty || hookSaved) && (
          <div className="row" style={{ marginTop: 10, alignItems: "center" }}>
            <button className="btn primary small" disabled={hookSaving} onClick={() => void saveHooks()}>{hookSaving ? "保存中…" : "保存钩子"}</button>
            {hookSaved && <span className="small" style={{ color: "var(--ok)" }}>已保存，下次任务生效</span>}
          </div>
        )}

        <div className="row" style={{ justifyContent: "space-between", alignItems: "center", marginTop: 26, marginBottom: 4 }}>
          <h3 style={{ margin: 0 }}>命令执行策略</h3>
          <span className="small muted">优先级：拒绝 → 需确认 → 放行 → 权限模式默认</span>
        </div>
        <p className="small muted" style={{ margin: "0 0 10px" }}>
          控制智能体执行 shell 命令时的安全边界：每行一条正则，按 bash 语法树匹配完整命令与每个简单命令（含管道、复合语句、<code>$(...)</code> / 反引号嵌套）。<code>deny</code> 一律阻止；<code>ask</code> 即使自动模式也会请求确认，记住时只记住该条命令；<code>allow</code> 在确认模式下可免确认（重定向、子 shell、控制结构、动态命令名与解析失败不会自动放行；<code>bash script.sh</code>、<code>source</code>、<code>eval</code> 默认请求确认）。内置规则始终生效。
        </p>
        {policyErr && <div className="error-bar">{policyErr}</div>}
        <div style={{ display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(220px, 1fr))", gap: 10 }}>
          <label className="small" style={{ display: "grid", gap: 6 }}>
            <span><strong>拒绝（deny）</strong> <span className="muted">· 自定义 {policyLines.deny.split("\n").filter((x) => x.trim()).length} 条</span></span>
            <textarea className="input" style={{ width: "100%", minHeight: 96, lineHeight: 1.6, resize: "vertical", fontFamily: "var(--mono)", fontSize: 12.5 }} spellCheck={false} placeholder="例如：^docker\s+rm" value={policyLines.deny} onChange={(e) => { setPolicySaved(false); setPolicyLines({ ...policyLines, deny: e.target.value }) }} />
          </label>
          <label className="small" style={{ display: "grid", gap: 6 }}>
            <span><strong>需确认（ask）</strong> <span className="muted">· 自定义 {policyLines.ask.split("\n").filter((x) => x.trim()).length} 条</span></span>
            <textarea className="input" style={{ width: "100%", minHeight: 96, lineHeight: 1.6, resize: "vertical", fontFamily: "var(--mono)", fontSize: 12.5 }} spellCheck={false} placeholder="例如：^npm\s+run\s+deploy" value={policyLines.ask} onChange={(e) => { setPolicySaved(false); setPolicyLines({ ...policyLines, ask: e.target.value }) }} />
          </label>
          <label className="small" style={{ display: "grid", gap: 6 }}>
            <span><strong>放行（allow）</strong> <span className="muted">· 自定义 {policyLines.allow.split("\n").filter((x) => x.trim()).length} 条</span></span>
            <textarea className="input" style={{ width: "100%", minHeight: 96, lineHeight: 1.6, resize: "vertical", fontFamily: "var(--mono)", fontSize: 12.5 }} spellCheck={false} placeholder="例如：^go\s+test\b" value={policyLines.allow} onChange={(e) => { setPolicySaved(false); setPolicyLines({ ...policyLines, allow: e.target.value }) }} />
          </label>
        </div>
        <div className="row" style={{ marginTop: 10, alignItems: "center" }}>
          <button className="btn primary small" disabled={policySaving} onClick={() => void savePolicy()}>{policySaving ? "保存中…" : "保存执行策略"}</button>
          {policySaved && <span className="small" style={{ color: "var(--ok)" }}>已保存，下次命令执行生效</span>}
        </div>
        <details style={{ marginTop: 8 }}>
          <summary className="small muted" style={{ cursor: "pointer" }}>查看内置规则（拒绝 {builtinPolicy.deny.length} 条 / 需确认 {builtinPolicy.ask.length} 条 / 放行 {builtinPolicy.allow.length} 条）</summary>
          <div style={{ display: "grid", gap: 8, marginTop: 8 }}>
            {([["内置拒绝 deny", builtinPolicy.deny], ["内置需确认 ask", builtinPolicy.ask], ["内置放行 allow", builtinPolicy.allow]] as [string, string[]][]).map(([label, list]) => (
              <div key={label}>
                <div className="small" style={{ fontWeight: 600, marginBottom: 3 }}>{label}</div>
                <pre style={{ margin: 0, padding: 8, background: "var(--bg-soft)", borderRadius: 8, fontSize: 11.5, lineHeight: 1.55, whiteSpace: "pre-wrap", wordBreak: "break-all", fontFamily: "var(--mono)" }}>{list.join("\n")}</pre>
              </div>
            ))}
          </div>
        </details>

        <div className="row" style={{ justifyContent: "space-between", alignItems: "center", marginTop: 26, marginBottom: 4 }}>
          <h3 style={{ margin: 0 }}>沙箱与资源限制</h3>
          <span className="small muted">工作区级策略，保存后对后续命令、终端与智能体工具生效</span>
        </div>
        <p className="small muted" style={{ margin: "0 0 10px" }}>
          控制命令与终端的联网方式和资源上限：<strong>允许联网</strong>保持默认；<strong>断网严格模式</strong>在独立网络命名空间内运行（不能访问外网、本机服务或宿主机端口）；<strong>白名单代理</strong>只放行下面列出的开发源，HTTP/HTTPS 流量经内置白名单代理校验并拒绝内网地址。资源限制通过 systemd 委派的 cgroup v2 生效，超限会终止进程并给出原因；磁盘配额同时约束智能体写入、上传与命令产物。
        </p>
        {sandboxErr && <div className="error-bar">{sandboxErr}</div>}
        {sandboxPolicy && (
          <div style={{ display: "grid", gap: 12 }}>
            <div style={{ display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(220px, 1fr))", gap: 10 }}>
              <label className="small" style={{ display: "grid", gap: 6 }}>
                <span><strong>网络模式</strong></span>
                <select className="input" value={sandboxPolicy.network} onChange={(e) => { setSandboxSaved(false); setSandboxPolicy({ ...sandboxPolicy, network: e.target.value }) }} aria-label="沙箱网络模式">
                  <option value="allow">允许联网（默认）</option>
                  <option value="offline">断网严格模式</option>
                  <option value="proxy">白名单代理</option>
                </select>
              </label>
              <label className="small" style={{ display: "grid", gap: 6 }}>
                <span><strong>CPU 上限（核，0=不限）</strong></span>
                <input className="input" type="number" min={0} max={64} step={0.25} value={sandboxPolicy.cpu_cores} onChange={(e) => { setSandboxSaved(false); setSandboxPolicy({ ...sandboxPolicy, cpu_cores: Number(e.target.value) }) }} />
              </label>
              <label className="small" style={{ display: "grid", gap: 6 }}>
                <span><strong>内存上限（MB，0=不限，最小 64）</strong></span>
                <input className="input" type="number" min={0} max={65536} step={64} value={sandboxPolicy.memory_mb} onChange={(e) => { setSandboxSaved(false); setSandboxPolicy({ ...sandboxPolicy, memory_mb: Number(e.target.value) }) }} />
              </label>
              <label className="small" style={{ display: "grid", gap: 6 }}>
                <span><strong>进程/线程上限（0=不限，最小 32）</strong></span>
                <input className="input" type="number" min={0} max={8192} step={32} value={sandboxPolicy.pids} onChange={(e) => { setSandboxSaved(false); setSandboxPolicy({ ...sandboxPolicy, pids: Number(e.target.value) }) }} />
              </label>
              <label className="small" style={{ display: "grid", gap: 6 }}>
                <span><strong>单命令时长上限（秒，0=沿用默认）</strong></span>
                <input className="input" type="number" min={0} max={3600} step={10} value={sandboxPolicy.command_timeout_sec} onChange={(e) => { setSandboxSaved(false); setSandboxPolicy({ ...sandboxPolicy, command_timeout_sec: Number(e.target.value) }) }} />
              </label>
              <label className="small" style={{ display: "grid", gap: 6 }}>
                <span><strong>工作区磁盘配额（MB，0=不限，最小 16）</strong></span>
                <input className="input" type="number" min={0} max={102400} step={16} value={sandboxPolicy.disk_quota_mb} onChange={(e) => { setSandboxSaved(false); setSandboxPolicy({ ...sandboxPolicy, disk_quota_mb: Number(e.target.value) }) }} />
              </label>
            </div>
            {sandboxPolicy.network === "proxy" && (
              <div style={{ display: "grid", gap: 6 }}>
                <div className="small"><strong>白名单域名</strong> <span className="muted">· 每行一条，支持 <code>域名</code>、<code>*.域名</code>、<code>域名:端口</code>；不写端口只放行 80/443</span></div>
                <textarea className="input" style={{ width: "100%", minHeight: 110, lineHeight: 1.6, resize: "vertical", fontFamily: "var(--mono)", fontSize: 12.5 }} spellCheck={false} value={sandboxHosts} onChange={(e) => { setSandboxSaved(false); setSandboxHosts(e.target.value) }} placeholder={"registry.npmjs.org\npypi.org"} />
                {sandboxPresets.length > 0 && (
                  <div className="row" style={{ flexWrap: "wrap", gap: 6 }}>
                    <button type="button" className="btn ghost small" onClick={() => { setSandboxSaved(false); setSandboxHosts(sandboxPresets.join("\n")) }}>填入常用开发源</button>
                    <button type="button" className="btn ghost small" onClick={() => { setSandboxSaved(false); setSandboxHosts("") }}>清空白名单</button>
                  </div>
                )}
                <div className="small muted">白名单模式需要宿主机安装 socat；沙箱内只能通过代理访问白名单域名，直接填写的 IP 或内网地址会被拒绝。</div>
              </div>
            )}
            {sandboxStatus && (
              <div className="small" style={{ display: "grid", gap: 4, padding: "10px 12px", borderRadius: 10, background: "var(--bg-soft)" }}>
                <div>命令沙箱：<strong>{sandboxStatus.sandbox ? "bubblewrap 已启用" : "不可用（严格模式下拒绝执行）"}</strong>{sandboxStatus.strict ? " · 严格模式" : ""} <span className="muted">（{sandboxStatus.sandbox_mode}）</span></div>
                <div>资源限制（cgroup v2）：<strong>{sandboxStatus.cgroup.available ? "可用" : "不可用"}</strong>{!sandboxStatus.cgroup.available && sandboxStatus.cgroup.reason ? <span className="muted"> · {sandboxStatus.cgroup.reason}</span> : null}</div>
                <div>白名单代理：<strong>{sandboxStatus.proxy.available && sandboxStatus.proxy.socat ? "可用" : "不可用"}</strong>{(!sandboxStatus.proxy.available || !sandboxStatus.proxy.socat) && sandboxStatus.proxy.reason ? <span className="muted"> · {sandboxStatus.proxy.reason}</span> : null}</div>
                <div className="muted">断网或白名单模式下，终端进程在独立网络命名空间内运行，宿主机无法访问其本地监听端口，因此「实时预览」会被禁用。</div>
              </div>
            )}
            <div className="row" style={{ alignItems: "center" }}>
              <button className="btn primary small" disabled={sandboxSaving} onClick={() => void saveSandbox()}>{sandboxSaving ? "保存中…" : "保存沙箱与资源策略"}</button>
              {sandboxSaved && <span className="small" style={{ color: "var(--ok)" }}>已保存，下次命令/终端/任务生效</span>}
            </div>
          </div>
        )}

        <div className="row" style={{ justifyContent: "space-between", alignItems: "center", marginTop: 26, marginBottom: 4, flexWrap: "wrap", gap: 8 }}>
          <h3 style={{ margin: 0 }}>语言服务器（LSP）</h3>
          <span className="small muted">{lspDetected.length > 0 ? `已检测到：${lspDetected.join("、")}` : "当前环境未检测到语言服务器"}</span>
        </div>
        <p className="small muted" style={{ margin: "0 0 10px", lineHeight: 1.7 }}>
          安装语言服务器后，智能体的 <code>lsp</code> 工具可以做诊断（带缓存）、悬停、跳转定义、引用（支持批量）、补全、工作区符号搜索、文档大纲、语义重命名与代码操作；<code>format</code> 也会优先使用它返回的 edits 格式化。已安装的服务器会自动探测，无需手动配置；需要固定参数时再写入配置。
        </p>
        {lspCatalog.length > 0 && (
          <div style={{ display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(240px, 1fr))", gap: 10, marginBottom: 12 }}>
            {lspCatalog.map((e) => (
              <div key={e.key} style={{ border: "1px solid var(--line)", borderRadius: 12, padding: "12px 14px", background: e.installed ? "var(--bg-soft)" : "var(--panel)", display: "grid", gap: 6, alignContent: "start" }}>
                <div className="row" style={{ justifyContent: "space-between", alignItems: "center", gap: 8 }}>
                  <strong style={{ fontSize: 14 }}>{e.name}</strong>
                  <span className="small" style={{ color: e.installed ? "var(--ok)" : "var(--danger)", whiteSpace: "nowrap" }}>{e.installed ? "已安装" : "未安装"}</span>
                </div>
                <div className="small muted" style={{ lineHeight: 1.6 }}>
                  命令：<code>{e.command}</code>{e.extensions?.length ? ` · 支持 ${e.extensions.join(" ")}` : ""}
                </div>
                {e.installed ? (
                  <div className="small muted" style={{ wordBreak: "break-all" }} title={e.path}>{e.path}</div>
                ) : (
                  <>
                    <div className="small muted" style={{ lineHeight: 1.6 }}>手动安装：<code style={{ whiteSpace: "pre-wrap", wordBreak: "break-word" }}>{e.install_hint}</code></div>
                    <div>
                      <button type="button" className="btn ghost small" disabled={!!lspBusyKey || !e.installable} onClick={() => void installLSP(e.key)} title={e.installable ? `一键安装 ${e.name}` : "当前机器缺少对应的包管理器，请按手动安装提示操作"}>
                        {lspBusyKey === e.key ? "安装中…" : e.installable ? "一键安装" : "需手动安装"}
                      </button>
                    </div>
                  </>
                )}
              </div>
            ))}
          </div>
        )}
        <div className="row" style={{ flexWrap: "wrap", gap: 8, alignItems: "center", marginBottom: 8 }}>
          <button type="button" className="btn ghost small" onClick={fillInstalledLSP}>填入已安装项配置</button>
          <button className="btn primary small" disabled={lspSaving} onClick={() => void saveLSP()}>{lspSaving ? "保存中…" : "保存 LSP 配置"}</button>
          {lspSaved && <span className="small" style={{ color: "var(--ok)" }}>已保存，下次工具调用生效</span>}
        </div>
        {lspErr && <div className="error-bar" style={{ marginBottom: 8 }}>{lspErr}</div>}
        {lspNotice && <div className="small" style={{ color: "var(--ok)", marginBottom: 8 }}>{lspNotice}</div>}
        <details style={{ marginTop: 4 }}>
          <summary className="small muted" style={{ cursor: "pointer", marginBottom: 8 }}>高级：直接编辑 .badseed/lsp.json</summary>
          <textarea className="input" style={{ width: "100%", minHeight: 130, lineHeight: 1.6, resize: "vertical", fontFamily: "var(--mono)", fontSize: 12.5 }} spellCheck={false} value={lspText} onChange={(e) => { setLspText(e.target.value); setLspSaved(false); setLspNotice("") }} placeholder={'{\n  "servers": {\n    "gopls": { "command": "gopls", "args": ["serve"], "extensions": [".go"] }\n  }\n}'} />
        </details>
      </div>
    </div>
  )
}
