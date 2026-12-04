import { useState } from 'react'
import { ArrowLeft, Box, FileText, FolderOpen, Network, Plus, Search, SearchX, Upload } from 'lucide-react'
import { agentPath, agentRef, archives, copyToClipboard, desktop, groupPackages, installAgentPackage, openAgentWorkspace, shellQuote, useResource } from './api.js'
import { ArchiveMenu, Button, Dialog, Notice, PageHeading, RequireConnection, Results, SelectField, Status, StatusTag, TextField } from './components.jsx'

export function AgentHub({ request, catalog, query, refresh, credentials, navigate, detailName, notify, importing, onImport, onImported, searchField, onSearch, address }) {
  const [busy, setBusy] = useState(false)
  const [installing, setInstalling] = useState(null)
  const groups = groupPackages(catalog.data || [], query)
  const packageList = detailName ? groupPackages(catalog.data || []) : groups
  const selected = packageList.find(({ name }) => name === detailName)

  async function exportArchive(item, kind) {
    setBusy(true)
    try {
      const path = `${agentPath(item)}/${kind}.zip`
      const filename = `${item.name}-${item.version}-${kind}.zip`
      if (desktop) {
        if (!await request(path, { archive: filename })) return
      } else {
        const blob = await request(path, { archive: true })
        const url = URL.createObjectURL(blob)
        const download = document.createElement('a')
        download.href = url
        download.download = filename
        download.click()
        setTimeout(() => URL.revokeObjectURL(url), 1000)
      }
      notify(`已导出 ${archives.find(([id]) => id === kind)[1]}`)
    } catch (error) {
      if (error.status === 401) credentials()
      else notify(error.message, true)
    } finally {
      setBusy(false)
    }
  }

  if (!catalog.data) return <RequireConnection resource={catalog} reconnect={refresh} credentials={credentials} />

  return <>
    {importing ? <ImportDialog request={request} onClose={onImported} /> : null}
    {installing ? <InstallDialog item={installing} onClose={() => setInstalling(null)} /> : null}
    {selected ? <PackageDetail key={selected.name} item={selected} request={request} goBack={() => navigate('hub')}
      onInstall={setInstalling} onExport={exportArchive} busy={busy} credentials={credentials} notify={notify} address={address} />
      : detailName ? <Status icon={SearchX} title="找不到这个 Agent 包" action="返回 Agent Hub" onAction={() => navigate('hub')} />
      : <div className="page">
        <PageHeading title="Agent 包" count={`${groups.length} 个包`}>
          <div className="actions hub-actions">
            <label className="search">
              <Search size={15} />
              <input ref={searchField} type="search" aria-label="搜索 Agent 包" placeholder="搜索 Agent 包"
                value={query} onChange={(event) => onSearch(event.target.value)} />
            </label>
            <Button variant="primary" className="import-button" aria-label="导入 Agent 包" onClick={onImport}>
              <Plus size={16} />导入
            </Button>
          </div>
        </PageHeading>
        {groups.length ? <div className="package-grid">
          {groups.map((group) => <PackageCard key={group.name} group={group} busy={busy}
            open={() => navigate('hub', group.name)} onExport={(kind) => exportArchive(group.latest, kind)} />)}
        </div> : <Status icon={query ? SearchX : Box} title={query ? '没有匹配的 Agent 包' : '还没有 Agent 包'}
          message={query ? `没有找到与「${query}」匹配的包。` : '导入一个 Agent 源包，开始管理版本和分发。'} />}
      </div>}
  </>
}

function PackageCard({ group, busy, open, onExport }) {
  const latest = group.latest
  return <article className="package-card">
    <button type="button" className="package-open" onClick={open}>
      <span className="package-card-top"><span className="tile-icon"><Box size={21} /></span>
        <StatusTag>v{latest.version}</StatusTag>
      </span>
      <strong>{group.name}</strong>
      <span className="package-description">{latest.description}</span>
    </button>
    <div className="package-card-footer">
      <span>{group.versions.length} 个版本</span>
      <ArchiveMenu title={agentRef(latest)} onExport={onExport} busy={busy} />
    </div>
  </article>
}

function PackageDetail({ item, request, goBack, onInstall, onExport, busy, credentials, notify, address }) {
  const [selectedVersion, setSelectedVersion] = useState(item.latest.version)
  const [retry, setRetry] = useState(0)
  const version = item.versions.find((entry) => entry.version === selectedVersion) || item.latest
  const definition = useResource(request, agentPath(version), retry)
  const servers = Object.entries(definition.data?.mcp?.mcp_servers || {})
  const skills = definition.data?.skills || []
  const command = !desktop && address && `AGENTHUB_URL=${shellQuote(address)} aircat install-pi ${version.name} ${version.version} /path/to/project`

  return <div className="page detail-page">
    <Button variant="link" className="back-link" onClick={goBack}><ArrowLeft size={15} />所有 Agent 包</Button>
    <div className="detail-heading">
      <span className="tile-icon"><Box size={23} /></span>
      <div><h1>{version.name}</h1><p className="muted">{version.description}</p></div>
    </div>
    <div className="actions detail-actions">
      <SelectField inline label="版本" value={version.version} onValueChange={setSelectedVersion}
        options={item.versions.map((entry) => ({ value: entry.version, label: entry.version }))} />
      <div className="actions">
        {desktop ? <Button variant="primary" onClick={() => onInstall(version)}>一键安装</Button> : null}
        <ArchiveMenu title={agentRef(version)} onExport={(kind) => onExport(version, kind)} busy={busy} />
      </div>
    </div>
    {definition.data ? <div className="section-grid">
      <Results title="Skills">
        {skills.length ? <ul className="metadata-list">{skills.map((skill) => <li key={skill}><FileText size={16} />{skill}</li>)}</ul>
          : <p className="muted">此版本没有 Skills。</p>}
      </Results>
      <Results title="MCP">
        {servers.length ? <ul className="metadata-list">{servers.map(([id, server]) => <li key={id}>
          <Network size={16} /><div><strong>{id}</strong><p className="muted">{server.url || `网关连接 · ${server.connection}`}</p>
            {server.authentication?.token_env_var ? <code>{server.authentication.token_env_var}</code> : null}
          </div>
        </li>)}</ul> : <p className="muted">此版本没有 MCP 配置。</p>}
      </Results>
      <Results title="角色指令"><pre>{definition.data.role}</pre></Results>
      {command ? <Results title="Pi 安装命令">
        <pre>{command}</pre>
        <Button onClick={async () => {
          try { await copyToClipboard(command); notify('已复制安装命令') }
          catch { notify('无法复制，可以手动选择命令。', true) }
        }}>复制命令</Button>
      </Results> : null}
    </div> : <RequireConnection resource={definition} reconnect={() => setRetry(retry + 1)} credentials={credentials} />}
  </div>
}

const agentClients = [{ value: 'pi', label: 'Pi' }, { value: 'codex', label: 'Codex' }, { value: 'cursor', label: 'Cursor' }]
const workspaceOptions = [{ value: 'managed', label: 'AirCat 独立工作区' }, { value: 'existing', label: '选择已有项目' }]

function InstallDialog({ item, onClose }) {
  const [client, setClient] = useState('pi')
  const [existingProject, setExistingProject] = useState(false)
  const [working, setWorking] = useState(false)
  const [project, setProject] = useState('')
  const [error, setError] = useState('')
  const clientLabel = agentClients.find(({ value }) => value === client).label

  async function install(event) {
    event.preventDefault()
    setError('')
    setWorking(true)
    try {
      const result = await installAgentPackage({ name: item.name, version: item.version, client, existingProject })
      if (result) setProject(result.project)
    } catch (failure) {
      setError(typeof failure === 'string' ? failure : '安装失败，请重试。')
    } finally {
      setWorking(false)
    }
  }

  async function openWorkspace() {
    setError('')
    try { await openAgentWorkspace(project) }
    catch (failure) { setError(typeof failure === 'string' ? failure : '无法打开工作区。') }
  }

  return <Dialog title={project ? `已安装到 ${clientLabel}` : '一键安装 Agent 包'} onClose={() => { if (!working) onClose() }}>
    {project ? <div className="form">
      <p className="muted">在 {clientLabel} 中用此工作区开启新会话。</p>
      <code className="install-path">{project}</code>
      <Notice error>{error}</Notice>
      <div className="actions dialog-actions">
        <Button onClick={onClose}>完成</Button>
        <Button variant="primary" onClick={openWorkspace}><FolderOpen size={15} />打开工作区</Button>
      </div>
    </div> : <form className="form" onSubmit={install}>
      <p className="muted">{item.name} · v{item.version}</p>
      <SelectField label="客户端" value={client} options={agentClients} onValueChange={setClient} disabled={working} />
      <SelectField label="工作区" value={existingProject ? 'existing' : 'managed'} options={workspaceOptions}
        onValueChange={(value) => setExistingProject(value === 'existing')} disabled={working} />
      <p className="muted">安装角色指令、Skills 和此版本所需的 MCP。</p>
      <Notice error>{error}</Notice>
      <div className="actions dialog-actions">
        <Button onClick={onClose} disabled={working}>取消</Button>
        <Button variant="primary" type="submit" disabled={working}>{working ? '正在安装…' : existingProject ? '选择项目并安装' : `安装到 ${clientLabel}`}</Button>
      </div>
    </form>}
  </Dialog>
}

function ImportDialog({ request, onClose }) {
  const [error, setError] = useState('')
  const [working, setWorking] = useState(false)

  async function importPackage(event) {
    event.preventDefault()
    const file = desktop ? null : new FormData(event.currentTarget).get('package')
    if (!desktop && !file?.size) return
    setWorking(true)
    setError('')
    try {
      const manifest = await request('/v1/agents/archive', desktop ? { nativeFile: true }
        : { method: 'POST', body: file, contentType: 'application/zip' })
      if (manifest) onClose(manifest)
    } catch (failure) {
      setError(failure.status === 401 ? '请在访问凭据中输入管理令牌，再导入。' : failure.message)
    } finally {
      setWorking(false)
    }
  }

  return <Dialog title="导入 Agent 包" onClose={() => { if (!working) onClose() }}>
    <form className="form" onSubmit={importPackage}>
      {desktop ? <p className="muted">选择一个 AirCat 源包 ZIP。</p>
        : <TextField label="源包 ZIP" type="file" name="package" accept=".zip,application/zip" required disabled={working} />}
      <Notice error>{error}</Notice>
      <div className="actions dialog-actions">
        <Button onClick={() => onClose()} disabled={working}>取消</Button>
        <Button variant="primary" type="submit" disabled={working}><Upload size={15} />{working ? '正在导入…' : desktop ? '选择 ZIP 并导入' : '导入'}</Button>
      </div>
    </form>
  </Dialog>
}
