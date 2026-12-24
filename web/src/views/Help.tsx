import { useEffect, useState } from "react"
import { api } from "../api"
import { openFeedback } from "../components/FeedbackDialog"

type Item = { t: string; d: React.ReactNode }

function Group({ id, title, sub, items }: { id: string; title: string; sub: string; items: Item[] }) {
  return (
    <section className="card help-section" id={id}>
      <div className="help-head">
        <h3>{title}</h3>
        <span className="small muted">{sub}</span>
      </div>
      <ul className="help-list">
        {items.map((it) => (
          <li key={it.t}><b>{it.t}</b><span>{it.d}</span></li>
        ))}
      </ul>
    </section>
  )
}

export function Help() {
  const [version, setVersion] = useState("")
  useEffect(() => {
    api<{ version?: string }>("/api/health").then((d) => setVersion(d.version || "")).catch(() => { /* 忽略 */ })
  }, [])

  return (
    <div className="page">
      <div className="page-col help-col">
        <h2>帮助与关于</h2>
        <p className="lead">Badseed 是一个安静、顺手的个人 AI 助手：不登录也能直接聊，登录后把资料、自动化与工作区一起接上。{version ? `当前版本 ${version} · ` : ""}轻量、开箱即用，国内网络直接可用。</p>

        <nav className="help-toc" aria-label="帮助目录">
          <a className="chip" href="#help-start">开始使用</a>
          <a className="chip" href="#help-answer">回答之后</a>
          <a className="chip" href="#help-assets">资料与助手</a>
          <a className="chip" href="#help-power">进阶能力</a>
          <a className="chip" href="#help-billing">额度与说明</a>
          <a className="chip" href="#help-feedback">遇到问题</a>
        </nav>

        <Group id="help-start" title="开始使用" sub="免登录，打开就能用" items={[
          { t: "访客模式", d: <>打开网站自动进入访客模式：历史记录、文件、笔记、关于我、助手、多模型对比、协作分享和自定义模型都可以直接用。登录后解锁工作区智能体、自动化与账号管理。</> },
          { t: "直接聊", d: <>首屏输入框写问题，Enter 发送，Shift+Enter 换行；Ctrl/⌘+K 搜历史，Ctrl/⌘+Shift+O 新对话。输入框下方的「润色」可在发送前改写表达（润色 / 更简洁 / 更正式 / 更口语 / 扩写），结果可一键撤销；回答会按段落、代码块和表格排版，代码块右上角可一键复制。</> },
          { t: "先填自己的模型", d: <>平台不内置模型。第一次使用先点左下角账号 →「设置 → 模型与能力」，填上 OpenAI 兼容的接口地址（一般以 /v1 结尾）和自己的 Key，点「识别可用模型」选一个保存。回到对话输入框下方的模型菜单就能切换或保持「自动选择」；多模型对比需要添加两个以上自己的模型。</> },
          { t: "联网与资料库", d: <>点「联网」再发问，回答会带 [1][2] 来源角标和来源列表；点「资料库」则先从你上传的文件正文里检索相关片段，再交给模型作答，回答下方能看到引用了哪几段。</> },
          { t: "图片与文档", d: <>回形针或直接粘贴、拖拽：图片可看图问答（一次最多 4 张），PDF / Word / PPT / Excel / 文本会上传后抽取正文，随这条消息一起交给模型。</> },
          { t: "快捷指令", d: <>输入框敲 <code>/</code> 打开菜单：切模型、开关联网与资料库、新建对话，也能调用你在设置里保存的自定义指令。</> },
        ]} />

        <Group id="help-answer" title="回答之后" sub="复制、分享、再加工" items={[
          { t: "复制 / 朗读 / 重答 / 赞踩", d: <>每条回答下方有这些操作；重答会生成新版本，可以用左右箭头切换历史版本。</> },
          { t: "分享与导出", d: <>右上角「分享」生成只读链接，可设置访问密码和有效期，也能随时撤销；「导出」把整段对话存成 Markdown。</> },
          { t: "编辑并重发", d: <>自己发过的消息旁有小铅笔，改完保存会从这条消息开始重新回答，后面的旧内容自动替换。</> },
          { t: "存成笔记", d: <>回答下方可以「存笔记」，到「笔记」页继续编辑、导出 PDF，或一键带着笔记回到对话让助手接着处理。</> },
        ]} />

        <Group id="help-assets" title="资料与助手" sub="把常用背景和工具放在手边" items={[
          { t: "我的文件", d: <>上传的资料和助手生成的文件都在这里，每人 1GB；可筛选、分目录、打标签、预览和复制正文。Word / PPT / Excel / PDF 也能让助手直接生成；图片支持单独「识别文字」。</> },
          { t: "关于我（记忆）", d: <>写一段自我介绍，并让系统在聊天后自动记下关于你的长期信息；可以设为自动写入、先确认或不自动记忆。所有条目都能编辑、合并、删除。</> },
          { t: "助手与技能", d: <>内置学习讲解、代码助手、看图助手、查资料等官方助手，也可以照着改一份自己的或从零新建，并为助手勾选可用的工具（联网、资料库、文件、提醒等）。下方「工作区技能」对应 OpenCode 的 Skills：写成 <code>SKILL.md</code> 并保存后，智能体遇到匹配任务会先读取技能说明再执行。</> },
          { t: "多模型对比", d: <>同一个问题同时问两个自己的模型，左右并排看差别；还可以让裁判模型点评双方并合并出一份更完整的回答。先在设置里添加至少两个模型。</> },
          { t: "会话管理", d: <>历史记录支持按关键词搜索、置顶、归档、打标签和批量删除；从侧栏底部「管理全部对话」进入即可整理。</> },
        ]} />

        <Group id="help-power" title="进阶能力" sub="登录后可用，或按浏览器能力启用" items={[
          { t: "工作区 · 智能体（登录后）", d: <>从输入框的「工作区」或「/code」也能进入，工作区顶部的「← 对话」随时返回聊天。它会它会在真实工作区里浏览、读改文件（<code>ls / read / write / edit / grep / glob</code>）、跑命令（<code>bash</code>）、抓取公开网页（<code>webfetch</code>）、做轻量项目诊断（<code>diagnose</code>：JSON 语法、Go vet、TypeScript 与 Python 语法），也能把只读调研交给子智能体（<code>task</code>）完成，过程实时显示；任务在后台执行，刷新也能回来看进度、停止或撤销本次文件改动，改动列表里还可以逐个文件单独还原。权限可切换「先规划（只读）」只做调研并给出计划、不碰文件；或选择「写文件/命令前确认」逐步审批。它会遵守 <code>AGENTS.md</code> 约定，支持「助手与技能」里管理的工作区 Skills、<code>.mcp.json</code> 里的 MCP 工具与工作区钩子（在任务开始、工具前后、任务结束时运行自定义命令），右侧可预览和下载产物。多步骤任务会用待办清单（<code>todowrite</code>）实时更新进度，改动多个文件时可用 <code>apply_patch</code> 一次应用补丁。</> },
          { t: "自动化（登录后）", d: <>顶部按「提醒 / 定时简报 / 订阅与监控 / 通知」四个分区整理。定时提醒可设不重复 / 每天 / 工作日 / 每周并导出 .ics 日历；AI 定时简报到点按提示词跑一次并通知；RSS 订阅与网页监控每 90 秒检查一次。配置邮件服务后还能勾选同时发邮件；从左侧铃铛进入时会直接落到通知或提醒分区。</> },
          { t: "语音输入与通话", d: <>麦克风按钮把说的话填进输入框、不自动发送；「通话」进入连续语音模式，停顿自动发送、答完自动朗读并继续听下一句。Chrome / Edge 最稳，手机也可以用系统键盘自带的语音输入。</> },
          { t: "桌面通知与 PWA", d: <>在设置里开启桌面通知，切到别的标签页时回答完成或收到提醒会弹出系统提示；在「设置 → 偏好 → 外观」点「安装到桌面 / 主屏幕」，或从浏览器菜单选「安装应用 / 添加到主屏幕」，即可像 App 一样使用。</> },
          { t: "外观", d: <>设置里可以切换浅色纸感 / 深色夜读，界面偏好会保存在当前浏览器。</> },
        ]} />

        <div className="card help-section" id="help-feedback">
          <div className="help-head"><h3>遇到问题？</h3><span className="small muted">问题反馈通道</span></div>
          <p className="small" style={{ margin: "0 0 12px" }}>页面报错、功能不生效、操作不顺手，或者想要新功能，都可以提交问题反馈。写清所在页面和操作步骤会更快定位；管理员回复后会显示在反馈面板里。</p>
          <button type="button" className="btn primary small" onClick={openFeedback}>提交问题反馈</button>
        </div>

        <div className="card help-section" id="help-billing">
          <div className="help-head"><h3>额度与说明</h3><span className="small muted">费用与边界</span></div>
          <p className="small" style={{ margin: 0 }}>
            平台默认不内置模型，也不收取模型费用：模型、语音、搜索都使用你在「设置 → 模型与能力」填写的接口地址与 Key，费用由你自己的模型服务商结算。回答由所选第三方模型生成，可能有误，重要信息请自行核实。
          </p>
        </div>
      </div>
    </div>
  )
}
