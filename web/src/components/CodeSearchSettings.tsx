import { useEffect, useState } from "react"
import { api } from "../api"

type Props = {
  models: { id: string; name: string; base_url: string; key_hint: string; model: string }[]
}

type SettingsView = {
  enabled: boolean
  user_model_id: string
  embedding_model: string
  effective: boolean
  reason: string
  mode: string
  stats: { total: number; embedded: number; pending: number }
  user_model?: { id: string; name: string; base_url: string; model: string; key_hint: string }
}

/** 语义搜索（兼容代码与知识库）：默认本地关键词检索；开启后用用户自带的 embedding 模型做混合检索。 */
export function CodeSearchSettings({ models }: Props) {
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [embedding, setEmbedding] = useState(false)
  const [testing, setTesting] = useState(false)
  const [msg, setMsg] = useState("")
  const [err, setErr] = useState("")
  const [enabled, setEnabled] = useState(false)
  const [modelId, setModelId] = useState("")
  const [embedModel, setEmbedModel] = useState("")
  const [view, setView] = useState<SettingsView | null>(null)

  const apply = (v: SettingsView) => {
    setView(v)
    setEnabled(v.enabled)
    setModelId(v.user_model_id || "")
    setEmbedModel(v.embedding_model || "")
  }

  useEffect(() => {
    let alive = true
    ;(async () => {
      try {
        const d = await api<{ settings: SettingsView }>("/api/code-index/settings", { noRetry: true })
        if (alive) apply(d.settings)
      } catch (e) {
        if (alive) setErr(e instanceof Error ? e.message : "读取代码搜索设置失败")
      } finally {
        if (alive) setLoading(false)
      }
    })()
    return () => { alive = false }
  }, [])

  // 首次加载后若已有模型来源但没有选择，默认选中第一个，减少一次点击。
  useEffect(() => {
    if (!loading && !modelId && models.length > 0) setModelId(models[0].id)
  }, [loading, models, modelId])

  const save = async (silent = false) => {
    setSaving(true)
    setErr("")
    if (!silent) setMsg("")
    try {
      const d = await api<{ ok: boolean; settings: SettingsView }>("/api/code-index/settings", {
        method: "PUT",
        body: JSON.stringify({ enabled, user_model_id: modelId, embedding_model: embedModel.trim() }),
      })
      apply(d.settings)
      if (!silent) setMsg(enabled ? "已保存：向量检索已开启" : "已保存：当前只用本地关键词检索")
      return d.settings
    } catch (e) {
      const text = e instanceof Error ? e.message : "保存代码搜索设置失败"
      setErr(text)
      throw e
    } finally {
      setSaving(false)
    }
  }

  const testConn = async () => {
    setTesting(true)
    setErr("")
    setMsg("")
    try {
      // 测试的是已保存配置；先保存当前表单，避免改了模型名却测到旧配置。
      const saved = await save(true)
      if (!saved.effective) {
        setErr(saved.reason || "请先开启并填写 embedding 模型名称")
        return
      }
      const d = await api<{ ok: boolean; dim: number; ms: number; model: string }>("/api/code-index/embedding/test", { method: "POST", timeoutMs: 50000 })
      setMsg(`向量接口可用：${d.model}，维度 ${d.dim}，耗时 ${d.ms} ms`)
    } catch (e) {
      setErr(e instanceof Error ? e.message : "向量接口测试失败")
    } finally {
      setTesting(false)
    }
  }

  const runEmbed = async () => {
    setEmbedding(true)
    setErr("")
    setMsg("")
    try {
      const d = await api<{ ok: boolean; report: { embedded: number; pending: number; total: number; batches: number; duration_ms: number }; stats: { total: number; embedded: number; pending: number } }>("/api/code-index/embed", {
        method: "POST",
        body: JSON.stringify({ limit: 128 }),
        timeoutMs: 200000,
      })
      setView((v) => (v ? { ...v, stats: d.stats } : v))
      if (d.report.embedded === 0 && d.stats.pending === 0) {
        setMsg(`向量已是最新：${d.stats.embedded}/${d.stats.total} 个代码块已向量化`)
      } else {
        setMsg(`本次生成 ${d.report.embedded} 个代码块向量（${d.report.batches} 批，${d.report.duration_ms} ms）；已向量化 ${d.stats.embedded}/${d.stats.total}，剩余 ${d.stats.pending}`)
      }
    } catch (e) {
      setErr(e instanceof Error ? e.message : "生成代码向量失败")
    } finally {
      setEmbedding(false)
    }
  }

  const stats = view?.stats
  const hasModels = models.length > 0
  const pending = stats?.pending ?? 0

  return (
    <div className="cap-block" style={{ marginTop: 16, borderTop: "1px solid var(--line, rgba(127,127,127,.2))", paddingTop: 14 }}>
      <div className="row" style={{ justifyContent: "space-between", gap: 8 }}>
        <b className="small">语义搜索（代码与资料库）</b>
        <span className={`badge ${view?.effective ? "accent" : ""}`}>
          {loading ? "加载中…" : view?.effective ? "关键词 + 向量混合" : "本地关键词（FTS5）"}
        </span>
      </div>
      <p className="small muted" style={{ margin: "6px 0 10px" }}>
        智能体用 codeindex 查代码、或在资料库里检索资料/笔记/记忆时，默认只做本地 FTS5 关键词检索（中文也能搜，不联网）。开启后复用你已保存的模型来源调用 /embeddings，为代码块与知识片段生成向量，把文本发给下面这个模型地址；关闭或调用失败会自动退回关键词检索，不会上传到平台。资料库里的「生成语义向量」按钮也复用这份配置。
      </p>
      {loading ? (
        <div className="small muted">正在读取设置…</div>
      ) : (
        <>
          <div className="row" style={{ alignItems: "center", gap: 10, marginBottom: 8, flexWrap: "wrap" }}>
            <label className="small" style={{ display: "inline-flex", alignItems: "center", gap: 6, cursor: "pointer" }}>
              <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
              开启向量检索（BYOK）
            </label>
            {stats && (
              <span className="small muted">
                索引 {stats.total} 个代码块 · 已向量化 {stats.embedded} · 待处理 {stats.pending}
              </span>
            )}
          </div>
          <div className="row" style={{ marginBottom: 8, flexWrap: "wrap" }}>
            <select className="input" style={{ flex: "1 1 210px", minWidth: 180 }} value={modelId} onChange={(e) => setModelId(e.target.value)} disabled={!hasModels || !enabled}>
              <option value="">{hasModels ? "选择模型来源（复用其接口地址与 Key）" : "还没有模型来源，请先到「模型」标签添加"}</option>
              {models.map((m) => (
                <option key={m.id} value={m.id}>{m.name} · {m.base_url}</option>
              ))}
            </select>
            <input
              className="input"
              style={{ flex: "1 1 190px", minWidth: 170 }}
              placeholder="embedding 模型名，如 text-embedding-v3 或 bge-m3"
              value={embedModel}
              onChange={(e) => setEmbedModel(e.target.value)}
              disabled={!enabled}
            />
          </div>
          <div className="row" style={{ flexWrap: "wrap" }}>
            <button className="btn primary small" onClick={() => void save().catch(() => {})} disabled={saving || embedding}>
              {saving ? "保存中…" : "保存设置"}
            </button>
            <button className="btn small" onClick={() => void testConn()} disabled={testing || saving || embedding || !hasModels} title="先保存当前表单，再用已保存配置真实请求一次 embedding">
              {testing ? "测试中…" : "测试向量接口"}
            </button>
            <button className="btn small" onClick={() => void runEmbed()} disabled={embedding || saving || testing || !view?.effective} title={view?.effective ? "为尚未向量化的代码块生成向量，每次最多处理 128 块" : "先开启并保存向量配置"}>
              {embedding ? "生成向量中…" : pending > 0 ? `继续生成向量（剩余 ${pending}）` : "生成 / 更新向量"}
            </button>
          </div>
          {view?.reason && enabled && !view.effective && (
            <div className="small" style={{ color: "var(--danger)", marginTop: 8 }}>{view.reason}</div>
          )}
          {err && <div className="small" style={{ color: "var(--danger)", marginTop: 8 }}>{err}</div>}
          {msg && <div className="small" style={{ color: "var(--ok)", marginTop: 8 }}>{msg}</div>}
          {view && !enabled && (
            <div className="small muted" style={{ marginTop: 8 }}>当前只做本地关键词检索，不会向任何外部地址发送代码。</div>
          )}
          {view && enabled && view.effective && pending > 0 && (
            <div className="small muted" style={{ marginTop: 8 }}>已有 {stats?.embedded ?? 0} 个代码块可用于混合检索；其余 {pending} 个待向量化，点「继续生成向量」补齐后自然语言检索效果更好。</div>
          )}
        </>
      )}
    </div>
  )
}
