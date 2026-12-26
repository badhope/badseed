// 浏览器端 Realtime 语音会话：麦克风采集 → PCM16 24kHz → 同源 WebSocket 代理；
// 上游返回的音频增量按时间轴排队播放，并收集 user/assistant 文字记录。

export type RealtimeTurn = { role: "user" | "assistant"; content: string }
export type RealtimeState = "listening" | "thinking" | "speaking"

type Callbacks = {
  onState: (state: RealtimeState) => void
  onTurns: (turns: RealtimeTurn[]) => void
  onError: (message: string) => void
  onClose: () => void
}

function bytesToBase64(bytes: Uint8Array): string {
  let bin = ""
  const chunk = 0x8000
  for (let i = 0; i < bytes.length; i += chunk) {
    const seg = bytes.subarray(i, Math.min(bytes.length, i + chunk))
    for (let j = 0; j < seg.length; j++) bin += String.fromCharCode(seg[j])
  }
  return btoa(bin)
}

function base64ToBytes(b64: string): Uint8Array {
  const bin = atob(b64)
  const out = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i)
  return out
}

export class RealtimeVoiceSession {
  private ws: WebSocket | null = null
  private stream: MediaStream | null = null
  private captureCtx: AudioContext | null = null
  private playCtx: AudioContext | null = null
  private proc: ScriptProcessorNode | null = null
  private source: MediaStreamAudioSourceNode | null = null
  private mute: GainNode | null = null
  private sources = new Set<AudioBufferSourceNode>()
  private playHead = 0
  private listenTimer: number | null = null
  private turns: RealtimeTurn[] = []
  private draft = ""
  private assistantOpen = false
  private state: RealtimeState = "listening"
  private stopped = false
  private opened = false
  private closedNotified = false
  private voice: string
  private cb: Callbacks

  constructor(opts: { voice?: string } & Callbacks) {
    this.voice = (opts.voice || "alloy").trim() || "alloy"
    this.cb = opts
  }

  private setState(s: RealtimeState) {
    if (this.stopped || this.state === s) return
    this.state = s
    this.cb.onState(s)
  }

  private emitTurns() {
    if (this.stopped) return
    const list = this.turns.map((t) => ({ ...t }))
    if (this.assistantOpen && this.draft.trim()) list.push({ role: "assistant", content: this.draft.trim() })
    this.cb.onTurns(list)
  }

  private pushTurn(role: "user" | "assistant", content: string) {
    const text = content.trim()
    if (!text) return
    this.turns.push({ role, content: text })
    this.emitTurns()
  }

  private finishAssistant(final?: string) {
    const text = (final ?? this.draft).trim()
    this.draft = ""
    this.assistantOpen = false
    if (text) this.pushTurn("assistant", text)
    else this.emitTurns()
  }

  private clearListenTimer() {
    if (this.listenTimer != null) {
      window.clearTimeout(this.listenTimer)
      this.listenTimer = null
    }
  }

  private scheduleListening() {
    this.clearListenTimer()
    const ctx = this.playCtx
    if (!ctx || this.stopped) return
    const waitMs = Math.max(0, (this.playHead - ctx.currentTime) * 1000) + 280
    this.listenTimer = window.setTimeout(() => {
      this.listenTimer = null
      if (!this.stopped && this.state === "speaking") this.setState("listening")
    }, waitMs)
  }

  private stopPlayback() {
    this.clearListenTimer()
    for (const s of this.sources) {
      try { s.stop() } catch { /* 忽略 */ }
    }
    this.sources.clear()
    this.playHead = 0
  }

  private playAudio(b64: string) {
    const ctx = this.playCtx
    if (!ctx || !b64) return
    if (ctx.state === "suspended") void ctx.resume().catch(() => { /* 忽略 */ })
    const bytes = base64ToBytes(b64)
    const samples = Math.floor(bytes.length / 2)
    if (samples <= 0) return
    const buf = ctx.createBuffer(1, samples, 24000)
    const ch = buf.getChannelData(0)
    for (let i = 0; i < samples; i++) {
      const lo = bytes[2 * i]
      const hi = bytes[2 * i + 1]
      let v = lo | (hi << 8)
      if (v >= 0x8000) v -= 0x10000
      ch[i] = v / 32768
    }
    const src = ctx.createBufferSource()
    src.buffer = buf
    src.connect(ctx.destination)
    const now = ctx.currentTime
    const start = Math.max(now, this.playHead || now)
    src.start(start)
    this.playHead = start + buf.duration
    this.sources.add(src)
    src.onended = () => { this.sources.delete(src) }
    this.scheduleListening()
  }

  private handleMessage(raw: string) {
    let ev: any
    try { ev = JSON.parse(raw) } catch { return }
    if (!ev || typeof ev.type !== "string") return
    switch (ev.type) {
      case "conversation.item.input_audio_transcription.completed": {
        const text = String(ev.transcript || "").trim()
        if (text) this.pushTurn("user", text)
        break
      }
      case "response.audio_transcript.delta":
      case "response.output_text.delta": {
        const delta = String(ev.delta || "")
        if (!delta) break
        if (!this.assistantOpen) { this.assistantOpen = true; this.draft = "" }
        this.draft += delta
        this.emitTurns()
        this.setState("speaking")
        break
      }
      case "response.audio_transcript.done": {
        if (this.assistantOpen) this.finishAssistant(typeof ev.transcript === "string" ? ev.transcript : undefined)
        break
      }
      case "response.audio.delta": {
        if (typeof ev.delta === "string") {
          this.setState("speaking")
          this.playAudio(ev.delta)
        }
        break
      }
      case "response.created": {
        if (this.state !== "speaking") this.setState("thinking")
        break
      }
      case "response.done": {
        if (this.assistantOpen) this.finishAssistant()
        this.scheduleListening()
        break
      }
      case "input_audio_buffer.speech_started": {
        this.stopPlayback()
        if (this.assistantOpen) this.finishAssistant()
        this.setState("listening")
        break
      }
      case "error": {
        const msg = String(ev?.error?.message || ev?.message || "实时语音服务返回错误").trim()
        if (msg && !/cancellation failed/i.test(msg)) this.cb.onError("实时语音提示：" + msg)
        break
      }
      default:
        break
    }
  }

  private sendChunk(input: Float32Array, sampleRate: number) {
    const ws = this.ws
    if (!ws || ws.readyState !== WebSocket.OPEN || this.stopped || !input.length) return
    const ratio = sampleRate / 24000
    const outLen = Math.max(1, Math.floor(input.length / ratio))
    const out = new Int16Array(outLen)
    for (let i = 0; i < outLen; i++) {
      const pos = i * ratio
      const i0 = Math.floor(pos)
      const frac = pos - i0
      const a = input[i0] || 0
      const b = input[Math.min(input.length - 1, i0 + 1)] || a
      const s = a * (1 - frac) + b * frac
      out[i] = Math.max(-1, Math.min(1, s)) * 32767
    }
    ws.send(JSON.stringify({ type: "input_audio_buffer.append", audio: bytesToBase64(new Uint8Array(out.buffer)) }))
  }

  private async startAudio() {
    if (!navigator.mediaDevices?.getUserMedia) throw new Error("当前浏览器不支持麦克风采集")
    const AC = window.AudioContext || (window as any).webkitAudioContext
    if (!AC) throw new Error("当前浏览器不支持 Web Audio")
    const stream = await navigator.mediaDevices.getUserMedia({
      audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: true },
    })
    if (this.stopped) {
      stream.getTracks().forEach((t) => t.stop())
      return
    }
    this.stream = stream
    this.captureCtx = new AC()
    this.playCtx = new AC()
    await this.captureCtx.resume().catch(() => { /* 忽略 */ })
    await this.playCtx.resume().catch(() => { /* 忽略 */ })
    const src = this.captureCtx.createMediaStreamSource(stream)
    const proc = this.captureCtx.createScriptProcessor(4096, 1, 1)
    const mute = this.captureCtx.createGain()
    mute.gain.value = 0
    src.connect(proc)
    proc.connect(mute)
    mute.connect(this.captureCtx.destination)
    proc.onaudioprocess = (e) => {
      if (this.stopped) return
      this.sendChunk(e.inputBuffer.getChannelData(0), this.captureCtx?.sampleRate || 48000)
    }
    this.source = src
    this.proc = proc
    this.mute = mute
  }

  private cleanupAudio() {
    this.clearListenTimer()
    this.stopPlayback()
    try { if (this.proc) this.proc.onaudioprocess = null } catch { /* 忽略 */ }
    try { this.source?.disconnect() } catch { /* 忽略 */ }
    try { this.proc?.disconnect() } catch { /* 忽略 */ }
    try { this.mute?.disconnect() } catch { /* 忽略 */ }
    this.source = null
    this.proc = null
    this.mute = null
    this.stream?.getTracks().forEach((t) => t.stop())
    this.stream = null
    try { void this.captureCtx?.close() } catch { /* 忽略 */ }
    try { void this.playCtx?.close() } catch { /* 忽略 */ }
    this.captureCtx = null
    this.playCtx = null
  }

  private notifyCloseOnce() {
    if (this.closedNotified) return
    this.closedNotified = true
    this.cleanupAudio()
    this.cb.onClose()
  }

  async start(): Promise<void> {
    if (this.ws) return
    if (typeof WebSocket === "undefined") throw new Error("当前浏览器不支持 WebSocket")
    const proto = window.location.protocol === "https:" ? "wss:" : "ws:"
    const ws = new WebSocket(`${proto}//${window.location.host}/api/voice/realtime`)
    this.ws = ws
    await new Promise<void>((resolve, reject) => {
      let settled = false
      const fail = (err: Error) => {
        if (settled) return
        settled = true
        window.clearTimeout(timer)
        reject(err)
      }
      const timer = window.setTimeout(() => fail(new Error("连接实时语音超时，请稍后重试")), 12000)
      ws.onopen = () => {
        this.opened = true
        ws.send(JSON.stringify({
          type: "session.update",
          session: {
            modalities: ["audio", "text"],
            instructions: "你是 Badseed，一个自然、可靠的中文语音助手。用口语化、简洁的方式回答，通常不超过三句话，除非用户要求展开。",
            voice: this.voice,
            input_audio_format: "pcm16",
            output_audio_format: "pcm16",
            input_audio_transcription: { model: "whisper-1" },
            turn_detection: { type: "server_vad", threshold: 0.5, prefix_padding_ms: 300, silence_duration_ms: 600 },
          },
        }))
        void this.startAudio().then(() => {
          if (settled) return
          settled = true
          window.clearTimeout(timer)
          this.setState("listening")
          this.cb.onState("listening")
          resolve()
        }).catch((e: any) => {
          fail(new Error(e?.message || "无法打开麦克风，请检查浏览器麦克风权限"))
          this.stop()
        })
      }
      ws.onmessage = (e) => {
        if (typeof e.data === "string") this.handleMessage(e.data)
      }
      ws.onerror = () => {
        if (!this.opened) fail(new Error("实时语音连接失败，请检查登录状态、网络或实时语音配置"))
        else if (!this.stopped) this.cb.onError("实时语音连接出现波动")
      }
      ws.onclose = () => {
        if (!this.opened) fail(new Error("实时语音连接已关闭，请检查实时语音配置或稍后重试"))
        if (!this.stopped) this.notifyCloseOnce()
      }
    })
  }

  stop() {
    if (this.stopped) return
    this.stopped = true
    this.closedNotified = true
    this.clearListenTimer()
    const ws = this.ws
    this.ws = null
    if (ws) {
      try {
        if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: "input_audio_buffer.clear" }))
      } catch { /* 忽略 */ }
      try { ws.close(1000, "bye") } catch { /* 忽略 */ }
    }
    this.cleanupAudio()
  }
}