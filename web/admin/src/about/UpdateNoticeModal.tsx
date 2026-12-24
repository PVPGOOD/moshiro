import { useEffect, useState, type ReactNode } from 'react'
import confetti from 'canvas-confetti'
import ReactMarkdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { Modal } from '../components/Modal'
import { type ChangelogCategory } from '../api'

export type UpdateSummary = {
  fromVersion: string
  toVersion: string
  fromNotes?: string
  notes: string
  categories?: ChangelogCategory[]
}

const MUTE_KEY = 'moshiro_update_notice_muted_date'
const JUST_UPDATED_KEY = 'moshiro_just_updated'

function headingBadge(children: ReactNode, categories?: ChangelogCategory[]) {
  const text = String(Array.isArray(children) ? children.join('') : children ?? '').trim()
  const match = categories?.find(cat => cat.label === text)
  if (match) {
    return <span className="changelog-tag" data-tone={match.tone}>{match.label}</span>
  }
  return children
}

function ChangelogMarkdown({ content, categories }: { content: string; categories?: ChangelogCategory[] }) {
  return (
    <div className="changelog-md">
      <ReactMarkdown
        remarkPlugins={[remarkGfm]}
        components={{
          a: ({ href, children }) => (
            <a href={href} target="_blank" rel="noreferrer">{children}</a>
          ),
          h2: ({ children }) => <h4>{headingBadge(children, categories)}</h4>,
          h3: ({ children }) => <h5>{headingBadge(children, categories)}</h5>,
        }}
      >
        {content}
      </ReactMarkdown>
    </div>
  )
}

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

  const sameVersion = Boolean(summary?.fromVersion && summary?.toVersion && summary.fromVersion === summary.toVersion)

  return (
    <Modal open={open && summary !== null} title="更新说明" size="wide" onClose={handleClose}>
      {summary && (
        <div className="update-notice">
          <div className="update-version-flow">
            {summary.fromVersion && !sameVersion ? (
              <>
                <code>{summary.fromVersion}</code>
                <span aria-hidden="true">→</span>
                <code className="update-version-new">{summary.toVersion || '当前版本'}</code>
              </>
            ) : (
              <code className="update-version-new">{summary.toVersion || '当前版本'}</code>
            )}
          </div>
          <div className="update-notes-compare">
            <div className="update-notes-pane">
              <div className="update-notes-pane-head">
                <h3>上一版本</h3>
                <code>{summary.fromVersion && !sameVersion ? summary.fromVersion : '—'}</code>
              </div>
              <div className="update-notes-scroll">
                <ChangelogMarkdown content={summary.fromNotes || '暂无上一版本更新日志。'} categories={summary.categories} />
              </div>
            </div>
            <div className="update-notes-pane is-current">
              <div className="update-notes-pane-head">
                <h3>当前 / 目标版本</h3>
                <code className="update-version-new">{summary.toVersion || '—'}</code>
              </div>
              <div className="update-notes-scroll">
                <ChangelogMarkdown content={summary.notes || '暂无更新说明。'} categories={summary.categories} />
              </div>
            </div>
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
