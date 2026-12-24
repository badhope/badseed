import { useMemo, useState } from "react"
import { ArrowRight, FileText, RefreshCw, Download, NotebookPen } from "lucide-react"
import { api } from "../api"
import { useAsyncResource } from "../hooks/useAsyncResource"
import { EmptyState, ErrorState, PageSkeleton } from "../components/PageState"
import { copyText, fmtSize } from "../utils"

type WFile = { path: string; name: string; is_dir: boolean; size: number; mod_time: number; preview?: boolean; ext?: string }

export function Artifacts({ onOpenWorkspace, onContinueChat }: { onOpenWorkspace?: () => void; onContinueChat?: (prompt: string) => void }) {
  const [noteBusy, setNoteBusy] = useState("")
  const [msg, setMsg] = useState("")
  const res = useAsyncResource(async (signal) => {
    const d = await api<{ files: WFile[] }>("/api/workspace/files", { signal })
    return d.files || []
  }, [])

  const files = useMemo(
    () => (res.data || [])
      .filter((f) => !f.is_dir && !f.path.split("/").some((seg) => seg === "skills" || seg.startsWith(".")))
      .sort((a, b) => b.mod_time - a.mod_time),
    [res.data],
  )
  const loading = res.loading
  const err = res.error

  function downloadUrl(f: WFile) {
    return `${window.location.origin}/api/workspace/file?path=${encodeURIComponent(f.path)}&download=1`
  }

  async function saveArtifactNote(f: WFile) {
    if (noteBusy) return
    setNoteBusy(f.path); setMsg("")
    try {
      const when = f.mod_time ? new Date(f.mod_time * 1000).toLocaleString("zh-CN") : "—"
      await api("/api/notes", {
        method: "POST",
        body: JSON.stringify({
          title: `工作区产物：${f.name}`,
          content: `## 工作区产物\n\n- 文件：${f.path}\n- 大小：${fmtSize(f.size)}\n- 修改时间：${when}\n- 下载：${downloadUrl(f)}\n\n## 后续笔记\n\n`,
        }),
      })
      setMsg(`已把「${f.name}」存成笔记`)
    } catch (e: any) {
      setMsg(e.message || "存笔记失败")
    } finally {
      setNoteBusy("")
    }
  }

  function continueChat(f: WFile) {
    const prompt = `我在工作区产物里看到了 ${f.path}（${f.name}，${fmtSize(f.size)}）。请先读取这个文件，结合它的内容帮我继续完善或解释：\n`
    if (onContinueChat) onContinueChat(prompt)
  }

  return (
    <div className="page">
      <div className="page-col">
        <h2>工作区产物</h2>
        <p className="lead">智能体在工作区里生成、整理的文件汇总在这里；点开可下载，或回到工作区继续编辑与预览。</p>
        {msg && <div className="small file-op-msg" role="status">{msg}</div>}
        <div className="card spread">
          <div className="small muted">{loading && !res.data ? "正在读取产物…" : `共 ${files.length} 个工作区文件`}</div>
          <div className="row">
            <button className="btn ghost small" onClick={() => void res.reload({ quiet: true })} disabled={loading}><RefreshCw size={14} /> 刷新</button>
            {onOpenWorkspace && <button className="btn primary small" onClick={onOpenWorkspace}>打开工作区 <ArrowRight size={14} /></button>}
          </div>
        </div>
        {loading && !res.data && <PageSkeleton rows={4} />}
        {err && !res.data && <ErrorState title="产物列表没加载出来" message={err} onRetry={() => void res.reload()} />}
        {err && res.data && <ErrorState title="刷新产物失败" message={err} onRetry={() => void res.reload({ quiet: true })} />}
        {!loading && !err && files.length === 0 && (
          <div className="card">
            <EmptyState
              icon={<FileText size={20} />}
              title="还没有工作区产物"
              description="在对话里打开「工作区」并交办一个任务，生成的文件会自动出现在这里。"
              action={onOpenWorkspace ? <button className="btn primary small" onClick={onOpenWorkspace}>去工作区创建 <ArrowRight size={14} /></button> : undefined}
            />
          </div>
        )}
        {files.length > 0 && (
          <div className="card artifact-list" role="list" aria-label="工作区产物">
            {files.map((f) => (
              <div className="artifact-row" role="listitem" key={f.path}>
                <span className="artifact-ico"><FileText size={17} /></span>
                <div className="artifact-meta">
                  <b title={f.path}>{f.name}</b>
                  <span>{f.path} · {fmtSize(f.size)} · {f.mod_time ? new Date(f.mod_time * 1000).toLocaleString("zh-CN", { month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit" }) : "—"}</span>
                </div>
                <div className="artifact-actions">
                  <button type="button" className="btn ghost small" onClick={() => continueChat(f)} title="带着这个文件回到对话继续完善或解释">继续对话</button>
                  <button type="button" className="btn ghost small" onClick={() => void saveArtifactNote(f)} disabled={noteBusy === f.path} title="把这个文件存进笔记，方便后续整理讲评"><NotebookPen size={14} /> {noteBusy === f.path ? "保存中…" : "存笔记"}</button>
                  {onOpenWorkspace && <button type="button" className="btn ghost small" onClick={onOpenWorkspace} title="回到工作区继续编辑、预览或运行该文件">进工作区</button>}
                  <button type="button" className="btn ghost small" onClick={async () => { const ok = await copyText(downloadUrl(f)); setMsg(ok ? "下载链接已复制" : "复制失败，请手动复制地址栏链接") }} title="复制这个文件的下载链接">复制链接</button>
                  <a className="btn ghost small" href={`/api/workspace/file?path=${encodeURIComponent(f.path)}&download=1`} title={`下载 ${f.name}`} aria-label={`下载 ${f.name}`}><Download size={14} /> 下载</a>
                </div>
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  )
}