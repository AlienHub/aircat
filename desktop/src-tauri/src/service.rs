use reqwest::Client;
use serde::{Deserialize, Serialize};
use std::{
    collections::HashMap,
    fs::{File, OpenOptions},
    io::ErrorKind,
    net::SocketAddr,
    os::unix::fs::{MetadataExt, OpenOptionsExt, PermissionsExt},
    path::{Path, PathBuf},
    process::Command,
    sync::atomic::{AtomicBool, Ordering},
    time::Duration,
};
use tauri::{AppHandle, Manager};
use tokio::sync::Mutex as AsyncMutex;
use uuid::Uuid;

// Desktop and the CLI both bind this port so client configs stay put.
const LISTEN: &str = "127.0.0.1:18888";
const LOG_HINT: &str = "请在「AirCat」菜单打开数据目录，查看 desktop-service.log。";

#[derive(Clone)]
pub struct Connection {
    pub address: String,
    pub admin: String,
    pub client: String,
}

#[derive(Debug, Default, Deserialize, Eq, PartialEq, Serialize)]
#[serde(default, rename_all = "PascalCase")]
struct ServiceConfig {
    label: String,
    program_arguments: Vec<String>,
    environment_variables: HashMap<String, String>,
    #[serde(skip_serializing_if = "skip_false")]
    run_at_load: bool,
    #[serde(skip_serializing_if = "skip_false")]
    keep_alive: bool,
    #[serde(skip_serializing_if = "String::is_empty")]
    working_directory: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    standard_out_path: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    standard_error_path: String,
}

fn skip_false(value: &bool) -> bool {
    !*value
}

enum PortOwner {
    Free,
    DesktopHelper,
    LaunchAgent,
    Other,
}

struct AgentPlan {
    config: ServiceConfig,
    reload: bool,
}

pub struct LocalService {
    pub client: Client,
    pub support: PathBuf,
    home: PathBuf,
    executable: PathBuf,
    default_listener: SocketAddr,
    connection: AsyncMutex<Option<Connection>>,
    aligned: AtomicBool,
}

impl LocalService {
    pub fn new(app: &AppHandle) -> Result<Self, Box<dyn std::error::Error>> {
        let home = app.path().home_dir()?;
        let executable = std::env::current_exe()?.with_file_name("aircat");
        Ok(Self::with_paths(home, executable, LISTEN.parse()?)?)
    }

    fn with_paths(
        home: PathBuf,
        executable: PathBuf,
        default_listener: SocketAddr,
    ) -> Result<Self, reqwest::Error> {
        let support = home.join("Library/Application Support/AirCat");
        let client = Client::builder()
            .no_proxy()
            .redirect(reqwest::redirect::Policy::none())
            .timeout(Duration::from_secs(35))
            .build()?;
        Ok(Self {
            home,
            support,
            client,
            executable,
            default_listener,
            connection: AsyncMutex::new(None),
            aligned: AtomicBool::new(false),
        })
    }

    pub async fn connect(&self) -> Result<Connection, String> {
        let mut connection = self.connection.lock().await;
        let credentials = if let Some(credentials) = connection.as_ref() {
            credentials.clone()
        } else {
            let credentials = self.start().await?;
            *connection = Some(credentials.clone());
            credentials
        };
        drop(connection);
        self.align_clients(&credentials).await;
        Ok(credentials)
    }

    async fn align_clients(&self, credentials: &Connection) {
        if credentials.client.is_empty() || self.aligned.swap(true, Ordering::AcqRel) {
            return;
        }
        let home = self.home.clone();
        let endpoint = format!("{}/mcp", credentials.address);
        let token = credentials.client.clone();
        let _ = tauri::async_runtime::spawn_blocking(move || {
            crate::client_setup::align_configured_clients(&home, &endpoint, &token)
        })
        .await;
    }

    async fn start(&self) -> Result<Connection, String> {
        self.start_agent()
            .await
            .map_err(|message| match message.contains("desktop-service.log") {
                true => message,
                false => format!("{message}{LOG_HINT}"),
            })
    }

    async fn start_agent(&self) -> Result<Connection, String> {
        let listen = self.default_listener;
        let port = listen.port();
        let owner = tauri::async_runtime::spawn_blocking(move || classify_port(port))
            .await
            .map_err(|_| "无法检查网关端口。")?;
        if matches!(owner, PortOwner::Other) {
            return Err(format!("AirCat 的固定端口 {port} 已被占用。"));
        }

        let home = self.home.clone();
        let support = self.support.clone();
        let executable = self.executable.clone();
        let plan = tauri::async_runtime::spawn_blocking(move || {
            prepare_agent(&home, &support, &executable, listen, owner)
        })
        .await
        .map_err(|_| "无法初始化 AirCat 本机服务。")??;
        if !plan.reload && self.ready(listen).await {
            return Ok(connection(listen, &plan.config));
        }

        let plist = self
            .home
            .join("Library/LaunchAgents/com.aircat.local.plist");
        let reloaded = plan.reload;
        tauri::async_runtime::spawn_blocking(move || {
            if reloaded {
                bootout_agent();
                release_desktop_helper(port);
                wait_until_free(port)?;
            }
            bootstrap_agent(&plist)
        })
        .await
        .map_err(|_| "无法启动 AirCat 本机服务。")??;

        let deadline = tokio::time::Instant::now() + Duration::from_secs(15);
        while tokio::time::Instant::now() < deadline {
            if self.ready(listen).await {
                return Ok(connection(listen, &plan.config));
            }
            tokio::time::sleep(Duration::from_millis(200)).await;
        }
        let _ = tauri::async_runtime::spawn_blocking(bootout_agent).await;
        Err("等待 AirCat 核心启动超时。".into())
    }

    async fn ready(&self, address: SocketAddr) -> bool {
        if !self.healthy(address).await {
            return false;
        }
        let Ok(page) = self
            .client
            .get(format!("http://{address}"))
            .timeout(Duration::from_millis(1300))
            .send()
            .await
        else {
            return false;
        };
        page.status().is_success()
            && page.text().await.is_ok_and(|text| {
                text.contains("<title>AirCat</title>") && text.contains("id=\"authForm\"")
            })
    }

    async fn healthy(&self, address: SocketAddr) -> bool {
        let Ok(health) = self
            .client
            .get(format!("http://{address}/healthz"))
            .timeout(Duration::from_millis(1300))
            .send()
            .await
        else {
            return false;
        };
        health.status().is_success()
            && health
                .json::<serde_json::Value>()
                .await
                .is_ok_and(|body| body["status"] == "ok")
    }
}

fn connection(address: SocketAddr, config: &ServiceConfig) -> Connection {
    let env = &config.environment_variables;
    Connection {
        address: format!("http://{address}"),
        admin: env.get("AGENTHUB_ADMIN_TOKEN").cloned().unwrap_or_default(),
        client: env.get("AGENTHUB_MCP_TOKEN").cloned().unwrap_or_default(),
    }
}

fn validate_private(file: &File) -> Result<(), String> {
    let info = file
        .metadata()
        .map_err(|_| "无法读取 AirCat 私有配置权限。")?;
    // The file descriptor already has O_NOFOLLOW, so validation applies to the same file we read.
    if !info.is_file() || info.uid() != unsafe { libc::getuid() } || info.mode() & 0o077 != 0 {
        return Err("AirCat 私有配置的文件权限不正确。".into());
    }
    Ok(())
}

fn read_config(path: &Path) -> Result<Option<ServiceConfig>, String> {
    let file = match OpenOptions::new()
        .read(true)
        .custom_flags(libc::O_NOFOLLOW)
        .open(path)
    {
        Ok(file) => file,
        Err(error) if error.kind() == ErrorKind::NotFound => return Ok(None),
        Err(_) => return Err("无法打开 AirCat 私有配置文件。".into()),
    };
    validate_private(&file)?;
    if file.metadata().map_err(|_| "无法读取配置大小。")?.len() > 1_000_000 {
        return Err("AirCat 私有配置文件过大。".into());
    }
    plist::from_reader(file)
        .map(Some)
        .map_err(|_| "AirCat 私有配置文件格式不正确。".into())
}

fn valid_tokens(config: &ServiceConfig) -> bool {
    let env = &config.environment_variables;
    match (
        env.get("AGENTHUB_ADMIN_TOKEN"),
        env.get("AGENTHUB_MCP_TOKEN"),
    ) {
        (Some(admin), Some(client)) => !admin.is_empty() && !client.is_empty() && admin != client,
        _ => false,
    }
}

fn resolve_tokens(agent: &Path, desktop: &Path) -> Result<HashMap<String, String>, String> {
    for path in [agent, desktop] {
        if let Some(config) = read_config(path)?.filter(valid_tokens) {
            return Ok(config.environment_variables);
        }
    }
    if read_config(desktop)?.is_none() {
        return Ok(desktop_config(desktop)?.environment_variables);
    }
    let secret = || format!("{}{}", Uuid::new_v4().simple(), Uuid::new_v4().simple());
    Ok(HashMap::from([
        ("AGENTHUB_ADMIN_TOKEN".into(), secret()),
        ("AGENTHUB_MCP_TOKEN".into(), secret()),
    ]))
}

fn agent_config(
    executable: &Path,
    data: &Path,
    work: &Path,
    log: &Path,
    listen: SocketAddr,
    environment_variables: HashMap<String, String>,
) -> ServiceConfig {
    ServiceConfig {
        label: "com.aircat.local".into(),
        program_arguments: vec![
            executable.to_string_lossy().into_owned(),
            "serve".into(),
            "-listen".into(),
            listen.to_string(),
            "-data".into(),
            data.to_string_lossy().into_owned(),
        ],
        environment_variables,
        run_at_load: true,
        keep_alive: true,
        working_directory: work.to_string_lossy().into_owned(),
        standard_out_path: log.to_string_lossy().into_owned(),
        standard_error_path: log.to_string_lossy().into_owned(),
    }
}

fn app_bundle(executable: &Path) -> Option<&Path> {
    executable
        .ancestors()
        .find(|path| path.extension().is_some_and(|ext| ext == "app"))
}

fn install_login_item(home: &Path, executable: &Path) -> Result<(), String> {
    let Some(bundle) = app_bundle(executable) else {
        return Ok(());
    };
    let config = ServiceConfig {
        label: "com.aircat.desktop".into(),
        program_arguments: vec![
            "/usr/bin/open".into(),
            "-g".into(),
            "-a".into(),
            bundle.to_string_lossy().into_owned(),
            "--args".into(),
            "--login-item".into(),
        ],
        run_at_load: true,
        ..ServiceConfig::default()
    };
    let path = home.join("Library/LaunchAgents/com.aircat.desktop.plist");
    if read_config(&path)?.as_ref() == Some(&config) {
        return Ok(());
    }
    write_private_plist(&path, &config)
}

fn prepare_agent(
    home: &Path,
    support: &Path,
    executable: &Path,
    listen: SocketAddr,
    owner: PortOwner,
) -> Result<AgentPlan, String> {
    if !executable.is_file() {
        return Err("AirCat.app 中缺少内置服务程序。".into());
    }
    let data = support.join("data");
    std::fs::create_dir_all(&data).map_err(|_| "无法创建 AirCat 数据目录。")?;
    std::fs::create_dir_all(home.join("Library/LaunchAgents"))
        .map_err(|_| "无法创建 LaunchAgents 目录。")?;
    let log = support.join("desktop-service.log");
    OpenOptions::new()
        .append(true)
        .create(true)
        .mode(0o600)
        .custom_flags(libc::O_NOFOLLOW)
        .open(&log)
        .map_err(|_| "无法打开 AirCat 服务日志。")?;
    let plist = home.join("Library/LaunchAgents/com.aircat.local.plist");
    let tokens = resolve_tokens(&plist, &support.join("desktop-service.plist"))?;
    let desired = agent_config(executable, &data, support, &log, listen, tokens);
    let changed = read_config(&plist)?.as_ref() != Some(&desired);
    if changed {
        write_private_plist(&plist, &desired)?;
    }
    install_login_item(home, executable)?;
    Ok(AgentPlan {
        config: desired,
        reload: changed || matches!(owner, PortOwner::DesktopHelper),
    })
}

fn write_private_plist(path: &Path, config: &ServiceConfig) -> Result<(), String> {
    let dir = path.parent().ok_or("无法写入开机启动配置。")?;
    std::fs::create_dir_all(dir).map_err(|_| "无法创建 LaunchAgents 目录。")?;
    let mut temp = tempfile::NamedTempFile::new_in(dir).map_err(|_| "无法写入开机启动配置。")?;
    plist::to_writer_xml(temp.as_file_mut(), config).map_err(|_| "无法写入开机启动配置。")?;
    temp.as_file()
        .set_permissions(std::fs::Permissions::from_mode(0o600))
        .map_err(|_| "无法写入开机启动配置。")?;
    temp.persist(path).map_err(|_| "无法写入开机启动配置。")?;
    Ok(())
}

fn classify_port(port: u16) -> PortOwner {
    let Some(pid) = listener_pid(port) else {
        return PortOwner::Free;
    };
    if is_desktop_helper(pid) {
        return PortOwner::DesktopHelper;
    }
    if launchd_pid() == Some(pid) {
        return PortOwner::LaunchAgent;
    }
    PortOwner::Other
}

fn launchd_pid() -> Option<u32> {
    let output = Command::new("/bin/launchctl")
        .args(["list", "com.aircat.local"])
        .output()
        .ok()?;
    if !output.status.success() {
        return None;
    }
    String::from_utf8_lossy(&output.stdout)
        .lines()
        .find_map(|line| {
            let value = line
                .trim()
                .strip_prefix("\"PID\"")?
                .trim()
                .strip_prefix('=')?;
            value
                .trim()
                .trim_end_matches(';')
                .trim()
                .parse::<u32>()
                .ok()
        })
}

fn bootout_agent() {
    let target = format!("gui/{}/com.aircat.local", unsafe { libc::getuid() });
    let _ = Command::new("/bin/launchctl")
        .args(["bootout", &target])
        .output();
}

fn wait_until_free(port: u16) -> Result<(), String> {
    for _ in 0..50 {
        if listener_pid(port).is_none() {
            return Ok(());
        }
        std::thread::sleep(Duration::from_millis(100));
    }
    Err(format!("AirCat 的固定端口 {port} 已被占用。"))
}

fn bootstrap_agent(plist: &Path) -> Result<(), String> {
    let uid = unsafe { libc::getuid() };
    let domain = format!("gui/{uid}");
    let output = Command::new("/bin/launchctl")
        .args(["bootstrap", &domain, &plist.to_string_lossy()])
        .output()
        .map_err(|_| "无法调用 launchctl。")?;
    if output.status.success() {
        return Ok(());
    }
    let detail = String::from_utf8_lossy(&output.stderr);
    let already =
        output.status.code() == Some(5) || detail.to_ascii_lowercase().contains("already");
    if !already {
        return Err(format!(
            "无法注册开机启动的网关服务（{}）。",
            launchctl_detail(&detail)
        ));
    }
    let target = format!("{domain}/com.aircat.local");
    let kick = Command::new("/bin/launchctl")
        .args(["kickstart", "-k", &target])
        .output()
        .map_err(|_| "无法调用 launchctl。")?;
    if kick.status.success() {
        return Ok(());
    }
    let detail = String::from_utf8_lossy(&kick.stderr);
    Err(format!(
        "无法启动网关服务（{}）。",
        launchctl_detail(&detail)
    ))
}

fn launchctl_detail(text: &str) -> String {
    text.lines()
        .find(|line| !line.trim().is_empty())
        .unwrap_or("launchctl 失败")
        .trim()
        .chars()
        .take(180)
        .collect()
}

fn desktop_config(path: &Path) -> Result<ServiceConfig, String> {
    if let Some(config) = read_config(path)? {
        return Ok(config);
    }
    let secret = || format!("{}{}", Uuid::new_v4().simple(), Uuid::new_v4().simple());
    let config = ServiceConfig {
        environment_variables: HashMap::from([
            ("AGENTHUB_ADMIN_TOKEN".into(), secret()),
            ("AGENTHUB_MCP_TOKEN".into(), secret()),
        ]),
        ..ServiceConfig::default()
    };
    match OpenOptions::new()
        .write(true)
        .create_new(true)
        .mode(0o600)
        .open(path)
    {
        Ok(file) => plist::to_writer_xml(file, &config)
            .map(|_| config)
            .map_err(|_| "无法保存 AirCat 私有配置。".into()),
        Err(error) if error.kind() == ErrorKind::AlreadyExists => {
            read_config(path)?.ok_or_else(|| "无法读取已创建的 AirCat 私有配置。".into())
        }
        Err(_) => Err("无法创建 AirCat 私有配置。".into()),
    }
}

fn release_desktop_helper(port: u16) {
    let Some(pid) = listener_pid(port).filter(|pid| *pid > 1 && is_desktop_helper(*pid)) else {
        return;
    };
    unsafe { libc::kill(pid as i32, libc::SIGTERM) };
    for _ in 0..20 {
        if listener_pid(port).is_none() {
            return;
        }
        std::thread::sleep(Duration::from_millis(100));
    }
    unsafe { libc::kill(pid as i32, libc::SIGKILL) };
    std::thread::sleep(Duration::from_millis(200));
}

fn listener_pid(port: u16) -> Option<u32> {
    let output = Command::new("/usr/sbin/lsof")
        .args(["-n", "-P", "-t", &format!("-iTCP:{port}"), "-sTCP:LISTEN"])
        .output()
        .ok()?;
    if !output.status.success() {
        return None;
    }
    String::from_utf8_lossy(&output.stdout)
        .split_whitespace()
        .find_map(|value| value.parse().ok())
}

fn is_desktop_helper(pid: u32) -> bool {
    let Ok(output) = Command::new("/bin/ps")
        .args(["-p", &pid.to_string(), "-o", "args="])
        .output()
    else {
        return false;
    };
    let args = String::from_utf8_lossy(&output.stdout);
    output.status.success() && args.contains("-desktop-ready") && args.contains("aircat")
}

#[cfg(test)]
mod tests {
    use super::{
        agent_config, app_bundle, read_config, resolve_tokens, write_private_plist, LocalService,
        ServiceConfig,
    };
    use std::{
        collections::HashMap,
        env,
        error::Error,
        net::TcpListener,
        os::unix::fs::MetadataExt,
        path::{Path, PathBuf},
    };

    fn sample_agent() -> ServiceConfig {
        agent_config(
            Path::new("/Applications/AirCat.app/Contents/MacOS/aircat"),
            Path::new("/tmp/AirCat/data"),
            Path::new("/tmp/AirCat"),
            Path::new("/tmp/AirCat/desktop-service.log"),
            "127.0.0.1:18888".parse().unwrap(),
            HashMap::from([
                ("AGENTHUB_ADMIN_TOKEN".into(), "admin".into()),
                ("AGENTHUB_MCP_TOKEN".into(), "client".into()),
            ]),
        )
    }

    #[test]
    fn agent_stays_up_at_login_without_a_desktop_parent() {
        let config = sample_agent();
        assert!(config.run_at_load && config.keep_alive);
        assert_eq!(config.label, "com.aircat.local");
        assert_eq!(config.program_arguments[1], "serve");
        assert!(!config
            .program_arguments
            .iter()
            .any(|arg| arg == "-desktop-ready"));
    }

    #[test]
    fn login_item_is_only_the_packaged_app() {
        assert!(app_bundle(Path::new("/tmp/target/debug/aircat")).is_none());
        assert_eq!(
            app_bundle(Path::new(
                "/Applications/AirCat.app/Contents/MacOS/AirCatDesktop"
            )),
            Some(Path::new("/Applications/AirCat.app"))
        );
    }

    #[test]
    fn agent_plist_roundtrip_keeps_login_settings() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("com.aircat.local.plist");
        let config = sample_agent();
        write_private_plist(&path, &config).unwrap();
        let mode = std::fs::metadata(&path).unwrap().mode();
        assert_eq!(mode & 0o077, 0);
        assert_eq!(read_config(&path).unwrap().as_ref(), Some(&config));
    }

    #[test]
    fn tokens_prefer_the_launch_agent() {
        let dir = tempfile::tempdir().unwrap();
        let agent = dir.path().join("agent.plist");
        let desktop = dir.path().join("desktop.plist");
        let agent_tokens = ServiceConfig {
            environment_variables: HashMap::from([
                ("AGENTHUB_ADMIN_TOKEN".into(), "admin-agent".into()),
                ("AGENTHUB_MCP_TOKEN".into(), "client-agent".into()),
            ]),
            ..ServiceConfig::default()
        };
        let desktop_tokens = ServiceConfig {
            environment_variables: HashMap::from([
                ("AGENTHUB_ADMIN_TOKEN".into(), "admin-desktop".into()),
                ("AGENTHUB_MCP_TOKEN".into(), "client-desktop".into()),
            ]),
            ..ServiceConfig::default()
        };
        write_private_plist(&agent, &agent_tokens).unwrap();
        write_private_plist(&desktop, &desktop_tokens).unwrap();
        let tokens = resolve_tokens(&agent, &desktop).unwrap();
        assert_eq!(
            tokens.get("AGENTHUB_MCP_TOKEN").map(String::as_str),
            Some("client-agent")
        );
    }

    #[test]
    #[ignore = "requires AIRCAT_TEST_CORE and loopback networking"]
    fn embedded_service_reports_a_busy_fixed_port() -> Result<(), Box<dyn Error>> {
        let executable =
            PathBuf::from(env::var_os("AIRCAT_TEST_CORE").expect("set AIRCAT_TEST_CORE"));
        let home = tempfile::tempdir()?;
        let occupied = TcpListener::bind(("127.0.0.1", 0))?;
        let default = occupied.local_addr()?;
        let service = LocalService::with_paths(home.path().to_owned(), executable, default)?;

        let message = match tauri::async_runtime::block_on(service.connect()) {
            Ok(_) => return Err("a busy fixed port must not move to another port".into()),
            Err(message) => message,
        };
        assert!(
            message.contains(&default.port().to_string()),
            "the error should name the fixed port: {message}"
        );
        assert!(
            TcpListener::bind(default).is_err(),
            "the original listener remains bound"
        );
        Ok(())
    }
}
