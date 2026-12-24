import { useEffect, useRef } from 'react'
import { getAppearance, subscribeAppearance } from './appearance'

interface Layer {
  size: readonly [number, number]
  speed: number
  alpha: number
  blur: number
  share: number
  wind: number
}

interface Particle {
  layer: number
  size: number
  x: number
  y: number
  fall: number
  pulse: number
  pulseFreq: number
  vx: number
  px: number
  py: number
  clock: number
  lift: number
  amp: number
  freq: number
  phase: number
}

const LAYERS: readonly Layer[] = [
  { size: [1.2, 2.2], speed: 30, alpha: 0.42, blur: 0.9, share: 0.45, wind: 0.55 },
  { size: [2.2, 3.8], speed: 56, alpha: 0.55, blur: 0.65, share: 0.35, wind: 0.85 },
  { size: [7, 14], speed: 98, alpha: 0.34, blur: 0.97, share: 0.2, wind: 1.15 },
]

const AREA_PER_PARTICLE = 8500
const MIN_PARTICLES = 60
const MAX_PARTICLES = 220
const WIND_NORMAL = 130
const WIND_GUST = 320
const PHONE = '(max-width: 640px), ((pointer: coarse) and (max-width: 900px))'
const MAX_STEP = 0.05
const GUST_CHANCE = 0.15
const LEFT_BIAS = 0.85
const WIND_INTERVAL = [1.5, 6] as const
const WIND_EASE_SECONDS = 1.1
const MOUSE_WIND = 0.35
const MOUSE_WIND_MAX = 380
const MOUSE_WIND_FADE_SECONDS = 0.7
const MOUSE_LEAN = 45
const MOUSE_RADIUS = 130
const MOUSE_PUSH = 900
const BULLET_DWELL_SECONDS = 0.25
const BULLET_RADIUS = 260
const BULLET_SLOWEST = 0.08
const BULLET_EASE_SECONDS = 0.35

const random = (min: number, max: number) => min + Math.random() * (max - min)
const clamp = (value: number, limit: number) => Math.max(-limit, Math.min(limit, value))

function parseColor(color: string): [number, number, number] {
  const probe = document.createElement('canvas')
  probe.width = 1
  probe.height = 1
  const ctx = probe.getContext('2d')
  if (!ctx) return [255, 255, 255]
  ctx.fillStyle = color
  ctx.fillRect(0, 0, 1, 1)
  const [r, g, b] = ctx.getImageData(0, 0, 1, 1).data
  return [r, g, b]
}

function makeSnowSprite(core: string, halo: string, layer: Layer): HTMLCanvasElement {
  const side = 64
  const sprite = document.createElement('canvas')
  sprite.width = side
  sprite.height = side
  const ctx = sprite.getContext('2d')
  if (!ctx) return sprite
  const solid = 0.42 * (1 - layer.blur)
  const [cr, cg, cb] = parseColor(core)
  const [hr, hg, hb] = parseColor(halo)
  const gradient = ctx.createRadialGradient(side / 2, side / 2, 0, side / 2, side / 2, side / 2)
  gradient.addColorStop(0, `rgba(${cr}, ${cg}, ${cb}, 1)`)
  gradient.addColorStop(solid, `rgba(${cr}, ${cg}, ${cb}, 1)`)
  const steps = 8
  for (let i = 1; i <= steps; i++) {
    const u = i / steps
    const alpha = 0.5 * (1 + Math.cos(Math.PI * u))
    const r = Math.round(cr + (hr - cr) * u)
    const g = Math.round(cg + (hg - cg) * u)
    const b = Math.round(cb + (hb - cb) * u)
    gradient.addColorStop(solid + (1 - solid) * u, `rgba(${r}, ${g}, ${b}, ${alpha.toFixed(3)})`)
  }
  ctx.fillStyle = gradient
  ctx.fillRect(0, 0, side, side)
  return sprite
}

export function SnowCanvas() {
  const canvasRef = useRef<HTMLCanvasElement>(null)

  useEffect(() => {
    if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) return
    const phone = window.matchMedia(PHONE)
    const canvas = canvasRef.current
    const context = canvas?.getContext('2d')
    if (!canvas || !context) return

    let width = 0
    let height = 0
    let ratio = 1
    let particles: Particle[] = []
    let settings = getAppearance()
    let sprites: HTMLCanvasElement[] = LAYERS.map(layer => makeSnowSprite('#ffffff', '#ffffff', layer))
    let frame = 0
    let last = 0
    let time = 0
    let wind = 0
    let windTarget = 0
    let windChangeAt = 0
    let pointerX: number | null = null
    let pointerY = 0
    let lastPointer: { x: number; t: number } | null = null
    let mouseWind = 0
    let lastMoveAt = 0
    let bullet = 0

    const tuned = (layer: Layer): Layer => ({ ...layer, blur: Math.max(0, Math.min(1, layer.blur + (settings.blur - 1) * 0.6)) })
    const readColors = () => {
      const style = getComputedStyle(document.documentElement)
      const core = style.getPropertyValue('--weather-core').trim() || '#ffffff'
      const halo = style.getPropertyValue('--weather-halo').trim() || '#dce6f5'
      sprites = LAYERS.map(layer => makeSnowSprite(core, halo, tuned(layer)))
    }
    const spawn = (layer: number, anywhere: boolean): Particle => {
      const spec = LAYERS[layer]
      return {
        layer,
        size: random(spec.size[0], spec.size[1]) * settings.size,
        x: random(0, width),
        y: anywhere ? random(0, height) : -spec.size[1] * 3,
        fall: random(0.55, 1.7),
        pulse: random(0, Math.PI * 2),
        pulseFreq: random(0.25, 0.8),
        vx: wind * spec.wind,
        px: 0,
        py: 0,
        clock: 0,
        lift: random(0.6, 1.4),
        amp: random(5, 18) * (layer + 1) * 0.6,
        freq: random(0.3, 0.9),
        phase: random(0, Math.PI * 2),
      }
    }
    const spawnX = () => {
      const pick = Math.random()
      if (pick < 0.5) return random(width * 0.65, width * 1.5)
      if (pick < 0.8) return random(width * 0.3, width * 0.65)
      return random(0, width * 0.3)
    }
    const respawn = (particle: Particle) => Object.assign(particle, spawn(particle.layer, false), { x: spawnX() })
    const layout = () => {
      ratio = Math.min(window.devicePixelRatio || 1, 2)
      width = window.innerWidth
      height = window.innerHeight
      canvas.width = Math.round(width * ratio)
      canvas.height = Math.round(height * ratio)
      const total = Math.round(Math.max(MIN_PARTICLES, Math.min(MAX_PARTICLES, Math.round((width * height) / AREA_PER_PARTICLE))) * settings.density)
      particles = []
      LAYERS.forEach((spec, layer) => {
        for (let i = 0; i < Math.round(total * spec.share); i++) particles.push(spawn(layer, true))
      })
    }
    const blow = () => {
      const strength = Math.random() < GUST_CHANCE ? random(0.45, 1) * WIND_GUST : random(0, 1) * WIND_NORMAL
      windTarget = (Math.random() < LEFT_BIAS ? -1 : 1) * strength * (Math.random() < 0.12 ? 0.1 : 1)
      windChangeAt = time + random(WIND_INTERVAL[0], WIND_INTERVAL[1])
    }
    const draw = (now: number) => {
      frame = requestAnimationFrame(draw)
      const frameDt = Math.min((now - (last || now)) / 1000, MAX_STEP)
      last = now
      time += frameDt
      if (time >= windChangeAt) blow()
      wind += (windTarget - wind) * (1 - Math.exp(-frameDt / WIND_EASE_SECONDS))
      mouseWind *= Math.exp(-frameDt / MOUSE_WIND_FADE_SECONDS)
      const lean = pointerX === null ? 0 : (pointerX / width - 0.5) * 2 * MOUSE_LEAN
      const blowing = (wind + mouseWind + lean) * settings.wind
      const dwelling = settings.bullet && pointerX !== null && time - lastMoveAt > BULLET_DWELL_SECONDS
      bullet += ((dwelling ? 1 : 0) - bullet) * (1 - Math.exp(-frameDt / BULLET_EASE_SECONDS))

      context.setTransform(ratio, 0, 0, ratio, 0, 0)
      context.clearRect(0, 0, width, height)
      for (const particle of particles) {
        const spec = LAYERS[particle.layer]
        let pace = 1
        if (bullet > 0.001 && pointerX !== null) {
          const near = 1 - Math.min(1, Math.hypot(particle.x - pointerX, particle.y - pointerY) / BULLET_RADIUS)
          pace = 1 - bullet * (1 - BULLET_SLOWEST) * near * near * (3 - 2 * near)
        }
        const dt = frameDt * pace
        particle.clock += dt
        const speed = spec.speed * settings.speed * particle.fall * (1 + 0.25 * Math.sin(particle.pulse + particle.clock * particle.pulseFreq))
        const wanted = blowing * spec.wind * particle.lift
        particle.vx += (wanted - particle.vx) * (1 - Math.exp(-dt / 0.6))
        if (settings.mouse && pointerX !== null && !dwelling) {
          const dx = particle.x - pointerX
          const dy = particle.y - pointerY
          const distance = Math.hypot(dx, dy)
          if (distance < MOUSE_RADIUS && distance > 0.5) {
            const power = (1 - distance / MOUSE_RADIUS) ** 2 * MOUSE_PUSH * dt
            particle.px += (dx / distance) * power
            particle.py += (dy / distance) * power
          }
        }
        particle.px *= Math.exp(-dt / 0.45)
        particle.py *= Math.exp(-dt / 0.45)
        const vy = speed + (windTarget - wind) * 0.04 * particle.lift + particle.py
        const vx = particle.vx + particle.px
        particle.y += vy * dt
        particle.x += vx * dt
        if (particle.y > height + particle.size * 3) {
          respawn(particle)
          continue
        }
        const span = width * 1.5 + 80
        if (particle.x < -40) particle.x += span
        else if (particle.x > width * 1.5 + 40) particle.x -= span
        const x = particle.x + Math.sin(particle.phase + particle.clock * particle.freq) * particle.amp
        const radius = particle.size * 2.2
        context.globalAlpha = Math.min(1, spec.alpha * settings.opacity)
        context.drawImage(sprites[particle.layer], x - radius, particle.y - radius, radius * 2, radius * 2)
      }
    }

    const start = () => {
      if (frame || phone.matches || !settings.enabled) return
      last = 0
      layout()
      frame = requestAnimationFrame(draw)
    }
    const stop = () => {
      cancelAnimationFrame(frame)
      frame = 0
      context.clearRect(0, 0, canvas.width, canvas.height)
    }
    const toggle = () => (phone.matches ? stop() : start())
    const move = (event: PointerEvent) => {
      const stamp = performance.now()
      if (lastPointer) {
        const seconds = Math.max((stamp - lastPointer.t) / 1000, 0.008)
        mouseWind = clamp(mouseWind + ((event.clientX - lastPointer.x) / seconds) * MOUSE_WIND * 0.25, MOUSE_WIND_MAX)
      }
      lastMoveAt = time
      lastPointer = { x: event.clientX, t: stamp }
      pointerX = event.clientX
      pointerY = event.clientY
    }
    const leave = () => {
      pointerX = null
      lastPointer = null
    }
    const resize = () => {
      if (!phone.matches) layout()
    }
    const changed = () => {
      const before = settings
      settings = getAppearance()
      if (!settings.enabled) return stop()
      if (!before.enabled) return start()
      if (before.blur !== settings.blur) readColors()
      if (before.density !== settings.density || before.size !== settings.size) layout()
    }
    const unsubscribe = subscribeAppearance(changed)
    readColors()
    start()
    phone.addEventListener('change', toggle)
    const observer = new MutationObserver(readColors)
    observer.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] })
    window.addEventListener('resize', resize)
    window.addEventListener('pointermove', move, { passive: true })
    document.documentElement.addEventListener('mouseleave', leave)
    return () => {
      cancelAnimationFrame(frame)
      unsubscribe()
      observer.disconnect()
      phone.removeEventListener('change', toggle)
      window.removeEventListener('resize', resize)
      window.removeEventListener('pointermove', move)
      document.documentElement.removeEventListener('mouseleave', leave)
    }
  }, [])

  return <canvas ref={canvasRef} className="weather-layer" aria-hidden="true" />
}
