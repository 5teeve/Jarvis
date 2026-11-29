//! Coquille desktop de Jarvis.
//!
//! Le cœur Go reste maître de l'interface : la fenêtre charge directement
//! `http://127.0.0.1:3777`. Cette coquille vérifie (et au besoin démarre) le
//! cœur, puis lui transmet le jeton API sans le placer dans l'URL.

use std::env;
use std::net::{SocketAddr, TcpStream};
use std::path::PathBuf;
use std::process::{Command, Stdio};
use std::thread;
use std::time::{Duration, Instant};

use tauri::{WebviewUrl, WebviewWindowBuilder};
use tauri_plugin_dialog::{DialogExt, MessageDialogKind};

const CORE_ADDR: &str = "127.0.0.1:3777";
const CORE_URL: &str = "http://127.0.0.1:3777";
const CORE_WAIT: Duration = Duration::from_secs(5);

/// Injecte le jeton avant le chargement de la page, uniquement pour l'origine du cœur.
fn token_script(token: &str) -> String {
    let encoded = serde_json::to_string(token).unwrap_or_else(|_| "\"\"".to_owned());
    let origin = serde_json::to_string(CORE_URL).unwrap_or_else(|_| "\"\"".to_owned());
    format!(
        "if (window.location.origin === {origin}) {{ window.__JARVIS_TOKEN__ = {encoded}; }}"
    )
}

/// Simple test TCP : `GET /api/health` reste la vérification HTTP du cœur.
fn core_alive() -> bool {
    match CORE_ADDR.parse::<SocketAddr>() {
        Ok(addr) => TcpStream::connect_timeout(&addr, Duration::from_millis(250)).is_ok(),
        Err(_) => false,
    }
}

fn data_dir() -> PathBuf {
    match env::var_os("JARVIS_DATA_DIR") {
        Some(dir) if !dir.is_empty() => PathBuf::from(dir),
        _ => PathBuf::from(env::var_os("HOME").unwrap_or_default())
            .join(".local")
            .join("share")
            .join("jarvis"),
    }
}

fn read_token() -> String {
    std::fs::read_to_string(data_dir().join("token"))
        .unwrap_or_default()
        .trim()
        .to_owned()
}

fn core_command() -> String {
    env::var("JARVIS_BIN").unwrap_or_else(|_| "jarvis".to_owned())
}

fn spawn_core() {
    let mut command = Command::new(core_command());
    command
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());

    #[cfg(unix)]
    {
        use std::os::unix::process::CommandExt;
        // Groupe de processus distinct : la fermeture de la fenêtre n'atteint pas le cœur.
        command.process_group(0);
    }
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        const DETACHED_PROCESS: u32 = 0x0000_0008;
        const CREATE_NEW_PROCESS_GROUP: u32 = 0x0000_0200;
        command.creation_flags(DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP);
    }

    // Le Child est abandonné volontairement : aucun kill à la fermeture.
    let _ = command.spawn();
}

fn ensure_core() -> bool {
    if core_alive() {
        return true;
    }
    spawn_core();
    let deadline = Instant::now() + CORE_WAIT;
    while Instant::now() < deadline {
        if core_alive() {
            return true;
        }
        thread::sleep(Duration::from_millis(100));
    }
    core_alive()
}

fn show_core_error(app: &tauri::AppHandle) {
    let command = core_command();
    let message = format!(
        "Le cœur Jarvis n'a pas répondu sur {CORE_ADDR}.\n\nLancez-le dans un terminal puis relancez Jarvis :\n\n    {command}\n\nVérifiez JARVIS_DATA_DIR si vous utilisez un dossier de données personnalisé."
    );
    app.dialog()
        .message(message)
        .title("Jarvis — cœur indisponible")
        .kind(MessageDialogKind::Error)
        .show(|_| {});
}

pub fn run() {
    tauri::Builder::default()
        .plugin(tauri_plugin_dialog::init())
        .setup(|app| {
            if !ensure_core() {
                show_core_error(app.handle());
            }

            WebviewWindowBuilder::new(
                app,
                "main",
                WebviewUrl::External(CORE_URL.parse().expect("URL du cœur invalide")),
            )
            .title("Jarvis")
            .inner_size(1280.0, 800.0)
            .min_inner_size(960.0, 640.0)
            .initialization_script(token_script(&read_token()))
            .build()?;
            Ok(())
        })
        .run(tauri::generate_context!())
        .expect("erreur lors du lancement de Jarvis");
}

#[cfg(test)]
mod tests {
    use super::token_script;

    #[test]
    fn jeton_injecte_sans_url() {
        let script = token_script("abc\"def");
        assert!(script.contains("window.__JARVIS_TOKEN__"));
        assert!(script.contains("abc\\\"def"));
        assert!(!script.contains("token="));
    }
}
