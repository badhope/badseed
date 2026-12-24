import { BrandMark } from "../components/Brand"

/** /try 旧入口保留为引导页：平台默认不内置模型，免登录体验改为直接进入主站并填自己的模型 Key。 */
export function Try() {
  return (
    <div className="try-page">
      <div className="try-inner">
        <div className="login-brand">
          <BrandMark size={34} className="brand-mark" />
          <b>Badseed</b>
        </div>
        <h1>带上自己的模型，直接开始</h1>
        <p className="muted">Badseed 现在不内置模型：打开主站后，在「设置 → 模型与能力」填上自己的接口地址和 Key，识别并添加一个模型，就能聊天、做资料库问答、用工作区智能体和专项工具。</p>
        <div className="card" style={{ marginTop: 18 }}>
          <div style={{ fontWeight: 600, marginBottom: 8 }}>三步开始使用</div>
          <ol className="small" style={{ margin: 0, paddingLeft: 20, lineHeight: 1.9 }}>
            <li>打开主站，点左下角账号 →「设置 → 模型与能力」。</li>
            <li>填 OpenAI 兼容接口地址（一般以 /v1 结尾）和你的 Key，点「识别可用模型」选一个保存。</li>
            <li>回到对话，直接发消息即可；也可以随时在模型菜单里切换或保持「自动选择」。</li>
          </ol>
        </div>
        <div className="row" style={{ marginTop: 20, justifyContent: "space-between", alignItems: "center" }}>
          <a className="btn primary" href="/">进入 Badseed</a>
          <span className="small muted">已有账号？<a href="/?login=1" style={{ color: "var(--accent)" }}>去登录 / 注册</a></span>
        </div>
      </div>
    </div>
  )
}
