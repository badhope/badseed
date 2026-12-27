import { useEffect, useRef } from "react"

type Spore = {
  x: number
  y: number
  vx: number
  vy: number
  r: number
  phase: number
  speed: number
  tone: number
}

/**
 * 全局环境层：缓慢上升的孢子微粒 + 菌丝连线，带指针斥力/回弹与惯性。
 * 轻量 Canvas 2D，不抢主线程：离屏或后台暂停，移动端减量，reduced-motion 只画静态一帧。
 */
export default function LivingBackdrop({ className = "" }: { className?: string }) {
  const hostRef = useRef<HTMLDivElement | null>(null)
  const canvasRef = useRef<HTMLCanvasElement | null>(null)

  useEffect(() => {
    const host = hostRef.current
    const canvas = canvasRef.current
    if (!host || !canvas) return
    const ctx = canvas.getContext("2d", { alpha: true })
    if (!ctx) return
    const hostEl = host
    const canvasEl = canvas
    const c2d = ctx

    const reducedMotion = window.matchMedia("(prefers-reduced-motion: reduce)")
    let width = 0
    let height = 0
    let dpr = 1
    let spores: Spore[] = []
    let raf = 0
    let running = false
    let visible = true
    let last = 0
    let time = 0
    const pointer = { x: -9999, y: -9999, active: false, down: false }
    let light = document.documentElement.getAttribute("data-theme") === "light"

    const rand = (min: number, max: number) => min + Math.random() * (max - min)

    function seedSpores() {
      const area = width * height
      const count = Math.max(12, Math.min(44, Math.round(area / 30000)))
      // reduced-motion 下只画静态一帧：使用固定种子，保证视觉回归基线可重复；
      // 正常动画模式保留随机分布，避免每次进入页面都是同一幅图案。
      let state = 0x5eed2026
      const rng = reducedMotion.matches
        ? () => {
            state = (Math.imul(state, 1664525) + 1013904223) >>> 0
            return state / 4294967296
          }
        : Math.random
      const rnd = (min: number, max: number) => min + rng() * (max - min)
      spores = Array.from({ length: count }, () => ({
        x: rnd(0, width),
        y: rnd(0, height),
        vx: rnd(-0.05, 0.05),
        vy: rnd(-0.22, -0.04),
        r: rnd(0.7, 2.4),
        phase: rnd(0, Math.PI * 2),
        speed: rnd(0.4, 1.25),
        tone: rng(),
      }))
    }

    function resize() {
      const rect = hostEl.getBoundingClientRect()
      width = Math.max(1, Math.round(rect.width))
      height = Math.max(1, Math.round(rect.height))
      dpr = Math.min(window.devicePixelRatio || 1, 1.5)
      canvasEl.width = Math.round(width * dpr)
      canvasEl.height = Math.round(height * dpr)
      c2d.setTransform(dpr, 0, 0, dpr, 0, 0)
      seedSpores()
      if (reducedMotion.matches) draw(0)
    }

    function step(dt: number) {
      // 每帧位移按 60fps 归一，避免高刷屏跑太快。
      const f = Math.min(dt, 0.05) * 60
      for (const p of spores) {
        p.phase += 0.0025 * p.speed * f
        p.vx += Math.sin(time * 0.00035 + p.y * 0.006 + p.phase) * 0.0035 * f
        p.vy += (Math.cos(time * 0.00028 + p.x * 0.007) * 0.003 - 0.002) * f
        if (pointer.active) {
          const dx = p.x - pointer.x
          const dy = p.y - pointer.y
          const d = Math.hypot(dx, dy) || 1
          const reach = pointer.down ? 220 : 150
          if (d < reach) {
            const force = (1 - d / reach) * (pointer.down ? 0.22 : 0.095) * f
            if (pointer.down) {
              // 按下时像搅动水面：给一个切向旋涡 + 轻微外推。
              p.vx += (-dy / d * 0.75 + dx / d * 0.25) * force
              p.vy += (dx / d * 0.75 + dy / d * 0.25) * force
            } else {
              p.vx += (dx / d) * force
              p.vy += (dy / d) * force
            }
          }
        }
        p.vx *= Math.pow(0.986, f)
        p.vy *= Math.pow(0.986, f)
        p.x += p.vx * f
        p.y += p.vy * f
        if (p.x < -24) p.x = width + 24
        else if (p.x > width + 24) p.x = -24
        if (p.y < -24) {
          p.y = height + 24
          p.x = rand(0, width)
        } else if (p.y > height + 24) {
          p.y = -24
          p.x = rand(0, width)
        }
      }
    }

    function draw(dt: number) {
      if (dt > 0) step(dt)
      c2d.clearRect(0, 0, width, height)
      const lime = light ? "53, 95, 43" : "200, 243, 106"
      const paper = light ? "110, 85, 44" : "243, 233, 210"

      // 缓慢移动的两团林间微光，比静态渐变更有呼吸感。
      const glowA = 0.055 + Math.sin(time * 0.00018) * 0.02
      const glowB = 0.04 + Math.cos(time * 0.00014) * 0.015
      const gx = width * (0.22 + Math.sin(time * 0.00008) * 0.08)
      const gy = height * (0.28 + Math.cos(time * 0.00011) * 0.08)
      const grad = c2d.createRadialGradient(gx, gy, 0, gx, gy, Math.max(width, height) * 0.55)
      grad.addColorStop(0, `rgba(${lime}, ${glowA})`)
      grad.addColorStop(1, `rgba(${lime}, 0)`)
      c2d.fillStyle = grad
      c2d.fillRect(0, 0, width, height)
      const grad2 = c2d.createRadialGradient(width * 0.82, height * 0.7, 0, width * 0.82, height * 0.7, Math.max(width, height) * 0.5)
      grad2.addColorStop(0, `rgba(${paper}, ${glowB})`)
      grad2.addColorStop(1, `rgba(${paper}, 0)`)
      c2d.fillStyle = grad2
      c2d.fillRect(0, 0, width, height)

      c2d.save()
      c2d.globalCompositeOperation = light ? "source-over" : "lighter"
      // 菌丝连线：只连接足够近的微粒，保持稀疏。
      const maxDist = 138
      c2d.lineWidth = 0.7
      for (let i = 0; i < spores.length; i++) {
        const a = spores[i]
        for (let j = i + 1; j < spores.length; j++) {
          const b = spores[j]
          const dx = a.x - b.x
          const dy = a.y - b.y
          const d2 = dx * dx + dy * dy
          if (d2 > maxDist * maxDist) continue
          const alpha = (1 - Math.sqrt(d2) / maxDist) * (light ? 0.13 : 0.11)
          c2d.strokeStyle = `rgba(${lime}, ${alpha})`
          c2d.beginPath()
          c2d.moveTo(a.x, a.y)
          c2d.lineTo(b.x, b.y)
          c2d.stroke()
        }
      }
      // 孢子本体与柔光外晕。
      for (const p of spores) {
        const pulse = 0.72 + Math.sin(p.phase) * 0.28
        const color = p.tone > 0.72 ? paper : lime
        const halo = c2d.createRadialGradient(p.x, p.y, 0, p.x, p.y, p.r * 5)
        halo.addColorStop(0, `rgba(${color}, ${(light ? 0.24 : 0.28) * pulse})`)
        halo.addColorStop(1, `rgba(${color}, 0)`)
        c2d.fillStyle = halo
        c2d.beginPath()
        c2d.arc(p.x, p.y, p.r * 5, 0, Math.PI * 2)
        c2d.fill()
        c2d.fillStyle = `rgba(${color}, ${(light ? 0.5 : 0.62) * pulse})`
        c2d.beginPath()
        c2d.arc(p.x, p.y, p.r, 0, Math.PI * 2)
        c2d.fill()
      }
      c2d.restore()
    }

    function frame(ts: number) {
      if (!running) return
      const dt = last ? (ts - last) / 1000 : 0.016
      last = ts
      time += dt * 1000
      draw(dt)
      raf = requestAnimationFrame(frame)
    }

    function start() {
      if (running || reducedMotion.matches || !visible || document.hidden) return
      running = true
      last = 0
      raf = requestAnimationFrame(frame)
    }
    function stop() {
      running = false
      if (raf) cancelAnimationFrame(raf)
      raf = 0
    }
    function onVisibility() {
      if (document.hidden) stop()
      else start()
    }
    function onPointerMove(e: PointerEvent) {
      const rect = hostEl.getBoundingClientRect()
      pointer.x = e.clientX - rect.left
      pointer.y = e.clientY - rect.top
      pointer.active = pointer.x >= -40 && pointer.y >= -40 && pointer.x <= rect.width + 40 && pointer.y <= rect.height + 40
    }
    function onPointerDown(e: PointerEvent) {
      onPointerMove(e)
      pointer.down = true
    }
    function onPointerUp() {
      pointer.down = false
    }
    function onPointerLeave() {
      pointer.active = false
      pointer.down = false
    }
    function onThemeChange() {
      light = document.documentElement.getAttribute("data-theme") === "light"
    }

    const ro = new ResizeObserver(resize)
    ro.observe(host)
    const io = new IntersectionObserver((entries) => {
      visible = entries.some((e) => e.isIntersecting)
      if (visible) start()
      else stop()
    }, { threshold: 0.01 })
    io.observe(host)
    resize()
    window.addEventListener("pointermove", onPointerMove, { passive: true })
    window.addEventListener("pointerdown", onPointerDown, { passive: true })
    window.addEventListener("pointerup", onPointerUp, { passive: true })
    window.addEventListener("pointercancel", onPointerUp, { passive: true })
    window.addEventListener("blur", onPointerLeave)
    document.addEventListener("visibilitychange", onVisibility)
    const themeObserver = new MutationObserver(onThemeChange)
    themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] })
    const motionListener = () => {
      stop()
      if (reducedMotion.matches) draw(0)
      else start()
    }
    reducedMotion.addEventListener?.("change", motionListener)
    start()

    return () => {
      stop()
      ro.disconnect()
      io.disconnect()
      themeObserver.disconnect()
      reducedMotion.removeEventListener?.("change", motionListener)
      window.removeEventListener("pointermove", onPointerMove)
      window.removeEventListener("pointerdown", onPointerDown)
      window.removeEventListener("pointerup", onPointerUp)
      window.removeEventListener("pointercancel", onPointerUp)
      window.removeEventListener("blur", onPointerLeave)
      document.removeEventListener("visibilitychange", onVisibility)
    }
  }, [])

  return (
    <div ref={hostRef} className={`living-backdrop ${className}`.trim()} aria-hidden="true">
      <canvas ref={canvasRef} />
    </div>
  )
}
