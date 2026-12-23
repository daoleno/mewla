//! Mewla for Mac: the AppKit host around client/ui (as client/ios is the iOS host), which carries this computer's
//! daemon and `mewla` CLI in its bundle (`Contents/Helpers/mewla`).
//!
//! It runs the app the way NSH's release runner does (`nsh-macos-app`: the bundle in `Contents/Resources/nsh`, its
//! `app.json`, the logger), with a host channel that answers the calls the app makes of every host:
//! - `secure.get` / `secure.set` / `secure.remove`: the device key and other secrets;
//! - `app.pairing`: `mewla pair -json` of this computer's daemon (the phone QR, and the link the app pairs itself
//!   with, silently: it is this computer);
//! - `app.share`: a link handed to the Mac's share menu (share.rs);
//! - `app.stop`: Stop Mewla on this Mac… (the LaunchAgent unregistered, then `mewla boot give-back`);
//! - `link.start` / `link.stop` / `link.stopAll` / `link.events`: Mewla Relay's pinned tunnels (link.rs);
//! - `app.permissionGuide`: a permission given where it can be: macOS's own request first, else System Settings on its list, with the panel beside it (permissions.rs);
//!
//! The daemon: the app (`ai.mewla`; `com.daoleno.mewla` before it moved to Mewla's own team) registers it as a LaunchAgent with SMAppService, run through this
//! executable (`Mewla --daemon serve`, host.rs) so that macOS charges its permissions to the app, after taking over
//! the install `mewla boot install` made (agent.rs), so it runs with the app closed and after a restart. Mewla Dev
//! starts `mewla serve` as its child on its own state and stops it when the app quits.
//!
//! Mewla Dev runs beside an installed Mewla with its own state, address and data (its daemon leaves Chrome's native
//! host and the cloud CLIs to that Mewla: `MEWLA_BESIDE_INSTALLED`), named by the environment:
//! `MEWLA_APP_STATE_ROOT` (the daemon's state root), `MEWLA_APP_ADDR` (`127.0.0.1:<port>`), `MEWLA_APP_DATA_DIR`
//! (the app's storage and logs), `MEWLA_APP_PHONE_ADDRESS` (the address the phone QR names),
//! `MEWLA_APP_QUICK_CHAT_SHORTCUT`, `MEWLA_APP_BRAIN_HOST_EXECUTOR` (Brain held to one agent, or `none`: no Brain host),
//! `MEWLA_APP_DEV_SCRIPT` (a JSON proof script the app runs once connected) and
//! `MEWLA_APP_BACKGROUND=1` (never the active app) and `MEWLA_APP_PROOF_BLANK_TEXT=<seconds>` (text_heal.rs's proof).

#[cfg(target_os = "macos")]
mod agent;
#[cfg_attr(not(target_os = "macos"), allow(dead_code))]
mod launchjob;
mod link;
#[cfg(target_os = "macos")]
mod daemon;
#[cfg_attr(not(target_os = "macos"), allow(dead_code))]
mod moved;
mod downloads;
#[cfg(target_os = "macos")]
mod host;
#[cfg_attr(not(target_os = "macos"), allow(dead_code))]
mod instance;
#[cfg_attr(not(target_os = "macos"), allow(dead_code))]
mod permission_flow;
#[cfg(target_os = "macos")]
mod permissions;
#[cfg(target_os = "macos")]
mod reopen;
#[cfg(target_os = "macos")]
mod secure;
#[cfg(target_os = "macos")]
mod share;
mod terminal;
mod genui;
#[cfg(target_os = "macos")]
mod text_heal;

#[cfg(target_os = "macos")]
fn main() -> std::process::ExitCode {
    use nsh_platform_macos::{AppSource, AssetBase, Bundle, run_app};

    // launchd's job for the release's daemon (host.rs): this executable as the daemon's parent, never the app.
    let mut args = std::env::args_os().skip(1);
    if args.next().is_some_and(|first| first == host::FLAG) {
        return host::run(args.collect());
    }
    // Started directly with a command (`…/MacOS/mewla version`: APFS is case-insensitive), this is the CLI, never a
    // second app (instance.rs, the owner's MacBook 12-01). Launch Services starting the app is the app.
    let installed = instance::Installed::at_launch();
    let by_system = installed.as_ref().and_then(|i| instance::app_id(i.exe())).is_some_and(|id| {
        instance::launched_by_system(std::env::var("XPC_SERVICE_NAME").ok().as_deref(), std::os::unix::process::parent_id(), &id)
    });
    if let instance::Launch::Cli(args) = instance::launch(&std::env::args_os().skip(1).collect::<Vec<_>>(), by_system) {
        return run_cli(args);
    }
    // Started again in place of a window that was hidden (`app.relaunch {hidden}`): the window stays hidden. Read once;
    // nothing the app starts inherits it.
    let start_hidden = std::env::var("MEWLA_APP_START_HIDDEN").as_deref() == Ok("1");
    // SAFETY: no other thread runs yet.
    unsafe { std::env::remove_var("MEWLA_APP_START_HIDDEN") };
    // Started again while the person was not using the window (`app.relaunch {inactive}`): the app that was in front
    // (its pid; 0 when none was) gets the focus back as the new window shows (NSH activates every window it shows at
    // launch, `open -g` or not). Read once, as the above.
    let start_inactive = std::env::var("MEWLA_APP_START_INACTIVE").ok().and_then(|pid| pid.parse::<u32>().ok());
    // SAFETY: no other thread runs yet.
    unsafe { std::env::remove_var("MEWLA_APP_START_INACTIVE") };
    // Every part of `nsh/base` the app's code imports (the stock host serves only its core part to a Rust app). NSH 0.8's
    // runner reaches the parts through link-time gates so `nsh package` can drop unused ones; this host links them all.
    nsh_platform_macos::set_ui_sets(vec![nsh_base::registry()]);
    // The terminal's native view (`mewla.terminal`, terminal/), as client/ios and client/android register theirs.
    // Agents' UI cards (`mewla.genuiCard`, genui.rs): each in an engine of its own.
    nsh_platform_macos::set_components(register_components);
    let (dir, mut options) = setup();
    // One app per installation: a second start of this very executable (a script running the app again, `open -n`)
    // leaves the one that runs and ends. One that runs a moved or deleted copy is not this installation: it hands over
    // by itself (`app.replaced`).
    if let Some(ours) = &installed
        && let Some(pid) = instance::already_running(&options.app_id, ours)
    {
        let shown = !options.background && instance::activate(pid);
        log::warn!("instance: Mewla already runs from {} (pid {pid}, brought forward: {shown}); this start ends", ours.exe().display());
        return std::process::ExitCode::SUCCESS;
    }
    if let Some(app) = installed.as_ref().and_then(instance::Installed::app) {
        instance::release_held(&app, instance::process_alive);
    }
    let contents = dir.parent().and_then(|p| p.parent()).map(std::path::Path::to_path_buf).unwrap_or_default();
    // SAFETY: the bytecode is a resource of this app's own bundle, which the code signature covers.
    let bundle = match unsafe { Bundle::read_trusted(&dir.join("bundle.nshc")) } {
        Ok(bundle) => bundle,
        Err(err) => {
            log::error!("cannot read the app bundle in {}: {err}", dir.display());
            return std::process::ExitCode::FAILURE;
        }
    };
    let support_dir = nsh_engine::support_dir();
    // What this host offers a signed package (NSH 0.10, longbridge/nsh#6226): one needing an nshm or runtime part it lacks is refused.
    let mut launch = nsh_engine::updates::launch(bundle, &dir, support_dir.as_deref(), &nsh_platform_macos::host_profile());
    options.asset_base = Some(AssetBase::Directory(launch.assets.clone()));

    let config = daemon::Config::from_env(&contents);
    // The main window opens as large and where the person left it (the engine keeps its placement as it changes);
    // before they have one, at its first size. It never resizes itself while open. `MEWLA_APP_WINDOW_SIZE=<w>x<h>`
    // (Mewla Dev's proof runs) opens it at that size whatever was kept.
    let forced = std::env::var("MEWLA_APP_WINDOW_SIZE").ok().as_deref().and_then(parse_size);
    launch.bundle.main_window.get_or_insert_with(Default::default).restore_bounds = forced.is_none();
    // Its hidden title bar, the strip's 52 with the lights 19 in from the top and the side (core/mac/strip.ts; ui/mac/mac.ts
    // sets the same), and transparency from the first frame: set only later by the app, the kept size came back 32 pt
    // shorter on every launch (the fidelity captures of 11-22).
    let ours = serde_json::json!({
        "titleBar": { "style": "hidden", "height": 52, "controlsOffset": { "x": 19, "y": 19 } },
        "transparent": true,
    });
    match nsh_core::desktop::MainWindowOptions::from_json(&ours) {
        Ok(ours) => launch.bundle.main_window.get_or_insert_with(Default::default).attributes.merge(&ours.attributes),
        Err(err) => log::warn!("main window options: {err}"),
    }
    options.size = forced.unwrap_or_else(|| first_size(&config.root()));
    // The real app's daemon is its LaunchAgent (agent.rs); Mewla Dev's is its child, on its own state.
    let release = config.state_root.is_none() && options.app_id == RELEASE_ID;
    let child = if release {
        let home = std::env::var_os("HOME").map(std::path::PathBuf::from).unwrap_or_default();
        let cli = config.cli.clone();
        std::thread::spawn(move || {
            // Warn: the release logger keeps info only for the app's own code (target `js`), and these few lines are
            // what explains a daemon that did not come up.
            for line in agent::adopt_and_register(&home, &cli) {
                log::warn!("takeover: {line}");
            }
        });
        None
    } else {
        daemon::start(&config)
    };
    // The release signed with Developer ID keeps its secrets in the Keychain under its own id; Mewla Dev and an ad hoc
    // signed release in their file (secure.rs).
    let keychain = release && secure::keychain_usable();
    log::warn!("secrets: {}", if keychain { "the Keychain" } else { "secure.json (not Developer ID signed, or Mewla Dev)" });
    let secrets = secure::Store::open(
        options.data_dir.clone().or_else(|| nsh_engine::logging::log_dir(&options.app_id).and_then(|d| d.parent().map(Into::into))),
        keychain.then(|| options.app_id.clone()),
    );
    install_host(&options.host, config, secrets, release, installed, start_hidden, start_inactive);

    // NSH's texts painted off the main thread drawn again whenever the window can be seen again (text_heal.rs).
    if let Some(mtm) = nsh_platform_macos::objc2::MainThreadMarker::new() {
        text_heal::install(mtm);
        reopen::install(mtm);
    }
    if let Some(seconds) = std::env::var("MEWLA_APP_PROOF_BLANK_TEXT").ok().and_then(|s| s.parse().ok()) {
        text_heal::blank_for_proof(seconds);
    }
    let code = run_app(AppSource::Bundle(launch.bundle), options);
    daemon::stop(child);
    code
}

#[cfg(target_os = "macos")]
fn register_components(components: &nsh_platform_macos::Components) {
    terminal::register(components);
    genui::register(components);
}

#[cfg(target_os = "macos")]
fn install_host(
    host: &nsh_engine::HostChannel,
    config: daemon::Config,
    secrets: secure::Store,
    release: bool,
    installed: Option<instance::Installed>,
    start_hidden: bool,
    start_inactive: Option<u32>,
) {
    use serde_json::{Map, Value, json};

    let mut params = Map::new();
    params.insert("deviceName".into(), json!("Mewla for Mac"));
    params.insert("computerName".into(), json!(daemon::computer_name()));
    // The release (ai.mewla): it starts at login by default; Mewla Dev never registers a login item.
    params.insert("release".into(), json!(release));
    if let Some(shortcut) = std::env::var("MEWLA_APP_QUICK_CHAT_SHORTCUT").ok().filter(|s| !s.is_empty()) {
        params.insert("quickChatShortcut".into(), json!(shortcut));
    }
    if let Some(script) = std::env::var("MEWLA_APP_DEV_SCRIPT").ok().and_then(|s| serde_json::from_str::<Value>(&s).ok()) {
        params.insert("devScript".into(), script);
    }
    // The window this start replaces was hidden (`app.relaunch {hidden}`): ui/mac/mac.ts keeps the new one hidden.
    if start_hidden {
        params.insert("startHidden".into(), json!(true));
    }
    if start_inactive.is_some() {
        params.insert("startInactive".into(), json!(true));
    }
    host.set_params(params);

    let store = std::sync::Arc::new(secrets);
    for name in ["secure.get", "secure.set", "secure.remove"] {
        let store = store.clone();
        host.handle(name, move |call| {
            let key = call.data().get("key").and_then(Value::as_str).unwrap_or_default().to_owned();
            let result = match call.name() {
                "secure.get" => store.get(&key).map(|value| value.map_or(Value::Null, Value::String)),
                "secure.set" => {
                    let value = call.data().get("value").and_then(Value::as_str).unwrap_or_default().to_owned();
                    store.set(&key, &value).map(|()| Value::Null)
                }
                _ => store.remove(&key).map(|()| Value::Null),
            };
            call.reply(result);
        });
    }

    // `app.replaced` → {replaced, version?}: the app on disk is no longer the one this process runs (This Mac's daemon
    // updated it, another instance's updater did, a new copy was dragged in; instance.rs). The window then starts
    // again as it (ui/update/update.ts): never a window running a replaced app, whose Update has nothing to install.
    {
        let installed = installed.clone();
        host.handle("app.replaced", move |call| {
            let answer = match &installed {
                Some(installed) if installed.replaced() => {
                    // What this process staged for its quit would go over the newer app, by a Quit as by the hand-over.
                    if let Some(held) = installed.app().and_then(|app| instance::hold_staged_update(&app, std::process::id())) {
                        log::warn!("replaced: dropped the update this process staged for its quit; {} held until it ends", held.display());
                    }
                    json!({ "replaced": true, "version": installed.version_now() })
                }
                _ => json!({ "replaced": false }),
            };
            call.reply(Ok::<Value, String>(answer));
        });
    }

    // `app.relaunch {hidden?}`: the window starts again as the app now installed where this one started (This Mac's
    // daemon or another instance replaced it; ui/update/update.ts quits right after): a shell waits for this process
    // to end and opens the app at that path, in the background (`open -g`, so it does not take the person's keyboard),
    // its window hidden when this one's was (`hidden`). The path is the one taken at launch: afterwards this process's
    // own executable is the old app, moved aside.
    let installed_app = installed.as_ref().and_then(instance::Installed::app);
    host.handle("app.relaunch", move |call| {
        use std::os::unix::process::CommandExt as _;
        let Some(app) = installed_app.clone() else {
            call.reply(Err::<Value, String>("not run from an app bundle".into()));
            return;
        };
        let hidden = call.data().get("hidden").and_then(Value::as_bool).unwrap_or(false);
        // The window is not in use: the app in front now is the one the new window gives the focus back to.
        let inactive = call.data().get("inactive").and_then(Value::as_bool).unwrap_or(false).then(front_app_pid);
        // An update this process staged for its quit would go over the app installed meanwhile (instance.rs).
        let pid = std::process::id();
        let held = instance::hold_staged_update(&app, pid).or_else(|| instance::held(&app, pid));
        if let Some(held) = &held {
            log::warn!("relaunch: what this process staged for its quit is dropped; {} held until it ends", held.display());
        }
        let spawned = std::process::Command::new("/bin/sh")
            .arg("-c")
            .arg(relaunch_script(hidden, inactive))
            .arg(std::process::id().to_string())
            .arg(&app)
            .arg(held.unwrap_or_default())
            .stdin(std::process::Stdio::null())
            .stdout(std::process::Stdio::null())
            .stderr(std::process::Stdio::null())
            .process_group(0)
            .spawn();
        log::warn!("relaunch: {} (hidden: {hidden}, inactive: {inactive:?}) once this process ends: {:?}", app.display(), spawned.as_ref().map(|child| child.id()));
        call.reply(spawned.map(|_| Value::Null).map_err(|err| err.to_string()));
    });

    // The Expo app's storage the phone hosts hand over once: a Mac never had one.
    host.handle("app.legacyStorage", |call| call.reply(Ok(Value::Null)));
    host.handle("app.legacyStorageCopied", |call| call.reply(Ok(Value::Null)));

    // `app.deactivate`: the app gives the focus back to the app that was in front when the window it replaces was
    // started again (ui/mac/mac.ts), on a later turn of the main queue. macOS lets an app give up the focus only to
    // another: it yields to that app and asks it to come forward; with none known it just deactivates.
    host.handle("app.deactivate", move |call| {
        let front = start_inactive.unwrap_or(0);
        dispatch2::DispatchQueue::main().exec_async(move || give_focus_back(front));
        call.reply(Ok::<Value, String>(Value::Null));
    });

    // `app.share {url}`: the link in the Mac's share menu over the window (share.rs), on a later turn of the main queue.
    host.handle("app.share", |call| {
        let url = call.data().get("url").and_then(Value::as_str).unwrap_or_default().to_owned();
        if let Err(error) = share::parse(&url) {
            call.reply(Err::<Value, String>(error));
            return;
        }
        dispatch2::DispatchQueue::main().exec_async(move || {
            let Some(mtm) = nsh_platform_macos::objc2::MainThreadMarker::new() else { return };
            if let Ok(url) = share::parse(&url) {
                share::show(mtm, url);
            }
        });
        call.reply(Ok::<Value, String>(Value::Null));
    });

    // `app.permissionGuide {permission}`: a person's Allow or Fix for a permission on this Mac (permissions.rs): macOS's
    // own request where Mewla is not in the list and has not asked yet (its dialog then leads to System Settings), else
    // System Settings on the list; the panel beside it either way. Answers `{step, listed, guide}` once decided (the
    // request waits up to 2 s for macOS to list Mewla): step `asked` (macOS's dialog), `turn_on`, `add` or `granted`;
    // `guide`, this guide's id. Nothing is reset by it: only the panel's Reset Mewla's entry…, confirmed in its sheet.
    // `{guide: id}`: how that guide stands, `{state, dialog, settings}` (state waiting, shown, given, closed, replaced or
    // ended; macOS's dialog and System Settings' window on screen): the app stops watching a guide the person closed or
    // another replaced. `{given, guide}`: the daemon reads that grant as given, so that guide's panel closes (an older
    // app's `{given}` names no guide: the permission's). `{close: id}` closes that guide's panel; `{}` whatever is open.
    host.handle("app.permissionGuide", |call| {
        // Routed by permission_flow::route alone (tested there), the calls each answered here.
        let permission = match permission_flow::route(call.data()) {
            permission_flow::Call::Status(guide) => {
                call.reply(Ok::<Value, String>(permissions::status(guide)));
                return;
            }
            permission_flow::Call::Given(given, guide) => {
                dispatch2::DispatchQueue::main().exec_async(move || {
                    if let Some(mtm) = nsh_platform_macos::objc2::MainThreadMarker::new() {
                        permissions::given(mtm, given, guide);
                    }
                });
                call.reply(Ok::<Value, String>(Value::Null));
                return;
            }
            permission_flow::Call::Close(guide) => {
                dispatch2::DispatchQueue::main().exec_async(move || permissions::close(guide));
                call.reply(Ok::<Value, String>(Value::Null));
                return;
            }
            permission_flow::Call::Invalid(why) => {
                call.reply(Err::<Value, String>(format!("app.permissionGuide: {why}")));
                return;
            }
            permission_flow::Call::Ask(permission) => permission,
        };
        let Some(reply) = call.into_reply() else { return };
        let guide = permissions::next_id();
        permissions::begin(guide);
        std::thread::spawn(move || {
            let (step, listed) = permissions::decide(permission);
            dispatch2::DispatchQueue::main().exec_async(move || {
                if let Some(mtm) = nsh_platform_macos::objc2::MainThreadMarker::new() {
                    permissions::show(mtm, permission, step, guide);
                }
            });
            reply.reply(Ok::<Value, String>(json!({ "step": step.id(), "listed": listed.id(), "guide": guide })));
        });
    });

    // `app.stop`: Stop Mewla on this Mac… (the app quits after it): the release's LaunchAgent is unregistered; Mewla
    // Dev's daemon, the app's child, stops as the app quits.
    // Then Codex and Claude Code get their own settings back (agent::give_back).
    let stop_cli = config.cli.clone();
    host.handle("app.stop", move |call| {
        let Some(reply) = call.into_reply() else { return };
        let cli = stop_cli.clone();
        std::thread::spawn(move || {
            let result = if release { agent::unregister() } else { Ok("the daemon stops with the app".into()) };
            if let Ok(line) = &result {
                log::warn!("stop: {line}");
                if release {
                    log::warn!("stop: {}", agent::give_back(&cli));
                }
            }
            reply.reply(result.map(Value::String));
        });
    });

    let config = std::sync::Arc::new(config);
    if release {
        let config = config.clone();
        host.handle("app.setLAN", move |call| {
            let enabled = call.data().get("enabled").and_then(Value::as_bool);
            let Some(reply) = call.into_reply() else { return };
            let config = config.clone();
            std::thread::spawn(move || {
                let result = enabled.ok_or("expected a LAN setting".to_string())
                    .and_then(|on| config.set_lan(on)).map(|()| Value::Null);
                reply.reply(result);
            });
        });
    }
    // `files.save*` (downloads.rs): Download saves into ~/Downloads, the app streaming the bytes in. Off the engine's
    // thread: the first save waits on macOS's question about the Downloads folder.
    let saves = downloads::downloads_dir().map(|dir| std::sync::Arc::new(downloads::Saves::new(dir)));
    for name in ["files.saveOpen", "files.saveWrite", "files.saveFinish", "files.saveAbort"] {
        let saves = saves.clone();
        host.handle(name, move |call| {
            let name = call.name().to_owned();
            let data = call.data().clone();
            let Some(reply) = call.into_reply() else { return };
            let saves = saves.clone();
            std::thread::spawn(move || {
                let Some(saves) = saves else {
                    reply.reply(Err::<Value, String>("This Mac has no Downloads folder for Mewla (HOME is not set).".into()));
                    return;
                };
                let text = |key: &str| data.get(key).and_then(Value::as_str).unwrap_or_default().to_owned();
                let number = |key: &str| data.get(key).and_then(Value::as_u64).unwrap_or(0);
                let result = match name.as_str() {
                    "files.saveOpen" => {
                        let names: Vec<String> = data.get("names").and_then(Value::as_array).into_iter().flatten().filter_map(Value::as_str).map(str::to_owned).collect();
                        saves.open(&names, number("maxBytes"))
                    }
                    "files.saveWrite" => saves.write(&text("id"), &text("data")),
                    "files.saveFinish" => saves.finish(&text("id"), number("size")),
                    _ => {
                        saves.abort(&text("id"));
                        Ok(Value::Null)
                    }
                };
                reply.reply(result);
            });
        });
    }
    // Mewla Relay's pinned tunnels (link.rs), as the phone hosts carry them: a computer paired through Mewla Relay,
    // and the LAN or Tailscale address it announces, is reached only through one.
    let tunnels = std::sync::Arc::new(link::Tunnels::new(link::dial_by_name()));
    {
        let tunnels = tunnels.clone();
        host.handle("link.start", move |call| {
            let data = call.data();
            let text = |name: &str| data.get(name).and_then(Value::as_str).unwrap_or_default().to_owned();
            let (key, host_, pin, mode) = (text("key"), text("host"), text("pin"), text("mode"));
            let port = data.get("port").and_then(Value::as_u64).and_then(|p| u16::try_from(p).ok()).unwrap_or(0);
            let Some(reply) = call.into_reply() else { return };
            let tunnels = tunnels.clone();
            // It dials and handshakes: never on the engine's thread.
            std::thread::spawn(move || {
                reply.reply(tunnels.start(&key, &host_, port, &pin, &mode).map(|(port, rtt)| json!({ "port": port, "rttMs": rtt })));
            });
        });
    }
    {
        let tunnels = tunnels.clone();
        host.handle("link.stop", move |call| {
            let key = call.data().get("key").and_then(Value::as_str).unwrap_or_default().to_owned();
            tunnels.stop(&key);
            call.reply(Ok::<Value, String>(Value::Null));
        });
    }
    host.handle("link.stopAll", move |call| {
        tunnels.stop_all();
        call.reply(Ok::<Value, String>(Value::Null));
    });
    host.handle("link.events", |call| call.reply(Ok::<Value, String>(json!([]))));
    // `link.network {online}`: the Mac's network changed or it woke from sleep (link.rs `watch_network`).
    {
        let host = host.clone();
        link::watch_network(move |online| {
            let _ = host.send("link.network", json!({ "online": online }));
        });
    }

    // `app.configured` → bool: this launch's takeover and the daemon's registration are over (agent.rs), or `release`
    // is false; ui/mac/mac.ts registers the first run's login item only after it.
    host.handle("app.configured", move |call| {
        let Some(reply) = call.into_reply() else { return };
        std::thread::spawn(move || {
            let done = !release || agent::wait_configured(std::time::Duration::from_secs(300));
            reply.reply(Ok::<Value, String>(json!(done)));
        });
    });

    host.handle("app.pairing", move |call| {
        let Some(reply) = call.into_reply() else { return };
        let config = config.clone();
        // `mewla pair` waits for the daemon (up to a minute while it starts): off the engine's thread.
        // Why the daemon's job cannot start, when the takeover found that it cannot (agent.rs): This Mac says it
        // before "Mewla is not running" (ui/mac/local.ts), as `launch_problem`, or in place of `mewla pair`'s error.
        std::thread::spawn(move || {
            let pairing = daemon::pairing(&config);
            // Read after: the takeover may still be deciding while `mewla pair` waits.
            let problem = if release { agent::launch_problem() } else { None };
            reply.reply(match pairing {
                Ok(mut pairing) => {
                    if let (Some(problem), Some(fields)) = (problem, pairing.as_object_mut()) {
                        fields.insert("launch_problem".into(), problem.into());
                    }
                    Ok(pairing)
                }
                Err(err) => Err(problem.unwrap_or(err)),
            })
        });
    });
}

/// The pid of the app in front (this one when it is; 0 when none is).
#[cfg(target_os = "macos")]
fn front_app_pid() -> u32 {
    use nsh_platform_macos::objc2_app_kit::NSWorkspace;
    NSWorkspace::sharedWorkspace().frontmostApplication().map_or(0, |app| u32::try_from(app.processIdentifier()).unwrap_or(0))
}
#[cfg(not(target_os = "macos"))]
fn front_app_pid() -> u32 {
    0
}

/// This app gives the focus to the app `pid` (`app.deactivate`), on the main thread: it yields its activation to it
/// and asks it to come forward; with no such app it only deactivates.
#[cfg(target_os = "macos")]
fn give_focus_back(pid: u32) {
    use nsh_platform_macos::objc2::MainThreadMarker;
    use nsh_platform_macos::objc2_app_kit::{NSApplication, NSApplicationActivationOptions, NSRunningApplication};
    let Some(mtm) = MainThreadMarker::new() else { return };
    let app = NSApplication::sharedApplication(mtm);
    let target = i32::try_from(pid).ok().filter(|pid| *pid > 0).and_then(NSRunningApplication::runningApplicationWithProcessIdentifier);
    match target {
        Some(target) => {
            app.yieldActivationToApplication(&target);
            let came = target.activateFromApplication_options(&NSRunningApplication::currentApplication(), NSApplicationActivationOptions::empty());
            log::warn!("deactivate: the focus goes back to pid {pid}: {came}");
        }
        None => {
            app.deactivate();
            log::warn!("deactivate: no app to give the focus to (pid {pid}); deactivated");
        }
    }
}
#[cfg(not(target_os = "macos"))]
fn give_focus_back(_pid: u32) {}

/// The `app.relaunch` shell (`$0` the process to wait for, `$1` the app, `$2` what it held for its quit or ""): once
/// that process ended, it removes what was held and opens the app, in the background, its window hidden when `hidden`,
/// and giving the focus back to the app `inactive` names (by pid) as it shows (the window it replaces was not in use).
#[cfg_attr(not(target_os = "macos"), allow(dead_code))]
fn relaunch_script(hidden: bool, inactive: Option<u32>) -> String {
    let env = format!(
        "{}{}",
        if hidden { "--env MEWLA_APP_START_HIDDEN=1 ".to_string() } else { String::new() },
        inactive.map(|pid| format!("--env MEWLA_APP_START_INACTIVE={pid} ")).unwrap_or_default()
    );
    format!(
        "while kill -0 \"$0\" 2>/dev/null; do sleep 0.2; done; [ -n \"$2\" ] && rm -rf \"$2\"; exec /usr/bin/open -g {env}\"$1\""
    )
}

/// The CLI in this app (`Contents/Helpers/mewla`), run with `args` in place of this process: this executable started
/// directly with a command (instance.rs).
#[cfg(target_os = "macos")]
fn run_cli(args: Vec<std::ffi::OsString>) -> std::process::ExitCode {
    use std::os::unix::process::CommandExt as _;
    let Some(cli) = host::helper().filter(|cli| cli.is_file()) else {
        eprintln!("mewla: this is Mewla's app; its command line (Contents/Helpers/mewla) is missing");
        return std::process::ExitCode::from(78);
    };
    let err = std::process::Command::new(&cli).args(args).exec();
    eprintln!("mewla: {}: {err}", cli.display());
    std::process::ExitCode::from(126)
}

/// The app's `nsh` resources and its window's options, read as NSH's release runner reads them
/// (nsh-macos-app `setup`, NSH 0.11.0, Apache-2.0), with the app's data directory from `MEWLA_APP_DATA_DIR`.
#[cfg(target_os = "macos")]
fn setup() -> (std::path::PathBuf, nsh_platform_macos::AppOptions) {
    use nsh_platform_macos::{AppOptions, Appearance, AssetBase, Limits};

    let dir = std::env::current_exe()
        .and_then(|exe| exe.canonicalize())
        .ok()
        .and_then(|exe| Some(exe.parent()?.parent()?.join("Resources/nsh")))
        .unwrap_or_default();
    let mut options = AppOptions {
        asset_base: Some(AssetBase::Directory(dir.join("assets"))),
        limits: Limits::standalone(),
        login_item: true,
        ..AppOptions::default()
    };
    let info = std::fs::read_to_string(dir.join("app.json"))
        .ok()
        .and_then(|text| serde_json::from_str::<serde_json::Value>(&text).ok());
    let field = |key: &str| info.as_ref().and_then(|info| info.get(key)?.as_str().map(str::to_owned));
    if let Some(id) = field("id") {
        options.app_id = id;
    }
    options.data_dir = std::env::var_os("MEWLA_APP_DATA_DIR")
        .map(std::path::PathBuf::from)
        .or_else(|| field("dataDir").as_deref().and_then(nsh_engine::resolve_data_dir));
    if let Some(name) = field("name") {
        options.title = name;
    }
    match field("appearance").as_deref() {
        Some("light") => options.appearance = Appearance::Light,
        Some("dark") => options.appearance = Appearance::Dark,
        _ => {}
    }
    // The design's Brain frame (DESIGN-MAC.md `w-home`); `main` picks the first size (`first_size`).
    options.size = MAIN_SIZE;
    // ⌘W hides the window; the app (the Dock icon, the menu bar cat, the perch) keeps running until Quit.
    options.keep_alive_on_close = true;
    // Mewla Dev on a Mac someone is using: never the active app, so its windows come up without taking the keyboard
    // (NSApplicationActivationPolicyProhibited, as `nsh test --target macos` runs apps); the one run with no Dock icon.
    options.background = std::env::var("MEWLA_APP_BACKGROUND").as_deref() == Ok("1");
    // The release that moved to Mewla's own team: the old app's data, once, before the logger or NSH opens its own.
    let adopted = (options.data_dir.is_none() && options.app_id == RELEASE_ID)
        .then(nsh_engine::support_dir)
        .flatten()
        .map(|support| moved::adopt(&support, RELEASE_ID));
    install_logger(&options.app_id, options.data_dir.as_deref());
    match adopted {
        Some(Ok(true)) => log::warn!("moved: copied the data of {} to {RELEASE_ID}", moved::LEGACY_ID),
        Some(Err(err)) => log::warn!("moved: could not copy the data of {}: {err}", moved::LEGACY_ID),
        _ => {}
    }
    (dir, options)
}

#[cfg(target_os = "macos")]
fn install_logger(app_id: &str, data_dir: Option<&std::path::Path>) {
    let mut unified = nsh_platform_apple::unified_log::Options::default();
    unified.filtered = true;
    let unified = nsh_platform_apple::unified_log::logger(unified);
    let mut logging = nsh_engine::logging::LogOptions::default();
    logging.directory = match data_dir {
        Some(dir) => Some(dir.join("logs")),
        None => nsh_engine::logging::log_dir(app_id),
    };
    logging.output = Some(Box::new(move |r: &log::Record<'_>| unified.log(r)));
    nsh_engine::logging::install(logging);
}

/// The release's id (package.sh, scripts/lib/release_identity.py MAC_BUNDLE_ID): the app on Mewla's own team. Before
/// the move it was `com.daoleno.mewla` (daemon/macupdate/move.go); Mewla Dev is `com.daoleno.mewla.dev`.
#[cfg_attr(not(target_os = "macos"), allow(dead_code))]
const RELEASE_ID: &str = "ai.mewla";

/// The main window's default: the design's Brain frame, two panes (DESIGN-MAC.md `w-home`).
#[cfg_attr(not(target_os = "macos"), allow(dead_code))]
const MAIN_SIZE: (i32, i32) = (1280, 800);
/// The design's first-run window: one column, the waking cat, then ready (the gallery's m-waking, m-ready, m-noagent,
/// m-perm frames).
#[cfg_attr(not(target_os = "macos"), allow(dead_code))]
const FIRST_RUN_SIZE: (i32, i32) = (720, 560);

/// The main window's size before the person has one of their own: the first-run window on a Mac where Mewla's daemon
/// has never run (so there is no Session or Work for the left pane to hold), the main default where it has (its
/// state root holds its identity or Brain's database). Read from disk before the daemon is up, so an approximation: a
/// daemon that ran once and holds nothing still opens two panes.
#[cfg_attr(not(target_os = "macos"), allow(dead_code))]
fn first_size(state_root: &std::path::Path) -> (i32, i32) {
    let ran = ["identity.json", "brain/brain.db"].iter().any(|marker| state_root.join(marker).exists());
    if ran { MAIN_SIZE } else { FIRST_RUN_SIZE }
}

/// `<w>x<h>` in points.
#[cfg_attr(not(target_os = "macos"), allow(dead_code))]
fn parse_size(text: &str) -> Option<(i32, i32)> {
    let (w, h) = text.trim().split_once('x')?;
    let (w, h) = (w.trim().parse::<i32>().ok()?, h.trim().parse::<i32>().ok()?);
    (w >= 200 && h >= 200).then_some((w, h))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_new_mac_opens_the_first_run_window_and_one_that_ran_mewla_the_main_one() {
        let root = std::env::temp_dir().join(format!("mewla-first-size-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&root);
        assert_eq!(first_size(&root), FIRST_RUN_SIZE, "no state root at all");
        std::fs::create_dir_all(root.join("logs")).unwrap();
        assert_eq!(first_size(&root), FIRST_RUN_SIZE, "only the app's daemon log");
        std::fs::create_dir_all(root.join("brain")).unwrap();
        std::fs::write(root.join("brain/brain.db"), b"").unwrap();
        assert_eq!(first_size(&root), MAIN_SIZE, "Brain's database");
        std::fs::remove_dir_all(&root).unwrap();
    }

    #[test]
    fn a_relaunch_opens_the_app_once_this_process_ended_and_hidden_only_when_asked() {
        assert_eq!(
            relaunch_script(false, None),
            r#"while kill -0 "$0" 2>/dev/null; do sleep 0.2; done; [ -n "$2" ] && rm -rf "$2"; exec /usr/bin/open -g "$1""#
        );
        assert_eq!(
            relaunch_script(true, None),
            r#"while kill -0 "$0" 2>/dev/null; do sleep 0.2; done; [ -n "$2" ] && rm -rf "$2"; exec /usr/bin/open -g --env MEWLA_APP_START_HIDDEN=1 "$1""#
        );
        assert_eq!(
            relaunch_script(false, Some(321)),
            r#"while kill -0 "$0" 2>/dev/null; do sleep 0.2; done; [ -n "$2" ] && rm -rf "$2"; exec /usr/bin/open -g --env MEWLA_APP_START_INACTIVE=321 "$1""#
        );
    }

    #[test]
    fn the_relaunch_shell_waits_removes_what_was_held_and_then_opens() {
        // The script as the shell runs it, `open` swapped for a marker: nothing before the process ends.
        let dir = std::env::temp_dir().join(format!("mewla-relaunch-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(dir.join("held/held")).unwrap();
        let opened = dir.join("opened");
        let script = relaunch_script(true, None).replace("exec /usr/bin/open -g ", &format!("echo >{} ", opened.display()));
        let mut old = std::process::Command::new("/bin/sh").args(["-c", "sleep 0.6"]).spawn().unwrap();
        let mut shell = std::process::Command::new("/bin/sh")
            .args(["-c", &script, &old.id().to_string(), "/Applications/Mewla.app", &dir.join("held").to_string_lossy()])
            .spawn()
            .unwrap();
        std::thread::sleep(std::time::Duration::from_millis(250));
        assert!(!opened.exists() && dir.join("held").exists(), "acted while the process ran");
        old.wait().unwrap();
        assert!(shell.wait().unwrap().success());
        assert!(opened.exists() && !dir.join("held").exists());
        std::fs::remove_dir_all(&dir).unwrap();
    }

    #[test]
    fn a_forced_size_reads_w_by_h() {
        assert_eq!(parse_size("1280x800"), Some((1280, 800)));
        assert_eq!(parse_size(" 720 x 560 "), Some((720, 560)));
        assert_eq!(parse_size("1280"), None);
        assert_eq!(parse_size("0x0"), None);
    }
}

#[cfg(not(target_os = "macos"))]
fn main() {
    eprintln!("Mewla for Mac builds on macOS");
    std::process::exit(1);
}
