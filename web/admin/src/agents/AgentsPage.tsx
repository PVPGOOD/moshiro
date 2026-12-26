import { useEffect, useState } from 'react'
import { SubNavLayout, type SubNavGroup } from '../components'
import { DiagSection } from './DiagSection'
import { MetricsSection } from './MetricsSection'
import { NodesSection } from './NodesSection'
import { StorageSection } from './StorageSection'
import { TasksSection } from './TasksSection'

type Tab = 'nodes' | 'tasks' | 'diag' | 'metrics' | 'storage'

const VALID_TABS = new Set<Tab>(['nodes', 'tasks', 'diag', 'metrics', 'storage'])

const AGENT_NAV: readonly SubNavGroup<Tab>[] = [
  {
    items: [
      { id: 'nodes', label: '节点管理' },
      { id: 'tasks', label: '互测任务' },
      { id: 'diag', label: '单测与诊断' },
      { id: 'metrics', label: '指标数据' },
      { id: 'storage', label: '磁盘与存储' },
    ],
  },
]

function initialTab(): Tab {
  const hash = window.location.hash.replace('#', '') as Tab
  return VALID_TABS.has(hash) ? hash : 'nodes'
}

export function AgentsPage() {
  const [tab, setTab] = useState<Tab>(initialTab)

  function selectTab(next: Tab) {
    setTab(next)
    window.history.replaceState(null, '', `${window.location.pathname}#${next}`)
  }

  useEffect(() => {
    function onHashChange() {
      const next = window.location.hash.replace('#', '') as Tab
      if (VALID_TABS.has(next)) setTab(next)
    }
    window.addEventListener('hashchange', onHashChange)
    return () => window.removeEventListener('hashchange', onHashChange)
  }, [])

  return (
    <>
      <h1 className="page-title">节点</h1>
      <SubNavLayout
        ariaLabel="节点导航"
        groups={AGENT_NAV}
        activeId={tab}
        onSelect={selectTab}
      >
        {tab === 'nodes' ? <NodesSection /> : tab === 'tasks' ? <TasksSection /> : tab === 'diag' ? <DiagSection /> : tab === 'metrics' ? <MetricsSection /> : <StorageSection />}
      </SubNavLayout>
    </>
  )
}
