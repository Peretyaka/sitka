#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

mod daemon;
mod tray;
mod update;

use serde_json::Value;
use tauri::{AppHandle, Manager, WindowEvent};
use tauri_plugin_opener::OpenerExt;

/// What the window may ask sitkad for.
const CALLS: [&str; 16] = [
    "accounts",
    "networks",
    "status",
    "signin",
    "signin-wait",
    "enroll",
    "logout",
    "up",
    "down",
    "share",
    "unshare",
    "use",
    "unuse",
    "exit",
    "trust",
    "untrust",
];

#[tauri::command]
async fn call(name: String, request: Value) -> Result<Value, daemon::Error> {
    if !CALLS.contains(&name.as_str()) {
        return Err(daemon::Error::failed(format!("unknown call {name}")));
    }
    tauri::async_runtime::spawn_blocking(move || daemon::call(&name, &request))
        .await
        .map_err(daemon::Error::failed)?
}

/// Opens a sign-in page. The address comes from a server, so nothing but a web
/// page may be opened.
#[tauri::command]
fn open_in_browser(app: AppHandle, url: String) -> Result<(), String> {
    let web = tauri::Url::parse(&url).is_ok_and(|u| matches!(u.scheme(), "https" | "http"));
    if !web {
        return Err("not a web address".into());
    }
    app.opener().open_url(url, None::<&str>).map_err(|e| e.to_string())
}

/// Browsers on Linux have their own lists of certificates, one for each user, so the
/// service cannot change them. The command line tool does it as this user.
#[tauri::command]
async fn sync_browsers() -> Result<(), String> {
    #[cfg(target_os = "linux")]
    {
        let run = || std::process::Command::new("sitka").arg("trust").output();
        let out = tauri::async_runtime::spawn_blocking(run)
            .await
            .map_err(|e| e.to_string())?
            .map_err(|e| e.to_string())?;
        if !out.status.success() {
            return Err(String::from_utf8_lossy(&out.stderr).trim().trim_start_matches("sitka: ").into());
        }
    }
    Ok(())
}

fn show(app: &AppHandle) {
    if let Some(window) = app.get_webview_window("main") {
        let _ = window.show();
        let _ = window.unminimize();
        let _ = window.set_focus();
    }
}

fn main() {
    let app = tauri::Builder::default()
        // Must be the first plugin. Starting the app again shows its window, which
        // also helps on desktops without a tray.
        .plugin(tauri_plugin_single_instance::init(|app, _, _| show(app)))
        .plugin(tauri_plugin_opener::init());
    #[cfg(windows)]
    let app = app.plugin(tauri_plugin_updater::Builder::new().build());
    app.invoke_handler(tauri::generate_handler![
        call,
        open_in_browser,
        sync_browsers,
        tray::set_tray,
        update::find_update,
        update::install_update
    ])
    .setup(|app| Ok(tray::create(app.handle())?))
    .on_window_event(|window, event| {
        if let WindowEvent::CloseRequested { api, .. } = event {
            api.prevent_close();
            let _ = window.hide();
        }
    })
    .run(tauri::generate_context!())
    .expect("cannot start the app");
}
