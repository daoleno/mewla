//! One Mewla on a Mac, the current one, after every update (the owner's MacBook, 12-01).
//!
//! What happened there: an agent ran `/Applications/Mewla.app/Contents/MacOS/mewla version` over ssh to read the
//! version. APFS is case-insensitive, so that is this executable, the app, not the CLI (`Contents/Helpers/mewla`): a
//! second window started beside the person's. It downloaded 0.4.39, a press of its Update installed it and NSH's
//! restart started it again (`open -n … --args version`), while the person's window ran on from the bundle the
//! update had moved aside: its Update had nothing left to install (the new instance's updater deleted what it had
//! staged), and the new one, hidden once its window was closed, held the next update for 7 hours.
//!
//! So, three rules:
//! - [`launch`]: this executable started directly with a command (`Mewla version`, `…/MacOS/mewla pair`) is the CLI,
//!   never a second app. Launch Services starting the app (the Finder, the Dock, `open`) is the app whatever it
//!   passes, as NSH's restart hands on the arguments the app was started with.
//! - [`Installed::replaced`]: the app on disk is no longer the one this process runs (the daemon's update, another
//!   instance's, a new copy dragged in): the window hands over to it (ui/update/update.ts), as it is not in use.
//! - [`same_installation`]: a second process of this very app (the same executable path) leaves the first to run; one
//!   that runs a moved or deleted copy is not this installation any more, and hands over by itself.

use std::ffi::OsString;
use std::path::{Path, PathBuf};

/// What a start of this executable is.
#[derive(Debug, PartialEq, Eq)]
pub enum Launch {
    /// The app: its window, its menu bar cat.
    App,
    /// The CLI (`Contents/Helpers/mewla`) with these arguments.
    Cli(Vec<OsString>),
}

/// What this start of the executable is, from its arguments (after the program) and how it started. `by_system`:
/// Launch Services started it as the app ([`launched_by_system`]).
pub fn launch(args: &[OsString], by_system: bool) -> Launch {
    match args.first() {
        // macOS's and AppKit's own flags (`-psn_…`, `-NSDocumentRevisionsDebugMode YES`), and none: the app.
        Some(first) if !by_system && !first.to_string_lossy().starts_with('-') => Launch::Cli(args.to_vec()),
        _ => Launch::App,
    }
}

/// Whether Launch Services started this process as the app `app_id`: launchd is its parent and its job is the app's
/// (`XPC_SERVICE_NAME=application.<id>.<…>`). Either alone is not enough: a child of the app inherits the variable
/// and, once the app is gone, launchd adopts it.
pub fn launched_by_system(xpc_service_name: Option<&str>, parent: u32, app_id: &str) -> bool {
    parent == 1
        && !app_id.is_empty()
        && xpc_service_name.is_some_and(|name| {
            // `application.<id>.<number>.<number>[.<uuid>]`: the id ends where the numbers start (com.daoleno.mewla
            // is not com.daoleno.mewla.dev).
            name.strip_prefix("application.")
                .and_then(|rest| rest.strip_prefix(app_id))
                .and_then(|rest| rest.strip_prefix('.'))
                .and_then(|rest| rest.split('.').next())
                .is_some_and(|first| !first.is_empty() && first.bytes().all(|b| b.is_ascii_digit()))
        })
}

/// The app's id in its `Contents/Resources/nsh/app.json` (as main.rs `setup` reads it), from the executable's path.
pub fn app_id(exe: &Path) -> Option<String> {
    let dir = exe.parent()?.parent()?.join("Resources/nsh");
    let text = std::fs::read_to_string(dir.join("app.json")).ok()?;
    let info: serde_json::Value = serde_json::from_str(&text).ok()?;
    info.get("id")?.as_str().map(str::to_owned)
}

/// The executable this process started from, as it was then: its path and the file there.
#[derive(Debug, Clone)]
pub struct Installed {
    exe: PathBuf,
    file: (u64, u64),
}

impl Installed {
    /// This process's executable, taken at launch (afterwards an update may have moved it aside).
    pub fn at_launch() -> Option<Installed> {
        Installed::of(&std::env::current_exe().ok()?.canonicalize().ok()?)
    }

    pub fn of(exe: &Path) -> Option<Installed> {
        Some(Installed { exe: exe.to_path_buf(), file: file_id(exe)? })
    }

    /// The executable's path at launch.
    pub fn exe(&self) -> &Path {
        &self.exe
    }

    /// The `.app` it is in (`<app>/Contents/MacOS/<exe>`).
    pub fn app(&self) -> Option<PathBuf> {
        let app = self.exe.parent()?.parent()?.parent()?;
        app.extension().is_some_and(|ext| ext == "app").then(|| app.to_path_buf())
    }

    /// Another file stands where this process's executable stood: the app was replaced (an update renames the old app
    /// aside and the new one in; a copy dragged over it). Nothing there (half way through a swap, the app thrown
    /// away) is not replaced: there is nothing to hand over to.
    pub fn replaced(&self) -> bool {
        file_id(&self.exe).is_some_and(|now| now != self.file)
    }

    /// The version of the app now at the path (its `nsh/app.json`), when it says one.
    pub fn version_now(&self) -> Option<String> {
        let text = std::fs::read_to_string(self.exe.parent()?.parent()?.join("Resources/nsh/app.json")).ok()?;
        let info: serde_json::Value = serde_json::from_str(&text).ok()?;
        info.get("version")?.as_str().map(str::to_owned)
    }
}

/// What NSH's updater in process `pid` staged beside `app` to install as that process quits (`installOnQuit`):
/// nsh-updater (0.9 to 0.11) names each stage `.nsh-updater-staged-<pid>.<seq>-<app's name>` (`Installation::staged_dir`).
pub fn staged_updates(app: &Path, pid: u32) -> Vec<PathBuf> {
    let (Some(parent), Some(name)) = (app.parent(), app.file_name()) else { return Vec::new() };
    let prefix = format!(".nsh-updater-staged-{pid}.");
    let suffix = format!("-{}", name.to_string_lossy());
    let Ok(entries) = std::fs::read_dir(parent) else { return Vec::new() };
    entries
        .flatten()
        .filter(|entry| {
            let file = entry.file_name();
            let file = file.to_string_lossy();
            file.strip_prefix(&*prefix)
                .and_then(|rest| rest.strip_suffix(&*suffix))
                .is_some_and(|seq| !seq.is_empty() && seq.bytes().all(|b| b.is_ascii_digit()))
        })
        .map(|entry| entry.path())
        .collect()
}

/// Where NSH's updater in process `pid` moves `app` aside as it installs (`.nsh-updater-old-<pid>-<app's name>`).
pub fn moved_aside(app: &Path, pid: u32) -> Option<PathBuf> {
    let name = app.file_name()?.to_string_lossy();
    Some(app.parent()?.join(format!(".nsh-updater-old-{pid}-{name}")))
}

/// Keeps what this process's updater staged for its quit from going over the app installed meanwhile: as the app
/// quits (its Quit, or the hand-over), nsh-updater's `Staged::finish` swaps its staged app in for whatever is at the
/// path. A window whose app was replaced drops what it staged, so the swap finds nothing to put in and undoes itself
/// (NSH 0.10 on macOS swaps the `.app`'s `Contents` and renames it back; Linux's whole-directory swap, as 0.9's, fails
/// at once on the aside name this holds with a folder that is not empty). Returns the folder when it held one now.
pub fn hold_staged_update(app: &Path, pid: u32) -> Option<PathBuf> {
    let staged = staged_updates(app, pid);
    if staged.is_empty() {
        return None;
    }
    for staged in staged {
        let _ = std::fs::remove_dir_all(staged);
    }
    let aside = moved_aside(app, pid)?;
    std::fs::create_dir_all(aside.join(HELD)).ok()?;
    Some(aside)
}

/// The folder process `pid` holds beside `app` ([`hold_staged_update`]), if it holds one.
pub fn held(app: &Path, pid: u32) -> Option<PathBuf> {
    moved_aside(app, pid).filter(|aside| aside.join(HELD).is_dir())
}

/// Removes the folders that processes now gone held beside `app` ([`hold_staged_update`]): the relaunch removes its
/// own, a window quit or ended otherwise leaves it to the next start.
pub fn release_held(app: &Path, alive: impl Fn(u32) -> bool) {
    let (Some(parent), Some(name)) = (app.parent(), app.file_name()) else { return };
    let suffix = format!("-{}", name.to_string_lossy());
    let Ok(entries) = std::fs::read_dir(parent) else { return };
    for entry in entries.flatten() {
        let file = entry.file_name();
        let file = file.to_string_lossy();
        let Some(pid) = file
            .strip_prefix(".nsh-updater-old-")
            .and_then(|rest| rest.strip_suffix(&*suffix))
            .and_then(|pid| pid.parse::<u32>().ok())
        else {
            continue;
        };
        let path = entry.path();
        // Only a hold: one empty `held` folder, never an app nsh-updater moved aside.
        let only_held = std::fs::read_dir(&path).is_ok_and(|inside| {
            let names: Vec<_> = inside.flatten().map(|e| e.file_name()).collect();
            names.len() == 1 && names[0] == HELD
        }) && std::fs::read_dir(path.join(HELD)).is_ok_and(|mut inside| inside.next().is_none());
        if only_held && !alive(pid) {
            let _ = std::fs::remove_dir_all(&path);
        }
    }
}

/// Whether process `pid` runs.
#[cfg(unix)]
pub fn process_alive(pid: u32) -> bool {
    let Ok(pid) = i32::try_from(pid) else { return false };
    // SAFETY: signal 0 only checks.
    unsafe { libc::kill(pid, 0) == 0 || std::io::Error::last_os_error().raw_os_error() == Some(libc::EPERM) }
}

const HELD: &str = "held";

#[cfg(unix)]
fn file_id(path: &Path) -> Option<(u64, u64)> {
    use std::os::unix::fs::MetadataExt as _;
    std::fs::metadata(path).ok().map(|m| (m.dev(), m.ino()))
}

#[cfg(not(unix))]
fn file_id(_: &Path) -> Option<(u64, u64)> {
    None
}

/// Whether another process of the app, running the executable at `theirs` (what the system says now: a moved app
/// shows its new path, a deleted one none), runs this very file (`ours`, this process's executable): then this process
/// is a second start of the same app. By the file, not the path's text: APFS is case-insensitive.
pub fn same_installation(ours: &Installed, theirs: Option<&Path>) -> bool {
    theirs.and_then(file_id).is_some_and(|theirs| theirs == ours.file)
}

/// The process of the app `app_id` other than this one that runs this very executable (`ours`), if any.
#[cfg(target_os = "macos")]
pub fn already_running(app_id: &str, ours: &Installed) -> Option<i32> {
    use objc2_app_kit::NSRunningApplication;
    use objc2_foundation::NSString;
    let own = std::process::id() as i32;
    NSRunningApplication::runningApplicationsWithBundleIdentifier(&NSString::from_str(app_id))
        .iter()
        .map(|app| app.processIdentifier())
        .filter(|pid| *pid != own)
        .find(|pid| same_installation(ours, process_path(*pid).as_deref()))
}

/// Brings the app's process `pid` forward, its windows with it.
#[cfg(target_os = "macos")]
pub fn activate(pid: i32) -> bool {
    use objc2_app_kit::{NSApplicationActivationOptions, NSRunningApplication};
    NSRunningApplication::runningApplicationWithProcessIdentifier(pid)
        .is_some_and(|app| app.activateWithOptions(NSApplicationActivationOptions::ActivateAllWindows))
}

/// The executable process `pid` runs, where it is now (moved: its new path; deleted: none).
#[cfg(target_os = "macos")]
fn process_path(pid: i32) -> Option<PathBuf> {
    use std::os::unix::ffi::OsStringExt as _;
    // PROC_PIDPATHINFO_MAXSIZE.
    let mut buffer = vec![0u8; 4 * 1024];
    // SAFETY: the buffer is as long as it says.
    let len = unsafe { libc::proc_pidpath(pid, buffer.as_mut_ptr().cast(), buffer.len() as u32) };
    if len <= 0 {
        return None;
    }
    buffer.truncate(len as usize);
    Some(PathBuf::from(OsString::from_vec(buffer)))
}

#[cfg(test)]
mod tests {
    use super::*;

    fn args(list: &[&str]) -> Vec<OsString> {
        list.iter().map(OsString::from).collect()
    }

    #[test]
    fn a_command_run_directly_is_the_cli() {
        assert_eq!(launch(&args(&["version"]), false), Launch::Cli(args(&["version"])));
        assert_eq!(launch(&args(&["pair", "-json"]), false), Launch::Cli(args(&["pair", "-json"])));
        assert_eq!(launch(&[], false), Launch::App, "no arguments: the app, as the release runners start it");
        assert_eq!(launch(&args(&["-NSDocumentRevisionsDebugMode", "YES"]), false), Launch::App);
        assert_eq!(launch(&args(&["-psn_0_12345"]), false), Launch::App);
    }

    #[test]
    fn the_app_started_by_the_system_stays_the_app_whatever_it_was_passed() {
        // NSH's restart starts the app again with its own arguments (`open -n … --args version`): the owner's window
        // since 12-01 carries `version`, and its next restart must still be the app.
        assert_eq!(launch(&args(&["version"]), true), Launch::App);
    }

    #[test]
    fn only_launch_services_starting_this_app_counts_as_the_system() {
        let id = "com.daoleno.mewla";
        let ls = "application.com.daoleno.mewla.210472538.210472544.4E23A2D0-E71E-41F0-B997-6436CC2A1C56";
        assert!(launched_by_system(Some(ls), 1, id));
        assert!(!launched_by_system(Some(ls), 4242, id), "a child of the app: it inherits the variable");
        assert!(!launched_by_system(None, 1, id), "launchd without Launch Services");
        assert!(!launched_by_system(Some("com.daoleno.mewla.installed-daemon"), 1, id), "the daemon's job");
        assert!(!launched_by_system(Some("application.com.apple.Terminal.1.2"), 1, id), "another app's");
        assert!(!launched_by_system(Some("application.com.daoleno.mewla.dev.1.2"), 1, id), "Mewla Dev is not Mewla");
        assert!(launched_by_system(Some("application.com.daoleno.mewla.dev.1.2"), 1, "com.daoleno.mewla.dev"));
        assert!(!launched_by_system(Some(ls), 1, ""));
    }

    fn scratch(name: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!("mewla-instance-{name}-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        dir
    }

    fn app_at(parent: &Path, version: &str) -> PathBuf {
        let app = parent.join("Mewla.app");
        std::fs::create_dir_all(app.join("Contents/MacOS")).unwrap();
        std::fs::create_dir_all(app.join("Contents/Resources/nsh")).unwrap();
        std::fs::write(app.join("Contents/MacOS/Mewla"), version).unwrap();
        std::fs::write(
            app.join("Contents/Resources/nsh/app.json"),
            format!(r#"{{"id":"com.daoleno.mewla","version":"{version}"}}"#),
        )
        .unwrap();
        app
    }

    #[test]
    fn an_app_swapped_by_an_update_reads_as_replaced() {
        let dir = scratch("swap");
        let app = app_at(&dir, "0.4.40");
        let running = Installed::of(&app.join("Contents/MacOS/Mewla")).unwrap();
        assert_eq!(running.app().as_deref(), Some(app.as_path()));
        assert_eq!(app_id(running.exe()).as_deref(), Some("com.daoleno.mewla"));
        assert!(!running.replaced(), "nothing changed");
        // The daemon's swap (daemon/macupdate Swap) and NSH's: the old app renamed aside, the new one renamed in.
        let staged = scratch("swap-staged");
        let new = app_at(&staged, "0.4.41");
        std::fs::rename(&app, dir.join(".mewla-update-old-0.4.40.app")).unwrap();
        assert!(!running.replaced(), "half way: nothing at the path to hand over to");
        std::fs::rename(&new, &app).unwrap();
        assert!(running.replaced());
        assert_eq!(running.version_now().as_deref(), Some("0.4.41"));
        // The guard putting the old app back: this process's own file is there again.
        std::fs::rename(&app, staged.join("failed.app")).unwrap();
        std::fs::rename(dir.join(".mewla-update-old-0.4.40.app"), &app).unwrap();
        assert!(!running.replaced(), "the app it runs is back");
        std::fs::remove_dir_all(&dir).unwrap();
        std::fs::remove_dir_all(&staged).unwrap();
    }

    #[test]
    fn a_copy_dragged_over_the_app_reads_as_replaced_and_a_deleted_one_does_not() {
        let dir = scratch("copy");
        let app = app_at(&dir, "0.4.40");
        let running = Installed::of(&app.join("Contents/MacOS/Mewla")).unwrap();
        // The new copy exists before the old one goes (as the Finder's replace does), so no file system can give the
        // new executable the old one's inode number.
        let downloads = scratch("copy-new");
        let new = app_at(&downloads, "0.4.41");
        let trash = scratch("copy-trash");
        std::fs::rename(&app, trash.join("Mewla.app")).unwrap();
        assert!(!running.replaced(), "thrown away: nothing to hand over to");
        std::fs::rename(&new, &app).unwrap();
        assert!(running.replaced());
        for d in [&dir, &downloads, &trash] {
            std::fs::remove_dir_all(d).unwrap();
        }
    }

    #[test]
    fn the_update_a_window_staged_for_its_quit_is_found_as_nsh_names_it() {
        // nsh-updater 0.9's `Installation::staged_dir`: `.nsh-updater-staged-<pid>.<seq>-<app's directory name>`. The
        // 12-13 MacBook had `.nsh-updater-staged-73930.1-Mewla.app`; a name without the seq found nothing to hold.
        let dir = scratch("staged-names");
        let app = app_at(&dir, "0.4.75");
        for name in [
            ".nsh-updater-staged-33981.1-Mewla.app",
            ".nsh-updater-staged-33981.12-Mewla.app",
            ".nsh-updater-staged-339810.1-Mewla.app",
            ".nsh-updater-staged-33981.1-Other.app",
            ".nsh-updater-staged-33981.x-Mewla.app",
            ".nsh-updater-staged-33981.-Mewla.app",
            ".nsh-updater-staged-33981-Mewla.app",
            ".nsh-updater-staged-33981.1-x-Mewla.app",
            ".nsh-updater-staged-3398.1-Mewla.app",
            ".nsh-updater-old-33981-Mewla.app",
        ] {
            std::fs::create_dir_all(dir.join(name)).unwrap();
        }
        let mut found = staged_updates(&app, 33981);
        found.sort();
        assert_eq!(found, [dir.join(".nsh-updater-staged-33981.1-Mewla.app"), dir.join(".nsh-updater-staged-33981.12-Mewla.app")]);
        assert!(staged_updates(&app, 4242).is_empty());
        std::fs::remove_dir_all(&dir).unwrap();
        assert_eq!(
            moved_aside(Path::new("/Applications/Mewla.app"), 93073).as_deref(),
            Some(Path::new("/Applications/.nsh-updater-old-93073-Mewla.app"))
        );
    }

    #[test]
    fn a_staged_update_is_dropped_and_its_install_cannot_move_the_installed_app() {
        let dir = scratch("held");
        let app = app_at(&dir, "0.4.42");
        assert_eq!(hold_staged_update(&app, 4242), None, "nothing staged: nothing to hold");
        // As nsh-updater 0.9 stages it: the window staged 0.4.41, the daemon installed 0.4.42 meanwhile.
        let staged = dir.join(".nsh-updater-staged-4242.1-Mewla.app");
        app_at(&staged, "0.4.41");
        let aside = hold_staged_update(&app, 4242).unwrap();
        assert!(!staged.exists());
        // What nsh-updater's swap does first, as the app quits: it fails, and the installed app stays.
        assert!(std::fs::rename(&app, &aside).is_err());
        assert_eq!(Installed::of(&app.join("Contents/MacOS/Mewla")).unwrap().version_now().as_deref(), Some("0.4.42"));
        assert_eq!(held(&app, 4242).as_deref(), Some(aside.as_path()));
        assert_eq!(hold_staged_update(&app, 4242), None, "held already: nothing more to do");
        // The next start removes the holds of processes gone, never a live one's, nor an app moved aside.
        let other = moved_aside(&app, 5151).unwrap();
        std::fs::create_dir_all(other.join("held")).unwrap();
        let real = moved_aside(&app, 6161).unwrap();
        std::fs::create_dir_all(real.join("Contents/MacOS")).unwrap();
        release_held(&app, |pid| pid == 5151);
        assert!(!aside.exists(), "a hold of a process gone");
        assert!(other.exists(), "a live process's hold");
        assert!(real.exists(), "an app nsh-updater moved aside is not a hold");
        assert!(app.exists());
        std::fs::remove_dir_all(&dir).unwrap();
    }

    /// An app nsh-updater takes: its executable runs, and on macOS it is signed (ad hoc), as `Installation::stage`
    /// checks `codesign --verify --deep --strict`.
    fn runnable_app_at(parent: &Path, version: &str) -> PathBuf {
        use std::os::unix::fs::PermissionsExt as _;
        let app = app_at(parent, version);
        let exe = app.join("Contents/MacOS/Mewla");
        #[cfg(target_os = "macos")]
        {
            std::fs::copy("/usr/bin/true", &exe).unwrap();
            std::fs::write(
                app.join("Contents/Info.plist"),
                format!(
                    r#"<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>CFBundleExecutable</key><string>Mewla</string><key>CFBundleIdentifier</key><string>ai.mewla.instance-test</string><key>CFBundleShortVersionString</key><string>{version}</string><key>CFBundlePackageType</key><string>APPL</string></dict></plist>
"#
                ),
            )
            .unwrap();
        }
        std::fs::set_permissions(&exe, std::fs::Permissions::from_mode(0o755)).unwrap();
        #[cfg(target_os = "macos")]
        assert!(std::process::Command::new("/usr/bin/codesign").args(["--force", "--deep", "--sign", "-"]).arg(&app).status().unwrap().success());
        app
    }

    fn version_at(app: &Path) -> Option<String> {
        Installed::of(&app.join("Contents/MacOS/Mewla"))?.version_now()
    }

    /// The 12-13 MacBook, with versions that differ: the window's own updater (nsh-updater, as the app runs it) stages
    /// 0.4.75 for its quit, This Mac's daemon installs 0.4.76 meanwhile (its swap: the old app renamed aside, the new
    /// one in), and the window, replaced, quits to start again as it. With the hold, nsh-updater's quit-install fails
    /// and 0.4.76 stays; without it, the same quit puts the older stage over the daemon's app.
    #[test]
    fn the_quit_install_never_puts_an_older_stage_over_the_app_the_daemon_installed() {
        let pid = std::process::id();
        for hold in [true, false] {
            let dir = scratch(if hold { "nsh-quit-held" } else { "nsh-quit-unheld" });
            let app = runnable_app_at(&dir, "0.4.74");
            let source = dir.join("source");
            let staged_app = runnable_app_at(&source, "0.4.75");
            let archive = dir.join("Mewla-0.4.75.tar.gz");
            let tar = std::process::Command::new("tar")
                .env("COPYFILE_DISABLE", "1")
                .arg("-czf")
                .arg(&archive)
                .arg("-C")
                .arg(&source)
                .arg("Mewla.app")
                .status()
                .unwrap();
            assert!(tar.success());
            std::fs::remove_dir_all(&staged_app).unwrap();

            let installation = nsh_updater::install::Installation::directory(&app, &app.join("Contents/MacOS/Mewla")).unwrap();
            let staged = installation.stage(&archive).expect("nsh-updater stages 0.4.75 beside the app");
            let found = staged_updates(&app, pid);
            assert_eq!(found.len(), 1, "the stage nsh-updater made, by its own name: {found:?}");
            assert!(staged_updates(&app, pid + 1).is_empty(), "another process's stage is not this one's");

            // This Mac's daemon installs 0.4.76 (daemon/macupdate Swap).
            let daemons = dir.join("daemon");
            let newer = runnable_app_at(&daemons, "0.4.76");
            std::fs::rename(&app, dir.join(".mewla-update-old-0.4.74.app")).unwrap();
            std::fs::rename(&newer, &app).unwrap();

            if hold {
                let held = hold_staged_update(&app, pid).expect("the window holds what it staged");
                assert!(staged_updates(&app, pid).is_empty(), "what it staged is dropped");
                assert!(staged.finish().is_err(), "the quit-install must not move the daemon's app");
                assert_eq!(version_at(&app).as_deref(), Some("0.4.76"));
                assert!(held.join(HELD).is_dir());
                release_held(&app, |_| false);
                assert!(!held.exists(), "the next start removes the hold");
            } else {
                staged.finish().expect("unheld, nsh-updater swaps whatever is at the path");
                assert_eq!(version_at(&app).as_deref(), Some("0.4.75"), "the older stage went over the daemon's app");
            }
            std::fs::remove_dir_all(&dir).unwrap();
        }
    }

    #[test]
    fn this_process_is_alive() {
        assert!(process_alive(std::process::id()));
        assert!(!process_alive(u32::MAX));
    }

    #[test]
    fn a_second_start_of_the_same_app_is_the_same_installation() {
        let dir = scratch("second");
        let app = app_at(&dir, "0.4.41");
        let exe = app.join("Contents/MacOS/Mewla");
        let ours = Installed::of(&exe).unwrap();
        assert!(same_installation(&ours, Some(&exe)));
        // The owner's 0.4.38 window after the update: it runs the app that was moved aside (or deleted: no path).
        let old = scratch("second-old");
        let moved = app_at(&old, "0.4.38");
        assert!(!same_installation(&ours, Some(&moved.join("Contents/MacOS/Mewla"))));
        assert!(!same_installation(&ours, None));
        // Another copy (a proof build in a scratch folder) is another installation, left alone.
        let copy = scratch("second-copy");
        let other = app_at(&copy, "0.4.41");
        assert!(!same_installation(&ours, Some(&other.join("Contents/MacOS/Mewla"))));
        for d in [&dir, &old, &copy] {
            std::fs::remove_dir_all(d).unwrap();
        }
    }
}
