import { useEffect, useRef, useState } from 'react'
import { AnimatePresence, motion } from 'motion/react'
import { api, errorMessage, type BuildInfo, type RuntimeInfo, type SystemState, type UpdateSnapshot } from '../api'
import { VersionSection } from './VersionSection'
import { UpdateSection, type UpdateAction } from './UpdateSection'
import { UpdateOverlay } from './UpdateOverlay'
import { saveJustUpdated } from './UpdateNoticeModal'

type Section = 'version' | 'update'

const sections: { id: Section; label: string }[] = [
  { id: 'version', label: '版本与环境' },
  { id: 'update', label: '更新与回滚' },
]

export function AboutPage() {
  const [section, setSection] = useState<Section>(() => (
    window.location.hash === '#update' ? 'update' : 'version'
  ))
  const [build, setBuild] = useState<BuildInfo | null>(null)
  const [runtime, setRuntime] = useState<RuntimeInfo | null>(null)
  const [state, setState] = useState<SystemState | null>(null)
  const [stateLabel, setStateLabel] = useState<string | undefined>(undefined)
  const [update, setUpdate] = useState<UpdateSnapshot | null>(null)
  const [loaded, setLoaded] = useState(false)
  const [busy, setBusy] = useState<UpdateAction | null>(null)
  const [error, setError] = useState('')
  const autoCheckedRef = useRef(false)
  const wasActiveRef = useRef(false)
  const updateStateRef = useRef<UpdateSnapshot['state'] | undefined>(undefined)
  updateStateRef.current = update?.state

  function selectSection(next: Section) {
    setSection(next)
    const target = next === 'update' ? `${window.location.pathname}#update` : window.location.pathname
    window.history.replaceState(null, '', target)
  }

  useEffect(() => {
    const controller = new AbortController()
    Promise.all([api.adminHealth(controller.signal), api.updateStatus(controller.signal)])
      .then(([health, snap]) => {
        if (health.build) setBuild(health.build)
        if (health.runtime) setRuntime(health.runtime)
        setState(health.state)
        setStateLabel(health.state_label)
        setUpdate(snap)
        setLoaded(true)
      })
      .catch(err => {
        if (!controller.signal.aborted) {
          setError(errorMessage(err))
          setLoaded(true)
        }
      })
    return () => controller.abort()
  }, [])

  useEffect(() => {
    if (section !== 'update' || !loaded) {
      autoCheckedRef.current = false
      return
    }
    if (autoCheckedRef.current) return
    if (updateStateRef.current === 'downloading' || updateStateRef.current === 'applying') return
    autoCheckedRef.current = true
    void runAction('check')
  }, [section, loaded])

  const isActive = update?.state === 'downloading' || update?.state === 'applying'
  useEffect(() => {
    if (!isActive) return
    wasActiveRef.current = true
    const timer = window.setInterval(() => {
      api.updateStatus().then(snap => {
        setUpdate(snap)
        if (wasActiveRef.current && snap.state === 'succeeded') {
          wasActiveRef.current = false
          saveJustUpdated({
            fromVersion: snap.previous_version || build?.version || snap.current_version,
            toVersion: snap.target_version || snap.current_version,
            fromNotes: snap.previous_release_notes,
            notes: snap.release_notes || snap.message || '',
            categories: snap.changelog_categories,
          })
          waitForRestartAndReload()
        }
      }).catch(() => {})
    }, 500)
    return () => window.clearInterval(timer)
  }, [isActive, build?.version])

  async function runAction(kind: UpdateAction) {
    setBusy(kind)
    setError('')
    try {
      let snap: UpdateSnapshot
      switch (kind) {
        case 'check':
          snap = await api.checkUpdate()
          break
        case 'download':
          snap = await api.downloadUpdate()
          break
        case 'apply':
          snap = await api.applyUpdate()
          if (snap.state === 'succeeded') {
            saveJustUpdated({
              fromVersion: build?.version || snap.current_version,
              toVersion: snap.target_version || snap.current_version,
              notes: snap.release_notes || snap.message || '',
            })
            waitForRestartAndReload()
          }
          break
        case 'pause':
          snap = await api.pauseUpdate()
          break
        case 'resume':
          snap = await api.resumeUpdate()
          break
        case 'cancel':
          snap = await api.cancelUpdate()
          break
        case 'rollback':
          snap = await api.rollbackUpdate()
          break
        case 'agents':
          snap = await api.setAgentsPaused(!update?.agents_paused)
          break
      }
      setUpdate(snap)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(null)
    }
  }

  function waitForRestartAndReload() {
    let attempts = 0
    const timer = window.setInterval(() => {
      attempts += 1
      api.adminHealth().then(res => {
        if (attempts >= 2 || (res.build && res.build.version !== build?.version)) {
          window.clearInterval(timer)
          window.location.href = '/overview'
        }
      }).catch(() => {
        if (attempts > 30) {
          window.clearInterval(timer)
          window.location.href = '/overview'
        }
      })
    }, 1000)
  }

  return (
    <>
      <h1 className="page-title">关于</h1>
      <UpdateOverlay
        update={update}
        onPause={() => void runAction('pause')}
        onCancel={() => void runAction('cancel')}
      />
      {error && <p className="error" role="alert">{error}</p>}
      <div className="about-layout">
        <nav className="about-nav" aria-label="关于导航">
          {sections.map(item => (
            <button
              key={item.id}
              type="button"
              className="about-nav-item"
              aria-current={section === item.id ? 'page' : undefined}
              onClick={() => selectSection(item.id)}
            >
              {item.label}
            </button>
          ))}
        </nav>

        <div className="about-content">
          <AnimatePresence mode="wait">
            {section === 'version' ? (
              <motion.div
                key="version"
                initial={{ opacity: 0, y: 4 }}
                animate={{ opacity: 1, y: 0 }}
                exit={{ opacity: 0, y: -4 }}
              >
                <VersionSection build={build} runtime={runtime} state={state} stateLabel={stateLabel} />
              </motion.div>
            ) : (
              <motion.div
                key="update"
                initial={{ opacity: 0, y: 4 }}
                animate={{ opacity: 1, y: 0 }}
                exit={{ opacity: 0, y: -4 }}
              >
                <UpdateSection
                  currentVersion={build?.version}
                  update={update}
                  isContainer={runtime?.mode === 'container'}
                  busy={busy}
                  onAction={kind => void runAction(kind)}
                />
              </motion.div>
            )}
          </AnimatePresence>
        </div>
      </div>
    </>
  )
}
