import { useState } from 'react'
import { AnimatePresence, motion } from 'motion/react'
import { sectionMotion } from '@shared/motion'
import { VersionSection } from './VersionSection'
import { UpdateSection } from './UpdateSection'
import { UpdateOverlay } from './UpdateOverlay'
import { useUpdateController } from './useUpdateController'

type Section = 'version' | 'update'

const sections: { id: Section; label: string }[] = [
  { id: 'version', label: '版本与环境' },
  { id: 'update', label: '更新与回滚' },
]

export function AboutPage() {
  const [section, setSection] = useState<Section>(() => (
    window.location.hash === '#update' ? 'update' : 'version'
  ))
  const {
    build,
    runtime,
    state,
    stateLabel,
    update,
    logs,
    logsLoading,
    policySaving,
    busy,
    error,
    runAction,
    refreshLogs,
    saveMirrorPolicy,
  } = useUpdateController(section === 'update')

  function selectSection(next: Section) {
    setSection(next)
    const target = next === 'update' ? `${window.location.pathname}#update` : window.location.pathname
    window.history.replaceState(null, '', target)
  }

  const isContainer = runtime?.mode === 'container'

  return (
    <>
      <h1 className="page-title">关于</h1>
      <UpdateOverlay
        update={update}
        isContainer={isContainer}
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
              <motion.div key="version" {...sectionMotion}>
                <VersionSection
                  build={build}
                  webVersion={update?.web_version || build?.version}
                  runtime={runtime}
                  state={state}
                  stateLabel={stateLabel}
                />
              </motion.div>
            ) : (
              <motion.div key="update" {...sectionMotion}>
                <UpdateSection
                  currentVersion={build?.version}
                  update={update}
                  isContainer={isContainer}
                  busy={busy}
                  logs={logs}
                  logsLoading={logsLoading}
                  policySaving={policySaving}
                  onAction={kind => void runAction(kind)}
                  onRefreshLogs={() => void refreshLogs()}
                  onSaveMirrorPolicy={saveMirrorPolicy}
                />
              </motion.div>
            )}
          </AnimatePresence>
        </div>
      </div>
    </>
  )
}
