//! The tray icon: networks to switch on and off without opening the window.

use serde::Deserialize;
use tauri::menu::{CheckMenuItem, Menu, MenuItem, PredefinedMenuItem};
use tauri::tray::TrayIconBuilder;
use tauri::{AppHandle, Emitter, Wry};

const ID: &str = "main";
const OPEN: &str = "open";
const QUIT: &str = "quit";
const NETWORK: &str = "network ";

#[derive(Deserialize)]
pub struct Item {
    id: String,
    label: String,
    up: bool,
}

fn menu(app: &AppHandle, items: &[Item]) -> tauri::Result<Menu<Wry>> {
    let menu = Menu::new(app)?;
    for i in items {
        let id = format!("{NETWORK}{}", i.id);
        menu.append(&CheckMenuItem::with_id(app, id, &i.label, true, i.up, None::<&str>)?)?;
    }
    if !items.is_empty() {
        menu.append(&PredefinedMenuItem::separator(app)?)?;
    }
    menu.append(&MenuItem::with_id(app, OPEN, "Open Sitka", true, None::<&str>)?)?;
    menu.append(&MenuItem::with_id(app, QUIT, "Quit (networks stay connected)", true, None::<&str>)?)?;
    Ok(menu)
}

pub fn create(app: &AppHandle) -> tauri::Result<()> {
    let mut tray =
        TrayIconBuilder::with_id(ID).tooltip("Sitka").menu(&menu(app, &[])?).on_menu_event(|app, event| {
            match event.id().as_ref() {
                OPEN => crate::show(app),
                QUIT => app.exit(0),
                id => {
                    if let Some(network) = id.strip_prefix(NETWORK) {
                        let _ = app.emit("toggle", network);
                    }
                }
            }
        });
    if let Some(icon) = app.default_window_icon() {
        tray = tray.icon(icon.clone());
    }
    tray.build(app)?;
    Ok(())
}

/// The window knows the networks, so it keeps the menu up to date.
#[tauri::command]
pub fn set_tray(app: AppHandle, items: Vec<Item>) -> Result<(), String> {
    let update = || match app.tray_by_id(ID) {
        Some(tray) => tray.set_menu(Some(menu(&app, &items)?)),
        None => Ok(()),
    };
    update().map_err(|e| e.to_string())
}
