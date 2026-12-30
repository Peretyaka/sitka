//! Updates of the app on Windows. On Linux the package manager does it.

use tauri::AppHandle;

#[cfg(windows)]
async fn find(app: &AppHandle) -> Result<Option<tauri_plugin_updater::Update>, String> {
    use tauri_plugin_updater::UpdaterExt;
    let updater = app.updater().map_err(|e| e.to_string())?;
    updater.check().await.map_err(|e| e.to_string())
}

/// The version to update to, if there is a newer one.
#[tauri::command]
pub async fn find_update(app: AppHandle) -> Result<Option<String>, String> {
    #[cfg(windows)]
    return Ok(find(&app).await?.map(|u| u.version));
    #[cfg(not(windows))]
    {
        let _ = app;
        Ok(None)
    }
}

/// Downloads the update, checks its signature and starts the installer, which closes
/// the app and opens it again.
#[tauri::command]
pub async fn install_update(app: AppHandle) -> Result<(), String> {
    #[cfg(windows)]
    if let Some(update) = find(&app).await? {
        update.download_and_install(|_, _| {}, || {}).await.map_err(|e| e.to_string())?;
    }
    #[cfg(not(windows))]
    let _ = app;
    Ok(())
}
