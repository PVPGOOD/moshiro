import { useEffect, useState, type FormEvent } from 'react'
import { AnimatePresence, motion } from 'motion/react'
import { api, errorMessage, type Member, type Role } from './api'

type Section = 'account' | 'security'

const roleLabels: Record<Role, string> = { admin: '管理员', viewer: '只读' }
const dateTime = new Intl.DateTimeFormat('zh-CN', { dateStyle: 'medium', timeStyle: 'short', hourCycle: 'h23' })

const sections: { id: Section; label: string }[] = [
  { id: 'account', label: '账号资料' },
  { id: 'security', label: '安全与密码' },
]

export function ProfilePage({ member, onMemberUpdate }: {
  member: Member
  onMemberUpdate: (member: Member) => void
}) {
  const [section, setSection] = useState<Section>('account')

  const [username, setUsername] = useState(member.username)
  const [email, setEmail] = useState(member.email)
  const [profileSaving, setProfileSaving] = useState(false)
  const [profileNotice, setProfileNotice] = useState('')
  const [profileError, setProfileError] = useState('')

  const [currentPassword, setCurrentPassword] = useState('')
  const [newPassword, setNewPassword] = useState('')
  const [passwordSaving, setPasswordSaving] = useState(false)
  const [passwordNotice, setPasswordNotice] = useState('')
  const [passwordError, setPasswordError] = useState('')

  useEffect(() => {
    setUsername(member.username)
    setEmail(member.email)
  }, [member.username, member.email])

  const profileDirty = username.trim().toLowerCase() !== member.username || email.trim().toLowerCase() !== member.email
  const passwordValid = [...newPassword].length >= 8 && /\p{L}/u.test(newPassword) && /\p{Nd}/u.test(newPassword)

  async function saveProfile(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setProfileSaving(true)
    setProfileNotice('')
    setProfileError('')
    try {
      const updated = await api.updateProfile(username, email)
      onMemberUpdate(updated)
      setProfileNotice('基本资料已更新。')
    } catch (error) {
      setProfileError(errorMessage(error))
    } finally {
      setProfileSaving(false)
    }
  }

  async function savePassword(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setPasswordSaving(true)
    setPasswordNotice('')
    setPasswordError('')
    try {
      await api.changePassword(currentPassword, newPassword)
      setCurrentPassword('')
      setNewPassword('')
      setPasswordNotice('密码已更新。')
    } catch (error) {
      setPasswordError(errorMessage(error))
    } finally {
      setPasswordSaving(false)
    }
  }

  return (
    <>
      <h1 className="page-title">个人</h1>
      <div className="profile-layout">
        <nav className="profile-nav" aria-label="个人设置">
          {sections.map(item => (
            <button
              key={item.id}
              type="button"
              className="profile-nav-item"
              aria-current={section === item.id ? 'page' : undefined}
              onClick={() => setSection(item.id)}
            >
              {item.label}
            </button>
          ))}
        </nav>

        <div className="profile-panel">
          <AnimatePresence mode="wait">
            {section === 'account' ? (
              <motion.section
                key="account"
                initial={{ opacity: 0, y: 4 }}
                animate={{ opacity: 1, y: 0 }}
                exit={{ opacity: 0, y: -4 }}
                aria-labelledby="profile-identity"
              >
                <div className="profile-head">
                  <h2 id="profile-identity">账号资料</h2>
                  <span className="role">{roleLabels[member.role]}</span>
                </div>
                <p className="profile-meta">
                  注册于 <time dateTime={member.created_at}>{dateTime.format(new Date(member.created_at))}</time>
                  {member.email && !member.email_verified && ' · 邮箱待验证'}
                </p>
                <form className="profile-form" onSubmit={saveProfile}>
                  <label>
                    <span>用户名</span>
                    <input value={username} onChange={event => setUsername(event.target.value)}
                      required maxLength={32} pattern="[A-Za-z0-9_]{3,32}" autoComplete="username" />
                  </label>
                  <label>
                    <span>绑定邮箱</span>
                    <input type="email" value={email} onChange={event => setEmail(event.target.value)}
                      maxLength={254} placeholder="可选，修改后需重新验证" autoComplete="email" />
                  </label>
                  {profileNotice && <p className="notice" role="status">{profileNotice}</p>}
                  {profileError && <p className="error" role="alert">{profileError}</p>}
                  <div className="profile-actions">
                    <button type="submit" className="button primary" disabled={profileSaving || !profileDirty}>
                      {profileSaving ? '保存中…' : '保存资料'}
                    </button>
                  </div>
                </form>
              </motion.section>
            ) : (
              <motion.section
                key="security"
                initial={{ opacity: 0, y: 4 }}
                animate={{ opacity: 1, y: 0 }}
                exit={{ opacity: 0, y: -4 }}
                aria-labelledby="profile-security"
              >
                <h2 id="profile-security">安全与密码</h2>
                <p className="profile-meta">修改密码后会自动刷新当前会话令牌。</p>
                <form className="profile-form" onSubmit={savePassword}>
                  <label>
                    <span>当前密码</span>
                    <input type="password" value={currentPassword} onChange={event => setCurrentPassword(event.target.value)}
                      required autoComplete="current-password" />
                  </label>
                  <label>
                    <span>新密码</span>
                    <input type="password" value={newPassword} onChange={event => setNewPassword(event.target.value)}
                      required minLength={8} maxLength={128} autoComplete="new-password" />
                  </label>
                  <p className="field-hint" data-ok={newPassword.length > 0 && passwordValid}>
                    {passwordValid ? '密码符合要求。' : '至少 8 位，需包含字母和数字。'}
                  </p>
                  {passwordNotice && <p className="notice" role="status">{passwordNotice}</p>}
                  {passwordError && <p className="error" role="alert">{passwordError}</p>}
                  <div className="profile-actions">
                    <button type="submit" className="button primary" disabled={passwordSaving}>
                      {passwordSaving ? '更新中…' : '更新密码'}
                    </button>
                  </div>
                </form>
              </motion.section>
            )}
          </AnimatePresence>
        </div>
      </div>
    </>
  )
}
