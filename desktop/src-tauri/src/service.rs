use reqwest::Client;
use serde::{Deserialize, Serialize};
use std::{
    collections::HashMap,
    fs::{File, OpenOptions},
    io::{BufRead, BufReader, ErrorKind, Read, Write},
    net::SocketAddr,
    os::unix::fs::{MetadataExt, OpenOptionsExt},
    path::{Path, PathBuf},
    process::{Child, Command, Stdio},
    sync::{
        atomic::{AtomicBool, Ordering},
        Mutex,
    },
    time::Duration,
};
use tauri::{AppHandle, Manager};
use tokio::sync::Mutex as AsyncMutex;
use uuid::Uuid;

const LISTEN: &str = "127.0.0.1:8787";
const LOG_HINT: &str = "请在「AirCat」菜单打开数据目录，查看 desktop-service.log。";

#[derive(Clone)]
pub struct Connection {
    pub address: String,
    pub admin: String,
    pub client: String,
}

enum StartupFailure {
    PortInUse,
    Other(String),
}

impl From<String> for StartupFailure {
    fn from(message: String) -> Self {
        Self::Other(message)
    }
}

#[derive(Default, Deserialize, Serialize)]
#[serde(default, rename_all = "PascalCase")]
struct ServiceConfig {
    label: String,
    program_arguments: Vec<String>,
    environment_variables: HashMap<String, String>,
}

pub struct LocalService {
    pub client: Client,
    pub support: PathBuf,
    home: PathBuf,
    executable: PathBuf,
    default_listener: SocketAddr,
    connection: AsyncMutex<Option<Connection>>,
    child: Mutex<Option<Child>>,
    stopping: AtomicBool,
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
            child: Mutex::new(None),
            stopping: AtomicBool::new(false),
        })
    }

    pub async fn connect(&self) -> Result<Connection, String> {
        let mut connection = self.connection.lock().await;
        let helper_exited = {
            let mut child = self.child.lock().map_err(|_| "无法连接本机服务。")?;
            if child
                .as_mut()
                .is_some_and(|process| process.try_wait().ok().flatten().is_some())
            {
                *child = None;
                true
            } else {
                false
            }
        };
        if helper_exited {
            *connection = None;
        }
        if let Some(credentials) = connection.as_ref() {
            return Ok(credentials.clone());
        }
        let credentials = self.start().await?;
        *connection = Some(credentials.clone());
        Ok(credentials)
    }

    async fn start(&self) -> Result<Connection, String> {
        if self.stopping.load(Ordering::Relaxed) {
            return Err("AirCat 正在退出。".into());
        }
        let data = self.support.join("data");
        let launch_agent = self
            .home
            .join("Library/LaunchAgents/com.aircat.local.plist");
        let data_path = data.clone();
        let legacy =
            tauri::async_runtime::spawn_blocking(move || legacy_config(&launch_agent, &data_path))
                .await
                .map_err(|_| "无法读取本机服务配置。")??;

        if self.online(self.default_listener).await {
            let verified = legacy.is_some()
                && tauri::async_runtime::spawn_blocking(existing_listener)
                    .await
                    .unwrap_or(false);
            let config = if verified {
                legacy.unwrap_or_default()
            } else {
                ServiceConfig::default()
            };
            return Ok(connection(self.default_listener, &config));
        }

        let support = self.support.clone();
        let executable = self.executable.clone();
        let data_path = data.clone();
        let (log, environment) = tauri::async_runtime::spawn_blocking(move || {
            prepare_helper(&support, &data_path, &executable, legacy)
        })
        .await
        .map_err(|_| "无法初始化 AirCat 本机服务。")??;

        let port = preferred_port(&self.support).unwrap_or(self.default_listener.port());
        let preferred = SocketAddr::new(self.default_listener.ip(), port);
        let actual = match self
            .launch_helper(preferred, &data, &environment, &log)
            .await
        {
            Ok(actual) => Ok(actual),
            Err(StartupFailure::PortInUse) => {
                let fallback = SocketAddr::new(preferred.ip(), 0);
                self.launch_helper(fallback, &data, &environment, &log)
                    .await
            }
            Err(failure) => Err(failure),
        }
        .map_err(|failure| match failure {
            StartupFailure::PortInUse => format!("AirCat 找不到可用的本机端口。{LOG_HINT}"),
            StartupFailure::Other(message) => format!("{message}{LOG_HINT}"),
        })?;

        if actual.port() != self.default_listener.port() {
            if let Err(error) = remember_port(&self.support, actual.port()) {
                let _ = writeln!(&log, "could not remember AirCat desktop port: {error}");
            }
        }
        Ok(connection(actual, &environment))
    }

    async fn launch_helper(
        &self,
        listen: SocketAddr,
        data: &Path,
        environment: &ServiceConfig,
        log: &File,
    ) -> Result<SocketAddr, StartupFailure> {
        let stdout = {
            let mut child = self
                .child
                .lock()
                .map_err(|_| "无法启动本机服务。".to_owned())?;
            if self.stopping.load(Ordering::Relaxed) {
                return Err("AirCat 正在退出。".to_owned().into());
            }
            let mut process = Command::new(&self.executable)
                .args([
                    "serve",
                    "-desktop-ready",
                    "-listen",
                    &listen.to_string(),
                    "-data",
                ])
                .arg(data)
                .envs(&environment.environment_variables)
                .current_dir(&self.support)
                .stdin(Stdio::null())
                .stdout(Stdio::piped())
                .stderr(
                    log.try_clone()
                        .map_err(|_| "无法创建服务日志。".to_owned())?,
                )
                .spawn()
                .map_err(|error| format!("无法运行内置的 AirCat 核心服务（{error}）。"))?;
            let stdout = process.stdout.take().expect("the helper's stdout is piped");
            *child = Some(process);
            stdout
        };

        // The child reports the bound address through its own stdout pipe.
        let signal = tauri::async_runtime::spawn_blocking(move || {
            let mut line = String::new();
            BufReader::new(stdout).take(128).read_line(&mut line)?;
            Ok::<_, std::io::Error>(line)
        });
        let failure = match tokio::time::timeout(Duration::from_secs(15), signal).await {
            Ok(Ok(Ok(line))) if line.trim() == "aircat-port-in-use" => StartupFailure::PortInUse,
            Ok(Ok(Ok(line))) if line.starts_with("aircat-ready ") => {
                if let Some(actual) = line
                    .trim()
                    .strip_prefix("aircat-ready ")
                    .and_then(|value| value.parse::<SocketAddr>().ok())
                    .filter(|actual| {
                        actual.ip() == listen.ip()
                            && actual.port() != 0
                            && (listen.port() == 0 || actual.port() == listen.port())
                    })
                {
                    if self.healthy(actual).await && self.helper_is_running() {
                        return Ok(actual);
                    }
                }
                "AirCat 核心已开始监听，但健康检查未通过。"
                    .to_owned()
                    .into()
            }
            Err(_) => "等待 AirCat 核心启动超时。".to_owned().into(),
            _ => match self.helper_exit() {
                Some(status) => format!("AirCat 核心在启动时退出（{status}）。").into(),
                None => "AirCat 核心未报告启动结果。".to_owned().into(),
            },
        };
        self.stop_helper();
        Err(failure)
    }

    fn helper_is_running(&self) -> bool {
        self.child.lock().is_ok_and(|mut child| {
            child
                .as_mut()
                .is_some_and(|process| matches!(process.try_wait(), Ok(None)))
        })
    }

    fn helper_exit(&self) -> Option<std::process::ExitStatus> {
        self.child.lock().ok()?.as_mut()?.try_wait().ok().flatten()
    }

    async fn online(&self, address: SocketAddr) -> bool {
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
                [
                    "<title>AirCat</title>",
                    "id=\"authForm\"",
                    "id=\"packageList\"",
                ]
                .iter()
                .all(|marker| text.contains(marker))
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

    fn stop_helper(&self) {
        if let Ok(mut child) = self.child.lock() {
            if let Some(mut process) = child.take() {
                let _ = process.kill();
                let _ = process.wait();
            }
        }
    }

    pub fn stop(&self) {
        self.stopping.store(true, Ordering::Relaxed);
        self.stop_helper();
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

fn legacy_config(path: &Path, data: &Path) -> Result<Option<ServiceConfig>, String> {
    let Some(config) = read_config(path)? else {
        return Ok(None);
    };
    let args = &config.program_arguments;
    let matches = |flag, value: &str| {
        args.windows(2)
            .any(|pair| pair[0] == flag && pair[1] == value)
    };
    if config.label == "com.aircat.local"
        && matches("-listen", LISTEN)
        && matches("-data", &data.to_string_lossy())
    {
        Ok(Some(config))
    } else {
        Ok(None)
    }
}

fn existing_listener() -> bool {
    let Ok(status) = Command::new("/bin/launchctl")
        .args(["list", "com.aircat.local"])
        .output()
    else {
        return false;
    };
    if !status.status.success() {
        return false;
    }
    String::from_utf8_lossy(&status.stdout)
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
        .is_some_and(owns_listener)
}

fn owns_listener(pid: u32) -> bool {
    let pid = pid.to_string();
    let filter = format!("-iTCP@{LISTEN}");
    let Ok(status) = Command::new("/usr/sbin/lsof")
        .args(["-n", "-P", "-a", "-p", &pid, &filter, "-sTCP:LISTEN", "-t"])
        .output()
    else {
        return false;
    };
    status.status.success()
        && String::from_utf8_lossy(&status.stdout)
            .split_whitespace()
            .any(|value| value == pid)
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

fn preferred_port(support: &Path) -> Option<u16> {
    let file = OpenOptions::new()
        .read(true)
        .custom_flags(libc::O_NOFOLLOW)
        .open(support.join("desktop-port"))
        .ok()?;
    let mut value = String::new();
    file.take(16).read_to_string(&mut value).ok()?;
    value.trim().parse::<u16>().ok().filter(|port| *port != 0)
}

fn remember_port(support: &Path, port: u16) -> std::io::Result<()> {
    let mut file = tempfile::NamedTempFile::new_in(support)?;
    writeln!(file, "{port}")?;
    file.persist(support.join("desktop-port"))?;
    Ok(())
}

fn prepare_helper(
    support: &Path,
    data: &Path,
    executable: &Path,
    legacy: Option<ServiceConfig>,
) -> Result<(File, ServiceConfig), String> {
    if !executable.is_file() {
        return Err("AirCat.app 中缺少内置服务程序。".into());
    }
    std::fs::create_dir_all(data).map_err(|_| "无法创建 AirCat 数据目录。")?;
    let config = match legacy {
        Some(config) => config,
        None => desktop_config(&support.join("desktop-service.plist"))?,
    };
    let log = OpenOptions::new()
        .append(true)
        .create(true)
        .mode(0o600)
        .custom_flags(libc::O_NOFOLLOW)
        .open(support.join("desktop-service.log"))
        .map_err(|_| "无法打开 AirCat 服务日志。")?;
    validate_private(&log)?;
    Ok((log, config))
}

#[cfg(test)]
mod tests {
    use super::{preferred_port, LocalService};
    use std::{env, error::Error, net::TcpListener, path::PathBuf};

    #[test]
    #[ignore = "requires AIRCAT_TEST_CORE and loopback networking"]
    fn embedded_service_uses_and_remembers_a_free_port_when_default_is_busy(
    ) -> Result<(), Box<dyn Error>> {
        let executable =
            PathBuf::from(env::var_os("AIRCAT_TEST_CORE").expect("set AIRCAT_TEST_CORE"));
        let home = tempfile::tempdir()?;
        let occupied = TcpListener::bind(("127.0.0.1", 0))?;
        let default = occupied.local_addr()?;
        let create_service =
            || LocalService::with_paths(home.path().to_owned(), executable.clone(), default);
        let service = create_service()?;

        let (address, port) = tauri::async_runtime::block_on(async {
            let result = async {
                let connection = service.connect().await?;
                let address = reqwest::Url::parse(&connection.address)?;
                let port = address.port().ok_or("missing the bound port")?;
                if port == default.port() || preferred_port(&service.support) != Some(port) {
                    return Err("the fallback port was not selected and saved".into());
                }

                let gateway = connection.address.clone() + "/v1/mcp/gateway";
                let unauthenticated = service.client.get(&gateway).send().await?;
                let authenticated = service
                    .client
                    .get(&gateway)
                    .bearer_auth(connection.admin)
                    .send()
                    .await?;
                if unauthenticated.status() != 401 || !authenticated.status().is_success() {
                    return Err("the bundled service did not enforce its admin token".into());
                }
                let state = authenticated.json::<serde_json::Value>().await?;
                if state["public_url"] != connection.address {
                    return Err("the MCP gateway reported the wrong address".into());
                }
                Ok::<_, Box<dyn Error>>((connection.address, port))
            }
            .await;
            service.stop();
            result
        })?;

        let restarted = create_service()?;
        let reused = tauri::async_runtime::block_on(async {
            let result = restarted.connect().await;
            restarted.stop();
            result
        })?;
        assert_eq!(reused.address, address);
        assert!(
            TcpListener::bind(default).is_err(),
            "the original listener remains bound"
        );
        assert!(
            TcpListener::bind(("127.0.0.1", port)).is_ok(),
            "the helper releases its listener on stop"
        );
        Ok(())
    }
}
