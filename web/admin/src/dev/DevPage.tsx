import { useEffect, useState } from 'react'
import { SubNavLayout, type SubNavGroup } from '../components'
import { ApiKeysSection, ApiKeyScopesSection } from './ApiKeysSection'
import { McpSection } from './McpSection'

type Tab = 'keys' | 'scopes' | 'mcp'

const VALID_TABS = new Set<Tab>(['keys', 'scopes', 'mcp'])

const DEV_NAV: readonly SubNavGroup<Tab>[] = [
  {
    label: 'API Key',
    items: [
      { id: 'keys', label: '密钥管理' },
      { id: 'scopes', label: '权限配置' },
    ],
  },
  {
    label: 'MCP',
    items: [
      { id: 'mcp', label: 'MCP 运维' },
    ],
  },
]

function initialTab(): Tab {
  const hash = window.location.hash.replace('#', '') as Tab
  if (hash === 'tools' as string) return 'scopes'
  return VALID_TABS.has(hash) ? hash : 'keys'
}

export function DevPage() {
  const [tab, setTab] = useState<Tab>(initialTab)
  const [selectedKeyId, setSelectedKeyId] = useState<number | null>(null)

  function selectTab(next: Tab) {
    setTab(next)
    window.history.replaceState(null, '', `${window.location.pathname}#${next}`)
  }

  useEffect(() => {
    function onHashChange() {
      const hash = window.location.hash.replace('#', '')
      if (hash === 'tools') {
        setTab('scopes')
        return
      }
      if (VALID_TABS.has(hash as Tab)) setTab(hash as Tab)
    }
    window.addEventListener('hashchange', onHashChange)
    return () => window.removeEventListener('hashchange', onHashChange)
  }, [])

  function editKeyScopes(id: number) {
    setSelectedKeyId(id)
    selectTab('scopes')
  }

  return (
    <>
      <h1 className="page-title">开发</h1>
      <SubNavLayout
        ariaLabel="开发导航"
        groups={DEV_NAV}
        activeId={tab}
        onSelect={selectTab}
      >
        {tab === 'keys' && <ApiKeysSection onEditScopes={editKeyScopes} />}
        {tab === 'scopes' && <ApiKeyScopesSection initialKeyId={selectedKeyId} />}
        {tab === 'mcp' && <McpSection onOpenScopes={() => selectTab('scopes')} />}
      </SubNavLayout>
    </>
  )
}
