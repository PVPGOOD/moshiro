import type { AgentNode } from '../api'

type UpdateInfo = Pick<AgentNode, 'update_state' | 'update_message' | 'update_target_version'>

export function UpdateFailure({ node }: { node: UpdateInfo }) {
  if (!node.update_message) return null
  if (node.update_state === 'checking' || node.update_state === 'downloading') {
    return <div className="node-cell-sub">{node.update_message}</div>
  }
  if (node.update_state !== 'failed') return null
  return (
    <details className="node-update-failure">
      <summary>失败原因{node.update_target_version && ` · ${node.update_target_version}`}</summary>
      <div>{node.update_message}</div>
    </details>
  )
}
