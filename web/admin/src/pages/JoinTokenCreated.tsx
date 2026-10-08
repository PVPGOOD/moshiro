import type { CreatedJoinTokenDto } from '@shared/api/types'
import { fmtTime } from '@shared/format'
import { CommandTabs, CopyButton, Dialog, Field, guessPlatform, type CommandTab } from '@shared/ui'

/**
 * 加入令牌创建之后的对话框：Agent 和 Probe 共用同一份。
 * 首选 compose：把面板给的 .env 存下来，下载 compose.yaml，`compose up -d`，以后更新就是 `compose pull && compose up -d`。
 * .env 里只有公开的值（面板地址、一次性码、信任根指纹和属主），没有任何私钥；脚本一行命令留作备用。
 */
export function JoinTokenCreated({ created, kind, onClose }: { created: CreatedJoinTokenDto; kind: 'Agent' | 'Probe'; onClose: () => void }) {
  const compose = created.compose
  const script = created.install_commands
  const composeTabs: CommandTab[] = [
    { id: 'linux', label: 'Linux · Podman', command: compose.linux },
    ...(compose.macos ? [{ id: 'macos', label: 'macOS · Docker', command: compose.macos }] : []),
    ...(compose.windows ? [{ id: 'windows', label: 'Windows · Docker', command: compose.windows }] : []),
  ]
  const initial = composeTabs.some((t) => t.id === guessPlatform()) ? guessPlatform() : 'linux'
  return (
    <Dialog
      title="加入令牌已创建"
      onClose={onClose}
      actions={
        <button type="button" className="btn primary" onClick={onClose}>
          完成
        </button>
      }
    >
      <div className="stack">
        <div className="notice warn">一次性码只显示这一次，请现在就复制。下面只有公开的值（面板地址、一次性码、信任根指纹和属主），没有任何私钥。</div>
        <Field
          label={`容器安装（推荐）：在要加入的机器上运行（${kind}）`}
          hint="需要 podman compose 或 docker compose。命令建一个目录，把参数写进 .env（权限 600），下载 compose.yaml 并核对 SHA-256，一致才启动。节点名字默认取主机名；想自己定，在 .env 里加一行 MOSHIRO_NAME=名字（1–64 个字母、数字、点、下划线、横线）。"
        >
          <CommandTabs storageKey="moshiro.compose_tab" initial={initial} tabs={composeTabs} />
        </Field>
        <details>
          <summary>分步做：.env 内容、compose 下载地址和哈希</summary>
          <div className="stack" style={{ marginTop: 8 }}>
            <Field label=".env（存成当前目录下的 .env）">
              <div className="row" style={{ alignItems: 'flex-start', gap: 8 }}>
                <pre className="code" style={{ flex: 1, whiteSpace: 'pre-wrap', wordBreak: 'break-all', margin: 0 }}>{compose.env}</pre>
                <CopyButton text={compose.env} />
              </div>
            </Field>
            <Field label="compose.yaml">
              <div className="stack">
                <div className="row" style={{ gap: 8 }}>
                  <span className="mono" style={{ wordBreak: 'break-all' }}>{compose.url}</span>
                  <CopyButton text={compose.url} />
                </div>
                <div className="muted mono" style={{ wordBreak: 'break-all' }}>SHA-256 {compose.sha256}</div>
              </div>
            </Field>
          </div>
        </details>
        <p className="muted">
          以后更新：<span className="mono">podman compose pull &amp;&amp; podman compose up -d</span>（Docker 把 podman 换成 docker）；身份和配置在命名卷里，不会动。
          想固定版本，在 .env 里写 <span className="mono">MOSHIRO_VERSION=版本号</span>。注册成功之后，可以把 .env 里的 <span className="mono">MOSHIRO_JOIN</span> 一行删掉。
          {kind === 'Agent' ? (created.token.auto_approve ? ' 使用它注册的 Agent 会自动启用。' : ' 使用它注册的 Agent 需要你在列表里审批之后才会启用。') : ''}
          可用 {created.token.max_uses} 次，{fmtTime(created.token.expires_at)} 过期。
        </p>
        <details>
          <summary>备用：一行安装脚本（先核对脚本哈希再执行，需要 Docker 或 Podman）</summary>
          <div style={{ marginTop: 8 }}>
            <CommandTabs
              storageKey="moshiro.install_tab"
              initial={guessPlatform()}
              tabs={[
                { id: 'linux', label: 'Linux · 脚本', command: script.linux },
                { id: 'macos', label: 'macOS · 脚本', command: script.macos },
                { id: 'windows', label: 'Windows · 脚本', command: script.windows },
              ]}
            />
          </div>
        </details>
      </div>
    </Dialog>
  )
}
