//! The app's data from before it moved to Mewla's own team (`com.daoleno.mewla` → `ai.mewla`,
//! daemon/macupdate/move.go). NSH keeps an app's data under its id (`~/Library/Application Support/<id>`: the
//! computers list, This Mac's entry, settings, the window's place), so the moved app copies the old app's directory
//! to its own once, before anything opens it. Copied, not moved: an update that is rolled back reopens the old app on
//! its data as it was. The old app's logs stay behind. Its secrets do not follow (they are in the Keychain under the
//! old app's id, which another team's app cannot read without a prompt): This Mac's entry finds itself unpaired and
//! pairs again in place (ui/mac/local.ts), keeping its Sessions and name.

use std::io;
use std::path::Path;

/// The release's id before the move.
pub const LEGACY_ID: &str = "com.daoleno.mewla";

/// Copies `<support>/<LEGACY_ID>` to `<support>/<id>` when the latter does not exist yet. Whether it did.
pub fn adopt(support: &Path, id: &str) -> io::Result<bool> {
    let new = support.join(id);
    let old = support.join(LEGACY_ID);
    if new.symlink_metadata().is_ok() || !old.is_dir() {
        return Ok(false);
    }
    // Into a scratch name first, renamed when whole: a copy cut short is never taken for the app's data.
    let scratch = support.join(format!(".{id}.adopting-{}", std::process::id()));
    let _ = std::fs::remove_dir_all(&scratch);
    let copied = copy_tree(&old, &scratch, true).and_then(|()| std::fs::rename(&scratch, &new));
    if copied.is_err() {
        let _ = std::fs::remove_dir_all(&scratch);
    }
    copied.map(|()| true)
}

fn copy_tree(from: &Path, to: &Path, top: bool) -> io::Result<()> {
    std::fs::create_dir_all(to)?;
    for entry in std::fs::read_dir(from)? {
        let entry = entry?;
        let name = entry.file_name();
        if top && name == "logs" {
            continue;
        }
        let kind = entry.file_type()?;
        let target = to.join(&name);
        if kind.is_dir() {
            copy_tree(&entry.path(), &target, false)?;
        } else if kind.is_symlink() {
            std::os::unix::fs::symlink(std::fs::read_link(entry.path())?, &target)?;
        } else {
            std::fs::copy(entry.path(), &target)?;
        }
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    fn scratch(name: &str) -> std::path::PathBuf {
        let dir = std::env::temp_dir().join(format!("mewla-moved-{name}-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        dir
    }

    #[test]
    fn the_old_apps_data_is_copied_once_without_its_logs() {
        let support = scratch("copy");
        let old = support.join(LEGACY_ID);
        std::fs::create_dir_all(old.join("storage")).unwrap();
        std::fs::create_dir_all(old.join("logs")).unwrap();
        std::fs::write(old.join("storage/servers"), "[1]").unwrap();
        std::fs::write(old.join("logs/app.log"), "old").unwrap();
        assert!(adopt(&support, "ai.mewla").unwrap());
        assert_eq!(std::fs::read_to_string(support.join("ai.mewla/storage/servers")).unwrap(), "[1]");
        assert!(!support.join("ai.mewla/logs").exists());
        assert!(old.join("storage/servers").exists(), "the old app's data stays for a rollback");
        // Once it has its own, nothing is copied again.
        std::fs::write(old.join("storage/servers"), "[2]").unwrap();
        assert!(!adopt(&support, "ai.mewla").unwrap());
        assert_eq!(std::fs::read_to_string(support.join("ai.mewla/storage/servers")).unwrap(), "[1]");
        assert!(std::fs::read_dir(&support).unwrap().all(|e| !e.unwrap().file_name().to_string_lossy().starts_with('.')));
        std::fs::remove_dir_all(&support).unwrap();
    }

    #[test]
    fn nothing_to_adopt_is_no_change() {
        let support = scratch("none");
        assert!(!adopt(&support, "ai.mewla").unwrap());
        assert!(!support.join("ai.mewla").exists());
        std::fs::remove_dir_all(&support).unwrap();
    }
}
