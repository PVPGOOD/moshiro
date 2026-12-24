import { useEffect, useState } from 'react'
import confetti from 'canvas-confetti'
import { Modal } from '../components/Modal'

export type UpdateSummary = {
  fromVersion: string
  toVersion: string
  notes: string
}

const MUTE_KEY = 'moshiro_update_notice_muted_date'
const JUST_UPDATED_KEY = 'moshiro_just_updated'

function todayKey() {
  const now = new Date()
  return `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, '0')}-${String(now.getDate()).padStart(2, '0')}`
}

export function isUpdateNoticeMutedToday() {
  try {
    return localStorage.getItem(MUTE_KEY) === todayKey()
  } catch {
    return false
  }
}

export function saveJustUpdated(summary: UpdateSummary) {
  try {
    sessionStorage.setItem(JUST_UPDATED_KEY, JSON.stringify(summary))
  } catch {}
}

export function consumeJustUpdated(): UpdateSummary | null {
  try {
    const raw = sessionStorage.getItem(JUST_UPDATED_KEY)
    if (!raw) return null
    sessionStorage.removeItem(JUST_UPDATED_KEY)
    return JSON.parse(raw) as UpdateSummary
  } catch {
    return null
  }
}

export function UpdateNoticeModal({ open, summary, celebrate, onClose }: {
  open: boolean
  summary: UpdateSummary | null
  celebrate?: boolean
  onClose: () => void
}) {
  const [muteToday, setMuteToday] = useState(false)

  useEffect(() => {
    if (!open || !celebrate) return
    if (window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) return
    void confetti({
      particleCount: 55,
      spread: 65,
      startVelocity: 32,
      origin: { y: 0.55 },
      colors: ['#235c3d', '#58685b', '#a87c24', '#8fb39b'],
    })
  }, [open, celebrate])

  function handleClose() {
    if (muteToday) {
      try { localStorage.setItem(MUTE_KEY, todayKey()) } catch {}
    }
    setMuteToday(false)
    onClose()
  }

  return (
    <Modal open={open && summary !== null} title="更新完成" onClose={handleClose}>
      {summary && (
        <div className="update-notice">
          <div className="update-version-flow">
            <code>{summary.fromVersion || '上一版本'}</code>
            <span aria-hidden="true">→</span>
            <code className="update-version-new">{summary.toVersion || '当前版本'}</code>
          </div>
          <div className="update-notes-box">
            <h3>更新内容</h3>
            <p>{summary.notes || '已完成版本升级，重启后生效。'}</p>
          </div>
          <div className="update-notice-foot">
            <label className="remember-field" style={{ margin: 0 }}>
              <input type="checkbox" checked={muteToday} onChange={event => setMuteToday(event.target.checked)} />
              <span>今日不弹出</span>
            </label>
            <button type="button" className="button primary" onClick={handleClose}>关闭</button>
          </div>
        </div>
      )}
    </Modal>
  )
}
