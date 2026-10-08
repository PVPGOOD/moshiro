import { useEffect, type RefObject } from 'react'
import type { Layer, Preset } from './presets'
import { getAppearance, subscribeAppearance } from '../appearance'

/** 手机和窄屏不画。 */
const PHONE = '(max-width: 640px), ((pointer: coarse) and (max-width: 900px))'
/** 单帧最长的时间步（秒）：切回标签页等造成长时间没画时，别让粒子一下子跳很远。 */
const MAX_STEP = 0.05

/** 风：每隔一阵（1.5–6 秒）随机换一个目标风速（像素/秒，正是向右，负是向左），偶尔来一阵很大的阵风；实际风速慢慢追上目标，所以是「一阵一阵」的。 */
const GUST_CHANCE = 0.15
/** 风向偏向左边（自右向左吹）的概率：剩下的偶尔反向吹一下。 */
const LEFT_BIAS = 0.85
const WIND_INTERVAL = [1.5, 6] as const
/** 实际风速追上目标的时间常数（秒）：越大风越「绵」。 */
const WIND_EASE_SECONDS = 1.1

/**
 * 和鼠标的互动：
 * - 鼠标横向快速移动，会把粒子向同一个方向吹（鼠标速度 × MOUSE_WIND，叠加在风上，之后慢慢散去）；
 * - 鼠标在窗口左边、右边，粒子会轻轻往那一侧飘一点（MOUSE_LEAN 像素/秒，在最边上时的值）；
 * - 鼠标附近 MOUSE_RADIUS 像素内的粒子会被推开。
 */
const MOUSE_WIND = 0.35
const MOUSE_WIND_MAX = 380
const MOUSE_WIND_FADE_SECONDS = 0.7
const MOUSE_LEAN = 45
const MOUSE_RADIUS = 130
const MOUSE_PUSH = 900

/**
 * 子弹时间：鼠标在一个点上停住超过 BULLET_DWELL_SECONDS 秒，以它为中心 BULLET_RADIUS 像素内的雪就慢下来（中心最慢，只有 BULLET_SLOWEST 倍速，往外渐渐恢复），
 * 看起来像时间在那一小块地方几乎停住；鼠标一动，慢动作就散开（BULLET_EASE_SECONDS 是进入和退出的快慢）。鼠标停住的时候不再拨动雪，只是慢下来。
 */
const BULLET_DWELL_SECONDS = 0.25
const BULLET_RADIUS = 260
const BULLET_SLOWEST = 0.08
const BULLET_EASE_SECONDS = 0.35

interface Particle {
  layer: number
  size: number
  x: number
  y: number
  /** 下落速度的随机系数，以及忽快忽慢的相位和频率。 */
  fall: number
  pulse: number
  pulseFreq: number
  /** 水平速度（像素/秒），被风吹着慢慢追上风速 × 这个粒子自己吃风的系数。 */
  vx: number
  /** 被鼠标推开的额外速度（像素/秒），会衰减。 */
  px: number
  py: number
  /** 这个粒子自己的时钟（秒）：在子弹时间里走得慢，晃动和忽快忽慢也跟着慢。 */
  clock: number
  lift: number
  amp: number
  freq: number
  phase: number
}

const random = (min: number, max: number) => min + Math.random() * (max - min)
const clamp = (value: number, limit: number) => Math.max(-limit, Math.min(limit, value))

/**
 * 天气（雪、雨……）的引擎：一块铺满窗口的画布，放在背景图的上面、所有内容的下面（和背景同一层），不接收鼠标。
 * - 粒子分远、中、近三层（见 preset.layers），每层大小、速度、透明度、虚化程度、吃风的多少都不同，近景最糊最大，远景最小最淡，有景深；
 * - 每个粒子下落速度各不相同、还会忽快忽慢；风是随机的一阵一阵（方向、大小、间隔都随机，偶尔有阵风）；鼠标会拨动粒子、带起风（见 MOUSE_*）；
 * - 颜色取自令牌 --weather-core / --weather-halo（亮色、暗色各一套），切换主题时自动换；
 * - 帧率跟着显示器走（每个显示帧画一次，位置按真实经过的时间算，165 Hz 的屏幕上速度也一样）；
 *   开了「减少动态效果」，或者在手机和窄屏上，就不画；窗口大小变了就重新排布。
 */
export function useWeather(canvasRef: RefObject<HTMLCanvasElement | null>, preset: Preset) {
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
    let sprites: HTMLCanvasElement[] = preset.layers.map((layer) => preset.makeSprite('#ffffff', '#ffffff', layer))
    let frame = 0
    let last = 0
    let time = 0
    let wind = 0
    let windTarget = 0
    let windChangeAt = 0
    // 鼠标：位置（CSS 像素，没动过为 null）、上一次的位置和时间（算速度用）、鼠标带起的风
    let pointerX: number | null = null
    let pointerY = 0
    let lastPointer: { x: number; t: number } | null = null
    let mouseWind = 0
    // 子弹时间：鼠标最后一次动是什么时候（秒，引擎自己的时钟）、慢动作现在有多强（0–1）
    let lastMoveAt = 0
    let bullet = 0

    const tuned = (layer: Layer): Layer => ({ ...layer, blur: Math.max(0, Math.min(1, layer.blur + (settings.blur - 1) * 0.6)) })
    const readColors = () => {
      const style = getComputedStyle(document.documentElement)
      const core = style.getPropertyValue('--weather-core').trim() || '#ffffff'
      const halo = style.getPropertyValue('--weather-halo').trim() || '#ffffff'
      sprites = preset.layers.map((layer) => preset.makeSprite(core, halo, tuned(layer)))
    }
    const spawn = (layer: number, anywhere: boolean): Particle => {
      const spec = preset.layers[layer]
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
    // 新粒子从顶上落下：不一定从哪一块，右上最多（风大多向左吹，吹着吹着就到了画面中间），中上、左上少一些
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
      const total = Math.round(Math.max(preset.minParticles, Math.min(preset.maxParticles, Math.round((width * height) / preset.areaPerParticle))) * settings.density)
      particles = []
      preset.layers.forEach((spec, layer) => {
        for (let i = 0; i < Math.round(total * spec.share); i++) particles.push(spawn(layer, true))
      })
    }
    const blow = () => {
      // 随机方向、随机大小；一成多的时候是阵风（风速大得多）；有时候几乎无风
      const strength = Math.random() < GUST_CHANCE ? random(0.45, 1) * preset.wind.gust : random(0, 1) * preset.wind.normal
      windTarget = (Math.random() < LEFT_BIAS ? -1 : 1) * strength * (Math.random() < 0.12 ? 0.1 : 1)
      windChangeAt = time + random(WIND_INTERVAL[0], WIND_INTERVAL[1])
    }
    const draw = (now: number) => {
      frame = requestAnimationFrame(draw)
      const frameDt = Math.min((now - (last || now)) / 1000, MAX_STEP)
      last = now
      const dt = frameDt
      time += dt
      if (time >= windChangeAt) blow()
      wind += (windTarget - wind) * (1 - Math.exp(-dt / WIND_EASE_SECONDS))
      mouseWind *= Math.exp(-dt / MOUSE_WIND_FADE_SECONDS)
      // 鼠标在窗口左边/右边时，整体向那一侧轻轻偏一点
      const lean = pointerX === null ? 0 : (pointerX / width - 0.5) * 2 * MOUSE_LEAN
      const blowing = (wind + mouseWind + lean) * settings.wind
      const dwelling = settings.bullet && pointerX !== null && time - lastMoveAt > BULLET_DWELL_SECONDS
      bullet += ((dwelling ? 1 : 0) - bullet) * (1 - Math.exp(-dt / BULLET_EASE_SECONDS))

      context.setTransform(ratio, 0, 0, ratio, 0, 0)
      context.clearRect(0, 0, width, height)
      for (const particle of particles) {
        const spec = preset.layers[particle.layer]
        // 子弹时间：离鼠标越近，这个粒子的时间走得越慢
        let pace = 1
        if (bullet > 0.001 && pointerX !== null) {
          const near = 1 - Math.min(1, Math.hypot(particle.x - pointerX, particle.y - pointerY) / BULLET_RADIUS)
          pace = 1 - bullet * (1 - BULLET_SLOWEST) * near * near * (3 - 2 * near)
        }
        const dt = frameDt * pace
        particle.clock += dt
        // 下落：层的速度 × 这个粒子自己的随机系数 × 忽快忽慢（±25%）；阵风还会带一点上升或下压的扰动
        const speed = spec.speed * settings.speed * particle.fall * (1 + 0.25 * Math.sin(particle.pulse + particle.clock * particle.pulseFreq))
        // 水平：被风吹着，速度慢慢追上「风速 × 这一层吃风的程度 × 这个的系数」
        const wanted = blowing * spec.wind * particle.lift
        particle.vx += (wanted - particle.vx) * (1 - Math.exp(-dt / 0.6))
        // 鼠标拨动：离鼠标越近推得越狠，推开的速度很快衰减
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
        // 出了左右边就绕到另一边（右边多留了半个窗口：风向左吹，粒子从右边外面进来）
        const span = width * 1.5 + 80
        if (particle.x < -40) particle.x += span
        else if (particle.x > width * 1.5 + 40) particle.x -= span
        const x = particle.x + Math.sin(particle.phase + particle.clock * particle.freq) * particle.amp
        preset.draw(context, sprites[particle.layer], x, particle.y, particle.size, Math.min(1, spec.alpha * settings.opacity), vx, vy)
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
    // 手机和窄屏：不画（转屏、拖窗口变宽变窄时跟着开关）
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

    // 设置变了：开关、数量、大小要重新排布，虚化要重做贴图，其余（速度、风、透明度等）下一帧自然读到新值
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
  }, [canvasRef, preset])
}
