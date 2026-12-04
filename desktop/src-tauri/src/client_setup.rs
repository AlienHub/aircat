use serde::{Deserialize, Serialize};
use serde_json::{Map, Value};
use std::{
    env,
    fs::{self, OpenOptions},
    io::{ErrorKind, Read, Write},
    os::unix::fs::{MetadataExt, OpenOptionsExt, PermissionsExt},
    path::{Path, PathBuf},
    sync::Mutex,
};
use toml_edit::{value, DocumentMut, InlineTable, Item, Table};

static CONFIG_WRITE: Mutex<()> = Mutex::new(());

#[derive(Clone, Copy, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum AgentClient {
    Pi,
    Codex,
    Cursor,
}

#[derive(Serialize)]
pub struct ConfiguredClient {
    server: String,
}

impl AgentClient {
    fn config_path(self, home: &Path) -> PathBuf {
        match self {
            Self::Pi => config_dir("PI_CODING_AGENT_DIR", home.join(".pi/agent")).join("mcp.json"),
            Self::Codex => config_dir("CODEX_HOME", home.join(".codex")).join("config.toml"),
            Self::Cursor => home.join(".cursor/mcp.json"),
        }
    }

    pub fn configure(
        self,
        home: &Path,
        endpoint: &str,
        token: &str,
    ) -> Result<ConfiguredClient, String> {
        self.configure_path(&self.config_path(home), endpoint, token)
    }

    fn configure_path(
        self,
        path: &Path,
        endpoint: &str,
        token: &str,
    ) -> Result<ConfiguredClient, String> {
        let _guard = CONFIG_WRITE.lock().map_err(|_| "无法写入客户端配置。")?;
        let target = resolve_config(path)?;
        let original = read_config(&target)?;
        let content = original.as_ref().map_or("", |(text, _)| text.as_str());
        let (output, server) = match self {
            Self::Codex => merge_toml(content, endpoint, token),
            Self::Pi | Self::Cursor => merge_json(content, endpoint, token, self),
        }
        .map_err(|message| format!("{message}（{}）", path.display()))?;

        let changed = !original
            .as_ref()
            .is_some_and(|(text, mode)| *text == output && mode & 0o077 == 0);
        if changed {
            write_config(&target, original.as_ref(), &output, 0o600)?;
        }
        Ok(ConfiguredClient { server })
    }

    fn normalize_name(self, name: &str) -> String {
        match self {
            Self::Pi => name.replace('-', "_"),
            _ => name.to_owned(),
        }
    }
}

fn resolve_config(path: &Path) -> Result<PathBuf, String> {
    match fs::symlink_metadata(path) {
        Ok(metadata) if metadata.is_symlink() => {
            fs::canonicalize(path).map_err(|_| format!("无法读取配置链接 {}。", path.display()))
        }
        Ok(_) => Ok(path.to_owned()),
        Err(error) if error.kind() == ErrorKind::NotFound => Ok(path.to_owned()),
        Err(error) => Err(format!("无法读取 {}（{error}）。", path.display())),
    }
}

fn config_dir(variable: &str, fallback: PathBuf) -> PathBuf {
    env::var_os(variable)
        .map(PathBuf::from)
        .filter(|path| path.is_absolute())
        .unwrap_or(fallback)
}

fn read_config(path: &Path) -> Result<Option<(String, u32)>, String> {
    let mut file = match OpenOptions::new()
        .read(true)
        .custom_flags(libc::O_NOFOLLOW | libc::O_NONBLOCK)
        .open(path)
    {
        Ok(file) => file,
        Err(error) if error.kind() == ErrorKind::NotFound => return Ok(None),
        Err(error) => return Err(format!("无法打开 {}（{error}）。", path.display())),
    };
    let metadata = file
        .metadata()
        .map_err(|error| format!("无法检查 {}（{error}）。", path.display()))?;
    if !metadata.is_file() || metadata.uid() != unsafe { libc::getuid() } {
        return Err(format!(
            "客户端配置必须是当前用户拥有的文件（{}）。",
            path.display()
        ));
    }
    let mut content = String::new();
    file.read_to_string(&mut content)
        .map_err(|error| format!("无法读取 {}（{error}）。", path.display()))?;
    Ok(Some((content, metadata.mode())))
}

fn write_config(
    path: &Path,
    original: Option<&(String, u32)>,
    content: &str,
    mode: u32,
) -> Result<(), String> {
    let write_error = |error| format!("无法保存 {}（{error}）。", path.display());
    let parent = path.parent().ok_or("客户端配置路径无效。")?;
    fs::create_dir_all(parent).map_err(write_error)?;
    let mut next = tempfile::NamedTempFile::new_in(parent).map_err(write_error)?;
    next.write_all(content.as_bytes()).map_err(write_error)?;
    next.as_file()
        .set_permissions(fs::Permissions::from_mode(mode))
        .map_err(write_error)?;

    // Avoid overwriting changes made by a client while preparing the merged file.
    if read_config(path)?.as_ref() != original {
        return Err(format!("{} 刚被其他进程修改。请重试。", path.display()));
    }
    if original.is_some() {
        next.persist(path)
            .map_err(|error| write_error(error.error))?;
    } else {
        next.persist_noclobber(path)
            .map_err(|error| write_error(error.error))?;
    }
    Ok(())
}

fn matches_server(url: Option<&str>, endpoint: &str) -> bool {
    if url == Some(endpoint) {
        return true;
    }
    fn gateway_path(url: &str) -> Option<String> {
        let url = reqwest::Url::parse(url).ok()?;
        let path = url.path().trim_end_matches('/');
        (url.scheme() == "http"
            && matches!(url.host_str(), Some("127.0.0.1" | "localhost" | "[::1]"))
            && (path == "/mcp" || path.starts_with("/mcp/"))
            && url.query().is_none()
            && url.fragment().is_none())
        .then(|| path.to_owned())
    }
    url.and_then(gateway_path)
        .is_some_and(|path| gateway_path(endpoint).as_ref() == Some(&path))
}

fn server_name(mut usable: impl FnMut(&str) -> bool) -> String {
    let fallback = "aircat_local".to_owned();
    std::iter::once("aircat".to_owned())
        .chain(std::iter::once(fallback.clone()))
        .chain((2..).map(|number| format!("{fallback}_{number}")))
        .find(|candidate| usable(candidate))
        .expect("a finite configuration has a free server name")
}

fn parse_toml(content: &str) -> Result<DocumentMut, &'static str> {
    content
        .trim_start_matches('\u{feff}')
        .parse()
        .map_err(|_| "现有 Codex 配置无法解析")
}

fn merge_toml(
    content: &str,
    endpoint: &str,
    token: &str,
) -> Result<(String, String), &'static str> {
    let mut document = parse_toml(content)?;
    let servers = document
        .entry("mcp_servers")
        .or_insert(Item::Table(Table::new()))
        .as_table_like_mut()
        .ok_or("mcp_servers 必须是 TOML 表")?;
    let name = server_name(|candidate| match servers.get(candidate) {
        None => true,
        Some(entry) => entry.as_table_like().is_some_and(|server| {
            server.get("command").is_none()
                && matches_server(server.get("url").and_then(Item::as_str), endpoint)
        }),
    });
    if !servers.contains_key(&name) {
        servers.insert(&name, Item::Value(InlineTable::new().into()));
    }
    let entry = servers
        .get_mut(&name)
        .and_then(Item::as_table_like_mut)
        .ok_or("AirCat 配置必须是 TOML 表")?;
    entry.insert("url", value(endpoint));
    if entry.get("enabled").and_then(Item::as_bool) == Some(false) {
        entry.insert("enabled", value(true));
    }
    entry.remove("bearer_token_env_var");
    if let Some(variables) = entry.get_mut("env_http_headers") {
        remove_authorization(
            variables
                .as_table_like_mut()
                .ok_or("env_http_headers 必须是 TOML 表")?,
        );
    }
    if !entry.contains_key("http_headers") {
        entry.insert("http_headers", Item::Value(InlineTable::new().into()));
    }
    let headers = entry
        .get_mut("http_headers")
        .and_then(Item::as_table_like_mut)
        .ok_or("http_headers 必须是 TOML 表")?;
    remove_authorization(headers);
    headers.insert("Authorization", value(format!("Bearer {token}")));
    Ok((document.to_string(), name))
}

fn remove_authorization(headers: &mut dyn toml_edit::TableLike) {
    let keys: Vec<_> = headers
        .iter()
        .filter(|(key, _)| key.eq_ignore_ascii_case("authorization"))
        .map(|(key, _)| key.to_owned())
        .collect();
    for key in keys {
        headers.remove(&key);
    }
}

fn parse_json(content: &str) -> Result<Map<String, Value>, &'static str> {
    let content = content.trim_start_matches('\u{feff}');
    if content.trim().is_empty() {
        return Ok(Map::new());
    }
    serde_json::from_str(content).map_err(|_| "现有客户端配置无法解析")
}

fn merge_json(
    content: &str,
    endpoint: &str,
    token: &str,
    client: AgentClient,
) -> Result<(String, String), &'static str> {
    let mut document = parse_json(content)?;
    let servers = document
        .entry("mcpServers")
        .or_insert_with(|| Value::Object(Map::new()))
        .as_object_mut()
        .ok_or("mcpServers 必须是 JSON 对象")?;
    let name = server_name(|candidate| {
        // Pi treats hyphens and underscores as equivalent in server names.
        match servers
            .iter()
            .find(|(key, _)| client.normalize_name(key) == candidate)
        {
            None => true,
            Some((key, entry)) => {
                key == candidate
                    && entry.get("command").is_none()
                    && matches_server(entry.get("url").and_then(Value::as_str), endpoint)
            }
        }
    });
    let entry = servers
        .entry(&name)
        .or_insert_with(|| Value::Object(Map::new()))
        .as_object_mut()
        .ok_or("AirCat 配置必须是 JSON 对象")?;
    entry.insert("url".into(), Value::String(endpoint.to_owned()));
    if entry.get("enabled").and_then(Value::as_bool) == Some(false) {
        entry.insert("enabled".into(), Value::Bool(true));
    }
    let headers = entry
        .entry("headers")
        .or_insert_with(|| Value::Object(Map::new()))
        .as_object_mut()
        .ok_or("headers 必须是 JSON 对象")?;
    headers.retain(|key, _| !key.eq_ignore_ascii_case("authorization"));
    headers.insert(
        "Authorization".into(),
        Value::String(format!("Bearer {token}")),
    );
    let output = serde_json::to_string_pretty(&document).map_err(|_| "无法生成客户端配置")?;
    Ok((output + "\n", name))
}

#[cfg(test)]
mod tests {
    use super::{AgentClient, DocumentMut};
    use serde_json::{json, Value};
    use std::{fs, os::unix::fs::PermissionsExt};

    const ENDPOINT: &str = "http://127.0.0.1:56789/mcp";
    const TOKEN: &str = "fixture-token";

    #[test]
    fn codex_updates_existing_loopback_and_preserves_other_settings() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("config.toml");
        fs::write(
            &path,
            r#"# Keep this comment
model = "fixture"

[mcp_servers.aircat]
url = "http://127.0.0.1:8787/mcp"
enabled = false
bearer_token_env_var = "AGENTHUB_TOKEN"
enabled_tools = ["status"]
env_http_headers = { authorization = "LEGACY_AUTH", "X-Proxy" = "PROXY" }
http_headers = { "X-Client" = "Local" }

[mcp_servers.other]
command = "other"
"#,
        )
        .unwrap();

        for _ in 0..2 {
            let result = AgentClient::Codex
                .configure_path(&path, ENDPOINT, TOKEN)
                .unwrap();
            assert_eq!(result.server, "aircat");
        }
        let text = fs::read_to_string(&path).unwrap();
        assert!(text.contains("# Keep this comment"));
        let document = text.parse::<DocumentMut>().unwrap();
        assert_eq!(document["model"].as_str(), Some("fixture"));
        assert_eq!(
            document["mcp_servers"]["other"]["command"].as_str(),
            Some("other")
        );
        let server = document["mcp_servers"]["aircat"].as_table_like().unwrap();
        assert_eq!(server.get("url").unwrap().as_str(), Some(ENDPOINT));
        assert_eq!(server.get("enabled").unwrap().as_bool(), Some(true));
        assert!(!server.contains_key("bearer_token_env_var"));
        assert_eq!(
            server
                .get("enabled_tools")
                .unwrap()
                .as_array()
                .unwrap()
                .len(),
            1
        );
        let headers = server.get("http_headers").unwrap().as_table_like().unwrap();
        assert_eq!(
            headers.get("Authorization").unwrap().as_str(),
            Some("Bearer fixture-token")
        );
        assert_eq!(headers.get("X-Client").unwrap().as_str(), Some("Local"));
        let variables = server
            .get("env_http_headers")
            .unwrap()
            .as_table_like()
            .unwrap();
        assert_eq!(variables.len(), 1);
        assert!(variables.contains_key("X-Proxy"));
        assert_eq!(
            fs::metadata(path).unwrap().permissions().mode() & 0o777,
            0o600
        );
    }

    #[test]
    fn pi_and_cursor_keep_unrelated_and_remote_entries() {
        let dir = tempfile::tempdir().unwrap();
        let remote = json!({"url": "https://example.invalid/mcp", "headers": {"Authorization": "Bearer private"}});
        for (client, filename) in [
            (AgentClient::Pi, "pi.json"),
            (AgentClient::Cursor, "cursor.json"),
        ] {
            let path = dir.path().join(filename);
            fs::write(
                &path,
                json!({"extra": {"pref": true}, "mcpServers": {"aircat": remote, "other": {"command": "other"}}}).to_string(),
            )
            .unwrap();
            let result = client.configure_path(&path, ENDPOINT, TOKEN).unwrap();
            assert_eq!(result.server, "aircat_local");
            let next = client
                .configure_path(&path, "http://127.0.0.1:56790/mcp", "updated")
                .unwrap();
            assert_eq!(next.server, "aircat_local");
            let document: Value =
                serde_json::from_str(&fs::read_to_string(&path).unwrap()).unwrap();
            let servers = document["mcpServers"].as_object().unwrap();
            assert_eq!(servers.len(), 3);
            assert_eq!(servers["aircat"], remote);
            assert_eq!(servers["other"]["command"], "other");
            assert_eq!(servers["aircat_local"]["url"], "http://127.0.0.1:56790/mcp");
            assert_eq!(
                servers["aircat_local"]["headers"]["Authorization"],
                "Bearer updated"
            );
            assert_eq!(document["extra"]["pref"], true);
            assert_eq!(
                fs::metadata(path).unwrap().permissions().mode() & 0o777,
                0o600
            );
        }
    }

    #[test]
    fn creates_missing_config_and_leaves_unparseable_config_alone() {
        let dir = tempfile::tempdir().unwrap();
        let toml = dir.path().join("new/config.toml");
        let result = AgentClient::Codex
            .configure_path(&toml, ENDPOINT, TOKEN)
            .unwrap();
        assert_eq!(result.server, "aircat");
        assert!(fs::read_to_string(toml)
            .unwrap()
            .parse::<DocumentMut>()
            .is_ok());

        let json = dir.path().join("mcp.json");
        let bad = r#"{"unknown":"do-not-log-this","mcpServers"]"#;
        fs::write(&json, bad).unwrap();
        let result = AgentClient::Cursor.configure_path(&json, ENDPOINT, TOKEN);
        assert!(matches!(result, Err(message) if !message.contains("do-not-log-this")));
        assert_eq!(fs::read_to_string(json).unwrap(), bad);
    }
}
