//! The release's daemon: a LaunchAgent the app registers with SMAppService (FACTS.md §2), from the plist the
//! bundle carries (`Contents/Library/LaunchAgents/ai.mewla.daemon.plist`, `BundleProgram`
//! `Contents/MacOS/Mewla --daemon serve`: this executable, which runs `Contents/Helpers/mewla serve` as its child so
//! macOS charges the daemon's permissions to the app; host.rs). It runs with the app closed or quit and after a restart, and System Settings lists it
//! under the app in Login Items. Only the real app (`ai.mewla`) does this; Mewla Dev never does.
//!
//! The app was `com.daoleno.mewla` on another Apple team until it moved to Mewla's own (daemon/macupdate/move.go): a
//! daemon still running under that app's jobs (`com.daoleno.mewla.daemon`, `com.daoleno.mewla.installed-daemon`; NSH's
//! own updater replaces the app while it runs) is this app's to take over, and those jobs, which macOS would no longer
//! let start the moved app's executable, are booted out on every launch.
//!
//! Before it registers, it takes over the install `mewla boot install` made (docs/install-daemon.md): that job is
//! booted out (one daemon, never two), its plist and its managed `~/Applications/Mewla.app` removed; the state in
//! `~/.mewla` (pairings, Brain, Work) is the same state the app's daemon opens. `~/.local/bin/mewla`, an installed copy
//! of the CLI, becomes a link to the app's.

use std::path::{Path, PathBuf};
use std::process::Command;

use objc2_foundation::NSString;
use objc2_service_management::{SMAppService, SMAppServiceStatus};

use crate::launchjob;
use serde_json::Value;
use std::{
    collections::BTreeMap,
    fs,
    time::{Duration, Instant},
};

pub const LABEL: &str = "ai.mewla.daemon";
const MANAGED_MARK: &str = "<!-- Managed by mewla boot install -->";

unsafe extern "C" {
    fn getuid() -> u32;
}

const INSTALLED_LABEL: &str = "ai.mewla.installed-daemon";
/// The jobs of the app before it moved (`com.daoleno.mewla`): the bundle's (also `mewla boot install`'s before the
/// move) and the installed one. daemon/macupdate/move.go's SuccessorLabels are LABEL and INSTALLED_LABEL.
const LEGACY_LABELS: [&str; 2] = ["com.daoleno.mewla.daemon", "com.daoleno.mewla.installed-daemon"];
const INSTALLED_CLI: &str = "/Applications/Mewla.app/Contents/Helpers/mewla";
/// What both jobs run: the app's own executable, the daemon's parent (host.rs), so its permissions are the app's.
const INSTALLED_HOST: &str = "/Applications/Mewla.app/Contents/MacOS/Mewla";
/// The bundle-relative program of the app's job; before 0.4.26 it was the bare `Contents/Helpers/mewla`.
const APP_PROGRAM: &str = "Contents/MacOS/Mewla";

fn domain() -> String {
    format!("gui/{}", unsafe { getuid() })
}

pub fn adopt_and_register(home: &Path, cli: &Path) -> Vec<String> {
    let mut said = Vec::new();
    if let Err(error) = configure(home, cli, &mut said) {
        said.push(error);
    }
    let (done, changed) = &CONFIGURED;
    if let Ok(mut done) = done.lock() {
        *done = true;
    }
    changed.notify_all();
    said
}

/// Whether this launch's takeover and registration are over (`adopt_and_register` returned).
static CONFIGURED: (std::sync::Mutex<bool>, std::sync::Condvar) = (std::sync::Mutex::new(false), std::sync::Condvar::new());

/// Waits until this launch's takeover and registration are over, `timeout` at most; true once they are. The first
/// run's login item (`SMAppService.mainApp`, ui/mac/mac.ts) waits for it, so the two never write to Background Task
/// Management at once: the one first launch whose agent launchd refused (EX_CONFIG, v0.4.49's launch smoke) is also
/// the one where the login item was registered between the agent's registration and its first spawn.
pub fn wait_configured(timeout: Duration) -> bool {
    let (done, changed) = &CONFIGURED;
    let Ok(guard) = done.lock() else { return false };
    changed.wait_timeout_while(guard, timeout, |done| !*done).is_ok_and(|(done, _)| *done)
}

fn configure(home: &Path, cli: &Path, said: &mut Vec<String>) -> Result<(), String> {
    let state = home.join(".mewla");
    fs::create_dir_all(&state).map_err(|e| e.to_string())?;
    let lock = fs::File::create(state.join("mac-app-takeover.lock")).map_err(|e| e.to_string())?;
    lock.try_lock().map_err(|_| "another instance is configuring the daemon".to_owned())?;
    // `mewla boot install`'s job: under LABEL, or under the label it had before the move.
    let boot_label = [LABEL, LEGACY_LABELS[0]]
        .into_iter()
        .find(|label| home.join("Library/LaunchAgents").join(format!("{label}.plist")).exists())
        .unwrap_or(LABEL);
    let legacy = home.join("Library/LaunchAgents").join(format!("{boot_label}.plist"));
    let pending = state.join("mac-app-takeover.pending");
    let installed = state.join("mac-app-takeover.complete");
    let relative_job = format!("{}/{boot_label}", domain());
    let owner = Command::new(cli).arg("mac-app-owner").output().map_err(|e| e.to_string())?;
    let pid: u32 = std::str::from_utf8(&owner.stdout).ok()
        .filter(|_| owner.status.success())
        .and_then(|text| text.trim().parse().ok())
        .ok_or("could not identify the current daemon; kept its installation")?;
    if pid != 0 {
        // The job's process is the daemon itself (before 0.4.26, and boot install's) or its parent, the app's host.
        let parent = parent_pid(pid);
        let matches = |label: &str| {
            launchd_listing(&format!("{}/{label}", domain())).is_some_and(|s| {
                s.lines().any(|line| line.trim() == format!("pid = {pid}") || parent.is_some_and(|p| line.trim() == format!("pid = {p}")))
            })
        };
        if !matches(LABEL) && !matches(INSTALLED_LABEL) && !LEGACY_LABELS.iter().any(|label| matches(label)) {
            return Err("externally managed daemon retained".into());
        }
    }
    if legacy.exists() {
        if !fs::read_to_string(&legacy).map_err(|e| e.to_string())?.contains(MANAGED_MARK) {
            return Err("externally managed daemon retained".into());
        }
        if cli != Path::new(INSTALLED_CLI) {
            return Err("move Mewla to /Applications before adopting the CLI installation".into());
        }
        if pending.exists() {
            restore(&legacy, boot_label, &pending)?;
            return Ok(());
        }
        let before = health().ok_or("existing daemon did not answer; kept its installation")?;
        let legacy_cli = home.join(".local/bin/mewla");
        let owned = Command::new(&legacy_cli).args(["boot", "status"]).output().map_err(|e| e.to_string())?;
        if !owned.status.success() || !launchd_listing(&relative_job).is_some_and(|s| s.lines().any(|l| l == "\tstate = running")) {
            return Err("existing daemon ownership could not be confirmed; kept its installation".into());
        }
        // The previous plist, executable, CLI link and state remain in place for rollback.
        fs::write(&pending, &before.0).map_err(|e| e.to_string())?;
        let trial: Result<(), String> = (|| {
            launchctl(&["bootout", &relative_job])?;
            if !wait(60, || launchd_listing(&relative_job).is_none() && health().is_none()) {
                return Err("previous daemon did not stop cleanly".into());
            }
            let paired = devices(cli)?;
            register_installed(said)?;
            let version = Command::new(cli).args(["version", "--json"]).output().map_err(|e| e.to_string())?;
            let version: Value = serde_json::from_slice(&version.stdout).map_err(|e| e.to_string())?;
            let version = version["version"].as_str().ok_or("missing helper version")?;
            if !wait(60, || {
                installed_running() && health().is_some_and(|h| h.0 == before.0 && h.1 == before.1 && h.2 == version)
            }) {
                return Err("installed helper failed its identity and version health check".into());
            }
            if !paired.is_empty()
                && !wait(120, || {
                    devices(cli).is_ok_and(|now| {
                        paired.keys().all(|id| now.contains_key(id))
                            && paired.iter().any(|(id, seen)| now.get(id).is_some_and(|next| next != seen))
                    })
                })
            {
                return Err("no existing paired device reauthenticated during takeover".into());
            }
            Ok(())
        })();
        if let Err(e) = trial {
            restore(&legacy, boot_label, &pending)?;
            return Err(format!("{e}; restored the previous daemon and login job"));
        }
        // Commit only after the new daemon answered with the old identity and a previous
        // device proved possession of its key. Until this point bootstrapping legacy is sufficient.
        fs::write(&installed, b"1").map_err(|e| e.to_string())?;
        fs::remove_file(&legacy).map_err(|e| e.to_string())?;
        let _ = fs::remove_file(legacy.with_extension("plist.meta.json"));
        let _ = fs::remove_file(&pending);
        let wrapper = home.join("Applications/Mewla.app");
        if fs::read_to_string(wrapper.join("Contents/Info.plist")).is_ok_and(|s| s.contains("MewlaManagedBundle")) {
            fs::remove_dir_all(wrapper).map_err(|e| e.to_string())?;
        }
        said.push("previous daemon identity and pairing verified; committed CLI takeover".into());
    } else if installed.exists() {
        retire_legacy_jobs(said)?;
        register_installed(said)?;
    } else if retire_legacy_jobs(said)? {
        // The app this one replaced ran the daemon: it goes on under this app's bundle job.
        if register(said, cli == Path::new(INSTALLED_CLI)) == Registered::RefusedInApplications {
            register_installed(said)?;
            fs::write(&installed, b"1").map_err(|e| e.to_string())?;
            said.push("the installed job runs the daemon from now on".into());
        }
    } else if cli == Path::new(INSTALLED_CLI)
        && launchd_listing(&relative_job).is_some_and(|s| s.contains("last exit code = 78") && s.contains("Contents/Helpers/mewla"))
    {
        // Recover an earlier app which already removed its managed CLI before launchd failed.
        unregister_label(LABEL)?;
        register_installed(said)?;
        if !wait(60, || installed_running() && health().is_some()) {
            return Err("installed daemon could not recover the previous app installation".into());
        }
        fs::write(installed, b"1").map_err(|e| e.to_string())?;
    } else if register(said, cli == Path::new(INSTALLED_CLI)) == Registered::RefusedInApplications {
        // launchd finds the bundle job's program through the app's identifier, and refused what it found: the job
        // that names its program by path instead (`mewla boot install`'s takeover uses it), from now on.
        register_installed(said)?;
        fs::write(installed, b"1").map_err(|e| e.to_string())?;
        said.push("the installed job runs the daemon from now on".into());
    }
    link_cli(home, cli, said);
    refresh_daemon(cli, said);
    Ok(())
}

fn wait(seconds: u64, mut ready: impl FnMut() -> bool) -> bool {
    let until = Instant::now() + Duration::from_secs(seconds);
    loop {
        if ready() {
            return true;
        }
        if Instant::now() >= until {
            return false;
        }
        std::thread::sleep(Duration::from_millis(500));
    }
}

fn health() -> Option<(String, String, String)> {
    let out = Command::new("/usr/bin/curl")
        .args(["--noproxy", "*", "-fsS", "--max-time", "1", "http://127.0.0.1:9876/health"])
        .output()
        .ok()?;
    let v: Value = serde_json::from_slice(&out.stdout).ok()?;
    if !out.status.success() || v["status"] != "ok" {
        return None;
    }
    Some((
        v["daemon_id"].as_str()?.to_owned(),
        v["daemon_public_key"].as_str()?.to_owned(),
        v["version"].as_str()?.to_owned(),
    ))
}

fn devices(cli: &Path) -> Result<BTreeMap<String, String>, String> {
    let out = Command::new(cli)
        .args(["devices", "list", "--json"])
        .output()
        .map_err(|e| e.to_string())?;
    if !out.status.success() {
        return Err("could not verify the paired device list".into());
    }
    let v: Value = serde_json::from_slice(&out.stdout).map_err(|e| e.to_string())?;
    if v["devices"].is_null() {
        return Ok(BTreeMap::new());
    }
    v["devices"]
        .as_array()
        .ok_or("invalid device list")?
        .iter()
        .map(|d| {
            Ok((
                d["id"].as_str().ok_or("missing device id")?.to_owned(),
                d["last_seen_at"].as_str().ok_or("missing last seen")?.to_owned(),
            ))
        })
        .collect()
}

fn launchctl(args: &[&str]) -> Result<(), String> {
    let status = Command::new("/bin/launchctl").args(args).status().map_err(|e| e.to_string())?;
    if status.success() {
        Ok(())
    } else {
        Err(format!("launchctl {}: {status}", args[0]))
    }
}

/// The parent of a process, from `ps`.
fn parent_pid(pid: u32) -> Option<u32> {
    let out = Command::new("/bin/ps").args(["-o", "ppid=", "-p", &pid.to_string()]).output().ok()?;
    std::str::from_utf8(&out.stdout).ok()?.trim().parse().ok().filter(|p| *p > 1)
}

fn installed_running() -> bool {
    launchd_listing(&format!("{}/{INSTALLED_LABEL}", domain()))
        .is_some_and(|s| s.lines().any(|l| l == "\tstate = running") && s.lines().any(|l| l.trim() == format!("program = {INSTALLED_HOST}")))
}

/// Why the daemon's job cannot start, in the app's words (This Mac says it: ui/mac/local.ts), once this launch found
/// it; empty otherwise.
static LAUNCH_PROBLEM: std::sync::Mutex<String> = std::sync::Mutex::new(String::new());

/// launchd refuses the job however often it is registered again.
pub const REFUSED: &str = "macOS is not letting Mewla start";
/// The person turned Mewla off in System Settings › General › Login Items.
pub const LOGIN_ITEM_OFF: &str = "Mewla is off in Login Items";

/// Why the daemon's job cannot start, when this launch found that it cannot.
pub fn launch_problem() -> Option<String> {
    let problem = LAUNCH_PROBLEM.lock().ok().map(|p| p.clone()).filter(|p| !p.is_empty())?;
    // A job that started since (launchd's next try, the person's switch in Login Items) has no problem: the installed
    // job (after a CLI takeover) or the bundle's.
    (!installed_running() && !bundle_running()).then_some(problem)
}

fn installed_target() -> String {
    format!("{}/{INSTALLED_LABEL}", domain())
}

fn installed_job() -> Option<launchjob::Job> {
    launchd_listing(&installed_target()).map(|listing| launchjob::read(&listing))
}

/// Registers the installed job and waits until launchd runs it. A job loaded from an older app (the bare helper as
/// its program), or one whose launch constraint still names the helper's identity, or one launchd cannot set up
/// (EX_CONFIG) is unregistered and registered again: launchd keeps the constraint recorded at the first
/// registration, Background Task Management reuses its item for the same plist, and once asked to repair that item
/// it drops it; nothing but a new registration heals the job (the owner's Mac after 0.4.25 → 0.4.26). The session
/// host and its Sessions run on throughout (AbandonProcessGroup). Each step is said, for the app's log.
fn register_installed(said: &mut Vec<String>) -> Result<(), String> {
    let before = installed_job();
    if before.as_ref().is_some_and(|job| job.running && job.program.as_deref() == Some(INSTALLED_HOST)) {
        return Ok(());
    }
    said.push(format!("installed job: {}", before.as_ref().map(launchjob::describe).unwrap_or_else(|| "not loaded".into())));
    unsafe {
        let service = SMAppService::agentServiceWithPlistName(&NSString::from_str(&format!("{INSTALLED_LABEL}.plist")));
        for round in 1..=3 {
            let job = installed_job();
            let why = job.as_ref().and_then(|job| launchjob::stale(job, INSTALLED_HOST));
            if let Some(why) = why {
                said.push(format!("installed job round {round}: registering again: {why} (status {})", service.status().0));
                if let Err(err) = service.unregisterAndReturnError() {
                    said.push(format!("unregister: {}", err.localizedDescription()));
                }
                if !wait(45, || installed_job().is_none()) {
                    // A job Background Task Management no longer knows may outlive its unregistration: launchd's own way.
                    let out = launchctl(&["bootout", &installed_target()]);
                    said.push(format!("still loaded after unregister; bootout: {out:?}"));
                    if !wait(15, || installed_job().is_none()) {
                        // Registered anyway: smd replaces a job it holds as it registers (the owner's Mac, 23:21).
                        said.push("still loaded after bootout; registering over it".into());
                    }
                }
            }
            match service.registerAndReturnError() {
                Ok(()) => said.push(format!("registered the installed job (status {})", service.status().0)),
                Err(err) => said.push(format!("register: {} (code {}, status {})", err.localizedDescription(), err.code(), service.status().0)),
            }
            if service.status() == SMAppServiceStatus::RequiresApproval {
                return Err(fail(LOGIN_ITEM_OFF, said, "the installed job needs approval in Login Items"));
            }
            // Its first spawn tells: running, or refused at once (EX_CONFIG) when an old item was reused.
            wait(20, || installed_job().is_some_and(|job| job.running || job.ex_config));
            let now = installed_job();
            said.push(format!("installed job after round {round}: {}", now.as_ref().map(launchjob::describe).unwrap_or_else(|| "not loaded".into())));
            if installed_running() {
                set_problem("");
                return Ok(());
            }
            if now.is_some() && now.as_ref().and_then(|job| launchjob::stale(job, INSTALLED_HOST)).is_none() {
                // Loaded, not refused, not running yet: launchd's throttle; the daemon follows.
                set_problem("");
                return Ok(());
            }
        }
    }
    Err(fail(REFUSED, said, "launchd still refuses the installed job"))
}

fn set_problem(words: &str) {
    if let Ok(mut problem) = LAUNCH_PROBLEM.lock() {
        *problem = words.to_owned();
    }
}

/// Keeps `words` for This Mac to say and returns the log's line.
fn fail(words: &str, said: &mut Vec<String>, line: &str) -> String {
    set_problem(words);
    said.push(format!("This Mac says: {words}"));
    line.to_owned()
}

fn unregister_label(label: &str) -> Result<(), String> {
    unsafe {
        let service = SMAppService::agentServiceWithPlistName(&NSString::from_str(&format!("{label}.plist")));
        if service.status() != SMAppServiceStatus::NotRegistered {
            service.unregisterAndReturnError().map_err(|e| e.localizedDescription().to_string())?;
        }
    }
    Ok(())
}

/// Boots out the jobs of the app before the move (LEGACY_LABELS) that launchd still holds, and waits until their
/// daemon has stopped, so this app's job starts the one daemon on the same state (`~/.mewla`: the same daemon id and
/// pairings). Whether one was there. Once they are gone this is a listing per label, on every launch: Background Task
/// Management may load a stale one again at login, and launchd would refuse it (EX_CONFIG: its launch constraint
/// names the other team's app).
fn retire_legacy_jobs(said: &mut Vec<String>) -> Result<bool, String> {
    let mut ran = false;
    for label in LEGACY_LABELS {
        let target = format!("{}/{label}", domain());
        let Some(listing) = launchd_listing(&target) else { continue };
        let job = launchjob::read(&listing);
        said.push(format!("the app before the move left {label}: {}; booting it out", launchjob::describe(&job)));
        let _ = launchctl(&["bootout", &target]);
        if !wait(60, || launchd_listing(&target).is_none()) {
            if job.running {
                return Err(format!("could not boot out {label}"));
            }
            said.push(format!("{label} is still listed; it runs nothing, so this app goes on"));
            continue;
        }
        // Only a job that ran a daemon hands one over; a stale one (refused, EX_CONFIG) ran nothing, and this app's
        // daemon may well be answering already.
        if let Some(pid) = job.pid.filter(|_| job.running) {
            if !wait(60, || !process_alive(pid)) {
                return Err(format!("the daemon of {label} (pid {pid}) did not stop"));
            }
            ran = true;
        }
    }
    Ok(ran)
}

fn process_alive(pid: u32) -> bool {
    Command::new("/bin/kill").args(["-0", &pid.to_string()]).status().is_ok_and(|s| s.success())
}

fn restore(legacy: &Path, label: &str, pending: &Path) -> Result<(), String> {
    let expected = fs::read_to_string(pending).map_err(|e| e.to_string())?;
    unregister_label(INSTALLED_LABEL)?;
    if !wait(45, || launchd_listing(&format!("{}/{INSTALLED_LABEL}", domain())).is_none()) {
        return Err("could not unload the trial job; previous installation retained".into());
    }
    let old = format!("{}/{label}", domain());
    if launchd_listing(&old).is_none() {
        launchctl(&["bootstrap", &domain(), legacy.to_str().ok_or("invalid login job path")?])?;
    }
    if !wait(60, || health().is_some_and(|h| h.0 == expected)) {
        return Err("restored the original login job but its daemon did not answer".into());
    }
    fs::remove_file(pending).map_err(|e| e.to_string())?;
    Ok(())
}

/// An update replaces the app while its daemon runs on: the LaunchAgent is already registered and loaded, so nothing
/// above starts the new one. The CLI of this app restarts a daemon older than itself onto it (`mewla restart
/// -if-older`: in place, after Workers' model replies finish; Sessions and Workers keep running) and leaves a current
/// one alone.
fn refresh_daemon(cli: &Path, said: &mut Vec<String>) {
    // The daemon may still be starting (the first launch, a login): ask again for a minute until it answers.
    for attempt in 1..=12 {
        match Command::new(cli).args(["restart", "-if-older"]).output() {
            Ok(out) => {
                let text = |bytes: &[u8]| String::from_utf8_lossy(bytes).trim().to_owned();
                said.push(
                    format!("mewla restart -if-older (try {attempt}): {} {}", text(&out.stdout), text(&out.stderr))
                        .trim_end()
                        .to_owned(),
                );
                if out.status.success() {
                    return;
                }
            }
            Err(err) => {
                said.push(format!("mewla restart -if-older: {err}"));
                return;
            }
        }
        std::thread::sleep(std::time::Duration::from_secs(5));
    }
}

/// `~/.local/bin/mewla`: an installed copy of the CLI (install.sh's) becomes a link to the app's, so a terminal runs
/// the CLI of the daemon that runs. Anything else there is left alone.
fn link_cli(home: &Path, cli: &Path, said: &mut Vec<String>) {
    let link = home.join(".local/bin/mewla");
    match std::fs::symlink_metadata(&link) {
        Ok(meta) if meta.file_type().is_symlink() => {
            if std::fs::read_link(&link).ok().as_deref() == Some(cli) {
                return;
            }
            let target = std::fs::canonicalize(&link).ok();
            if !target.is_some_and(|t| t.to_string_lossy().contains(".app/Contents/")) {
                said.push(format!("{} links elsewhere: left as it is", link.display()));
                return;
            }
        }
        Ok(meta) if meta.is_file() => {
            let version = Command::new(&link)
                .arg("version")
                .output()
                .map(|o| String::from_utf8_lossy(&o.stdout).into_owned())
                .unwrap_or_default();
            if !version.starts_with("mewla ") {
                said.push(format!("{} is not Mewla's CLI: left as it is", link.display()));
                return;
            }
        }
        Ok(_) => return,
        Err(_) => {
            if !link.parent().is_some_and(Path::is_dir) {
                return;
            }
        }
    }
    let temp = link.with_extension("app-link");
    let _ = std::fs::remove_file(&temp);
    match std::os::unix::fs::symlink(cli, &temp).and_then(|()| std::fs::rename(&temp, &link)) {
        Ok(()) => said.push(format!("{} -> {}", link.display(), cli.display())),
        Err(err) => said.push(format!("{}: {err}", link.display())),
    }
}

/// What launchd runs for the job (its `program` or `program identifier` line), when it has it loaded.
fn launchd_listing(target: &str) -> Option<String> {
    let out = Command::new("/bin/launchctl")
        .args(["print", target])
        .output()
        .ok()
        .filter(|o| o.status.success())?;
    Some(String::from_utf8_lossy(&out.stdout).into_owned())
}

fn app_job_running(listing: &str) -> bool {
    listing.lines().any(|line| line == "\tstate = running")
        && listing
            .lines()
            .any(|line| line.trim().split(" (mode:").next() == Some(&*format!("program identifier = {APP_PROGRAM}")))
}

/// Whether launchd runs the app's bundle job from this app (not an older app's program under the same label).
fn bundle_running() -> bool {
    launchd_listing(&format!("{}/{LABEL}", domain())).is_some_and(|listing| app_job_running(&listing))
}

/// Waits for an unregistered job to leave launchd; one Background Task Management no longer knows may outlive its
/// unregistration, so launchd's own way follows.
fn unload(target: &str, said: &mut Vec<String>) {
    if wait(45, || launchd_listing(target).is_none()) {
        return;
    }
    let out = launchctl(&["bootout", target]);
    said.push(format!("still loaded after unregister; bootout: {out:?}"));
    if !wait(15, || launchd_listing(target).is_none()) {
        // Registered anyway: smd replaces a job it holds as it registers (the owner's Mac, 23:21).
        said.push("still loaded after bootout; registering over it".into());
    }
}

/// Registers the bundle's LaunchAgent and waits until launchd runs it. `status()` alone is not enough: right after
/// a takeover, Background Task Management still holds the old install's item under the same label, and the service
/// reads as enabled while launchd has no job; registering again (after unregistering) loads the app's. A job launchd
/// cannot set up (EX_CONFIG: its program never ran) is unregistered, waited out of launchd and registered again, three
/// rounds at most; one launchd still refuses is said in This Mac (`launch_problem`), not left as "Mewla is not
/// running". Each step is said, for the app's log.
#[derive(Debug, PartialEq, Eq)]
enum Registered {
    /// Running, starting, or refused with its reason kept for This Mac.
    Done,
    /// launchd refused the bundle job (EX_CONFIG) of an app in /Applications, which has the installed job instead.
    RefusedInApplications,
}

fn register(said: &mut Vec<String>, in_applications: bool) -> Registered {
    let target = format!("{}/{LABEL}", domain());
    // Proof only (the launch smoke, macos-launch-repeat.yml): launchd's refusal could not be brought about on purpose, so
    // `fallback` takes a running bundle job for a refused one, and `refuse` also as if the app were not in
    // /Applications; everything after that is what a real refusal gets.
    let proof = std::env::var("MEWLA_APP_PROOF_REFUSE_BUNDLE_JOB").ok().filter(|v| v == "fallback" || v == "refuse");
    let in_applications = in_applications && proof.as_deref() != Some("refuse");
    if let Some(proof) = &proof {
        said.push(format!("proof: launchd's refusal of the bundle job is assumed ({proof})"));
    }
    let describe = |listing: Option<&str>| listing.map(|l| launchjob::describe(&launchjob::read(l))).unwrap_or_else(|| "not loaded".into());
    // SAFETY: plain calls of SMAppService with a valid string.
    unsafe {
        let service = SMAppService::agentServiceWithPlistName(&NSString::from_str(&format!("{LABEL}.plist")));
        let status = service.status();
        if status == SMAppServiceStatus::Enabled && bundle_running() && proof.is_none() {
            said.push("the daemon's LaunchAgent is registered and loaded".into());
            set_problem("");
            return Registered::Done;
        }
        if status == SMAppServiceStatus::Enabled {
            // An older app's job (`Contents/Helpers/mewla`), or one launchd has not loaded: registered again below.
            let out = service.unregisterAndReturnError();
            said.push(format!(
                "enabled but not ours ({}): unregistered ({:?})",
                describe(launchd_listing(&target).as_deref()),
                out.err().map(|e| e.localizedDescription().to_string())
            ));
            unload(&target, said);
        }
        for round in 1..=3 {
            // Right after a takeover Background Task Management still holds the old install's item under this label
            // and refuses the registration (Operation not permitted) until it collects it, about a minute after its
            // plist went (proven on a clean macOS 26 runner: registered on the 8th try): try again until it lets go.
            let mut tries = 0;
            loop {
                tries += 1;
                match service.registerAndReturnError() {
                    Ok(()) => {
                        said.push(format!(
                            "registered the daemon's LaunchAgent (round {round}, try {tries}; was {}, now {})",
                            status.0,
                            service.status().0
                        ));
                        break;
                    }
                    Err(err) => {
                        said.push(format!(
                            "register round {round} try {tries}: {} (code {}, status {})",
                            err.localizedDescription(),
                            err.code(),
                            service.status().0
                        ));
                        if tries >= 10 {
                            let line = fail(REFUSED, said, "the daemon's LaunchAgent could not be registered");
                            said.push(line);
                            return Registered::Done;
                        }
                        std::thread::sleep(Duration::from_secs(10));
                    }
                }
            }
            if service.status() == SMAppServiceStatus::RequiresApproval {
                let line = fail(LOGIN_ITEM_OFF, said, "the daemon's LaunchAgent needs approval in Login Items");
                said.push(line);
                return Registered::Done;
            }
            // Its first spawn tells: running, or refused at once (EX_CONFIG).
            wait(20, || launchd_listing(&target).is_some_and(|l| app_job_running(&l) || launchjob::read(&l).ex_config));
            let listing = launchd_listing(&target);
            said.push(format!("{target} after round {round}: {}", describe(listing.as_deref())));
            match listing.as_deref().filter(|_| proof.is_none()) {
                Some(listing) if app_job_running(listing) => {
                    said.push(format!("launchd runs {target} from the app"));
                    set_problem("");
                    return Registered::Done;
                }
                Some(listing) if !launchjob::read(listing).ex_config && !launchjob::read(listing).running => {
                    // Loaded, not refused, not running yet: launchd's throttle; the daemon follows.
                    said.push(format!("launchd holds {target}; it starts it"));
                    set_problem("");
                    return Registered::Done;
                }
                _ => {}
            }
            let refused = proof.is_some() || listing.as_deref().is_some_and(|listing| launchjob::read(listing).ex_config);
            // Refused (EX_CONFIG), not loaded, or running something not the app's: out of launchd before it is
            // registered again, or the registration reuses the job launchd already refuses.
            if let Err(err) = service.unregisterAndReturnError() {
                said.push(format!("unregister round {round}: {}", err.localizedDescription()));
            }
            unload(&target, said);
            if refused && in_applications {
                return Registered::RefusedInApplications;
            }
        }
        let line = fail(REFUSED, said, &format!("launchd still refuses {target}"));
        said.push(line);
        Registered::Done
    }
}

/// Stop Mewla on this Mac…: the LaunchAgent is unregistered, so launchd stops the daemon and does not start it again
/// until the app registers it at its next launch.
pub fn unregister() -> Result<String, String> {
    let migrated = std::env::var_os("HOME").is_some_and(|home| PathBuf::from(home).join(".mewla/mac-app-takeover.complete").exists());
    unregister_label(if migrated { INSTALLED_LABEL } else { LABEL })?;
    Ok("unregistered the daemon's LaunchAgent".into())
}

/// After Stop Mewla on this Mac…: Codex and Claude Code get back the settings they had before Mewla's gateway
/// (`mewla boot give-back`, which waits for the daemon to let go of its state), so a Mac whose Mewla is stopped and
/// then moved to the Trash leaves neither pointing at a gateway that no longer runs. The next launch points them at
/// the gateway again. Another Mewla's variables are left out, so it never reaches that one.
pub fn give_back(cli: &Path) -> String {
    let mut command = Command::new(cli);
    command.args(["boot", "give-back"]);
    for (key, _) in std::env::vars_os() {
        let name = key.to_string_lossy();
        if name.starts_with("MEWLA_") || name == "XPC_SERVICE_NAME" {
            command.env_remove(&key);
        }
    }
    match command.output() {
        Ok(out) if out.status.success() => "gave Codex and Claude Code their own settings back".into(),
        Ok(out) => format!("give-back: {}", String::from_utf8_lossy(&out.stdout).trim()),
        Err(err) => format!("give-back: {err}"),
    }
}
