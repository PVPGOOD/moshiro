import { useEffect, useRef, useState } from 'react'
import { APPEARANCE_DEFAULTS, APPEARANCE_RANGES, resetAppearance, setAppearance, useAppearance, type AppearanceSettings } from './appearance'
import { PHOTO_GROUPS, PHOTOS } from './backgrounds'

type Tab = 'weather' | 'background'

type SliderName = keyof typeof APPEARANCE_RANGES

interface Slider {
  name: SliderName
  label: string
  /** 悬停提示。 */
  hint?: string
  /** 数值怎么显示：默认是百分比。 */
  format?: (value: number) => string
}

const percent = (value: number) => `${Math.round(value * 100)}%`

const WEATHER_SLIDERS: Slider[] = [
  { name: 'density', label: '数量' },
  { name: 'speed', label: '速度' },
  { name: 'wind', label: '风力' },
  { name: 'size', label: '大小' },
  { name: 'blur', label: '虚化' },
  { name: 'opacity', label: '透明度' },
]

const WEATHER_SWITCHES: { name: 'mouse' | 'bullet'; label: string; hint: string }[] = [
  { name: 'mouse', label: '鼠标拨动', hint: '鼠标经过时把雪推开、带起风' },
  { name: 'bullet', label: '子弹时间', hint: '鼠标停住时，周围的雪慢下来' },
]

const BACKGROUND_SLIDERS: Slider[] = [
  { name: 'bgBlur', label: '再模糊', format: (value) => `${value}px` },
  { name: 'parallax', label: '晃动' },
  { name: 'bgVeil', label: '遮罩', hint: '盖在背景图上的那层灰色（暗色）/ 白色（亮色），0% 就是不盖' },
]

const WEATHER_KEYS: (keyof AppearanceSettings)[] = ['enabled', 'density', 'speed', 'wind', 'size', 'blur', 'opacity', 'bullet', 'mouse']
type Quality = 'blur' | 'sharp' | 'original'

const QUALITY_OPTIONS: { value: Quality; label: string; hint: string }[] = [
  { value: 'blur', label: '模糊', hint: '预先模糊过的图，最小（约 200–400KB）' },
  { value: 'sharp', label: '清晰', hint: '不模糊，压缩过的图（约 200–400KB）' },
  { value: 'original', label: '原图', hint: '不模糊，没压缩的原图（每张约 0.3–2MB，PNG 的更大）' },
]

const BACKGROUND_KEYS: (keyof AppearanceSettings)[] = ['photo', 'bgBlurred', 'bgBlur', 'bgOriginal', 'sway', 'parallax', 'bgVeil']

function SliderRow({ slider, settings, disabled }: { slider: Slider; settings: AppearanceSettings; disabled?: boolean }) {
  const { name, label, hint, format = percent } = slider
  return (
    <label className="appearance-row" title={hint}>
      <span>{label}</span>
      <input type="range" {...APPEARANCE_RANGES[name]} value={settings[name]} disabled={disabled} onChange={(event) => setAppearance({ [name]: Number(event.target.value) })} />
      <output>{format(settings[name])}</output>
    </label>
  )
}

function SwitchRow({ label, hint, checked, disabled, onChange, master }: { label: string; hint?: string; checked: boolean; disabled?: boolean; onChange: (checked: boolean) => void; master?: boolean }) {
  return (
    <label className={`appearance-row appearance-row-switch${master ? ' appearance-master' : ''}`} title={hint}>
      <span>{label}</span>
      <span className="appearance-switch">
        <input type="checkbox" checked={checked} disabled={disabled} onChange={(event) => onChange(event.target.checked)} />
        <span />
      </span>
    </label>
  )
}

/**
 * 右下角的「外观」：一个小按钮，点开是分类的设置面板，改动立刻生效并记在浏览器里。
 * 分类：「下雪」（雪的数量、速度、风力等）和「背景」（背景的额外模糊、跟着鼠标晃动的幅度）。
 */
export function AppearancePanel() {
  const settings = useAppearance()
  const [open, setOpen] = useState(false)
  const [tab, setTab] = useState<Tab>('weather')
  const root = useRef<HTMLDivElement>(null)

  useEffect(() => {
    if (!open) return
    const outside = (event: PointerEvent) => {
      if (root.current && !root.current.contains(event.target as Node)) setOpen(false)
    }
    const escape = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setOpen(false)
    }
    document.addEventListener('pointerdown', outside)
    document.addEventListener('keydown', escape)
    return () => {
      document.removeEventListener('pointerdown', outside)
      document.removeEventListener('keydown', escape)
    }
  }, [open])

  // 画质：模糊 / 清晰（不模糊，压缩）/ 原图（不模糊，没压缩）
  const quality: Quality = settings.bgBlurred ? 'blur' : settings.bgOriginal ? 'original' : 'sharp'
  const setQuality = (value: Quality) => setAppearance({ bgBlurred: value === 'blur', bgOriginal: value === 'original' })
  const keys = tab === 'weather' ? WEATHER_KEYS : BACKGROUND_KEYS
  const changed = keys.some((name) => settings[name] !== APPEARANCE_DEFAULTS[name])

  return (
    <div ref={root} className="appearance">
      <div className="appearance-panel" data-open={open} role="dialog" aria-label="外观设置" aria-hidden={!open}>
        <div className="appearance-tabs" data-tab={tab} role="tablist">
          <button type="button" role="tab" aria-selected={tab === 'weather'} tabIndex={open ? 0 : -1} onClick={() => setTab('weather')}>
            下雪
          </button>
          <button type="button" role="tab" aria-selected={tab === 'background'} tabIndex={open ? 0 : -1} onClick={() => setTab('background')}>
            背景
          </button>
        </div>
        {tab === 'weather' ? (
          <div className="appearance-body" key="weather" data-off={!settings.enabled}>
            <SwitchRow master label="下雪" checked={settings.enabled} onChange={(enabled) => setAppearance({ enabled })} />
            {WEATHER_SLIDERS.map((slider) => (
              <SliderRow key={slider.name} slider={slider} settings={settings} disabled={!settings.enabled} />
            ))}
            {WEATHER_SWITCHES.map(({ name, label, hint }) => (
              <SwitchRow key={name} label={label} hint={hint} checked={settings[name]} disabled={!settings.enabled} onChange={(checked) => setAppearance({ [name]: checked })} />
            ))}
          </div>
        ) : (
          <div className="appearance-body" key="background">
            {PHOTO_GROUPS.map((group) => (
              <div key={group} role="group" aria-label={group}>
                <div className="appearance-group-title">{group}</div>
                <div className="appearance-choices">
                  {PHOTOS.filter((photo) => photo.group === group).map(({ id, label, light }) => (
                    <button key={id} type="button" className="appearance-choice" aria-pressed={settings.photo === id} onClick={() => setAppearance({ photo: id })}>
                      <img src={light.blur} alt="" loading="lazy" />
                      {label}
                    </button>
                  ))}
                </div>
              </div>
            ))}
            <div className="appearance-row appearance-row-segment" role="group" aria-label="背景画质">
              <span>画质</span>
              <div className="appearance-segment">
                {QUALITY_OPTIONS.map(({ value, label, hint }) => (
                  <button key={value} type="button" title={hint} aria-pressed={quality === value} onClick={() => setQuality(value)}>
                    {label}
                  </button>
                ))}
              </div>
            </div>
            <SliderRow slider={BACKGROUND_SLIDERS[0]} settings={settings} disabled={quality !== 'blur'} />
            <SwitchRow label="背景晃动" hint="关掉就不跟着鼠标晃" checked={settings.sway} onChange={(sway) => setAppearance({ sway })} />
            <SliderRow slider={BACKGROUND_SLIDERS[1]} settings={settings} disabled={!settings.sway} />
            <SliderRow slider={BACKGROUND_SLIDERS[2]} settings={settings} />
          </div>
        )}
        <button type="button" className="appearance-reset" disabled={!changed} tabIndex={open ? 0 : -1} onClick={() => resetAppearance(keys)}>
          恢复默认
        </button>
      </div>
      <button type="button" className="appearance-fab" aria-label="外观设置" aria-expanded={open} title="外观设置" onClick={() => setOpen(!open)}>
        <svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" aria-hidden="true">
          <path d="M12 2v20M3.3 7l17.4 10M3.3 17L20.7 7M9 3.8l3 2.4 3-2.4M9 20.2l3-2.4 3 2.4" />
        </svg>
      </button>
    </div>
  )
}
