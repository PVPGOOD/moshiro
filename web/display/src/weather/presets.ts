/**
 * 一层粒子（景深）：远景小、慢、淡；中景居中；近景大、快，但是糊成一团柔光（像对焦在背景上时前面飘过的雪）。
 * 大小、速度之外，blur 决定边缘有多虚：0 是一个实心的圆点，1 是整个圆都在渐变（没有实心的核）。
 */
export interface Layer {
  /** 大小范围（半径，CSS 像素）。 */
  size: readonly [number, number]
  /** 下落速度（像素/秒），每个粒子再乘一个随机系数。 */
  speed: number
  alpha: number
  /** 模糊程度：0 清晰，1 完全虚化。 */
  blur: number
  /** 这一层占总数的比例。 */
  share: number
  /** 这一层吃多少风（远处的轻、离得远，被风吹得少一点；近处的被吹得多）。 */
  wind: number
}

/**
 * 一种天气（雪、雨……）：引擎只管粒子的位置、风、鼠标，长什么样由预设决定。
 * 换成雨：新写一个 rain 预设（细长的线、速度快），在 App.tsx 里把 Weather 的 preset 换掉就行，引擎不用动。
 */
export interface Preset {
  layers: readonly Layer[]
  /** 每多少平方像素一个粒子，以及总数的上下限。 */
  areaPerParticle: number
  minParticles: number
  maxParticles: number
  /** 风速（像素/秒）：普通风的上限和阵风的上限。 */
  wind: { normal: number; gust: number }
  /** 给某一层做一张贴图：--weather-core 是粒子本身，--weather-halo 是外面的光晕（亮色底上用来托出白色）。 */
  makeSprite(core: string, halo: string, layer: Layer): HTMLCanvasElement
  /** 画一个在空中的粒子（x、y 是中心；vx、vy 是此刻的速度，雨要用它拉出方向）。 */
  draw(context: CanvasRenderingContext2D, sprite: HTMLCanvasElement, x: number, y: number, size: number, alpha: number, vx: number, vy: number): void
}

/** 把任意 CSS 颜色解析成 [r, g, b]（借一个 1×1 的画布）。 */
function parse(color: string): [number, number, number] {
  const probe = document.createElement('canvas')
  probe.width = 1
  probe.height = 1
  const context = probe.getContext('2d')
  if (!context) return [255, 255, 255]
  context.fillStyle = color
  context.fillRect(0, 0, 1, 1)
  const [r, g, b] = context.getImageData(0, 0, 1, 1).data
  return [r, g, b]
}

export const snow: Preset = {
  layers: [
    { size: [1.2, 2.2], speed: 30, alpha: 0.42, blur: 0.9, share: 0.45, wind: 0.55 },
    { size: [2.2, 3.8], speed: 56, alpha: 0.55, blur: 0.65, share: 0.35, wind: 0.85 },
    { size: [7, 14], speed: 98, alpha: 0.34, blur: 0.97, share: 0.2, wind: 1.15 },
  ],
  areaPerParticle: 8500,
  minParticles: 60,
  maxParticles: 220,
  wind: { normal: 130, gust: 320 },
  // 一个柔和的圆点：中间是 core 色（blur 越大这一块越小），往外渐变成 halo 色的光晕，边缘透明
  makeSprite(core, halo, layer) {
    const side = 64
    const sprite = document.createElement('canvas')
    sprite.width = side
    sprite.height = side
    const context = sprite.getContext('2d')
    if (!context) return sprite
    const solid = 0.42 * (1 - layer.blur)
    const [cr, cg, cb] = parse(core)
    const [hr, hg, hb] = parse(halo)
    const gradient = context.createRadialGradient(side / 2, side / 2, 0, side / 2, side / 2, side / 2)
    gradient.addColorStop(0, `rgba(${cr}, ${cg}, ${cb}, 1)`)
    gradient.addColorStop(solid, `rgba(${cr}, ${cg}, ${cb}, 1)`)
    // 羽化：从实心的核到边缘，透明度按余弦曲线（两头缓、中间陡）一点点退到 0，颜色同时从 core 过渡到 halo，所以没有一圈生硬的边
    const steps = 8
    for (let i = 1; i <= steps; i++) {
      const u = i / steps
      const alpha = 0.5 * (1 + Math.cos(Math.PI * u))
      const r = Math.round(cr + (hr - cr) * u)
      const g = Math.round(cg + (hg - cg) * u)
      const b = Math.round(cb + (hb - cb) * u)
      gradient.addColorStop(solid + (1 - solid) * u, `rgba(${r}, ${g}, ${b}, ${alpha.toFixed(3)})`)
    }
    context.fillStyle = gradient
    context.fillRect(0, 0, side, side)
    return sprite
  },
  draw(context, sprite, x, y, size, alpha) {
    const radius = size * 2.2
    context.globalAlpha = alpha
    context.drawImage(sprite, x - radius, y - radius, radius * 2, radius * 2)
  },
}
