import { useState } from 'react'
import { Badge, Card } from '../components'
import { THEME_OPTIONS, applyTheme, getStoredTheme, type ThemePalette } from '@shared/theme'

export function AppearanceSection() {
  const [current, setCurrent] = useState<ThemePalette>(getStoredTheme)

  function selectTheme(next: ThemePalette) {
    setCurrent(next)
    applyTheme(next)
  }

  return (
    <div className="ui-stack">
      <div className="ui-section-head">
        <div>
          <h2>外观</h2>
          <p className="ui-section-desc">选择亮色主题的白系色阶，偏好仅保存在当前浏览器。</p>
        </div>
      </div>
      <Card>
        <div className="theme-grid" role="group" aria-label="亮色白系主题">
          {THEME_OPTIONS.map(option => {
            const active = current === option.code
            return (
              <button
                key={option.code}
                type="button"
                className="theme-option"
                aria-pressed={active}
                onClick={() => selectTheme(option.code)}
              >
                <div className="theme-swatches" aria-hidden="true">
                  {option.swatches.map((hex, i) => (
                    <span key={i} className="theme-swatch" style={{ backgroundColor: hex }} />
                  ))}
                </div>
                <div className="theme-option-title">
                  <span>{option.label}</span>
                  {active && <Badge tone="neutral">当前</Badge>}
                </div>
                <span className="theme-option-desc">{option.description}</span>
              </button>
            )
          })}
        </div>
      </Card>
    </div>
  )
}
