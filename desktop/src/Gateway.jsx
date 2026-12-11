import { useCallback, useEffect, useRef, useState } from 'react'
import { Activity, ChevronLeft, Copy, Plug, Plus, Radio, RefreshCw } from 'lucide-react'
import { configForClient, clientStatuses, configureGatewayClient, copyToClipboard, desktop, useResource } from './api.js'
import { agents } from './agents.jsx'
import { Button, CheckField, Dialog, IconButton, Notice, RequireConnection, Results, Segmented, SelectField, StatusTag, TextField } from './components.jsx'

const newConnection = { id: '', url: '', token_env: '', enabled: true }
const authenticationOptions = [
  { value: 'keychain', label: 'API Key · macOS 钥匙串' },
  { value: 'none', label: '无需认证' },
  { value: 'environment', label: '环境变量' },
]

const connectionStatuses = {
  ready: '可用', pending: '等待检查', disabled: '已停用', credential: '待配置凭据',
  unavailable: '连接失败', degraded: '目录部分可用',
}
const callFailures = { connection: '连接失败', upstream: '上游请求失败', tool: '工具返回错误', timeout: '调用超时', cancelled: '已取消' }
const capabilityLabels = { tools: '工具', prompts: '提示', resources: '资源', 'resource templates': '资源模板' }
const shortTime = new Intl.DateTimeFormat('zh-CN', { hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23' })
const duration = (milliseconds) => milliseconds === 0 ? '< 1 ms' : `${milliseconds} ms`
const statusTones = {
  ready: 'ok', pending: 'wait', disabled: 'off', credential: 'warn', unavailable: 'bad', degraded: 'warn',
}
const modules = [
  { id: 'access', label: '客户端', icon: Radio },
  { id: 'upstream', label: '上游', icon: Plug },
  { id: 'calls', label: '调用', icon: Activity },
]

export function Gateway({ request, credentials, notify, address }) {
  const [revision, setRevision] = useState(0)
  const [editor, setEditor] = useState(null)
  const [manualClient, setManualClient] = useState(null)
  const [module, setModule] = useState('access')
  const [setups, setSetups] = useState(null)
  const [configuring, setConfiguring] = useState('')
  const [upstreamView, setUpstreamView] = useState('configured')
  const [connectionId, setConnectionId] = useState('')
  const gateway = useResource(request, '/v1/mcp/gateway', revision)
  const connections = gateway.data?.connections || []
  const localEndpoint = mcpEndpoint(address || gateway.data?.public_url)
  const publishedEndpoint = mcpEndpoint(gateway.data?.public_url)
  const endpoint = desktop ? localEndpoint : publishedEndpoint || localEndpoint
  const externalEndpoint = desktop && publishedEndpoint !== localEndpoint ? publishedEndpoint : ''
  const refresh = useCallback(() => setRevision((current) => current + 1), [])
  useEffect(() => {
    if (!desktop) return undefined
    let cancel = false
    clientStatuses().then((rows) => { if (!cancel) setSetups(rows) }).catch(() => {})
    return () => { cancel = true }
  }, [revision])
  const checking = connections.some((item) => item.checking)
  const [startingCheck, setStartingCheck] = useState(false)
  const [adding, setAdding] = useState('')
  const installed = new Set(connections.map((item) => item.id))
  const builtins = gateway.data?.builtins || []
  const stats = gateway.data?.stats
  const current = modules.find((item) => item.id === module)
  const openConnection = connectionId ? connections.find((item) => item.id === connectionId) : null
  useEffect(() => {
    if (connectionId && gateway.data && !openConnection) setConnectionId('')
  }, [connectionId, gateway.data, openConnection])

  useEffect(() => {
    if (!gateway.data || gateway.loading || editor) return
    const onVisible = () => { if (!document.hidden) refresh() }
    const timer = setTimeout(onVisible, checking ? 750 : 5000)
    document.addEventListener('visibilitychange', onVisible)
    return () => {
      clearTimeout(timer)
      document.removeEventListener('visibilitychange', onVisible)
    }
  }, [checking, editor, gateway.data, gateway.loading, refresh])

  async function addBuiltin(item) {
    if (item.auth !== 'none') {
      setEditor({ builtin: item })
      return
    }
    setAdding(item.id)
    try {
      await request(`/v1/mcp/connections/${encodeURIComponent(item.id)}`, {
        method: 'PUT', json: { id: item.id, url: item.url, enabled: true, auth_mode: 'none' },
      })
      refresh()
      notify(`已添加 ${item.name}`)
    } catch (error) {
      notify(error.message, true)
    } finally {
      setAdding('')
    }
  }

  async function checkConnections(id = '') {
    setStartingCheck(true)
    try {
      await request('/v1/mcp/refresh', { method: 'POST', json: { id } })
      refresh()
    } catch (error) {
      notify(error.message, true)
    } finally {
      setStartingCheck(false)
    }
  }

  return <>
    <nav className="module-nav" aria-label="功能">
      {modules.map(({ id, label, icon: Icon }) => <Button variant="plain" key={id} className="module-tab"
        aria-pressed={module === id} aria-label={label} title={label} onClick={() => { setConnectionId(''); setModule(id) }}>
        <Icon size={18} />
      </Button>)}
    </nav>
    <div className="page">
    <header className="page-heading">
      {openConnection && module === 'upstream' ? <>
        <Button variant="plain" className="page-back" aria-label="返回上游" onClick={() => setConnectionId('')}><ChevronLeft size={16} /></Button>
        <h1>{openConnection.id}</h1>
        <span className="source-label">{isLocalUpstream(openConnection.url) ? '本机' : '远程'}</span>
        <ConnectionActions item={openConnection} endpoint={endpoint} notify={notify} startingCheck={startingCheck}
          check={() => checkConnections(openConnection.id)} edit={() => setEditor({ connection: openConnection })} />
      </> : <>
        <h1>{current.label}</h1>
        {module === 'upstream' && gateway.data ? <>
          <Segmented label="上游来源" value={upstreamView} onValueChange={setUpstreamView} options={[
            { value: 'configured', label: '连接器' },
            { value: 'hub', label: 'MCP Hub' },
          ]} />
          {upstreamView === 'configured' ? <div className="actions">
            <Button disabled={startingCheck || !connections.some((item) => item.enabled)} onClick={() => checkConnections()}>
              <RefreshCw size={15} />检查全部
            </Button>
            <Button variant="primary" onClick={() => setEditor({ connection: null })}><Plus size={16} />添加上游</Button>
          </div> : null}
        </> : null}
      </>}
    </header>
    {gateway.data ? <>
      {module === 'access' ? <section className="panel exposure-panel" aria-label="客户端">
        {endpoint ? <Endpoint label={desktop ? '本机地址' : '地址'} url={endpoint} notify={notify} /> : null}
        {externalEndpoint ? <Endpoint label="对外地址" url={externalEndpoint} notify={notify} /> : null}
        <AgentList endpoint={endpoint} hasToken={gateway.data.has_client_token} connected={gateway.data.clients}
          setups={setups} configuring={configuring} notify={notify} onConfigured={() => { setConfiguring(''); refresh() }}
          onConfigure={setConfiguring} onManual={setManualClient} />
      </section> : null}
      {module === 'upstream' ? openConnection ? <ConnectionDetail item={openConnection} request={request} /> : <section className="panel" aria-label="上游连接">
        {upstreamView === 'hub' ? (builtins.length ? <ul className="record-list">
          {builtins.map((item) => <li key={item.id}>
            <div className="gateway-connection">
              <div className="connection-title"><strong>{item.name}</strong></div>
              <small>{item.summary}</small>
            </div>
            {installed.has(item.id) ? <StatusTag tone="ok">已添加</StatusTag>
              : <Button aria-label={`添加 ${item.name}`} disabled={adding === item.id} onClick={() => addBuiltin(item)}>
                {adding === item.id ? '正在添加…' : '添加'}
              </Button>}
          </li>)}
        </ul> : <p className="empty">MCP Hub 暂时没有可添加的连接器。</p>)
        : (connections.length ? <ul className="record-list gateway-connections">
          {connections.map((item) => <ConnectionRow key={item.id} item={item} endpoint={endpoint} notify={notify}
            check={() => checkConnections(item.id)} startingCheck={startingCheck}
            edit={() => setEditor({ connection: item })} open={() => setConnectionId(item.id)} />)}
        </ul> : <p className="empty">添加本机或远程的 Streamable HTTP MCP 服务。</p>)}
      </section> : null}
      {module === 'calls' ? <Results actions={stats?.sample_count > 0 ? <Metrics stats={stats} /> : null}>
        {gateway.data.calls?.length ? <ul className="record-list">
          {gateway.data.calls.map((call) => <li className="call-row" key={`${call.at}-${call.tool}`}>
            <div><code>{call.tool}</code><small>{new Date(call.at).toLocaleString('zh-CN')}</small></div>
            <span className="call-duration">{duration(call.duration_ms)}</span>
            <StatusTag tone={call.outcome === 'ok' ? 'ok' : 'bad'}>{call.outcome === 'ok' ? '成功' : callFailures[call.reason] || '失败'}</StatusTag>
          </li>)}
        </ul> : <p className="empty">暂无工具调用。</p>}
      </Results> : null}
      {editor ? <ConnectionEditor request={request} connection={editor.connection} builtin={editor.builtin}
        keychain={gateway.data.supports_keychain} endpoint={endpoint} notify={notify}
        onClose={() => setEditor(null)} onSaved={(id) => {
          setEditor(null)
          refresh()
          notify(`已保存 ${id}`)
        }} /> : null}
      {manualClient ? <ManualGatewaySetup endpoint={endpoint} hasToken={gateway.data.has_client_token}
        initial={manualClient} notify={notify} close={() => setManualClient(null)} /> : null}
    </> : <RequireConnection resource={gateway} reconnect={refresh} credentials={credentials} />}
    </div>
  </>
}

function Metrics({ stats }) {
  return <dl className="metrics">
    <div><dt>调用</dt><dd>{stats.sample_count}</dd></div>
    <div><dt>失败</dt><dd className={stats.errors ? 'bad' : ''}>{stats.errors}</dd></div>
    <div><dt>P95</dt><dd>{duration(stats.p95_ms)}</dd></div>
  </dl>
}

function connectionStatus(item) {
  return item.status || (!item.enabled ? 'disabled' : item.credential_ready ? 'ready' : 'credential')
}

function ConnectionMeta({ item, detailed = false }) {
  const checked = item.enabled && item.checked_at
  const knownTools = item.tool_count > 0
  const failed = Boolean(item.issue)
  const showFacts = checked && (!failed || knownTools)
  const check = detailed && checked ? `检查 ${shortTime.format(new Date(item.checked_at))}${item.latency_ms != null ? ` · ${duration(item.latency_ms)}` : ''}` : ''
  if (!showFacts && !check) return null
  return <div className="connection-meta">
    {showFacts ? <span className="connection-facts">
      <span>{item.tool_count} 工具</span>
      <span>{item.prompt_count} 提示</span>
      <span>{item.resource_count} 资源</span>
    </span> : null}
    {check ? <span>{check}</span> : null}
  </div>
}

function connectionReason(item) {
  if (item.issue) return item.issue
  if (item.warnings?.length) return `未能读取${item.warnings.map((name) => capabilityLabels[name] || name).join('、')}`
  return ''
}

function ConnectionActions({ item, endpoint, notify, check, edit, startingCheck, className = 'actions' }) {
  const status = connectionStatus(item)
  return <div className={className}>
    <StatusTag tone={item.checking ? 'wait' : statusTones[status]} tip={item.checking ? '' : connectionReason(item)}>
      {item.checking ? '检查中…' : connectionStatuses[status]}
    </StatusTag>
    {endpoint && item.enabled ? <IconButton label={`复制 ${item.id} 的直连地址`}
      onClick={() => copy(`${endpoint}/${encodeURIComponent(item.id)}`, notify)}><Copy size={15} /></IconButton> : null}
    {item.enabled ? <IconButton label={`检查 ${item.id}`} disabled={item.checking || startingCheck} onClick={check}>
      <RefreshCw size={15} />
    </IconButton> : null}
    <Button aria-label={`编辑 ${item.id}`} onClick={edit}>编辑</Button>
  </div>
}

function ConnectionRow({ item, endpoint, notify, check, edit, startingCheck, open }) {
  return <li>
    <Button variant="plain" className="connection-open" aria-label={`查看 ${item.id}`} onClick={open}>
      <span className="gateway-connection">
        <span className="connection-title"><strong>{item.id}</strong><span className="source-label">{isLocalUpstream(item.url) ? '本机' : '远程'}</span></span>
        <code className="connection-url">{item.url}</code>
        <ConnectionMeta item={item} />
      </span>
    </Button>
    <ConnectionActions className="gateway-connection-actions" item={item} endpoint={endpoint} notify={notify} check={check} edit={edit} startingCheck={startingCheck} />
  </li>
}

function ConnectionDetail({ item, request }) {
  const [catalog, setCatalog] = useState({ status: 'loading', tools: [] })
  const [access, setAccess] = useState({})
  const [pendingAccess, setPendingAccess] = useState('')
  const checkedAt = item.checked_at || ''
  useEffect(() => {
    let cancel = false
    setCatalog((current) => ({ ...current, status: 'loading' }))
    request(`/v1/mcp/connections/${encodeURIComponent(item.id)}/tools`).then((data) => {
      if (!cancel) {
        setCatalog({ status: 'ready', tools: data.tools || [], issue: data.issue || '' })
        setAccess(data.access || {})
      }
    }, (error) => {
      if (!cancel) setCatalog({ status: 'error', tools: [], message: error.message })
    })
    return () => { cancel = true }
  }, [request, item.id, checkedAt])
  async function toggleAccess(client, enabled) {
    const previousAccess = access
    const previousTools = catalog.tools
    setPendingAccess(client)
    setAccess({ ...access, [client]: enabled })
    if (!enabled) {
      setCatalog((current) => ({
        ...current,
        tools: current.tools.map((tool) => ({ ...tool, clients: { ...tool.clients, [client]: false } })),
      }))
    }
    try {
      await request(`/v1/mcp/connections/${encodeURIComponent(item.id)}/access`, {
        method: 'PUT', json: { client, enabled },
      })
      const data = await request(`/v1/mcp/connections/${encodeURIComponent(item.id)}/tools`)
      setCatalog({ status: 'ready', tools: data.tools || [], issue: data.issue || '' })
      setAccess(data.access || {})
    } catch {
      setAccess(previousAccess)
      setCatalog((current) => ({ ...current, tools: previousTools }))
    } finally {
      setPendingAccess('')
    }
  }
  return <section className="panel connection-detail" aria-label={`${item.id} 的工具`}>
    <code className="connection-url">{item.url}</code>
    <ConnectionMeta item={item} detailed />
    {catalog.status === 'loading' && !catalog.tools.length ? <p className="muted">正在读取工具…</p> : null}
    {catalog.status === 'error' ? <p className="notice-error">{catalog.message}</p> : null}
    {catalog.tools.length ? <>
      {catalog.issue ? <p className="notice">这是上次读到的清单。</p> : null}
      <div className="upstream-access">
        <span>开放给</span>
        {agents.map((agent) => {
          const open = access[agent.id] !== false
          const Mark = agent.mark
          return <button key={agent.id} type="button" className="agent-open" aria-pressed={open}
            disabled={pendingAccess === agent.id} onClick={() => toggleAccess(agent.id, !open)}>
            <span className={`agent-mark${agent.id === 'pi' ? ' color' : ''}`}><Mark /></span>
            {agent.name}
          </button>
        })}
      </div>
      <p className="muted">先选择哪些客户端可以使用这个上游。打开之后，再在表格里收起单个工具。</p>
      <ToolTable tools={catalog.tools} upstream={item.id} request={request} access={access} />
    </> : null}
    {catalog.status === 'ready' && !catalog.tools.length ? <p className="empty">{catalog.issue ? '还没有读到工具。' : '这个上游没有提供工具。'}</p> : null}
  </section>
}

function ToolTable({ tools, upstream, request, access }) {
  return <div className="tool-sheet">
    <table className="tool-table">
      <thead>
        <tr>
          <th>工具</th>
          <th>说明</th>
          {agents.map((agent) => {
            const Mark = agent.mark
            const open = access[agent.id] !== false
            return <th key={agent.id} className="tool-agent-col" aria-label={agent.name}>
              <span className={`agent-mark grant-mark${agent.id === 'pi' ? ' color' : ''}${open ? '' : ' is-off'}`}><Mark /></span>
            </th>
          })}
        </tr>
      </thead>
      <tbody>
        {tools.map((tool) => <ToolRow key={tool.name} tool={tool} upstream={upstream} request={request} access={access} />)}
      </tbody>
    </table>
  </div>
}

function ToolRow({ tool, upstream, request, access }) {
  const [clients, setClients] = useState(tool.clients || {})
  const [pending, setPending] = useState('')
  useEffect(() => { setClients(tool.clients || {}) }, [tool])
  async function toggle(client, enabled) {
    const previous = clients
    setPending(client)
    setClients({ ...clients, [client]: enabled })
    try {
      const saved = await request(`/v1/mcp/connections/${encodeURIComponent(upstream)}/tools/${encodeURIComponent(tool.name)}`, {
        method: 'PUT', json: { client, enabled },
      })
      setClients(saved.clients || {})
    } catch {
      setClients(previous)
    } finally {
      setPending('')
    }
  }
  return <tr>
    <td className="tool-name"><code>{tool.name}</code></td>
    <td className="tool-desc"><span>{tool.description || ''}</span></td>
    {agents.map((agent) => {
      const Mark = agent.mark
      const opened = access[agent.id] !== false
      const available = opened && clients[agent.id] !== false
      return <td key={agent.id} className="tool-agent-col">
        <button type="button" className={`agent-grant${available ? ' on' : ''}`}
          aria-pressed={available} aria-label={`${agent.name} 可以使用 ${tool.name}`}
          disabled={!opened || pending === agent.id}
          onClick={() => toggle(agent.id, !available)}>
          <span className={`agent-mark grant-mark${agent.id === 'pi' ? ' color' : ''}`}><Mark /></span>
        </button>
      </td>
    })}
  </tr>
}

function Endpoint({ label, url, notify }) {
  return <div className="endpoint">
    <span className="muted">{label}</span><code>{url}</code>
    <IconButton label={`复制${label}`} onClick={() => copy(url, notify)}><Copy size={15} /></IconButton>
  </div>
}

function ConnectionEditor({ request, connection, builtin, keychain, endpoint, onClose, onSaved, notify }) {
  const preset = builtin && !connection ? builtin : null
  const [input, setInput] = useState(connection || (preset
    ? { id: preset.id, url: preset.url, token_env: keychain ? '' : preset.token_env || '', enabled: true }
    : newConnection))
  const [authMode, setAuthMode] = useState(connection?.has_api_key ? 'keychain'
    : connection?.token_env ? 'environment'
    : preset?.auth === 'keychain' && keychain ? 'keychain'
    : preset?.auth === 'keychain' ? 'environment' : 'none')
  const keyInput = useRef(null)
  const [working, setWorking] = useState('')
  const [feedback, setFeedback] = useState(null)
  const [probe, setProbe] = useState(null)

  function change(event) {
    const { name, type, value, checked } = event.target
    setInput({ ...input, [name]: type === 'checkbox' ? checked : value })
    setFeedback(null)
    setProbe(null)
  }

  async function submit(event) {
    event.preventDefault()
    const testing = event.nativeEvent.submitter?.value === 'probe'
    setWorking(testing ? 'probe' : 'save')
    setFeedback(null)
    setProbe(null)
    const json = Object.fromEntries(Object.entries(input)
      .filter(([key]) => Object.hasOwn(newConnection, key)).map(([key, value]) => [key, typeof value === 'string' ? value.trim() : value]))
    if (keychain) json.auth_mode = authMode
    const key = keyInput.current?.value.trim()
    if (key) json.api_key = key
    try {
      if (testing) {
        const result = await request('/v1/mcp/probe', { method: 'POST', json })
        setProbe(result)
        setFeedback({ text: `已读取 ${result.tools.length} 个工具、${result.prompt_count} 个提示、${result.resource_count} 项资源${result.latency_ms != null ? `，耗时 ${duration(result.latency_ms)}` : ''}。` })
      } else {
        const saved = await request(`/v1/mcp/connections/${encodeURIComponent(json.id)}`, { method: 'PUT', json })
        onSaved(saved.id)
      }
    } catch (error) {
      setFeedback({ error: true, text: error.message })
    } finally {
      setWorking('')
    }
  }

  const directURL = connection && endpoint && `${endpoint}/${encodeURIComponent(connection.id)}`
  return <Dialog title={connection ? `编辑 ${connection.id}` : preset ? `添加 ${preset.name}` : '添加 HTTP 上游'} onClose={() => { if (!working) onClose() }}>
    {directURL ? <Endpoint label="直连地址" url={directURL} notify={notify} /> : null}
    <form className="form" onSubmit={submit}>
      {preset ? <>
        <p className="muted">{preset.token_hint}</p>
        <code className="builtin-url">{preset.url}</code>
      </> : <>
        {!connection ? <TextField label="标识" name="id" value={input.id} onChange={change} required maxLength={40}
          pattern="[a-z0-9]+(?:-[a-z0-9]+)*" placeholder="devboard" disabled={Boolean(working)} /> : null}
        <TextField label="上游 URL" name="url" type="url" value={input.url} onChange={change} required placeholder="http://127.0.0.1:3000/mcp" disabled={Boolean(working)} />
      </>}
      {!preset && keychain ? <SelectField label="认证方式" value={authMode} options={authenticationOptions} disabled={Boolean(working)} onValueChange={(value) => {
        setAuthMode(value)
        setFeedback(null)
        setProbe(null)
      }} /> : null}
      {keychain && authMode === 'keychain' ? <TextField label="API Key" ref={keyInput} type="password" autoComplete="new-password"
        spellCheck={false} autoCapitalize="off" maxLength={4096} disabled={Boolean(working)} required={!connection?.has_api_key}
        placeholder={connection?.has_api_key ? '已保存在钥匙串，留空保留原 Key' : '粘贴上游 API Key'} /> : null}
      {keychain ? authMode === 'environment' ? <TokenEnvironment input={input} change={change} working={working} required /> : null
        : connection?.has_api_key ? <p className="muted">上游 API Key 已存入钥匙串。</p>
        : <TokenEnvironment input={input} change={change} working={working} required={Boolean(preset)} />}
      {desktop && !keychain ? <p className="muted">当前服务支持环境变量。更新本机 AirCat 服务后可使用 macOS 钥匙串。</p> : null}
      <CheckField label="启用上游" checked={input.enabled} disabled={Boolean(working)} onCheckedChange={(checked) => setInput({ ...input, enabled: checked })} />
      <div className="actions dialog-actions">
        <Button type="submit" name="operation" value="probe" disabled={Boolean(working)}>{working === 'probe' ? '正在测试…' : '测试连接'}</Button>
        <Button onClick={onClose} disabled={Boolean(working)}>取消</Button>
        <Button variant="primary" type="submit" name="operation" value="save" disabled={Boolean(working)}>{working === 'save' ? '正在保存…' : connection ? '保存' : '添加'}</Button>
      </div>
      <Notice error={feedback?.error}>{feedback?.text}</Notice>
    </form>
    {probe ? <details className="tools">
      <summary>查看 {probe.tools.length} 个工具</summary>
      {probe.warnings?.map((warning) => <Notice key={warning}>未能读取{capabilityLabels[warning] || warning}。</Notice>)}
      <ul>{probe.tools.map((tool) => <li key={tool}><code>{tool}</code></li>)}</ul>
    </details> : null}
  </Dialog>
}

function TokenEnvironment({ input, change, working, required = false }) {
  return <TextField label="令牌环境变量" name="token_env" value={input.token_env || ''} onChange={change}
    pattern="[A-Za-z_][A-Za-z0-9_]*" placeholder="填写服务端变量名" disabled={Boolean(working)} required={required} />
}

function AgentList({ endpoint, hasToken, connected, setups, configuring, notify, onConfigured, onConfigure, onManual }) {
  const live = new Set((connected || []).filter((item) => item.connected).map((item) => item.id))
  const written = new Map((setups || []).map((item) => [item.id, item]))

  async function configure(agent) {
    onConfigure(agent.id)
    try {
      await configureGatewayClient(agent.id)
      notify(`${agent.name} 已配置`)
      onConfigured()
    } catch (error) {
      notify(error?.message || `${agent.name} 配置失败。`, true)
      onConfigure('')
    }
  }

  return <ul className="record-list agent-list">
    {agents.map((agent) => {
      const Mark = agent.mark
      const setup = written.get(agent.id)
      const online = live.has(agent.id)
      const pending = desktop && !setups
      const configured = desktop && Boolean(setup?.configured)
      const stale = configured && setup.current === false
      const label = online ? '已连接' : pending ? '检查中' : stale ? '需更新' : configured ? '已配置' : desktop ? '未配置' : '未连接'
      return <li key={agent.id}>
        <span className={`agent-mark${agent.id === 'pi' ? ' color' : ''}`}><Mark /></span>
        <strong>{agent.name}</strong>
        <div className="agent-state">
          <StatusTag tone={online ? 'ok' : pending || configured ? 'wait' : 'off'}>{label}</StatusTag>
          {desktop && !pending && !online && (!configured || stale)
            ? <Button disabled={!hasToken || Boolean(configuring)} onClick={() => configure(agent)}>{configuring === agent.id ? '正在配置…' : stale ? '更新配置' : '一键配置'}</Button>
            : !desktop && endpoint ? <Button onClick={() => onManual(agent.name)}>复制配置</Button> : <span />}
        </div>
      </li>
    })}
  </ul>
}

function ManualGatewaySetup({ endpoint, hasToken, close, notify, initial = 'Pi' }) {
  const [client, setClient] = useState(initial)
  const config = configForClient(client, endpoint)
  return <Dialog title="接入 MCP 网关" onClose={close}>
    <div className="form">
      <code>{endpoint}</code>
      <Segmented label="客户端" value={client} onValueChange={setClient} options={['Pi', 'Codex', 'Cursor'].map((item) => ({ value: item, label: item }))} />
      <pre>{config}</pre>
      <p className="muted">{hasToken ? '在客户端的启动环境设置 AGENTHUB_TOKEN。' : '先在 AirCat 服务设置 AGENTHUB_MCP_TOKEN。'}</p>
      <div className="actions dialog-actions">
        <Button onClick={() => copy(config, notify)}>复制配置</Button>
        <Button variant="primary" onClick={close}>完成</Button>
      </div>
    </div>
  </Dialog>
}

function mcpEndpoint(base) {
  return base ? base.replace(/\/+$/, '') + '/mcp' : ''
}

function isLocalUpstream(url) {
  const host = new URL(url).hostname.toLowerCase()
  return host === 'localhost' || /^127(?:\.\d{1,3}){3}$/.test(host) || host === '[::1]'
}

async function copy(text, notify) {
  try { await copyToClipboard(text); notify('已复制') }
  catch { notify('无法复制，可以手动选中文本。', true) }
}
