use crate::{
    ask_hub,
    client_setup::{AgentClient, McpServer},
    service::{Connection, LocalService},
    MAX_ARCHIVE,
};
use reqwest::{Method, Url};
use serde::{Deserialize, Serialize};
use std::{
    collections::BTreeMap,
    fs,
    io::Write,
    os::unix::fs::DirBuilderExt,
    path::{Path, PathBuf},
    process::{Command, Stdio},
};
use tauri::{AppHandle, Manager, State};
use tauri_plugin_dialog::DialogExt;

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct InstallRequest {
    client: AgentClient,
    name: String,
    version: String,
    existing_project: bool,
}

#[derive(Serialize)]
pub struct InstalledAgent {
    project: PathBuf,
}

#[derive(Deserialize)]
struct Definition {
    mcp: PackageMcp,
}

#[derive(Deserialize)]
struct PackageMcp {
    #[serde(default)]
    mcp_servers: Option<BTreeMap<String, SourceMcp>>,
}

#[derive(Deserialize)]
#[serde(tag = "type", rename_all = "lowercase")]
enum SourceMcp {
    Gateway {
        connection: String,
    },
    Remote {
        url: Url,
        authentication: Option<TokenReference>,
    },
}

#[derive(Deserialize)]
struct TokenReference {
    header: String,
    scheme: String,
    token_env_var: String,
}

#[derive(Default, Deserialize)]
struct Gateway {
    #[serde(default)]
    connections: Vec<Upstream>,
}

#[derive(Deserialize)]
struct Upstream {
    id: String,
    url: Url,
    #[serde(default)]
    token_env: String,
    #[serde(default)]
    has_api_key: bool,
    enabled: bool,
    credential_ready: bool,
}

fn slug(name: &str) -> bool {
    !name.is_empty()
        && name.split('-').all(|part| {
            !part.is_empty()
                && part
                    .bytes()
                    .all(|b| b.is_ascii_lowercase() || b.is_ascii_digit())
        })
}

fn valid_version(version: &str) -> bool {
    version.len() <= 32
        && version.split('.').count() == 3
        && version.split('.').all(|part| {
            !part.is_empty()
                && (part.len() == 1 || !part.starts_with('0'))
                && part.bytes().all(|b| b.is_ascii_digit())
        })
}

fn package_servers(
    sources: BTreeMap<String, SourceMcp>,
    gateway: Gateway,
    local: &Connection,
) -> Result<Vec<McpServer>, String> {
    let ready = |upstream: &&Upstream| upstream.enabled && upstream.credential_ready;
    let local_mcp = |name, upstream: Option<&str>| {
        if local.client.is_empty() {
            return Err("无法读取 AirCat 网关的客户端令牌。".to_owned());
        }
        Ok(McpServer {
            name,
            endpoint: match upstream {
                Some(id) if slug(id) => format!("{}/mcp/{id}", local.address),
                None => format!("{}/mcp", local.address),
                _ => return Err("AirCat 网关连接名称无效。".to_owned()),
            },
            token: Some(local.client.clone()),
        })
    };
    let mut result = Vec::new();
    let mut aggregate = false;
    for (name, server) in sources {
        if !slug(&name) {
            return Err("Agent 包的 MCP 名称无效。".into());
        }
        match server {
            SourceMcp::Gateway { connection } => {
                if !gateway
                    .connections
                    .iter()
                    .filter(ready)
                    .any(|upstream| upstream.id == connection)
                {
                    return Err(format!(
                        "请在 AirCat「网关」中启用 {connection} 并确认其凭据就绪，然后重试。"
                    ));
                }
                if !aggregate {
                    result.push(local_mcp("aircat".into(), None)?);
                    aggregate = true;
                }
            }
            SourceMcp::Remote {
                url,
                authentication: Some(auth),
            } => {
                if auth.header != "Authorization" || auth.scheme != "Bearer" {
                    return Err(format!("Agent 包中的 MCP {name} 使用了不支持的认证方式。"));
                }
                let matching = || {
                    gateway
                        .connections
                        .iter()
                        .filter(ready)
                        .filter(|upstream| upstream.url == url)
                };
                let keychain = || matching().filter(|upstream| upstream.has_api_key);
                let upstream = keychain().find(|upstream| upstream.id == name)
                    .or_else(|| matching().find(|upstream| upstream.token_env == auth.token_env_var))
                    .or_else(|| {
                        let mut matches = keychain();
                        let first = matches.next()?;
                        matches.next().is_none().then_some(first)
                    }).ok_or_else(|| format!("请在 AirCat「网关」中配置并启用 {name} 的上游，然后输入 API Key 或使用环境变量 {}。", auth.token_env_var))?;
                result.push(local_mcp(name, Some(&upstream.id))?);
            }
            SourceMcp::Remote {
                url,
                authentication: None,
            } => {
                let loopback = matches!(url.host_str(), Some("127.0.0.1" | "localhost" | "[::1]"));
                if !(url.scheme() == "https" || url.scheme() == "http" && loopback)
                    || !url.username().is_empty()
                    || url.password().is_some()
                    || url.query().is_some()
                    || url.fragment().is_some()
                {
                    return Err(format!("Agent 包中的 MCP {name} 地址无效。"));
                }
                result.push(McpServer {
                    name,
                    endpoint: url.into(),
                    token: None,
                });
            }
        }
    }
    Ok(result)
}

#[tauri::command]
pub async fn install_agent_package(
    app: AppHandle,
    service: State<'_, LocalService>,
    request: InstallRequest,
) -> Result<Option<InstalledAgent>, String> {
    if request.name.len() > 64 || !slug(&request.name) || !valid_version(&request.version) {
        return Err("Agent 包名称或版本无效。".into());
    }
    let project = if request.existing_project {
        let app = app.clone();
        let chosen = tauri::async_runtime::spawn_blocking(move || {
            app.dialog()
                .file()
                .set_title("选择 Agent 工作区")
                .blocking_pick_folder()
        })
        .await
        .map_err(|_| "无法打开工作区选择窗口。")?;
        let Some(chosen) = chosen else {
            return Ok(None);
        };
        chosen.into_path().map_err(|_| "请选择本机文件夹。")?
    } else {
        service
            .support
            .join("Workspaces")
            .join(request.client.id())
            .join(&request.name)
            .join(&request.version)
    };

    let path = format!("/v1/agents/{}/{}", request.name, request.version);
    let definition = ask_hub(&service, Method::GET, &path, None, None)
        .await
        .map_err(|error| error.message)?
        .json::<Definition>()
        .await
        .map_err(|_| "无法读取 Agent 包的 MCP 定义。")?;
    let sources = definition.mcp.mcp_servers.unwrap_or_default();
    let requires_gateway = sources.values().any(|source| {
        !matches!(
            source,
            SourceMcp::Remote {
                authentication: None,
                ..
            }
        )
    });
    let gateway = if requires_gateway {
        ask_hub(&service, Method::GET, "/v1/mcp/gateway", None, None)
            .await
            .map_err(|error| error.message)?
            .json::<Gateway>()
            .await
            .map_err(|_| "无法读取 AirCat 网关设置。")?
    } else {
        Gateway::default()
    };
    let local = service.connect().await?;
    let servers = package_servers(sources, gateway, &local)?;
    let mut response = ask_hub(
        &service,
        Method::GET,
        &format!("{path}/source.zip"),
        None,
        None,
    )
    .await
    .map_err(|error| error.message)?;
    let mut archive = Vec::new();
    while let Some(chunk) = response
        .chunk()
        .await
        .map_err(|_| "无法读取 Agent 源包。")?
    {
        if archive.len() + chunk.len() > MAX_ARCHIVE {
            return Err("Agent 源包超过 8 MB。".into());
        }
        archive.extend_from_slice(&chunk);
    }
    let home = app
        .path()
        .home_dir()
        .map_err(|_| "无法读取本机用户目录。")?;
    tauri::async_runtime::spawn_blocking(move || {
        if !request.existing_project {
            fs::DirBuilder::new()
                .recursive(true)
                .mode(0o700)
                .create(&project)
                .map_err(|error| format!("无法创建工作区（{error}）。"))?;
        }
        let project = project
            .canonicalize()
            .map_err(|error| format!("无法打开工作区（{error}）。"))?;
        request
            .client
            .install_with_mcp(&home, &project, &servers, || {
                write_package_files(&project, &request, &archive)
            })?;
        Ok(Some(InstalledAgent { project }))
    })
    .await
    .map_err(|_| "安装 Agent 包时发生错误。")?
}

fn write_package_files(
    project: &Path,
    request: &InstallRequest,
    archive: &[u8],
) -> Result<(), String> {
    let aircat = std::env::current_exe()
        .map_err(|_| "无法定位 AirCat 本机服务。")?
        .with_file_name("aircat");
    let mut child = Command::new(aircat)
        .arg("install-client-files")
        .arg(request.client.id())
        .arg(project)
        .arg(&request.name)
        .arg(&request.version)
        .stdin(Stdio::piped())
        .stdout(Stdio::null())
        .stderr(Stdio::piped())
        .spawn()
        .map_err(|error| format!("无法启动 AirCat 安装程序（{error}）。"))?;
    let sent = child
        .stdin
        .take()
        .ok_or("无法传送 Agent 源包。")?
        .write_all(archive);
    let output = child
        .wait_with_output()
        .map_err(|error| format!("无法完成 Agent 包安装（{error}）。"))?;
    if !output.status.success() {
        let error = String::from_utf8_lossy(&output.stderr);
        return Err(error
            .trim()
            .strip_prefix("agenthub: ")
            .filter(|error| !error.is_empty())
            .unwrap_or("无法写入 Agent 角色和 Skills。")
            .to_owned());
    }
    sent.map_err(|_| "传送 Agent 源包失败。".to_owned())
}

#[tauri::command]
pub fn open_agent_workspace(project: PathBuf) -> Result<(), String> {
    if !project.is_absolute() || !project.is_dir() {
        return Err("工作区文件夹不存在。".into());
    }
    Command::new("/usr/bin/open")
        .args(["-a", "Finder"])
        .arg(project)
        .spawn()
        .map_err(|_| "无法打开工作区。".to_owned())?;
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn reuses_gateway_for_legacy_and_new_packages() {
        let sources = json!({
            "devboard": {"type": "remote", "url": "https://example.org/mcp", "authentication": {"header": "Authorization", "scheme": "Bearer", "token_env_var": "DEVBOARD_MCP_TOKEN"}},
            "one": {"type": "gateway", "connection": "devboard"},
            "two": {"type": "gateway", "connection": "devboard"},
            "public": {"type": "remote", "url": "https://public.example.org/mcp"}
        });
        let local = Connection {
            address: "http://127.0.0.1:45678".into(),
            admin: "admin-fixture".into(),
            client: "client-fixture".into(),
        };
        let gateway = |credential_ready| {
            serde_json::from_value(json!({"connections":[{
            "id":"devboard", "url":"https://example.org/mcp", "token_env":"DEVBOARD_MCP_TOKEN", "enabled":true, "credential_ready":credential_ready
        }]})).unwrap()
        };
        let failure = package_servers(
            serde_json::from_value(sources.clone()).unwrap(),
            gateway(false),
            &local,
        );
        assert!(matches!(failure, Err(message) if message.contains("DEVBOARD_MCP_TOKEN")));
        let servers = package_servers(
            serde_json::from_value(sources).unwrap(),
            gateway(true),
            &local,
        )
        .unwrap();
        assert_eq!(servers.len(), 3);
        assert_eq!(servers[0].endpoint, "http://127.0.0.1:45678/mcp/devboard");
        assert_eq!(servers[0].token.as_deref(), Some("client-fixture"));
        assert_eq!(servers[1].name, "aircat");
        assert_eq!(servers[1].endpoint, "http://127.0.0.1:45678/mcp");
        assert_eq!(servers[2].endpoint, "https://public.example.org/mcp");
        assert!(servers[2].token.is_none());
    }
}
