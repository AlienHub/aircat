mod client_setup;
mod service;

use client_setup::{client_statuses, AgentClient, ClientSetupStatus, ConfiguredClient};

use reqwest::{Method, Response};
use serde::Serialize;
use serde_json::Value;
use service::LocalService;
use std::process::Command;
use tauri::{AppHandle, Manager, State};
use tauri_plugin_clipboard_manager::ClipboardExt;
use tauri_plugin_dialog::DialogExt;

const MAX_REQUEST_BYTES: usize = 8 * 1024 * 1024;

#[derive(Serialize)]
struct ApiError {
    status: u16,
    message: String,
}

impl ApiError {
    fn new(status: u16, message: impl Into<String>) -> Self {
        Self {
            status,
            message: message.into(),
        }
    }
}

fn segments(path: &str) -> Option<Vec<&str>> {
    let path = path.strip_prefix('/')?;
    if path.contains(['?', '#', '\\']) {
        return None;
    }
    let items: Vec<_> = path.split('/').collect();
    if items
        .iter()
        .any(|part| part.is_empty() || *part == "." || *part == "..")
    {
        return None;
    }
    Some(items)
}

fn allowed(method: &Method, path: &str) -> bool {
    let Some(parts) = segments(path) else {
        return false;
    };
    match *method {
        Method::GET => matches!(
            parts.as_slice(),
            ["healthz"] | ["v1", "mcp", "gateway"] | ["v1", "mcp", "connections", _, "tools"]
        ),
        Method::POST => matches!(
            parts.as_slice(),
            ["v1", "mcp", "probe"] | ["v1", "mcp", "refresh"]
        ),
        Method::PUT => matches!(
            parts.as_slice(),
            ["v1", "mcp", "connections", _]
                | ["v1", "mcp", "connections", _, "access"]
                | ["v1", "mcp", "connections", _, "tools", _]
        ),
        _ => false,
    }
}

async fn ask_gateway(
    service: &LocalService,
    method: Method,
    path: &str,
    token: Option<String>,
    body: Option<(&str, Vec<u8>)>,
) -> Result<Response, ApiError> {
    let credentials = service
        .connect()
        .await
        .map_err(|message| ApiError::new(503, message))?;
    let authorization = token
        .filter(|token| !token.is_empty())
        .unwrap_or(credentials.admin);
    let mut request = service
        .client
        .request(method, format!("{}{path}", credentials.address));
    if !authorization.is_empty() {
        request = request.bearer_auth(authorization);
    }
    if let Some((content_type, body)) = body {
        if body.len() > MAX_REQUEST_BYTES {
            return Err(ApiError::new(413, "请求内容超过 8 MB。"));
        }
        request = request.header("Content-Type", content_type).body(body);
    }
    let response = request
        .send()
        .await
        .map_err(|_| ApiError::new(502, "无法请求 AirCat 本机服务。"))?;
    let status = response.status();
    if status.is_success() {
        return Ok(response);
    }
    let response = response.json::<Value>().await.unwrap_or(Value::Null);
    let message = response["error"]
        .as_str()
        .map(String::from)
        .unwrap_or_else(|| format!("请求失败（HTTP {}）", status.as_u16()));
    Err(ApiError::new(status.as_u16(), message))
}

async fn json_response(response: Response) -> Result<Value, ApiError> {
    response
        .json()
        .await
        .map_err(|_| ApiError::new(502, "本机服务返回了无法读取的响应。"))
}

#[tauri::command]
async fn gateway_request(
    service: State<'_, LocalService>,
    method: String,
    path: String,
    token: Option<String>,
    json: Option<Value>,
) -> Result<Value, ApiError> {
    let method =
        Method::from_bytes(method.as_bytes()).map_err(|_| ApiError::new(400, "请求方法无效。"))?;
    if !allowed(&method, &path) {
        return Err(ApiError::new(404, "未知的 AirCat 接口。"));
    }
    let body = json.map(|value| ("application/json", value.to_string().into_bytes()));
    let response = ask_gateway(&service, method, &path, token, body).await?;
    if path == "/healthz" {
        let address = response.url().origin().ascii_serialization();
        let mut health = json_response(response).await?;
        if let Some(fields) = health.as_object_mut() {
            fields.insert("address".into(), Value::String(address));
        }
        return Ok(health);
    }
    json_response(response).await
}

#[tauri::command]
fn copy_text(app: AppHandle, text: String) -> Result<(), String> {
    app.clipboard()
        .write_text(text)
        .map_err(|_| "无法访问剪贴板。".into())
}

#[tauri::command]
async fn copy_client_token(
    app: AppHandle,
    service: State<'_, LocalService>,
) -> Result<bool, String> {
    let credentials = service.connect().await?;
    if credentials.client.is_empty() {
        return Ok(false);
    }
    copy_text(app, credentials.client)?;
    Ok(true)
}

#[tauri::command]
async fn configure_gateway_client(
    app: AppHandle,
    service: State<'_, LocalService>,
    client: AgentClient,
) -> Result<ConfiguredClient, String> {
    let connection = service.connect().await?;
    if connection.client.is_empty() {
        return Err("当前 AirCat 服务的客户端令牌无法读取。".into());
    }
    let home = app
        .path()
        .home_dir()
        .map_err(|_| "无法读取本机用户目录。")?;
    let endpoint = format!("{}/mcp", connection.address);
    tauri::async_runtime::spawn_blocking(move || {
        client.configure(&home, &endpoint, &connection.client)
    })
    .await
    .map_err(|_| "无法写入客户端配置。")?
}

#[tauri::command]
async fn gateway_client_status(
    app: AppHandle,
    service: State<'_, LocalService>,
) -> Result<Vec<ClientSetupStatus>, String> {
    let connection = service.connect().await?;
    let home = app
        .path()
        .home_dir()
        .map_err(|_| "无法读取本机用户目录。")?;
    let endpoint = format!("{}/mcp", connection.address);
    Ok(
        tauri::async_runtime::spawn_blocking(move || client_statuses(&home, &endpoint))
            .await
            .map_err(|_| "无法读取客户端配置。")?,
    )
}

fn present(app: &AppHandle) {
    let _ = app.set_activation_policy(tauri::ActivationPolicy::Regular);
    if let Some(window) = app.get_webview_window("main") {
        let _ = window.show();
        let _ = window.unminimize();
        let _ = window.set_focus();
    }
}

fn configure_tray(app: &AppHandle) -> tauri::Result<()> {
    use tauri::menu::{Menu, MenuItem, PredefinedMenuItem};
    let menu = Menu::with_items(
        app,
        &[
            &MenuItem::with_id(app, "show", "打开 AirCat", true, None::<&str>)?,
            &MenuItem::with_id(app, "web", "在浏览器中打开", true, None::<&str>)?,
            &PredefinedMenuItem::separator(app)?,
            &PredefinedMenuItem::quit(app, Some("退出"))?,
        ],
    )?;
    tauri::tray::TrayIconBuilder::with_id("menu-bar")
        .menu(&menu)
        .tooltip("AirCat")
        .icon(tauri::include_image!("icons/tray-template.png"))
        .icon_as_template(true)
        .show_menu_on_left_click(true)
        .build(app)?;
    Ok(())
}

fn configure_menu(app: &AppHandle) -> tauri::Result<()> {
    use tauri::menu::{MenuBuilder, SubmenuBuilder};
    let aircat = SubmenuBuilder::new(app, "AirCat")
        .about(None)
        .text("web", "在浏览器中打开")
        .text("data", "打开数据目录")
        .separator()
        .hide()
        .hide_others()
        .show_all()
        .separator()
        .quit()
        .build()?;
    let edit = SubmenuBuilder::new(app, "编辑")
        .undo()
        .redo()
        .separator()
        .cut()
        .copy()
        .paste()
        .select_all()
        .build()?;
    let gateway = SubmenuBuilder::new(app, "网关")
        .text("reload", "重新加载工作台")
        .text("copy-mcp", "复制 MCP 地址")
        .text("copy-token", "复制客户端令牌")
        .build()?;
    let window = SubmenuBuilder::new(app, "窗口")
        .minimize()
        .fullscreen()
        .build()?;
    app.set_menu(
        MenuBuilder::new(app)
            .items(&[&aircat, &edit, &gateway, &window])
            .build()?,
    )?;
    Ok(())
}

pub fn run() {
    let application = tauri::Builder::default()
        .plugin(tauri_plugin_dialog::init())
        .plugin(tauri_plugin_clipboard_manager::init())
        .setup(|app| {
            app.manage(LocalService::new(app.handle())?);
            configure_menu(app.handle())?;
            configure_tray(app.handle())?;
            let login_item = std::env::args().any(|arg| arg == "--login-item");
            if login_item {
                let _ = app
                    .handle()
                    .set_activation_policy(tauri::ActivationPolicy::Accessory);
            } else {
                present(app.handle());
            }
            let handle = app.handle().clone();
            tauri::async_runtime::spawn(async move {
                let service = handle.state::<LocalService>();
                if let Err(error) = service.connect().await {
                    if login_item {
                        handle.dialog().message(error).title("AirCat").show(|_| {});
                    }
                }
            });
            Ok(())
        })
        .on_window_event(|window, event| {
            if let tauri::WindowEvent::CloseRequested { api, .. } = event {
                api.prevent_close();
                let _ = window.hide();
                let _ = window
                    .app_handle()
                    .set_activation_policy(tauri::ActivationPolicy::Accessory);
            }
        })
        .on_menu_event(|app, event| match event.id().as_ref() {
            "show" => present(app),
            action @ ("web" | "copy-mcp") => {
                let app = app.clone();
                let open_in_browser = action == "web";
                tauri::async_runtime::spawn(async move {
                    let service = app.state::<LocalService>();
                    match service.connect().await {
                        Ok(connection) if open_in_browser => {
                            let _ = Command::new("/usr/bin/open")
                                .arg(connection.address)
                                .spawn();
                        }
                        Ok(connection) => {
                            let _ = copy_text(app.clone(), format!("{}/mcp", connection.address));
                        }
                        Err(error) => app.dialog().message(error).title("AirCat").show(|_| {}),
                    }
                });
            }
            "data" => {
                let data = &app.state::<LocalService>().support;
                let _ = std::fs::create_dir_all(data);
                let _ = Command::new("/usr/bin/open").arg(data).spawn();
            }
            "reload" => {
                if let Some(window) = app.get_webview_window("main") {
                    let _ = window.eval("location.reload()");
                }
            }
            "copy-token" => {
                let app = app.clone();
                tauri::async_runtime::spawn(async move {
                    if !matches!(copy_client_token(app.clone(), app.state()).await, Ok(true)) {
                        app.dialog()
                            .message("无法从当前本机服务读取客户端令牌。")
                            .title("AirCat")
                            .show(|_| {});
                    }
                });
            }
            _ => {}
        })
        .invoke_handler(tauri::generate_handler![
            gateway_request,
            copy_text,
            copy_client_token,
            configure_gateway_client,
            gateway_client_status
        ])
        .build(tauri::generate_context!())
        .expect("Unable to initialize AirCat");
    application.run(|app, event| {
        if let tauri::RunEvent::Reopen {
            has_visible_windows: false,
            ..
        } = event
        {
            present(app);
        }
    });
}
