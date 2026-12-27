import { useEffect, useRef, useState } from "react"
import { SeedOrb } from "./Brand"

type GL = WebGLRenderingContext

function compileShader(gl: GL, type: number, src: string): WebGLShader {
  const sh = gl.createShader(type)
  if (!sh) throw new Error("无法创建着色器")
  gl.shaderSource(sh, src)
  gl.compileShader(sh)
  if (!gl.getShaderParameter(sh, gl.COMPILE_STATUS)) {
    const msg = gl.getShaderInfoLog(sh) || "着色器编译失败"
    gl.deleteShader(sh)
    throw new Error(msg)
  }
  return sh
}

function createProgram(gl: GL, vsSrc: string, fsSrc: string): WebGLProgram {
  const vs = compileShader(gl, gl.VERTEX_SHADER, vsSrc)
  const fs = compileShader(gl, gl.FRAGMENT_SHADER, fsSrc)
  const prog = gl.createProgram()
  if (!prog) throw new Error("无法创建 WebGL 程序")
  gl.attachShader(prog, vs)
  gl.attachShader(prog, fs)
  gl.linkProgram(prog)
  gl.deleteShader(vs)
  gl.deleteShader(fs)
  if (!gl.getProgramParameter(prog, gl.LINK_STATUS)) {
    const msg = gl.getProgramInfoLog(prog) || "WebGL 链接失败"
    gl.deleteProgram(prog)
    throw new Error(msg)
  }
  return prog
}

function perspective(fov: number, aspect: number, near: number, far: number): Float32Array {
  const out = new Float32Array(16)
  const f = 1 / Math.tan(fov / 2)
  out[0] = f / aspect
  out[5] = f
  out[10] = (far + near) / (near - far)
  out[11] = -1
  out[14] = (2 * far * near) / (near - far)
  return out
}

function rotationMat3(rx: number, ry: number): Float32Array {
  const cy = Math.cos(ry), sy = Math.sin(ry), cx = Math.cos(rx), sx = Math.sin(rx)
  // R = Rx * Ry，列主序传给 uniformMatrix3fv。
  return new Float32Array([cy, sx * sy, cx * sy, 0, cx, sx, sy, -sx * cy, cx * cy])
}

function buildSphere(latSeg = 40, lonSeg = 56) {
  const positions: number[] = []
  const normals: number[] = []
  const uvs: number[] = []
  const indices: number[] = []
  for (let lat = 0; lat <= latSeg; lat++) {
    const theta = (lat * Math.PI) / latSeg
    const sinT = Math.sin(theta), cosT = Math.cos(theta)
    for (let lon = 0; lon <= lonSeg; lon++) {
      const phi = (lon * 2 * Math.PI) / lonSeg
      const x = sinT * Math.cos(phi), y = cosT, z = sinT * Math.sin(phi)
      positions.push(x, y, z)
      normals.push(x, y, z)
      uvs.push(lon / lonSeg, lat / latSeg)
    }
  }
  for (let lat = 0; lat < latSeg; lat++) {
    for (let lon = 0; lon < lonSeg; lon++) {
      const a = lat * (lonSeg + 1) + lon
      const b = a + lonSeg + 1
      indices.push(a, b, a + 1, b, b + 1, a + 1)
    }
  }
  return {
    positions: new Float32Array(positions),
    normals: new Float32Array(normals),
    uvs: new Float32Array(uvs),
    indices: new Uint16Array(indices),
  }
}

function rotatePoint(x: number, y: number, z: number, ax: number, az: number): [number, number, number] {
  const cy = Math.cos(ax), sy = Math.sin(ax)
  const y1 = y * cy - z * sy
  const z1 = y * sy + z * cy
  const cz = Math.cos(az), sz = Math.sin(az)
  return [x * cz - y1 * sz, x * sz + y1 * cz, z1]
}

function buildRings() {
  const rings: { radius: number; tiltX: number; tiltZ: number; color: [number, number, number, number] }[] = [
    { radius: 1.3, tiltX: 1.12, tiltZ: -0.35, color: [0.78, 0.95, 0.42, 0.48] },
    { radius: 1.48, tiltX: 0.42, tiltZ: 0.55, color: [0.95, 0.9, 0.76, 0.3] },
    { radius: 1.62, tiltX: -0.3, tiltZ: 1.1, color: [0.78, 0.95, 0.42, 0.2] },
  ]
  return rings.map((ring) => {
    const pts: number[] = []
    const seg = 128
    for (let i = 0; i < seg; i++) {
      const a = (i / seg) * Math.PI * 2
      const b = ((i + 1) / seg) * Math.PI * 2
      const p1 = rotatePoint(Math.cos(a) * ring.radius, 0, Math.sin(a) * ring.radius, ring.tiltX, ring.tiltZ)
      const p2 = rotatePoint(Math.cos(b) * ring.radius, 0, Math.sin(b) * ring.radius, ring.tiltX, ring.tiltZ)
      pts.push(...p1, ...p2)
    }
    return { data: new Float32Array(pts), color: ring.color }
  })
}

const SPHERE_VS = `
precision mediump float;
attribute vec3 aPos;
attribute vec3 aNormal;
attribute vec2 aUv;
uniform mat3 uRot;
uniform mat4 uProj;
uniform float uCamZ;
varying vec3 vWorld;
varying vec3 vNormal;
varying vec2 vUv;
void main() {
  vec3 p = uRot * aPos;
  vWorld = p;
  vNormal = uRot * aNormal;
  vUv = aUv;
  gl_Position = uProj * vec4(p.x, p.y, p.z - uCamZ, 1.0);
}
`

const SPHERE_FS = `
precision mediump float;
varying vec3 vWorld;
varying vec3 vNormal;
varying vec2 vUv;
uniform sampler2D uTex;
uniform float uCamZ;
uniform float uTime;
void main() {
  vec3 N = normalize(vNormal);
  vec3 V = normalize(vec3(0.0, 0.0, uCamZ) - vWorld);
  vec3 L = normalize(vec3(-0.45, 0.78, 0.86));
  float diff = max(dot(N, L), 0.0);
  vec3 tex = texture2D(uTex, vUv).rgb;
  vec3 base = tex * vec3(0.98, 1.05, 0.88);
  vec3 col = base * (0.34 + 0.92 * diff);
  float spec = pow(max(dot(N, normalize(L + V)), 0.0), 42.0);
  col += vec3(0.85, 0.98, 0.55) * spec * 0.5;
  float fres = pow(1.0 - max(dot(N, V), 0.0), 2.1);
  col += vec3(0.72, 0.92, 0.38) * fres * 0.3;
  float vein = smoothstep(0.4, 0.82, tex.g) * (0.55 + 0.45 * smoothstep(0.15, 0.6, tex.r));
  col += vec3(0.62, 0.86, 0.28) * vein * (0.1 + 0.05 * sin(uTime * 0.0014));
  gl_FragColor = vec4(col, 1.0);
}
`

const LINE_VS = `
precision mediump float;
attribute vec3 aPos;
uniform mat3 uRot;
uniform mat4 uProj;
uniform float uCamZ;
void main() {
  vec3 p = uRot * aPos;
  gl_Position = uProj * vec4(p.x, p.y, p.z - uCamZ, 1.0);
}
`

const LINE_FS = `
precision mediump float;
uniform vec4 uColor;
void main() {
  gl_FragColor = uColor;
}
`

/**
 * 真实 WebGL 3D 种子球：PBR 风格光照 + 高清种子外壳贴图 + 轨道环。
 * 支持拖拽旋转、惯性阻尼、自动缓慢自转、键盘方向键旋转；离屏/后台暂停，WebGL 不可用时回退 SVG。
 */
export default function SeedOrb3D({ className = "", fallbackSize = 250 }: { className?: string; fallbackSize?: number }) {
  const hostRef = useRef<HTMLDivElement | null>(null)
  const canvasRef = useRef<HTMLCanvasElement | null>(null)
  const [fallback, setFallback] = useState(false)

  useEffect(() => {
    if (fallback) return
    const host = hostRef.current
    const canvas = canvasRef.current
    if (!host || !canvas) return
    let gl: GL | null = null
    try {
      gl = canvas.getContext("webgl", { alpha: true, antialias: true, premultipliedAlpha: true, powerPreference: "low-power" }) as GL | null
    } catch {
      gl = null
    }
    if (!gl) {
      setFallback(true)
      return
    }
    const glc: GL = gl
    const reducedMotion = window.matchMedia("(prefers-reduced-motion: reduce)")
    let disposed = false
    let raf = 0
    let running = false
    let visible = true
    let ready = false
    let lastTs = 0
    let timeMs = 0
    let width = 0
    let height = 0
    let rotX = -0.16
    let rotY = 0.55
    let velX = 0
    let velY = 0
    let dragging = false
    let lastX = 0
    let lastY = 0
    let lastMoveTs = 0
    let proj = perspective((40 * Math.PI) / 180, 1, 0.1, 30)
    const camZ = 4.35

    let sphereProg: WebGLProgram
    let lineProg: WebGLProgram
    let sphereBuf: WebGLBuffer
    let sphereNormalBuf: WebGLBuffer
    let sphereUvBuf: WebGLBuffer
    let sphereIdxBuf: WebGLBuffer
    let sphereIdxCount = 0
    let ringGeoms: { buf: WebGLBuffer; count: number; color: [number, number, number, number] }[] = []
    let tex: WebGLTexture | null = null

    try {
      sphereProg = createProgram(glc, SPHERE_VS, SPHERE_FS)
      lineProg = createProgram(glc, LINE_VS, LINE_FS)
      const sphere = buildSphere()
      const mkBuf = (data: Float32Array | Uint16Array, target: number = glc.ARRAY_BUFFER): WebGLBuffer => {
        const b = glc.createBuffer()
        if (!b) throw new Error("无法创建顶点缓冲")
        glc.bindBuffer(target, b)
        glc.bufferData(target, data, glc.STATIC_DRAW)
        return b
      }
      sphereBuf = mkBuf(sphere.positions)
      sphereNormalBuf = mkBuf(sphere.normals)
      sphereUvBuf = mkBuf(sphere.uvs)
      sphereIdxBuf = mkBuf(sphere.indices, glc.ELEMENT_ARRAY_BUFFER)
      sphereIdxCount = sphere.indices.length
      ringGeoms = buildRings().map((r) => ({ buf: mkBuf(r.data), count: r.data.length / 3, color: r.color }))
      tex = glc.createTexture()
      if (tex) {
        glc.bindTexture(glc.TEXTURE_2D, tex)
        glc.texImage2D(glc.TEXTURE_2D, 0, glc.RGBA, 1, 1, 0, glc.RGBA, glc.UNSIGNED_BYTE, new Uint8Array([22, 42, 28, 255]))
        glc.texParameteri(glc.TEXTURE_2D, glc.TEXTURE_WRAP_S, glc.REPEAT)
        glc.texParameteri(glc.TEXTURE_2D, glc.TEXTURE_WRAP_T, glc.REPEAT)
        glc.texParameteri(glc.TEXTURE_2D, glc.TEXTURE_MIN_FILTER, glc.LINEAR)
        glc.texParameteri(glc.TEXTURE_2D, glc.TEXTURE_MAG_FILTER, glc.LINEAR)
      }
    } catch (err) {
      console.warn("[SeedOrb3D] WebGL 资源创建失败，回退 SVG：", err)
      setFallback(true)
      return () => {
        try { glc.getExtension("WEBGL_lose_context")?.loseContext() } catch { /* 忽略 */ }
      }
    }

    const img = new Image()
    img.decoding = "async"
    img.onload = () => {
      if (disposed || !tex) return
      try {
        glc.bindTexture(glc.TEXTURE_2D, tex)
        glc.pixelStorei(glc.UNPACK_FLIP_Y_WEBGL, true)
        glc.texImage2D(glc.TEXTURE_2D, 0, glc.RGBA, glc.RGBA, glc.UNSIGNED_BYTE, img)
        glc.generateMipmap(glc.TEXTURE_2D)
        glc.texParameteri(glc.TEXTURE_2D, glc.TEXTURE_MIN_FILTER, glc.LINEAR_MIPMAP_LINEAR)
        glc.texParameteri(glc.TEXTURE_2D, glc.TEXTURE_WRAP_S, glc.REPEAT)
        glc.texParameteri(glc.TEXTURE_2D, glc.TEXTURE_WRAP_T, glc.REPEAT)
        ready = true
        if (reducedMotion.matches) drawFrame(0)
        else start()
      } catch (err) {
        console.warn("[SeedOrb3D] 贴图上传失败，回退 SVG：", err)
        setFallback(true)
      }
    }
    img.onerror = () => {
      console.warn("[SeedOrb3D] 种子贴图加载失败，回退 SVG")
      if (!disposed) setFallback(true)
    }
    img.src = "/nocturne-seed-texture.webp"

    function resize() {
      const rect = host?.getBoundingClientRect()
      if (!rect || rect.width < 8 || rect.height < 8) return
      const dpr = Math.min(window.devicePixelRatio || 1, 2)
      width = Math.round(rect.width)
      height = Math.round(rect.height)
      canvas!.width = Math.round(width * dpr)
      canvas!.height = Math.round(height * dpr)
      proj = perspective((40 * Math.PI) / 180, width / height, 0.1, 30)
      glc.viewport(0, 0, canvas!.width, canvas!.height)
      if (reducedMotion.matches && ready) drawFrame(0)
    }

    function bindAttr(prog: WebGLProgram, name: string, buf: WebGLBuffer, size: number) {
      const loc = glc.getAttribLocation(prog, name)
      if (loc < 0) return
      glc.bindBuffer(glc.ARRAY_BUFFER, buf)
      glc.enableVertexAttribArray(loc)
      glc.vertexAttribPointer(loc, size, glc.FLOAT, false, 0, 0)
    }

    function drawFrame(ts: number) {
      if (!ready || width < 8) return
      timeMs = ts
      glc.viewport(0, 0, canvas!.width, canvas!.height)
      glc.clearColor(0, 0, 0, 0)
      glc.clear(glc.COLOR_BUFFER_BIT | glc.DEPTH_BUFFER_BIT)
      glc.enable(glc.DEPTH_TEST)
      glc.depthFunc(glc.LEQUAL)
      glc.disable(glc.BLEND)
      const rot = rotationMat3(rotX, rotY)

      glc.useProgram(sphereProg)
      glc.uniformMatrix3fv(glc.getUniformLocation(sphereProg, "uRot"), false, rot)
      glc.uniformMatrix4fv(glc.getUniformLocation(sphereProg, "uProj"), false, proj)
      glc.uniform1f(glc.getUniformLocation(sphereProg, "uCamZ"), camZ)
      glc.uniform1f(glc.getUniformLocation(sphereProg, "uTime"), timeMs)
      glc.activeTexture(glc.TEXTURE0)
      glc.bindTexture(glc.TEXTURE_2D, tex)
      glc.uniform1i(glc.getUniformLocation(sphereProg, "uTex"), 0)
      bindAttr(sphereProg, "aPos", sphereBuf, 3)
      bindAttr(sphereProg, "aNormal", sphereNormalBuf, 3)
      bindAttr(sphereProg, "aUv", sphereUvBuf, 2)
      glc.bindBuffer(glc.ELEMENT_ARRAY_BUFFER, sphereIdxBuf)
      glc.drawElements(glc.TRIANGLES, sphereIdxCount, glc.UNSIGNED_SHORT, 0)

      glc.enable(glc.BLEND)
      glc.blendFunc(glc.SRC_ALPHA, glc.ONE_MINUS_SRC_ALPHA)
      glc.useProgram(lineProg)
      // 轨道环比种子自转慢半拍，形成层次。
      const ringRot = rotationMat3(rotX * 0.65 - 0.08, rotY * 0.42 + timeMs * 0.000035)
      glc.uniformMatrix3fv(glc.getUniformLocation(lineProg, "uRot"), false, ringRot)
      glc.uniformMatrix4fv(glc.getUniformLocation(lineProg, "uProj"), false, proj)
      glc.uniform1f(glc.getUniformLocation(lineProg, "uCamZ"), camZ)
      for (const ring of ringGeoms) {
        glc.uniform4fv(glc.getUniformLocation(lineProg, "uColor"), ring.color)
        bindAttr(lineProg, "aPos", ring.buf, 3)
        glc.drawArrays(glc.LINES, 0, ring.count)
      }
    }

    function step(dt: number) {
      if (!dragging) {
        rotY += (0.16 + velY) * dt
        rotX += velX * dt
        velY *= Math.exp(-dt * 1.55)
        velX *= Math.exp(-dt * 1.9)
        rotX += (-0.16 - rotX) * Math.min(1, dt * 0.4)
        rotX = Math.max(-0.9, Math.min(0.9, rotX))
      }
      timeMs += dt * 1000
    }

    function frame(ts: number) {
      if (!running) return
      const dt = lastTs ? Math.min((ts - lastTs) / 1000, 0.05) : 0.016
      lastTs = ts
      step(dt)
      drawFrame(ts)
      raf = requestAnimationFrame(frame)
    }
    function start() {
      if (running || disposed || !ready || reducedMotion.matches || !visible || document.hidden) return
      running = true
      lastTs = 0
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
    function onPointerDown(e: PointerEvent) {
      if (reducedMotion.matches || !ready) return
      dragging = true
      velX = 0
      velY = 0
      lastX = e.clientX
      lastY = e.clientY
      lastMoveTs = e.timeStamp
      canvas!.setPointerCapture?.(e.pointerId)
      canvas!.style.cursor = "grabbing"
    }
    function onPointerMove(e: PointerEvent) {
      if (!dragging) return
      const dx = e.clientX - lastX
      const dy = e.clientY - lastY
      lastX = e.clientX
      lastY = e.clientY
      const dt = Math.max(0.008, (e.timeStamp - lastMoveTs) / 1000)
      lastMoveTs = e.timeStamp
      rotY += dx * 0.009
      rotX = Math.max(-0.9, Math.min(0.9, rotX + dy * 0.006))
      velY = Math.max(-7, Math.min(7, (dx * 0.009) / dt))
      velX = Math.max(-5, Math.min(5, (dy * 0.006) / dt))
      if (reducedMotion.matches) drawFrame(timeMs)
    }
    function onPointerUp(e: PointerEvent) {
      if (!dragging) return
      dragging = false
      try { canvas!.releasePointerCapture?.(e.pointerId) } catch { /* 忽略 */ }
      canvas!.style.cursor = "grab"
    }
    function onKeyDown(e: KeyboardEvent) {
      if (reducedMotion.matches) return
      if (e.key === "ArrowLeft") { velY -= 1.2; e.preventDefault() }
      else if (e.key === "ArrowRight") { velY += 1.2; e.preventDefault() }
      else if (e.key === "ArrowUp") { velX -= 0.9; e.preventDefault() }
      else if (e.key === "ArrowDown") { velX += 0.9; e.preventDefault() }
    }
    function onMotionChange() {
      stop()
      if (reducedMotion.matches) drawFrame(0)
      else start()
    }
    function onContextLost(e: Event) {
      e.preventDefault()
      stop()
    }
    function onContextRestored() {
      if (!disposed) setFallback(true)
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
    canvas.style.cursor = "grab"
    canvas.addEventListener("pointerdown", onPointerDown)
    canvas.addEventListener("pointermove", onPointerMove)
    canvas.addEventListener("pointerup", onPointerUp)
    canvas.addEventListener("pointercancel", onPointerUp)
    canvas.addEventListener("keydown", onKeyDown)
    canvas.addEventListener("webglcontextlost", onContextLost)
    canvas.addEventListener("webglcontextrestored", onContextRestored)
    document.addEventListener("visibilitychange", onVisibility)
    reducedMotion.addEventListener?.("change", onMotionChange)

    return () => {
      disposed = true
      stop()
      img.onload = null
      img.onerror = null
      ro.disconnect()
      io.disconnect()
      canvas.removeEventListener("pointerdown", onPointerDown)
      canvas.removeEventListener("pointermove", onPointerMove)
      canvas.removeEventListener("pointerup", onPointerUp)
      canvas.removeEventListener("pointercancel", onPointerUp)
      canvas.removeEventListener("keydown", onKeyDown)
      canvas.removeEventListener("webglcontextlost", onContextLost)
      canvas.removeEventListener("webglcontextrestored", onContextRestored)
      document.removeEventListener("visibilitychange", onVisibility)
      reducedMotion.removeEventListener?.("change", onMotionChange)
      try {
        glc.deleteBuffer(sphereBuf); glc.deleteBuffer(sphereNormalBuf); glc.deleteBuffer(sphereUvBuf); glc.deleteBuffer(sphereIdxBuf)
        for (const r of ringGeoms) glc.deleteBuffer(r.buf)
        if (tex) glc.deleteTexture(tex)
        glc.deleteProgram(sphereProg); glc.deleteProgram(lineProg)
        glc.getExtension("WEBGL_lose_context")?.loseContext()
      } catch { /* 忽略 */ }
    }
  }, [fallback])

  if (fallback) return <SeedOrb className={className} size={fallbackSize} />

  return (
    <div ref={hostRef} className={`seed-orb-3d ${className}`.trim()}>
      <canvas
        ref={canvasRef}
        tabIndex={0}
        role="img"
        aria-label="可拖拽旋转的 3D 种子球，带轨道环与高清纹理；支持方向键旋转"
        title="拖动旋转 · 方向键微调"
        onPointerLeave={(e) => { e.currentTarget.style.cursor = "grab" }}
      />
    </div>
  )
}
