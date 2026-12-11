"use strict";

const $ = (id) => document.getElementById(id);
const state = {
  token: "", toast: 0,
  gatewayURL: "", gatewayKeychain: false, gatewayHasKey: false, gatewayPreset: null, gatewayBuiltins: "",
  gatewayPoll: 0, gatewayRevision: 0, gatewayRows: "", gatewayActivity: "", upstreamView: "configured",
  connections: [], connectionId: "", connectionSummary: "", connectionCatalogKey: "",
};

function element(tag, className, text) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
}

function button(label, action) {
  const node = element("button", "button", label);
  node.type = "button";
  node.addEventListener("click", action);
  return node;
}

function lucideIcon(id) {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("class", "icon");
  svg.setAttribute("aria-hidden", "true");
  const use = document.createElementNS("http://www.w3.org/2000/svg", "use");
  use.setAttribute("href", id);
  svg.append(use);
  return svg;
}

function iconButton(label, iconId, action) {
  const node = element("button", "icon-button");
  node.type = "button";
  node.setAttribute("aria-label", label);
  node.title = label;
  node.append(lucideIcon(iconId));
  node.addEventListener("click", action);
  return node;
}

function toast(message) {
  clearTimeout(state.toast);
  $("toast").textContent = message;
  $("toast").hidden = false;
  state.toast = setTimeout(() => { $("toast").hidden = true; }, 3800);
}

async function api(path, options = {}) {
  const headers = new Headers(options.headers);
  if (state.token) headers.set("Authorization", "Bearer " + state.token);
  const response = await fetch(path, {...options, headers, cache: "no-store"});
  if (!response.ok) {
    if (response.status === 401 && !$("authDialog").open) $("authDialog").showModal();
    const body = await response.json().catch(() => ({}));
    const error = new Error(body.error || "请求失败 (" + response.status + ")");
    error.status = response.status;
    throw error;
  }
  return response.json();
}

function post(path, value) {
  return api(path, {method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify(value)});
}

function notice(id, message) {
  $(id).hidden = !message;
  $(id).textContent = message || "";
}

function shellQuote(value) {
  return "'" + value.replaceAll("'", "'\\''") + "'";
}

function renderGatewayTools(tools, tested = false) {
  const rows = tools.map((name) => element("code", "gateway-tool", name));
  $("gatewayToolResults").hidden = !tested;
  $("gatewayTools").replaceChildren(...(rows.length ? rows : [element("p", "empty inline-empty", "上游没有提供工具。") ]));
}

function editGateway(item, builtin) {
  $("gatewayForm").reset();
  state.gatewayPreset = builtin || null;
  $("gatewayFormTitle").textContent = item ? `编辑 ${item.id}` : builtin ? `添加 ${builtin.name}` : "添加 HTTP 上游";
  $("gatewaySave").textContent = item ? "保存" : "添加";
  $("gatewayID").value = builtin?.id || item?.id || "";
  $("gatewayID").readOnly = Boolean(item) || Boolean(builtin);
  $("gatewayID").closest("label").hidden = Boolean(builtin);
  $("gatewayURL").value = builtin?.url || item?.url || "";
  $("gatewayURL").readOnly = Boolean(builtin);
  $("gatewayTokenEnv").value = !state.gatewayKeychain && builtin?.token_env ? builtin.token_env : item?.token_env || "";
  state.gatewayHasKey = Boolean(item?.has_api_key);
  $("gatewayAuthMode").value = state.gatewayHasKey ? "keychain"
    : builtin?.auth === "keychain" ? "keychain"
    : item?.token_env ? "environment" : "none";
  const hint = $("gatewayBuiltinHint");
  hint.hidden = !builtin?.token_hint;
  hint.textContent = builtin?.token_hint || "";
  updateGatewayAuthFields();
  $("gatewayEnabled").checked = item?.enabled ?? true;
  renderGatewayTools([]);
  const endpoint = $("gatewayConnectionEndpoint");
  endpoint.hidden = !item;
  endpoint.textContent = item ? `直连地址 ${gatewayEndpoint()}/${encodeURIComponent(item.id)}` : "";
  notice("gatewayFormNotice", "");
  $("gatewayEditor").showModal();
}

function updateGatewayAuthFields() {
  const mode = $("gatewayAuthMode").value;
  const useKey = state.gatewayKeychain && mode === "keychain";
  const useEnv = state.gatewayKeychain ? mode === "environment" : !state.gatewayHasKey;
  $("gatewayAuthField").hidden = !state.gatewayKeychain || Boolean(state.gatewayPreset);
  $("gatewayAuthMode").disabled = !state.gatewayKeychain;
  $("gatewayKeyField").hidden = !useKey;
  $("gatewayKey").disabled = !useKey;
  $("gatewayKey").required = useKey && !state.gatewayHasKey;
  $("gatewayKey").placeholder = state.gatewayHasKey ? "已保存在钥匙串，留空保留原 Key" : "粘贴上游 API Key";
  if (!useKey) $("gatewayKey").value = "";
  $("gatewayEnvField").hidden = !useEnv;
  $("gatewayTokenEnv").disabled = !useEnv;
  $("gatewayTokenEnv").required = useEnv && (state.gatewayKeychain || Boolean(state.gatewayPreset));
  $("gatewaySavedKey").hidden = state.gatewayKeychain || !state.gatewayHasKey;
}

function getGatewayForm() {
  const input = {id: $("gatewayID").value.trim(), url: $("gatewayURL").value.trim(), token_env: $("gatewayTokenEnv").value.trim(), enabled: $("gatewayEnabled").checked};
  if (state.gatewayKeychain) {
    input.auth_mode = $("gatewayAuthMode").value;
    const key = $("gatewayKey").value.trim();
    if (input.auth_mode === "keychain" && key) input.api_key = key;
  }
  return input;
}

function setServiceStatus(label, online) {
  const node = $("connection");
  node.classList.toggle("online", online);
  node.classList.toggle("offline", !online);
  node.firstElementChild.classList.toggle("online", online);
  node.firstElementChild.classList.toggle("offline", !online);
  node.lastElementChild.textContent = label;
}

function gatewayEndpoint() {
  return (state.gatewayURL || location.origin).replace(/\/+$/, "") + "/mcp";
}

function renderGatewayClient() {
  const url = gatewayEndpoint();
  $("gatewayAddress").textContent = url;
  const client = $("gatewayClient").value;
  let config;
  if (client === "Cursor") {
    config = JSON.stringify({mcpServers: {aircat: {url, headers: {Authorization: "Bearer ${env:AGENTHUB_TOKEN}"}}}}, null, 2);
  } else {
    config = `${client.toLowerCase()} mcp add aircat --url ${shellQuote(url)} --bearer-token-env-var AGENTHUB_TOKEN`;
  }
  $("gatewayClientConfig").textContent = config;
  $("copyGatewayConfig").setAttribute("aria-label", `复制 ${client} 配置`);
}

const gatewayStatuses = {ready: "可用", pending: "等待检查", disabled: "已停用", credential: "待配置凭据", unavailable: "连接失败", degraded: "目录部分可用"};
const gatewayFailures = {connection: "连接失败", upstream: "上游请求失败", tool: "工具返回错误", timeout: "调用超时", cancelled: "已取消"};
const gatewayCapabilities = {tools: "工具", prompts: "提示", resources: "资源", "resource templates": "资源模板"};
const gatewayDuration = (milliseconds) => milliseconds === 0 ? "< 1 ms" : `${milliseconds} ms`;

function applyUpstreamView() {
  const upstream = document.querySelector(".workspace").dataset.module === "upstream";
  const detail = upstream && Boolean(state.connectionId);
  const hub = upstream && !detail && state.upstreamView === "hub";
  for (const button of document.querySelectorAll("[data-upstream-view]")) {
    button.setAttribute("aria-pressed", String(button.dataset.upstreamView === state.upstreamView));
  }
  $("gatewayBuiltins").hidden = !hub;
  $("gatewayList").hidden = !upstream || hub || detail;
  $("gatewayDetail").hidden = !detail;
  $("pageBack").hidden = !detail;
  $("connectionSource").hidden = !detail;
  $("connectionActions").hidden = !detail;
  $("upstreamSource").hidden = !upstream || detail;
  $("refreshGateway").hidden = hub;
  $("gatewayNew").hidden = hub;
  $("upstreamActions").hidden = !upstream || detail || hub;
}

function renderGatewayBuiltins(items, connections) {
  const installed = new Set(connections.map((item) => item.id));
  const available = items || [];
  const snapshot = JSON.stringify([available, [...installed]]);
  const root = $("gatewayBuiltins");
  root.className = "builtin-upstreams";
  if (snapshot === state.gatewayBuiltins) return;
  state.gatewayBuiltins = snapshot;
  if (!available.length) {
    root.replaceChildren(element("p", "empty", "MCP Hub 暂时没有可添加的连接器。"));
    return;
  }
  const list = element("div", "record-list");
  for (const item of available) {
    const row = element("div", "record-row");
    const label = element("div", "gateway-connection");
    const title = element("div", "connection-title");
    title.append(element("strong", "", item.name));
    label.append(title, element("small", "", item.summary));
    if (installed.has(item.id)) {
      row.append(label, element("span", "status-tag ok", "已添加"));
    } else {
      const add = button("添加", () => addBuiltin(item, add));
      add.setAttribute("aria-label", `添加 ${item.name}`);
      row.append(label, add);
    }
    list.append(row);
  }
  root.replaceChildren(list);
}

async function addBuiltin(item, control) {
  if (item.auth !== "none") {
    editGateway(null, item);
    return;
  }
  control.disabled = true;
  try {
    await api("/v1/mcp/connections/" + encodeURIComponent(item.id), {
      method: "PUT", headers: {"Content-Type": "application/json"},
      body: JSON.stringify({id: item.id, url: item.url, enabled: true, auth_mode: "none"}),
    });
    state.gatewayBuiltins = "";
    await refreshGateway();
    toast("已添加 " + item.name);
  } catch (error) {
    toast(error.message);
    control.disabled = false;
  }
}

function openConnection(id) {
  state.connectionId = id;
  state.connectionSummary = "";
  state.connectionCatalogKey = "";
  $("pageTitle").textContent = id;
  applyUpstreamView();
  renderConnectionDetail();
}

function closeConnection() {
  state.connectionId = "";
  state.connectionSummary = "";
  const module = document.querySelector(".workspace").dataset.module;
  $("pageTitle").textContent = moduleCopy[module] || "上游";
  applyUpstreamView();
}

function connectionActions(item) {
  const status = item.status || (!item.enabled ? "disabled" : item.credential_ready ? "ready" : "credential");
  const tones = {ready: "ok", pending: "wait", disabled: "off", credential: "warn", unavailable: "bad", degraded: "warn"};
  const actions = element("div", "gateway-connection-actions");
  const tag = element("span", `status-tag ${item.checking ? "wait" : tones[status] || "wait"}`, item.checking ? "检查中…" : gatewayStatuses[status]);
  const reason = item.checking ? "" : item.issue || (item.warnings?.length ? `未能读取${item.warnings.map((name) => gatewayCapabilities[name] || name).join("、")}` : "");
  if (reason) {
    tag.classList.add("has-tip");
    tag.tabIndex = 0;
    const tip = element("span", "status-tag-tip", reason);
    tip.id = `status-tip-${item.id}`;
    tip.setAttribute("role", "tooltip");
    tag.setAttribute("aria-describedby", tip.id);
    tag.append(tip);
  }
  actions.append(tag);
  if (item.enabled) {
    const copy = iconButton(`复制 ${item.id} 的直连地址`, "#i-copy", async () => {
      try {
        await navigator.clipboard.writeText(`${gatewayEndpoint()}/${encodeURIComponent(item.id)}`);
        toast("已复制直连地址");
      } catch {
        toast("可在编辑窗口选中并复制直连地址");
      }
    });
    const check = iconButton(`检查 ${item.id}`, "#i-refresh-cw", () => checkGateway(item.id, check));
    check.disabled = item.checking;
    actions.append(copy, check);
  }
  const edit = button("编辑", () => editGateway(item));
  edit.setAttribute("aria-label", `编辑 ${item.id}`);
  actions.append(edit);
  return actions;
}

function connectionMeta(item, detailed = false) {
  const checked = item.enabled && item.checked_at;
  const showFacts = checked && (!item.issue || item.tool_count > 0);
  const meta = element("div", "connection-meta");
  if (showFacts) {
    const facts = element("span", "connection-facts");
    facts.append(
      element("span", "", `${item.tool_count} 工具`),
      element("span", "", `${item.prompt_count} 提示`),
      element("span", "", `${item.resource_count} 资源`),
    );
    meta.append(facts);
  }
  if (detailed && checked) {
    const time = new Date(item.checked_at).toLocaleTimeString("zh-CN", {hour12: false});
    const latency = item.latency_ms == null ? "" : ` · ${gatewayDuration(item.latency_ms)}`;
    meta.append(element("span", "", `检查 ${time}${latency}`));
  }
  return meta.childElementCount ? [meta] : [];
}

const gatewayClients = [
  {id: "cursor", label: "Cursor"},
  {id: "codex", label: "Codex"},
  {id: "pi", label: "Pi"},
];

function agentMark(id) {
  const source = document.querySelector(`[data-agent="${id}"] .agent-mark`);
  const mark = source ? source.cloneNode(true) : element("span", "agent-mark");
  mark.classList.add("grant-mark");
  return mark;
}

function paintGrant(button, available) {
  button.classList.toggle("on", available);
  button.setAttribute("aria-pressed", String(available));
}

function toolTable(item, tools, access) {
  const sheet = element("div", "tool-sheet");
  const table = document.createElement("table");
  table.className = "tool-table";
  const head = document.createElement("thead");
  const headRow = document.createElement("tr");
  headRow.append(element("th", "", "工具"), element("th", "", "说明"));
  for (const client of gatewayClients) {
    const column = element("th", "tool-agent-col");
    column.setAttribute("aria-label", client.label);
    const mark = agentMark(client.id);
    if (access[client.id] === false) mark.classList.add("is-off");
    column.append(mark);
    headRow.append(column);
  }
  head.append(headRow);
  const body = document.createElement("tbody");
  for (const tool of tools) body.append(toolRow(item, tool, access));
  table.append(head, body);
  sheet.append(table);
  return sheet;
}

function toolRow(item, tool, access) {
  const row = document.createElement("tr");
  const name = element("td", "tool-name");
  name.append(element("code", "", tool.name));
  const description = element("td", "tool-desc");
  description.append(element("span", "", tool.description || ""));
  row.append(name, description);
  for (const client of gatewayClients) {
    const cell = element("td", "tool-agent-col");
    const button = document.createElement("button");
    button.type = "button";
    button.className = "agent-grant";
    const opened = access[client.id] !== false;
    const available = opened && tool.clients?.[client.id] !== false;
    paintGrant(button, available);
    button.disabled = !opened;
    button.setAttribute("aria-label", `${client.label} 可以使用 ${tool.name}`);
    button.append(agentMark(client.id));
    button.addEventListener("click", async () => {
      const next = button.getAttribute("aria-pressed") !== "true";
      paintGrant(button, next);
      button.disabled = true;
      try {
        await api(`/v1/mcp/connections/${encodeURIComponent(item.id)}/tools/${encodeURIComponent(tool.name)}`, {
          method: "PUT",
          headers: {"Content-Type": "application/json"},
          body: JSON.stringify({client: client.id, enabled: next}),
        });
      } catch (error) {
        paintGrant(button, !next);
        toast(error.message);
      } finally {
        button.disabled = false;
      }
    });
    cell.append(button);
    row.append(cell);
  }
  return row;
}

function accessControls(item, access, reload) {
  const bar = element("div", "upstream-access");
  bar.append(element("span", "", "开放给"));
  for (const client of gatewayClients) {
    const button = document.createElement("button");
    button.type = "button";
    button.className = "agent-open";
    const open = access[client.id] !== false;
    button.setAttribute("aria-pressed", String(open));
    const mark = document.querySelector(`[data-agent="${client.id}"] .agent-mark`)?.cloneNode(true) || element("span", "agent-mark");
    button.append(mark, element("span", "", client.label));
    button.addEventListener("click", async () => {
      button.disabled = true;
      try {
        await api(`/v1/mcp/connections/${encodeURIComponent(item.id)}/access`, {
          method: "PUT",
          headers: {"Content-Type": "application/json"},
          body: JSON.stringify({client: client.id, enabled: button.getAttribute("aria-pressed") !== "true"}),
        });
        state.connectionCatalogKey = "";
        await reload();
      } catch (error) {
        toast(error.message);
      } finally {
        button.disabled = false;
      }
    });
    bar.append(button);
  }
  return bar;
}

let connectionCatalogRequest = 0;

async function loadConnectionTools(item) {
  const key = `${item.id}:${item.checked_at || ""}:${item.tool_count}`;
  if (state.connectionCatalogKey === key) return;
  state.connectionCatalogKey = key;
  const ticket = ++connectionCatalogRequest;
  const root = $("connectionTools");
  if (!root.childElementCount) root.replaceChildren(element("p", "muted", "正在读取工具…"));
  try {
    const data = await api(`/v1/mcp/connections/${encodeURIComponent(item.id)}/tools`);
    if (ticket !== connectionCatalogRequest || state.connectionId !== item.id) return;
    const tools = data.tools || [];
    root.replaceChildren();
    if (tools.length && data.issue) root.append(element("p", "notice", "这是上次读到的清单。"));
    if (!tools.length) {
      root.append(element("p", "empty", data.issue ? "还没有读到工具。" : "这个上游没有提供工具。"));
      return;
    }
    const access = data.access || {};
    root.append(accessControls(item, access, () => loadConnectionTools(item)));
    root.append(element("p", "muted", "先选择哪些客户端可以使用这个上游。打开之后，再在表格里收起单个工具。"));
    root.append(toolTable(item, tools, access));
  } catch (error) {
    if (ticket !== connectionCatalogRequest || state.connectionId !== item.id) return;
    root.replaceChildren(element("p", "notice-error", error.message));
  }
}

function renderConnectionDetail() {
  const item = state.connections.find((connection) => connection.id === state.connectionId);
  if (!item) return;
  const host = new URL(item.url).hostname.toLowerCase();
  const local = host === "localhost" || /^127(?:\.\d{1,3}){3}$/.test(host) || host === "[::1]";
  $("pageTitle").textContent = item.id;
  $("connectionSource").textContent = local ? "本机" : "远程";
  const summary = JSON.stringify([item, gatewayEndpoint()]);
  if (summary !== state.connectionSummary) {
    state.connectionSummary = summary;
    $("connectionSummary").replaceChildren(element("code", "connection-url", item.url), ...connectionMeta(item, true));
    $("connectionActions").replaceChildren(connectionActions(item));
  }
  loadConnectionTools(item);
}

function renderGatewayConnections(items) {
  const snapshot = JSON.stringify([gatewayEndpoint(), items]);
  if (snapshot === state.gatewayRows) return;
  state.gatewayRows = snapshot;
  const connections = items.map((item) => {
    const row = element("div", "record-row");
    const label = element("span", "gateway-connection");
    const title = element("span", "connection-title");
    const host = new URL(item.url).hostname.toLowerCase();
    const local = host === "localhost" || /^127(?:\.\d{1,3}){3}$/.test(host) || host === "[::1]";
    title.append(element("strong", "", item.id), element("span", "source-label", local ? "本机" : "远程"));
    label.append(title, element("code", "connection-url", item.url), ...connectionMeta(item));
    const open = element("button", "connection-open");
    open.type = "button";
    open.setAttribute("aria-label", `查看 ${item.id}`);
    open.append(label);
    open.addEventListener("click", () => openConnection(item.id));
    row.append(open, connectionActions(item));
    return row;
  });
  const focused = $("gatewayList").contains(document.activeElement) ? document.activeElement.getAttribute("aria-label") : "";
  $("gatewayList").replaceChildren(...(connections.length ? connections : [element("p", "empty", "添加本机或远程的 Streamable HTTP MCP 服务。") ]));
  if (focused) [...$("gatewayList").querySelectorAll("button")].find((item) => item.getAttribute("aria-label") === focused)?.focus();
}

function renderGatewayActivity(items, stats) {
  const snapshot = JSON.stringify([items, stats]);
  if (snapshot === state.gatewayActivity) return;
  state.gatewayActivity = snapshot;
  const summary = $("gatewayActivity");
  if (stats?.sample_count) {
    summary.hidden = false;
    const failure = element("dd", stats.errors ? "bad" : "", String(stats.errors));
    const metric = (label, value) => {
      const item = element("div");
      item.append(element("dt", "", label), value);
      return item;
    };
    summary.replaceChildren(
      metric("调用", element("dd", "", String(stats.sample_count))),
      metric("失败", failure),
      metric("P95", element("dd", "", gatewayDuration(stats.p95_ms))),
    );
  } else {
    summary.hidden = true;
    summary.replaceChildren();
  }
  const calls = items.map((call) => {
    const row = element("div", "record-row call-row");
    const label = element("div");
    label.append(element("code", "", call.tool), element("small", "", new Date(call.at).toLocaleString()));
    row.append(label, element("span", "call-duration", gatewayDuration(call.duration_ms)), element("span", call.outcome === "ok" ? "status-tag ok" : "status-tag bad", call.outcome === "ok" ? "成功" : gatewayFailures[call.reason] || "失败"));
    return row;
  });
  $("gatewayCalls").replaceChildren(...(calls.length ? calls : [element("p", "empty", "暂无工具调用。") ]));
}

function renderGatewayClients(clients) {
  const live = new Set(clients.filter((item) => item.connected).map((item) => item.id));
  document.querySelectorAll("[data-agent]").forEach((row) => {
    const online = live.has(row.dataset.agent);
    const tag = row.querySelector(".agent-state .status-tag");
    tag.className = online ? "status-tag ok" : "status-tag off";
    tag.textContent = online ? "已连接" : "未连接";
  });
}

async function refreshGateway() {
  const revision = ++state.gatewayRevision;
  clearTimeout(state.gatewayPoll);
  let delay = 5000;
  try {
    const data = await api("/v1/mcp/gateway");
    if (revision !== state.gatewayRevision) return;
    state.gatewayURL = data.public_url || "";
    state.gatewayKeychain = Boolean(data.supports_keychain);
    if (!$("gatewayEditor").open) updateGatewayAuthFields();
    renderGatewayClient();
    setServiceStatus("已连接", true);
    $("gateway").hidden = false;
    notice("gatewayNotice", "");
    renderGatewayClients(data.clients || []);
    $("refreshGateway").disabled = !data.connections.some((item) => item.enabled);
    state.connections = data.connections || [];
    if (state.connectionId && !state.connections.some((item) => item.id === state.connectionId)) {
      state.connectionId = "";
      state.connectionSummary = "";
      const module = document.querySelector(".workspace").dataset.module;
      $("pageTitle").textContent = moduleCopy[module] || "上游";
    }
    renderGatewayBuiltins(data.builtins, data.connections);
    renderGatewayConnections(data.connections);
    applyUpstreamView();
    if (state.connectionId) renderConnectionDetail();
    renderGatewayActivity(data.calls || [], data.stats);
    if (data.connections.some((item) => item.checking)) delay = 750;
  } catch (error) {
    if (revision !== state.gatewayRevision) return;
    if (error.status === 401) {
      delay = 0;
      $("gateway").hidden = true;
      setServiceStatus("已连接", true);
    } else {
      setServiceStatus("未连接", false);
    }
    notice("gatewayNotice", error.status === 401 ? "使用 AirCat 管理令牌访问网关设置。" : error.message);
  } finally {
    if (delay && revision === state.gatewayRevision && !document.hidden) {
      state.gatewayPoll = setTimeout(refreshGateway, delay);
    }
  }
}

async function checkGateway(id, button) {
  button.disabled = true;
  try {
    await post("/v1/mcp/refresh", {id});
  } catch (error) {
    toast(error.message);
  } finally {
    button.disabled = false;
    await refreshGateway();
  }
}

async function updateGateway(probe) {
  if ($("gatewaySave").disabled || !$("gatewayForm").reportValidity()) return;
  const input = getGatewayForm();
  const controls = [...$("gatewayForm").elements].filter((item) => item.matches("input, button, select"));
  controls.forEach((item) => { item.disabled = true; });
  notice("gatewayFormNotice", probe ? "正在连接上游…" : "正在保存…");
  try {
    if (probe) {
      const data = await post("/v1/mcp/probe", input);
      renderGatewayTools(data.tools, true);
      const details = `读取到 ${data.tools.length} 个工具、${data.prompt_count} 个提示和 ${data.resource_count} 项资源${data.latency_ms != null ? `，耗时 ${gatewayDuration(data.latency_ms)}` : ""}。`;
      notice("gatewayFormNotice", data.warnings?.length ? `${details} 部分上游目录读取失败。` : `连接成功。${details}`);
    } else {
      const saved = await api("/v1/mcp/connections/" + encodeURIComponent(input.id), {method: "PUT", headers: {"Content-Type": "application/json"}, body: JSON.stringify(input)});
      $("gatewayEditor").close();
      await refreshGateway();
      toast("已保存 " + saved.id);
    }
  } catch (error) {
    notice("gatewayFormNotice", error.message);
  } finally {
    controls.forEach((item) => { item.disabled = false; });
    updateGatewayAuthFields();
  }
}

const appearanceLabel = {system: "外观：跟随系统", light: "外观：浅色", dark: "外观：深色"};
const appearanceIcon = {system: "#i-monitor", light: "#i-sun", dark: "#i-moon"};
const nextAppearance = {system: "light", light: "dark", dark: "system"};

function readAppearance() {
  const saved = localStorage.getItem("aircat-appearance") || localStorage.getItem("aircat-theme");
  return saved === "light" || saved === "dark" || saved === "system" ? saved : "system";
}

function resolvedAppearance(appearance) {
  if (appearance === "light" || appearance === "dark") return appearance;
  return matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
}

function applyAppearance(appearance) {
  const resolved = resolvedAppearance(appearance);
  document.documentElement.dataset.theme = resolved;
  document.documentElement.dataset.appearance = appearance;
  const button = $("theme");
  button.setAttribute("aria-label", appearanceLabel[appearance]);
  button.title = appearanceLabel[appearance];
  button.querySelector("use").setAttribute("href", appearanceIcon[appearance]);
  localStorage.setItem("aircat-appearance", appearance);
}

$("theme").addEventListener("click", () => applyAppearance(nextAppearance[document.documentElement.dataset.appearance || "system"]));
matchMedia("(prefers-color-scheme: dark)").addEventListener("change", () => {
  if (document.documentElement.dataset.appearance === "system") applyAppearance("system");
});
applyAppearance(readAppearance());

const moduleCopy = { access: "客户端", upstream: "上游", calls: "调用" };

function showModule(id) {
  state.connectionId = "";
  state.connectionSummary = "";
  document.querySelector(".workspace").dataset.module = id;
  for (const button of document.querySelectorAll(".module-tab")) {
    button.setAttribute("aria-pressed", String(button.dataset.module === id));
  }
  for (const panel of document.querySelectorAll("[data-module-panel]")) {
    panel.hidden = panel.dataset.modulePanel !== id;
  }
  $("pageTitle").textContent = moduleCopy[id];
  if (id === "upstream") applyUpstreamView();
  else {
    $("upstreamSource").hidden = true;
    $("upstreamActions").hidden = true;
    $("pageBack").hidden = true;
    $("connectionSource").hidden = true;
    $("connectionActions").hidden = true;
    $("gatewayDetail").hidden = true;
  }
}

for (const button of document.querySelectorAll(".module-tab")) {
  button.addEventListener("click", () => showModule(button.dataset.module));
}

$("openAuth").addEventListener("click", () => $("authDialog").showModal());
for (const action of document.querySelectorAll("[data-close]")) {
  action.addEventListener("click", () => $(action.dataset.close).close());
}
$("authForm").addEventListener("submit", async (event) => {
  event.preventDefault();
  state.token = $("authToken").value.trim();
  $("authForm").reset();
  $("authDialog").close();
  await refreshGateway();
});
$("pageBack").addEventListener("click", closeConnection);
$("refreshGateway").addEventListener("click", () => checkGateway("", $("refreshGateway")));
document.addEventListener("visibilitychange", () => {
  if (!document.hidden) refreshGateway();
  else clearTimeout(state.gatewayPoll);
});
$("gatewayForm").addEventListener("submit", (event) => { event.preventDefault(); updateGateway(false); });
$("gatewayAuthMode").addEventListener("change", updateGatewayAuthFields);
$("gatewayProbe").addEventListener("click", () => updateGateway(true));
$("gatewayNew").addEventListener("click", () => editGateway());
for (const button of document.querySelectorAll("[data-upstream-view]")) {
  button.addEventListener("click", () => {
    state.upstreamView = button.dataset.upstreamView;
    state.gatewayRows = "";
    applyUpstreamView();
  });
}
$("gatewayEditor").addEventListener("cancel", (event) => { if ($("gatewaySave").disabled) event.preventDefault(); });
$("gatewayEditor").addEventListener("close", () => {
  $("gatewayKey").value = "";
  state.gatewayPreset = null;
  $("gatewayID").readOnly = false;
  $("gatewayURL").readOnly = false;
  $("gatewayID").closest("label").hidden = false;
  $("gatewayBuiltinHint").hidden = true;
});
document.querySelectorAll("[data-agent-config]").forEach((button) => {
  button.addEventListener("click", () => {
    $("gatewayClient").value = button.dataset.agentConfig;
    renderGatewayClient();
    $("gatewayClientDialog").showModal();
  });
});
$("copyGatewayAddress").addEventListener("click", async () => {
  try {
    await navigator.clipboard.writeText(gatewayEndpoint());
    toast("已复制网关地址");
  } catch {
    toast("可以手动选择并复制网关地址");
  }
});
$("gatewayClient").addEventListener("change", renderGatewayClient);
$("copyGatewayConfig").addEventListener("click", async () => {
  try {
    await navigator.clipboard.writeText($("gatewayClientConfig").textContent);
    toast("已复制客户端配置");
  } catch {
    toast("可以从配置框中选择并复制");
  }
});
renderGatewayClient();

refreshGateway();
