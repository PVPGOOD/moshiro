import { useEffect, useState } from 'react'
import { AnimatePresence, motion } from 'motion/react'
import { api, errorMessage, type BuildInfo, type RuntimeInfo, type SystemState, type UpdateSnapshot } from '../api'
import { VersionSection } from './VersionSection'
import { UpdateSection, type UpdateAction } from './UpdateSection'

type Section = 'version' | 'update'

const sections: { id: Section; label: string }[] = [
  { id: 'version', label: '版本与环境' },
  { id: 'update', label: '更新与回滚' },
]

export function AboutPage() {
  const [section, setSection] = useState<Section>('version')
  const [build, setBuild] = useState<BuildInfo | null>(null)
  const [runtime, setRuntime] = useState<RuntimeInfo | null>(null)
  const [state, setState] = useState<SystemState | null>(null)
  const [stateLabel, setStateLabel] = useState<string | undefined>(undefined)
  const [update, setUpdate] = useState<UpdateSnapshot | null>(null)
  const [busy, setBusy] = useState<UpdateAction | null>(null)
  const [error, setError] = useState('')

  useEffect(() => {
    const controller = new AbortController()
    Promise.all([api.adminHealth(controller.signal), api.updateStatus(controller.signal)])
      .then(([health, snap]) => {
        if (health.build) setBuild(health.build)
        if (health.runtime) setRuntime(health.runtime)
        setState(health.state)
        setStateLabel(health.state_label)
        setUpdate(snap)
      })
      .catch(err => {
        if (!controller.signal.aborted) setError(errorMessage(err))
      })
    return () => controller.abort()
  }, [])

  const isActive = update?.state === 'downloading' || update?.state === 'applying'
  useEffect(() => {
    if (!isActive) return
    const timer = window.setInterval(() => {
      api.updateStatus().then(setUpdate).catch(() => {})
    }, 500)
    return () => window.clearInterval(timer)
  }, [isActive])

  async function runAction(kind: UpdateAction) {
    setBusy(kind)
    setError('')
    try {
      let snap: UpdateSnapshot
      switch (kind) {
        case 'check':
          snap = await api.checkUpdate()
          break
        case 'apply':
          snap = await api.applyUpdate()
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

  return (
    <>
      <h1 className="page-title">关于</h1>
      {error && <p className="error" role="alert">{error}</p>}
      <div className="about-layout">
        <nav className="about-nav" aria-label="关于导航">
          {sections.map(item => (
            <button
              key={item.id}
              type="button"
              className="about-nav-item"
              aria-current={section === item.id ? 'page' : undefined}
              onClick={() => setSection(item.id)}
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
