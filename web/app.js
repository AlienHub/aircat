"use strict";

const $ = (id) => document.getElementById(id);
const state = {
  token: "", toast: 0,
  gatewayURL: "", gatewayKeychain: false, gatewayHasKey: false,
  gatewayPoll: 0, gatewayRevision: 0, gatewayRows: "", gatewayActivity: "",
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

function editGateway(item) {
  $("gatewayForm").reset();
  $("gatewayFormTitle").textContent = item ? `编辑 ${item.id}` : "添加 HTTP 上游";
  $("gatewaySave").textContent = item ? "保存" : "添加";
  $("gatewayID").value = item?.id || "";
  $("gatewayID").readOnly = Boolean(item);
  $("gatewayURL").value = item?.url || "";
  $("gatewayTokenEnv").value = item?.token_env || "";
  state.gatewayHasKey = Boolean(item?.has_api_key);
  $("gatewayAuthMode").value = state.gatewayHasKey ? "keychain" : item?.token_env ? "environment" : "none";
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
  $("gatewayAuthField").hidden = !state.gatewayKeychain;
  $("gatewayAuthMode").disabled = !state.gatewayKeychain;
  $("gatewayKeyField").hidden = !useKey;
  $("gatewayKey").disabled = !useKey;
  $("gatewayKey").required = useKey && !state.gatewayHasKey;
  $("gatewayKey").placeholder = state.gatewayHasKey ? "已保存在钥匙串，留空保留原 Key" : "粘贴上游 API Key";
  if (!useKey) $("gatewayKey").value = "";
  $("gatewayEnvField").hidden = !useEnv;
  $("gatewayTokenEnv").disabled = !useEnv;
  $("gatewayTokenEnv").required = useEnv && state.gatewayKeychain;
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
  $("connection").firstElementChild.classList.toggle("online", online);
  $("connection").lastElementChild.textContent = label;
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

function renderGatewayConnections(items) {
  const snapshot = JSON.stringify([gatewayEndpoint(), items]);
  if (snapshot === state.gatewayRows) return;
  state.gatewayRows = snapshot;
  const connections = items.map((item) => {
    const row = element("div", "record-row");
    const label = element("div", "gateway-connection");
    const title = element("div", "connection-title");
    const host = new URL(item.url).hostname.toLowerCase();
    const local = host === "localhost" || /^127(?:\.\d{1,3}){3}$/.test(host) || host === "[::1]";
    title.append(element("strong", "", item.id), element("span", "source-label", local ? "本机" : "远程"));
    label.append(title, element("small", "", item.url));
    if (item.enabled && item.checked_at) {
      const time = new Date(item.checked_at).toLocaleTimeString("zh-CN", {hour12: false});
      const counts = `${item.tool_count} 工具 · ${item.prompt_count} 提示 · ${item.resource_count} 资源`;
      label.append(element("small", "", `${counts} · 上次检查 ${time} · 耗时 ${gatewayDuration(item.latency_ms)}`));
    }
    const warning = item.warnings?.length ? `未能读取${item.warnings.map((name) => gatewayCapabilities[name] || name).join("、")}` : "";
    if (item.issue || warning) label.append(element("small", "gateway-issue", item.issue || warning));
    const status = item.status || (!item.enabled ? "disabled" : item.credential_ready ? "ready" : "credential");
    const attention = ["credential", "unavailable", "degraded"].includes(status);
    const actions = element("div", "gateway-connection-actions");
    actions.append(element("span", attention ? "status-tag attention" : "status-tag", item.checking ? "检查中…" : gatewayStatuses[status]));
    if (item.enabled) {
      const copy = button("复制直连地址", async () => {
        try {
          await navigator.clipboard.writeText(`${gatewayEndpoint()}/${encodeURIComponent(item.id)}`);
          toast("已复制直连地址");
        } catch {
          toast("可在编辑窗口选中并复制直连地址");
        }
      });
      copy.setAttribute("aria-label", `复制 ${item.id} 的直连地址`);
      const check = button("检查", () => checkGateway(item.id, check));
      check.setAttribute("aria-label", `检查 ${item.id}`);
      check.disabled = item.checking;
      actions.append(copy, check);
    }
    const edit = button("编辑", () => editGateway(item));
    edit.setAttribute("aria-label", `编辑 ${item.id}`);
    actions.append(edit);
    row.append(label, actions);
    return row;
  });
  const focused = $("gatewayList").contains(document.activeElement) ? document.activeElement.getAttribute("aria-label") : "";
  $("gatewayList").replaceChildren(...(connections.length ? connections : [element("p", "muted", "添加本机或远程的 Streamable HTTP MCP 服务。") ]));
  if (focused) [...$("gatewayList").querySelectorAll("button")].find((item) => item.getAttribute("aria-label") === focused)?.focus();
}

function renderGatewayActivity(items, stats) {
  const snapshot = JSON.stringify([items, stats]);
  if (snapshot === state.gatewayActivity) return;
  state.gatewayActivity = snapshot;
  notice("gatewayActivity", stats?.sample_count ? `${stats.sample_count} 次调用 · ${stats.errors} 次失败 · P95 ${gatewayDuration(stats.p95_ms)}` : "");
  const calls = items.map((call) => {
    const row = element("div", "record-row");
    const label = element("span", "gateway-connection");
    label.append(element("code", "", call.tool), element("small", "", new Date(call.at).toLocaleString() + ` · ${gatewayDuration(call.duration_ms)}`));
    row.append(label, element("span", call.outcome === "ok" ? "status-tag" : "status-tag attention", call.outcome === "ok" ? "成功" : gatewayFailures[call.reason] || "失败"));
    return row;
  });
  $("gatewayCalls").replaceChildren(...(calls.length ? calls : [element("p", "muted", "暂无工具调用。") ]));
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
    setServiceStatus("服务已连接", true);
    $("gateway").hidden = false;
    notice("gatewayNotice", "");
    $("gatewayTokenStatus").textContent = data.has_client_token ? "客户端使用 Bearer 令牌连接。" : "设置 AGENTHUB_MCP_TOKEN 后，客户端即可接入。";
    $("openGatewayClient").disabled = !data.has_client_token;
    $("refreshGateway").disabled = !data.connections.some((item) => item.enabled);
    renderGatewayConnections(data.connections);
    renderGatewayActivity(data.calls || [], data.stats);
    if (data.connections.some((item) => item.checking)) delay = 750;
  } catch (error) {
    if (revision !== state.gatewayRevision) return;
    if (error.status === 401) {
      delay = 0;
      $("gateway").hidden = true;
      setServiceStatus("服务已连接", true);
    } else {
      setServiceStatus("服务不可用", false);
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

$("theme").addEventListener("click", () => {
  const next = document.documentElement.dataset.theme === "dark" ? "light" : "dark";
  document.documentElement.dataset.theme = next;
  localStorage.setItem("aircat-theme", next);
});
document.documentElement.dataset.theme = localStorage.getItem("aircat-theme") || "light";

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
$("refreshGateway").addEventListener("click", () => checkGateway("", $("refreshGateway")));
document.addEventListener("visibilitychange", () => {
  if (!document.hidden) refreshGateway();
  else clearTimeout(state.gatewayPoll);
});
$("gatewayForm").addEventListener("submit", (event) => { event.preventDefault(); updateGateway(false); });
$("gatewayAuthMode").addEventListener("change", updateGatewayAuthFields);
$("gatewayProbe").addEventListener("click", () => updateGateway(true));
$("gatewayNew").addEventListener("click", () => editGateway());
$("gatewayEditor").addEventListener("cancel", (event) => { if ($("gatewaySave").disabled) event.preventDefault(); });
$("gatewayEditor").addEventListener("close", () => { $("gatewayKey").value = ""; });
$("openGatewayClient").addEventListener("click", () => $("gatewayClientDialog").showModal());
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
