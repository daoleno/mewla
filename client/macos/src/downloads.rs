//! A download saved into the person's Downloads folder, for the app's Download button (client/ui/more/files/host.ts,
//! `macDownloads`). The app reads the file's signed stream itself, as it reads every other stream, and hands the
//! bytes over in chunks; the host only writes them. Before this the Mac handed the stream's URL, capability and all,
//! to the system browser, which opened a 127.0.0.1 tab (owner 12-09).
//!
//! - `files.saveOpen {names, maxBytes}` → `{id, name, path}`: creates the first of `names` the folder does not have
//!   (never replacing a file), for at most `maxBytes`.
//! - `files.saveWrite {id, data}`: appends `data` (base64) to it; more than `maxBytes` in all fails it.
//! - `files.saveFinish {id, size}` → `{bytesWritten, name, path}`: done, when exactly `size` bytes came.
//! - `files.saveAbort {id}`: deletes the file it created.
//!
//! A save that fails for any reason deletes the file it created, and only that one. Not tied to macOS: `cargo test`
//! runs it anywhere.

#![cfg_attr(not(target_os = "macos"), allow(dead_code))]

use std::collections::HashMap;
use std::fs::{File, OpenOptions};
use std::io::{ErrorKind, Write};
use std::path::{Path, PathBuf};
use std::sync::Mutex;
use std::sync::atomic::{AtomicU64, Ordering};

use base64::Engine as _;
use serde_json::{Value, json};

/// macOS refused the folder: the person said no to "access files in your Downloads folder", or turned it off since.
pub const REFUSED: &str =
    "macOS did not let Mewla save to your Downloads folder. Allow it in System Settings → Privacy & Security → Files and Folders → Mewla.";

struct Open {
    file: File,
    path: PathBuf,
    name: String,
    written: u64,
    max: u64,
}

pub struct Saves {
    dir: PathBuf,
    open: Mutex<HashMap<String, Open>>,
    next: AtomicU64,
}

/// `~/Downloads`.
pub fn downloads_dir() -> Option<PathBuf> {
    std::env::var_os("HOME").filter(|home| !home.is_empty()).map(|home| PathBuf::from(home).join("Downloads"))
}

/// A name the app offers is one file's name in the folder: nothing that leaves it or hides in it.
fn valid_name(name: &str) -> bool {
    !name.is_empty()
        && name.len() <= 255
        && name != "."
        && name != ".."
        && !name.contains(['/', '\\', '\0'])
        && !name.chars().any(char::is_control)
}

fn io_error(error: std::io::Error, what: &str) -> String {
    if error.kind() == ErrorKind::PermissionDenied {
        REFUSED.to_string()
    } else {
        format!("Could not {what} the file in Downloads: {error}.")
    }
}

impl Saves {
    pub fn new(dir: PathBuf) -> Self {
        Self { dir, open: Mutex::new(HashMap::new()), next: AtomicU64::new(1) }
    }

    pub fn open(&self, names: &[String], max: u64) -> Result<Value, String> {
        if names.is_empty() || !names.iter().all(|name| valid_name(name)) {
            return Err("The download has no file name Mewla can save.".into());
        }
        for name in names {
            let path = self.dir.join(name);
            match OpenOptions::new().write(true).create_new(true).open(&path) {
                Ok(file) => {
                    let id = format!("save-{}", self.next.fetch_add(1, Ordering::Relaxed));
                    let answer = json!({ "id": id, "name": name, "path": path.to_string_lossy() });
                    self.open.lock().unwrap().insert(id, Open { file, path, name: name.clone(), written: 0, max });
                    return Ok(answer);
                }
                Err(error) if error.kind() == ErrorKind::AlreadyExists => continue,
                Err(error) => return Err(io_error(error, "create")),
            }
        }
        Err(format!("Downloads already has {} and {} more like it.", names[0], names.len() - 1))
    }

    pub fn write(&self, id: &str, data: &str) -> Result<Value, String> {
        let bytes = base64::engine::general_purpose::STANDARD.decode(data).map_err(|_| self.fail(id, "The download's data was unreadable."))?;
        let mut open = self.open.lock().unwrap();
        let Some(save) = open.get_mut(id) else { return Err("That download is no longer being saved.".into()) };
        if save.written + bytes.len() as u64 > save.max {
            drop(open);
            return Err(self.fail(id, "The file grew past the size it was opened at. Refresh and download it again."));
        }
        if let Err(error) = save.file.write_all(&bytes) {
            drop(open);
            return Err(self.fail(id, &io_error(error, "write")));
        }
        save.written += bytes.len() as u64;
        Ok(json!({ "bytesWritten": save.written }))
    }

    pub fn finish(&self, id: &str, size: u64) -> Result<Value, String> {
        let Some(save) = self.open.lock().unwrap().remove(id) else { return Err("That download is no longer being saved.".into()) };
        if save.written != size {
            remove(&save.path);
            return Err("The file changed while it was being downloaded. Refresh and download it again.".into());
        }
        if let Err(error) = save.file.sync_all() {
            remove(&save.path);
            return Err(io_error(error, "save"));
        }
        Ok(json!({ "bytesWritten": save.written, "name": save.name, "path": save.path.to_string_lossy() }))
    }

    /// Deletes the file `id` created; nothing when there is none.
    pub fn abort(&self, id: &str) {
        if let Some(save) = self.open.lock().unwrap().remove(id) {
            remove(&save.path);
        }
    }

    fn fail(&self, id: &str, message: &str) -> String {
        self.abort(id);
        message.to_string()
    }
}

fn remove(path: &Path) {
    if let Err(error) = std::fs::remove_file(path) {
        log::warn!("download: could not delete {}: {error}", path.display());
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn scratch(tag: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!("mewla-saves-{tag}-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        dir
    }

    fn b64(bytes: &[u8]) -> String {
        base64::engine::general_purpose::STANDARD.encode(bytes)
    }

    fn names(list: &[&str]) -> Vec<String> {
        list.iter().map(|name| name.to_string()).collect()
    }

    #[test]
    fn saves_the_bytes_under_the_first_free_name_never_replacing_a_file() {
        let dir = scratch("free");
        std::fs::write(dir.join("a.pdf"), b"theirs").unwrap();
        let saves = Saves::new(dir.clone());
        let opened = saves.open(&names(&["a.pdf", "a (1).pdf"]), 6).unwrap();
        assert_eq!(opened["name"], "a (1).pdf");
        let id = opened["id"].as_str().unwrap();
        saves.write(id, &b64(b"%PDF")).unwrap();
        saves.write(id, &b64(b"-1")).unwrap();
        let done = saves.finish(id, 6).unwrap();
        assert_eq!(done["bytesWritten"], 6);
        assert_eq!(std::fs::read(dir.join("a (1).pdf")).unwrap(), b"%PDF-1");
        assert_eq!(std::fs::read(dir.join("a.pdf")).unwrap(), b"theirs");
        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn a_failed_or_aborted_save_deletes_only_its_own_file() {
        let dir = scratch("fail");
        let saves = Saves::new(dir.clone());
        // Past the size it was opened at.
        let id = saves.open(&names(&["big.bin"]), 3).unwrap()["id"].as_str().unwrap().to_owned();
        assert!(saves.write(&id, &b64(b"1234")).unwrap_err().contains("grew past"));
        assert!(!dir.join("big.bin").exists());
        // Short of the size it was inspected at.
        let id = saves.open(&names(&["short.bin"]), 10).unwrap()["id"].as_str().unwrap().to_owned();
        saves.write(&id, &b64(b"12")).unwrap();
        assert!(saves.finish(&id, 10).unwrap_err().contains("changed"));
        assert!(!dir.join("short.bin").exists());
        // Cancelled.
        let id = saves.open(&names(&["gone.bin"]), 10).unwrap()["id"].as_str().unwrap().to_owned();
        saves.abort(&id);
        assert!(!dir.join("gone.bin").exists());
        assert!(saves.write(&id, &b64(b"1")).is_err());
        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn names_that_leave_the_folder_are_refused() {
        let dir = scratch("names");
        let saves = Saves::new(dir.clone());
        for bad in ["", ".", "..", "../x.pdf", "a/b.pdf", "a\0.pdf"] {
            assert!(saves.open(&names(&[bad]), 1).is_err(), "{bad:?}");
        }
        assert!(saves.open(&[], 1).is_err());
        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn a_folder_macos_refuses_says_where_to_allow_it() {
        assert_eq!(io_error(std::io::Error::from(ErrorKind::PermissionDenied), "create"), REFUSED);
    }
}
