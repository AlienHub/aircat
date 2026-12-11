import { useCallback, useEffect, useLayoutEffect, useMemo, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { KeyRound, Monitor, Moon, Sun } from 'lucide-react'
import logo from '../../web/logo.png'
import { desktop, makeClient, serviceAddress, useResource } from './api.js'
import { Gateway } from './Gateway.jsx'
import { Tooltip } from '@base-ui/react/tooltip'
import { Button, Dialog, IconButton, TextField } from './components.jsx'
import './styles.css'

function App() {
  const [token, setToken] = useState('')
  const [showCredentials, setShowCredentials] = useState(false)
  const [toast, setToast] = useState(null)
  const [theme, setTheme] = useState(readAppearance)
  const request = useMemo(() => makeClient(token), [token])
  const health = useResource(request, '/healthz', 0)
  const notify = useCallback((message, error = false) => setToast({ message, error }), [])
  const credentials = () => setShowCredentials(true)
  const serviceStatus = health.data ? '已连接' : health.error ? '未连接' : '连接中'
  const serviceState = health.data ? ' online' : health.error ? ' offline' : ''
  const drag = desktop || undefined
  const hasTrafficLights = desktop && navigator.userAgent.includes('Macintosh')

  useLayoutEffect(() => {
    const icon = document.querySelector('link[rel="icon"]') || document.head.appendChild(document.createElement('link'))
    icon.rel = 'icon'
    icon.href = logo
    const media = matchMedia('(prefers-color-scheme: dark)')
    const apply = () => {
      document.documentElement.dataset.theme = theme === 'system' ? (media.matches ? 'dark' : 'light') : theme
      document.documentElement.dataset.appearance = theme
    }
    apply()
    localStorage.setItem('aircat-appearance', theme)
    media.addEventListener('change', apply)
    return () => media.removeEventListener('change', apply)
  }, [theme])

  useEffect(() => {
    if (!toast) return
    const timer = setTimeout(() => setToast(null), 3400)
    return () => clearTimeout(timer)
  }, [toast])

  return <Tooltip.Provider delay={300}><div className={`app-shell${desktop ? ' desktop' : ''}${hasTrafficLights ? ' traffic-lights' : ''}`}>
    <header className="window-strip" data-tauri-drag-region={drag}>
      <div className="brand" data-tauri-drag-region={drag}><img className="brand-mark" src={logo} alt="" width="18" height="18" /><span data-tauri-drag-region={drag}>AirCat</span></div>
      <div className="window-actions">
        <span className={`service-status${serviceState}`} role="status"><i className={`status-dot${serviceState}`} aria-hidden /><span>{serviceStatus}</span></span>
        <IconButton label="管理令牌" onClick={credentials}><KeyRound size={16} /></IconButton>
        <IconButton label={appearanceLabel[theme]} onClick={() => setTheme(nextAppearance[theme])}>
          {theme === 'light' ? <Sun size={16} /> : theme === 'dark' ? <Moon size={16} /> : <Monitor size={16} />}
        </IconButton>
      </div>
    </header>
    <main className="workspace">
      <Gateway request={request} notify={notify} credentials={credentials} address={health.data?.address || serviceAddress} />
    </main>
    {showCredentials ? <CredentialsDialog hasOverride={desktop && Boolean(token)} close={() => setShowCredentials(false)} onConnect={(value) => {
      setToken(value)
      setShowCredentials(false)
    }} /> : null}
    {toast ? <div className="toast" role={toast.error ? 'alert' : 'status'}>{toast.message}</div> : null}
  </div></Tooltip.Provider>
}

function CredentialsDialog({ close, onConnect, hasOverride }) {
  return <Dialog title="管理令牌" onClose={close}>
    <form className="form" onSubmit={(event) => {
      event.preventDefault()
      onConnect(new FormData(event.currentTarget).get('token').trim())
    }}>
      <p className="muted">用于管理上游连接，仅在当前窗口使用。</p>
      <TextField label="访问令牌" type="password" name="token" required autoComplete="off" autoFocus />
      <div className="actions dialog-actions">
        {hasOverride ? <Button onClick={() => onConnect('')}>使用本机凭据</Button> : null}
        <Button onClick={close}>取消</Button>
        <Button variant="primary" type="submit">连接</Button>
      </div>
    </form>
  </Dialog>
}

const appearanceLabel = { system: '外观：跟随系统', light: '外观：浅色', dark: '外观：深色' }
const nextAppearance = { system: 'light', light: 'dark', dark: 'system' }

function readAppearance() {
  const saved = localStorage.getItem('aircat-appearance')
  return saved === 'light' || saved === 'dark' || saved === 'system' ? saved : 'system'
}

createRoot(document.getElementById('root')).render(<App />)
