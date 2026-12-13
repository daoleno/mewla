//! Giving Mewla a macOS permission (Screen Recording, Accessibility) where the person can really give it.
//!
//! A person's Allow or Fix on this Mac comes here (`app.permissionGuide`), never as a bare System Settings: the step is
//! permission_flow.rs's. Mewla not in the list and not asked since it started: macOS's own request, made by this app
//! (the bundle macOS charges both permissions to, the daemon included: launchd runs it as this executable's child,
//! host.rs, and Mewla Dev as its own child, daemon.rs). macOS then lists Mewla and shows its dialog, whose Open System
//! Settings goes to the list; Mewla opens nothing beside it. In the list switched off, or asked already: System
//! Settings on the list. Either way a small panel sits beside System Settings' window, on the display it is on, saying
//! the one thing left: turn Mewla on, or drag Mewla's icon (this app's own bundle, `NSBundle.mainBundle`) into the
//! list; without a drag, Copy puts Mewla's location on the clipboard for + and ⇧⌘G. Where the list can show Mewla
//! switched on while it gives nothing (a row of another signature of Mewla), the panel offers to reset Mewla's entry:
//! a button the person presses, never done by itself.
//!
//! The panel follows System Settings' window (the window server's list: no permission needed for a window's frame),
//! closes when that window closes, and once macOS reports the grant (TCC's preflight, which tells a row switched off
//! from no row) closes, bringing Mewla back only from System Settings. Applying the grant in the daemon, by a restart
//! where macOS needs one, is the daemon's (`/agent-use` follow, grants.Manager).

use std::cell::RefCell;
use std::ffi::{CString, c_void};
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

use objc2::rc::Retained;
use objc2::runtime::{AnyObject, ProtocolObject};
use objc2::{AnyThread, DefinedClass, MainThreadMarker, MainThreadOnly, define_class, msg_send, sel};
use objc2_app_kit::{
    NSAccessibility, NSAccessibilityAnnouncementKey, NSAccessibilityAnnouncementRequestedNotification,
    NSAccessibilityPostNotificationWithUserInfo, NSAlert, NSAlertFirstButtonReturn, NSApplication, NSModalResponse, NSBackingStoreType, NSButton, NSControlSize, NSDragOperation,
    NSDraggingContext, NSDraggingItem, NSDraggingSession, NSDraggingSource, NSEvent, NSFont, NSImage, NSImageView, NSPanel,
    NSPasteboard, NSPasteboardTypeString, NSRunningApplication, NSScreen, NSTextAlignment, NSTextField, NSView,
    NSWindowStyleMask, NSWindowTitleVisibility, NSWorkspace,
};
use objc2_foundation::{NSArray, NSBundle, NSDictionary, NSNumber, NSObject, NSObjectProtocol, NSPoint, NSRect, NSSize, NSString, NSURL};

pub use crate::permission_flow::{GuideState, Listed, Permission, Step};
use crate::permission_flow::{self as flow, Rect};

// --- TCC and the window server -------------------------------------------------------------------------------------

unsafe extern "C" {
    fn dlopen(path: *const i8, mode: i32) -> *mut c_void;
    fn dlsym(handle: *mut c_void, symbol: *const i8) -> *mut c_void;
}

#[link(name = "CoreGraphics", kind = "framework")]
unsafe extern "C" {
    fn CGWindowListCopyWindowInfo(option: u32, relative_to: u32) -> *mut AnyObject;
    fn CGPreflightScreenCaptureAccess() -> bool;
    fn CGRequestScreenCaptureAccess() -> bool;
}

#[link(name = "ApplicationServices", kind = "framework")]
unsafe extern "C" {
    fn AXIsProcessTrusted() -> bool;
    fn AXIsProcessTrustedWithOptions(options: *const c_void) -> bool;
}

type Preflight = unsafe extern "C" fn(service: *const AnyObject, options: *const c_void) -> i32;

fn tcc_preflight() -> Option<Preflight> {
    static PREFLIGHT: std::sync::OnceLock<Option<usize>> = std::sync::OnceLock::new();
    let address = *PREFLIGHT.get_or_init(|| -> Option<usize> {
        let path = CString::new("/System/Library/PrivateFrameworks/TCC.framework/TCC").ok()?;
        let name = CString::new("TCCAccessPreflight").ok()?;
        // SAFETY: plain dlopen/dlsym of a system framework; RTLD_LAZY.
        let symbol = unsafe {
            let handle = dlopen(path.as_ptr(), 1);
            if handle.is_null() {
                return None;
            }
            dlsym(handle, name.as_ptr())
        };
        (!symbol.is_null()).then_some(symbol as usize)
    })
    .as_ref()?;
    // SAFETY: TCCAccessPreflight(CFStringRef service, CFDictionaryRef options) -> int.
    Some(unsafe { std::mem::transmute::<usize, Preflight>(address) })
}

/// TCC's own answer for this app: `None` where its preflight is not there.
fn exact(permission: Permission) -> Option<Listed> {
    let preflight = tcc_preflight()?;
    let service = NSString::from_str(permission.tcc_service());
    // SAFETY: an NSString is a CFString (toll-free bridged); no options.
    let answer = unsafe { preflight(Retained::as_ptr(&service).cast(), std::ptr::null()) };
    Some(match answer {
        0 => Listed::Granted,
        1 => Listed::Off,
        _ => Listed::Missing,
    })
}

/// Where this app stands in a permission's list (the daemon, this app's child, stands the same). Any thread.
pub fn listed(permission: Permission) -> Listed {
    if let Some(listed) = exact(permission) {
        return listed;
    }
    // SAFETY: plain calls without arguments.
    let granted = unsafe {
        match permission {
            Permission::ScreenRecording => CGPreflightScreenCaptureAccess(),
            Permission::Accessibility => AXIsProcessTrusted(),
        }
    };
    if granted { Listed::Granted } else { Listed::Missing }
}

/// When this app made macOS's request for each permission since it started (permission_flow `first_step`).
static ASKED: Mutex<[Option<Instant>; 2]> = Mutex::new([None, None]);
/// One decision at a time: two clicks at once must not both ask macOS.
static DECIDING: Mutex<()> = Mutex::new(());
/// Whether macOS's request made Mewla's row just now (missing before, off after): a new row only waits for its switch,
/// so the panel offers no Reset for it (permission_flow `offers_reset`).
static MADE: Mutex<[bool; 2]> = Mutex::new([false, false]);

fn made(permission: Permission) -> bool {
    MADE.lock().unwrap_or_else(|e| e.into_inner())[permission.index()]
}

fn asked_ago(permission: Permission) -> Option<Duration> {
    ASKED.lock().unwrap_or_else(|e| e.into_inner())[permission.index()].map(|at| at.elapsed())
}

/// macOS's own request, from this app: it lists Mewla (switched off) and shows macOS's dialog, once.
fn request(permission: Permission) {
    log::warn!("permission guide: asking macOS for {permission:?}");
    match permission {
        // SAFETY: a plain call; it returns at once, the dialog is macOS's.
        Permission::ScreenRecording => unsafe {
            CGRequestScreenCaptureAccess();
        },
        Permission::Accessibility => {
            let key = NSString::from_str("AXTrustedCheckOptionPrompt");
            let yes = NSNumber::new_bool(true);
            let options = NSDictionary::<NSString, NSNumber>::from_slices(&[&*key], &[&*yes]);
            // SAFETY: AXIsProcessTrustedWithOptions(CFDictionaryRef): an NSDictionary is a CFDictionary.
            unsafe { AXIsProcessTrustedWithOptions(Retained::as_ptr(&options).cast()) };
        }
    }
}

/// The step for a person's Allow or Fix, macOS's request made where it comes first; then where Mewla stands. Off the
/// main thread: after the request it waits up to 2 s for macOS to list Mewla.
pub fn decide(permission: Permission) -> (Step, Listed) {
    let _one = DECIDING.lock().unwrap_or_else(|e| e.into_inner());
    let start = listed(permission);
    let step = flow::first_step(start, asked_ago(permission), dialog_up());
    log::warn!("permission guide: {permission:?} from {start:?}: {step:?}");
    if step != Step::Ask {
        return (step, start);
    }
    ASKED.lock().unwrap_or_else(|e| e.into_inner())[permission.index()] = Some(Instant::now());
    request(permission);
    let deadline = Instant::now() + Duration::from_secs(2);
    let mut now = start;
    while Instant::now() < deadline {
        std::thread::sleep(Duration::from_millis(100));
        now = listed(permission);
        if now != Listed::Missing {
            break;
        }
    }
    if start == Listed::Missing && now == Listed::Off {
        MADE.lock().unwrap_or_else(|e| e.into_inner())[permission.index()] = true;
    }
    let step = flow::after_ask(now);
    log::warn!("permission guide: {permission:?} after macOS's request: {now:?}: {step:?}");
    (step, now)
}

/// Removes this app's own rows for the permission (`tccutil reset <service> <this bundle id>`: never a whole service,
/// never another app's), then asks macOS again, which lists Mewla afresh. Only from the panel's Reset button, which the
/// person presses (permission_flow `offers_reset`). Off the main thread.
pub fn reset_and_ask(permission: Permission) -> (Step, Listed) {
    let Some(id) = NSBundle::mainBundle().bundleIdentifier().map(|id| id.to_string()).filter(|id| !id.is_empty()) else {
        return (Step::Add, listed(permission));
    };
    let service = permission.tccutil_service();
    log::warn!("permission guide: the person resets {id}'s rows for {service}");
    let mut child = match std::process::Command::new("/usr/bin/tccutil")
        .args(["reset", service, &id])
        .stdout(std::process::Stdio::null())
        .stderr(std::process::Stdio::null())
        .spawn()
    {
        Ok(child) => child,
        Err(err) => {
            log::warn!("permission guide: tccutil: {err}");
            return (Step::Add, listed(permission));
        }
    };
    // At most 3 s (it answers in milliseconds).
    let deadline = Instant::now() + Duration::from_secs(3);
    loop {
        match child.try_wait() {
            Ok(Some(status)) => {
                log::warn!("permission guide: reset {id}'s rows for {service}: {status}");
                break;
            }
            Ok(None) if Instant::now() < deadline => std::thread::sleep(Duration::from_millis(20)),
            _ => {
                let _ = child.kill();
                let _ = child.wait();
                log::warn!("permission guide: tccutil did not answer in 3 s");
                break;
            }
        }
    }
    ASKED.lock().unwrap_or_else(|e| e.into_inner())[permission.index()] = None;
    MADE.lock().unwrap_or_else(|e| e.into_inner())[permission.index()] = false;
    decide(permission)
}

/// System Settings' main window, in the window server's coordinates, when it is on screen.
fn settings_window() -> Option<Rect> {
    let pids: Vec<i32> = NSRunningApplication::runningApplicationsWithBundleIdentifier(&NSString::from_str(SETTINGS_ID))
        .iter()
        .map(|app| app.processIdentifier())
        .collect();
    if pids.is_empty() {
        return None;
    }
    // On screen only, without desktop elements.
    const OPTIONS: u32 = (1 << 0) | (1 << 4);
    // SAFETY: a Copy function: the array is ours, toll-free bridged to NSArray of NSDictionary.
    let windows: Retained<NSArray<NSDictionary<NSString, AnyObject>>> = unsafe {
        let raw = CGWindowListCopyWindowInfo(OPTIONS, 0);
        Retained::from_raw(raw.cast())?
    };
    let number = |dict: &NSDictionary<NSString, AnyObject>, key: &str| -> Option<f64> {
        let value = dict.objectForKey(&NSString::from_str(key))?;
        value.downcast::<NSNumber>().ok().map(|n| n.doubleValue())
    };
    windows.iter().find_map(|window| {
        let pid = number(&window, "kCGWindowOwnerPID")? as i32;
        if !pids.contains(&pid) || number(&window, "kCGWindowLayer")? != 0.0 {
            return None;
        }
        let bounds = window.objectForKey(&NSString::from_str("kCGWindowBounds"))?;
        let bounds = bounds.downcast::<NSDictionary>().ok()?;
        // SAFETY: the bounds dictionary holds NSNumbers under X, Y, Width and Height.
        let bounds: &NSDictionary<NSString, AnyObject> = unsafe { &*(Retained::as_ptr(&bounds).cast()) };
        let rect = Rect::new(number(bounds, "X")?, number(bounds, "Y")?, number(bounds, "Width")?, number(bounds, "Height")?);
        (rect.width > 200.0 && rect.height > 200.0).then_some(rect)
    })
}

const SETTINGS_ID: &str = "com.apple.systempreferences";

/// Whether a dialog of macOS's own about a permission is on screen (permission_flow `DIALOG_OWNERS`).
fn dialog_up() -> bool {
    const OPTIONS: u32 = (1 << 0) | (1 << 4);
    // SAFETY: a Copy function: the array is ours, toll-free bridged to NSArray of NSDictionary.
    let Some(windows): Option<Retained<NSArray<NSDictionary<NSString, AnyObject>>>> =
        (unsafe { Retained::from_raw(CGWindowListCopyWindowInfo(OPTIONS, 0).cast()) })
    else {
        return false;
    };
    let key = NSString::from_str("kCGWindowOwnerName");
    windows.iter().any(|window| {
        window
            .objectForKey(&key)
            .and_then(|name| name.downcast::<NSString>().ok())
            .is_some_and(|name| flow::DIALOG_OWNERS.contains(&name.to_string().as_str()))
    })
}

fn rect(r: NSRect) -> Rect {
    Rect::new(r.origin.x, r.origin.y, r.size.width, r.size.height)
}

// --- The panel -----------------------------------------------------------------------------------------------------

/// What the draggable icon carries: this app's bundle.
struct DragIvars {
    bundle: Retained<NSURL>,
}

define_class!(
    // SAFETY: NSImageView may be subclassed; the overrides keep its contract.
    #[unsafe(super(NSImageView, objc2_app_kit::NSControl, NSView, objc2_app_kit::NSResponder, objc2_foundation::NSObject))]
    #[thread_kind = MainThreadOnly]
    #[name = "MewlaPermissionDragView"]
    #[ivars = DragIvars]
    struct DragView;

    impl DragView {
        #[unsafe(method(mouseDown:))]
        fn mouse_down(&self, event: &NSEvent) {
            self.begin_drag(event);
        }

        #[unsafe(method(acceptsFirstMouse:))]
        fn accepts_first_mouse(&self, _event: Option<&NSEvent>) -> bool {
            true
        }

        #[unsafe(method(mouseDownCanMoveWindow))]
        fn mouse_down_can_move_window(&self) -> bool {
            false
        }
    }

    unsafe impl NSObjectProtocol for DragView {}

    unsafe impl NSDraggingSource for DragView {
        #[unsafe(method(draggingSession:sourceOperationMaskForDraggingContext:))]
        fn source_operation_mask(&self, _session: &NSDraggingSession, _context: NSDraggingContext) -> NSDragOperation {
            NSDragOperation::Copy | NSDragOperation::Generic | NSDragOperation::Link
        }
    }
);

impl DragView {
    fn new(mtm: MainThreadMarker, frame: NSRect, bundle: Retained<NSURL>, icon: &NSImage) -> Retained<DragView> {
        let this = DragView::alloc(mtm).set_ivars(DragIvars { bundle });
        // SAFETY: NSImageView's designated initializer.
        let this: Retained<DragView> = unsafe { msg_send![super(this), initWithFrame: frame] };
        this.setImage(Some(icon));
        this
    }

    /// The app's bundle as a file the list takes, its icon under the pointer.
    fn begin_drag(&self, event: &NSEvent) {
        let url = &self.ivars().bundle;
        let item = NSDraggingItem::initWithPasteboardWriter(NSDraggingItem::alloc(), ProtocolObject::from_ref(&**url));
        if let Some(image) = self.image() {
            // SAFETY: an NSImage is a valid dragging image.
            unsafe { item.setDraggingFrame_contents(self.bounds(), Some(&*image as &AnyObject)) };
        }
        let items = NSArray::from_retained_slice(&[item]);
        self.beginDraggingSessionWithItems_event_source(&items, event, ProtocolObject::from_ref(self));
    }
}

define_class!(
    // SAFETY: a plain NSObject subclass, the target of the panel's buttons.
    #[unsafe(super(NSObject))]
    #[thread_kind = MainThreadOnly]
    #[name = "MewlaPermissionActions"]
    struct Actions;

    impl Actions {
        /// Copy: Mewla's location on the clipboard, for +'s file dialog (⇧⌘G, paste): the way in without a drag.
        #[unsafe(method(copyLocation:))]
        fn copy_location(&self, _sender: Option<&AnyObject>) {
            copy_location();
        }

        /// Reset Mewla's entry…: asks first (what it removes, what follows), then only on the person's Reset.
        #[unsafe(method(resetEntry:))]
        fn reset_entry(&self, _sender: Option<&AnyObject>) {
            reset_pressed();
        }

        /// Open System Settings: the panel's own, while System Settings is not on screen.
        #[unsafe(method(openSettings:))]
        fn open_settings(&self, _sender: Option<&AnyObject>) {
            open_settings_pressed();
        }

        /// Can't find Mewla? / Hide help.
        #[unsafe(method(toggleHelp:))]
        fn toggle_help(&self, _sender: Option<&AnyObject>) {
            toggle_help();
        }
    }

    unsafe impl NSObjectProtocol for Actions {}
);

impl Actions {
    fn new(mtm: MainThreadMarker) -> Retained<Actions> {
        let this = Actions::alloc(mtm).set_ivars(());
        // SAFETY: NSObject's init.
        unsafe { msg_send![super(this), init] }
    }
}

// --- Guides, by id, for the app watching them ----------------------------------------------------------------------

static GUIDE_SEQ: AtomicU64 = AtomicU64::new(0);

/// Every guide by id (permission_flow::Guides), read from any thread.
static GUIDES: Mutex<flow::Guides> = Mutex::new(flow::Guides::new());

fn guides() -> std::sync::MutexGuard<'static, flow::Guides> {
    GUIDES.lock().unwrap_or_else(|e| e.into_inner())
}

/// A new guide's id, for one Allow or Fix.
pub fn next_id() -> u64 {
    GUIDE_SEQ.fetch_add(1, Ordering::Relaxed) + 1
}

fn end_id(id: u64, state: GuideState) {
    guides().end(id, state);
}

/// How guide `id` stands, as the app reads it (`flow::status_reply`): its state, what is on screen, the panel's words.
pub fn status(id: u64) -> serde_json::Value {
    let (state, on) = guides().status(id);
    flow::status_reply(state, on)
}

/// Guide `id` is under way (deciding its step): it reads waiting from now on, before its panel is there.
pub fn begin(id: u64) {
    guides().begin(id);
}

// --- The panel -------------------------------------------------------------------------------------------------------

/// The panel open now, on the main thread.
struct Guide {
    id: u64,
    permission: Permission,
    name: String,
    panel: Retained<NSPanel>,
    icon: Retained<DragView>,
    title: Retained<NSTextField>,
    line: Retained<NSTextField>,
    open: Retained<NSButton>,
    help: Retained<NSButton>,
    copy: Retained<NSButton>,
    /// Under Copy: the way without a drag, or how Copy went (permission_flow::panel_text).
    note: Retained<NSTextField>,
    trouble: Retained<NSTextField>,
    reset: Retained<NSButton>,
    _actions: Retained<Actions>,
    alive: Arc<AtomicBool>,
    started: Instant,
    /// Ordered front: after macOS's request the panel waits for System Settings' window (its dialog opens it).
    shown: bool,
    /// When System Settings' window was last seen; None before it first is.
    seen: Option<Instant>,
    placed: Option<(f64, f64)>,
    /// The person moved the panel: it stays where they put it.
    pinned: bool,
    /// "Can't find Mewla?" open; None until the person opens or closes it (then `help_open` decides).
    help_open: Option<bool>,
    /// How the person's last Copy went (None before it).
    copied: Option<bool>,
    /// What the panel says now: where Mewla stands, Reset offered, help open, Copy (None before it first says anything).
    says: Option<(Listed, bool, bool, Option<bool>)>,
    /// The line it says now, for VoiceOver to say a change.
    said: String,
    /// A reset the person confirmed is under way.
    resetting: bool,
}

thread_local! {
    static GUIDE: RefCell<Option<Guide>> = const { RefCell::new(None) };
}

const WIDTH: f64 = 248.0;
/// The Escape key's virtual key code.
const ESCAPE: u16 = 53;
const ICON: f64 = 56.0;
/// How long the panel waits for a grant at most.
const LIMIT: Duration = Duration::from_secs(15 * 60);

/// The panel for a decided step (`decide`), as guide `id`. Main thread. The same permission's panel open already is kept
/// where it is and takes the new id (the old one reads replaced); another's is replaced. Opens System Settings itself
/// only where the step does: after macOS's request its dialog leads, and the panel comes up beside System Settings once
/// that window is there, or by itself once no dialog of macOS's is on screen.
pub fn show(mtm: MainThreadMarker, permission: Permission, step: Step, id: u64) {
    if !guides().may_show(id) {
        log::warn!("permission guide: {id} for {permission:?} decided after a later press; it shows nothing");
        return;
    }
    if step == Step::Granted {
        if open_for() == Some(permission) {
            close_as(GuideState::Given);
        }
        end_id(id, GuideState::Given);
        return;
    }
    if step.opens_settings()
        && let Some(url) = NSURL::URLWithString(&NSString::from_str(permission.settings_url()))
    {
        NSWorkspace::sharedWorkspace().openURL(&url);
    }
    if open_for() == Some(permission) {
        let state = if step.opens_settings() { GuideState::Shown } else { GuideState::Waiting };
        GUIDE.with(|cell| {
            if let Some(guide) = cell.borrow_mut().as_mut() {
                if guide.id != id {
                    end_id(guide.id, GuideState::Replaced);
                }
                guide.id = id;
                guide.started = Instant::now();
                guide.seen = None;
                guide.resetting = false;
                let shown = guide.shown;
                set_live(id, if shown { GuideState::Shown } else { state });
                say(guide, listed(permission));
            }
        });
        return;
    }
    close_as(GuideState::Replaced);
    let bundle = NSBundle::mainBundle();
    let bundle_url = bundle.bundleURL();
    let name = bundle
        .objectForInfoDictionaryKey(&NSString::from_str("CFBundleName"))
        .and_then(|value| value.downcast::<NSString>().ok())
        .map(|name| name.to_string())
        .unwrap_or_else(|| "Mewla".into());
    log::warn!("permission guide: panel {id} for {permission:?} ({step:?})");

    let style = NSWindowStyleMask::Titled
        | NSWindowStyleMask::Closable
        | NSWindowStyleMask::NonactivatingPanel
        | NSWindowStyleMask::FullSizeContentView
        | NSWindowStyleMask::UtilityWindow;
    // SAFETY: NSPanel's designated initializer; the panel is kept (released_when_closed off) until replaced.
    let panel = unsafe {
        let panel = NSPanel::initWithContentRect_styleMask_backing_defer(
            NSPanel::alloc(mtm),
            NSRect::new(NSPoint::new(0.0, 0.0), NSSize::new(WIDTH, 200.0)),
            style,
            NSBackingStoreType::Buffered,
            false,
        );
        panel.setReleasedWhenClosed(false);
        panel
    };
    panel.setFloatingPanel(true);
    panel.setHidesOnDeactivate(false);
    // Key when clicked (its buttons then take the keyboard), never on its own: it does not take focus from System
    // Settings, nor activate Mewla (a nonactivating panel). Movable by its background; the close button ends it.
    panel.setBecomesKeyOnlyIfNeeded(false);
    panel.setTitleVisibility(NSWindowTitleVisibility::Hidden);
    panel.setTitlebarAppearsTransparent(true);
    panel.setMovableByWindowBackground(true);
    // Tab follows the controls as shown (permission_flow::panel_order), not the order they were made.
    panel.setAutorecalculatesKeyViewLoop(true);
    panel.setTitle(&NSString::from_str(&name));

    let content = panel.contentView().expect("a panel has a content view");
    let image = NSWorkspace::sharedWorkspace().iconForFile(&bundle_url.path().unwrap_or_else(|| NSString::from_str("")));
    let icon = DragView::new(mtm, NSRect::new(NSPoint::new(0.0, 0.0), NSSize::new(ICON, ICON)), bundle_url.clone(), &image);
    icon.setAccessibilityLabel(Some(&NSString::from_str(&format!("{name}, drag into the list"))));
    content.addSubview(&icon);

    let label = |text: &str, size: f64, bold: bool, wrap: bool| {
        let text = NSString::from_str(text);
        let field = if wrap { NSTextField::wrappingLabelWithString(&text, mtm) } else { NSTextField::labelWithString(&text, mtm) };
        // SAFETY: the system font at a size and weight.
        let font = unsafe {
            if bold {
                NSFont::systemFontOfSize_weight(size, objc2_app_kit::NSFontWeightSemibold)
            } else {
                NSFont::systemFontOfSize(size)
            }
        };
        field.setFont(Some(&font));
        field.setAlignment(NSTextAlignment::Center);
        content.addSubview(&field);
        field
    };
    let title = label(&name, 11.0, false, false);
    let line = label("", 13.0, true, true);
    let note = label("", 11.0, false, true);
    let trouble = label(&format!("{name} switched on but still not allowed?"), 11.0, false, true);
    let actions = Actions::new(mtm);
    let button = |text: &str, action| {
        // SAFETY: the target outlives the button (kept in Guide); the selector is one of Actions' methods.
        let button = unsafe { NSButton::buttonWithTitle_target_action(&NSString::from_str(text), Some(&actions), Some(action), mtm) };
        button.setControlSize(NSControlSize::Small);
        content.addSubview(&button);
        button
    };
    // Always there: System Settings may be open on another page (the window alone does not say which).
    let open = button("Open the list in System Settings", sel!(openSettings:));
    let help = button(&format!("Can't find {name}?"), sel!(toggleHelp:));
    let copy = button(&format!("Copy {name}'s location"), sel!(copyLocation:));
    let reset = button(&format!("Reset {name}'s entry…"), sel!(resetEntry:));
    reset.setAccessibilityHelp(Some(&NSString::from_str(&format!(
        "Asks first. Removes {name}'s own entry from this list only; then turn {name} on if macOS lists it again, or add it from this panel"
    ))));

    // Before System Settings' window is known: the right edge of the main screen.
    if let Some(screen) = NSScreen::mainScreen(mtm).map(|s| s.visibleFrame()) {
        panel.setFrameOrigin(NSPoint::new(
            screen.origin.x + screen.size.width - WIDTH - 24.0,
            screen.origin.y + screen.size.height - 240.0 - 80.0,
        ));
    }
    let opens = step.opens_settings();
    let alive = Arc::new(AtomicBool::new(true));
    let mut guide = Guide {
        id,
        permission,
        name,
        panel,
        icon,
        title,
        line,
        open,
        help,
        copy,
        note,
        trouble,
        reset,
        _actions: actions,
        alive: alive.clone(),
        started: Instant::now(),
        shown: false,
        seen: None,
        placed: None,
        pinned: false,
        help_open: None,
        copied: None,
        says: None,
        said: String::new(),
        resetting: false,
    };
    say(&mut guide, listed(permission));
    if opens {
        guide.panel.orderFrontRegardless();
        guide.shown = true;
    }
    set_live(id, if opens { GuideState::Shown } else { GuideState::Waiting });
    GUIDE.with(|cell| *cell.borrow_mut() = Some(guide));
    // Four times a second, on the main thread, until the panel closes.
    std::thread::spawn(move || {
        while alive.load(Ordering::Relaxed) {
            std::thread::sleep(Duration::from_millis(250));
            dispatch2::DispatchQueue::main().exec_async(tick);
        }
    });
}

fn set_live(id: u64, state: GuideState) {
    guides().set(id, state, None);
}

/// The panel's words and controls for where Mewla stands, laid out bottom up at the heights their words take (nothing
/// cut off at its width); the panel keeps its top where it was. VoiceOver says a change of its line, the words shown.
fn say(guide: &mut Guide, listed: Listed) {
    let asked = asked_ago(guide.permission).is_some();
    let reset = flow::offers_reset(guide.permission, listed, asked, made(guide.permission)) && !guide.resetting;
    let help = guide.help_open.unwrap_or_else(|| flow::help_open(listed));
    let key = (listed, reset, help, guide.copied);
    if guide.says == Some(key) {
        return;
    }
    let first = guide.says.is_none();
    guide.says = Some(key);
    let text = flow::panel_text(&guide.name, guide.permission, listed, help, guide.copied);
    guide.line.setStringValue(&NSString::from_str(&text.line));
    guide.note.setStringValue(&NSString::from_str(&text.note));
    guide.help.setTitle(&NSString::from_str(&if help { "Hide help".to_string() } else { format!("Can't find {}?", guide.name) }));
    guide.copy.setHidden(!help);
    guide.note.setHidden(!help || text.note.is_empty());
    guide.trouble.setHidden(!help || !reset);
    guide.reset.setHidden(!help || !reset);

    const MARGIN: f64 = 12.0;
    let inner = WIDTH - 2.0 * MARGIN;
    let at = |view: &NSView, y: f64, height: f64| view.setFrame(NSRect::new(NSPoint::new(MARGIN, y), NSSize::new(inner, height)));
    // A label's height at the panel's width, all of its words.
    let tall = |field: &NSTextField| {
        field.setPreferredMaxLayoutWidth(inner);
        field.sizeThatFits(NSSize::new(inner, 10_000.0)).height.ceil()
    };
    // Top to bottom as permission_flow::panel_order has it (the ways in first, the quiet ones last), laid out bottom up.
    let order = flow::panel_order(help, reset, !text.note.is_empty());
    guide.open.setBordered(!flow::quiet(flow::Control::Open, help));
    guide.help.setBordered(!flow::quiet(flow::Control::Help, help));
    let view = |control: flow::Control| -> &NSView {
        match control {
            flow::Control::Line => &guide.line,
            flow::Control::Copy => &guide.copy,
            flow::Control::Note => &guide.note,
            flow::Control::Trouble => &guide.trouble,
            flow::Control::Reset => &guide.reset,
            flow::Control::Help => &guide.help,
            flow::Control::Open => &guide.open,
        }
    };
    let mut y = MARGIN;
    for (i, control) in order.iter().enumerate().rev() {
        let height = match control {
            flow::Control::Line => tall(&guide.line),
            flow::Control::Note => tall(&guide.note),
            flow::Control::Trouble => tall(&guide.trouble),
            _ => 22.0,
        };
        at(view(*control), y, height);
        // Close under what it belongs to (Copy's note, Reset's question), apart from the next group otherwise.
        let gap = match (order.get(i.wrapping_sub(1)), control) {
            (_, flow::Control::Line) => 0.0,
            (Some(flow::Control::Copy), flow::Control::Note) | (Some(flow::Control::Trouble), flow::Control::Reset) => 2.0,
            _ => 6.0,
        };
        y += height + gap;
    }
    // Accessibility (VoiceOver, Full Keyboard Access) reads the panel in its subviews' order: the order shown. The
    // button that had the keyboard keeps it.
    if let Some(content) = guide.panel.contentView() {
        let focused = guide.panel.firstResponder();
        let icon: &NSView = &guide.icon;
        let title: &NSView = &guide.title;
        let mut views = vec![icon, title];
        views.extend(order.iter().map(|control| view(*control)));
        for control in [flow::Control::Copy, flow::Control::Note, flow::Control::Trouble, flow::Control::Reset] {
            if !order.contains(&control) {
                views.push(view(control));
            }
        }
        for v in views {
            content.addSubview(v);
        }
        if let Some(focused) = focused {
            guide.panel.makeFirstResponder(Some(&focused));
        }
    }
    at(&guide.title, y, 16.0);
    y += 16.0 + 2.0;
    guide.icon.setFrame(NSRect::new(NSPoint::new((WIDTH - ICON) / 2.0, y), NSSize::new(ICON, ICON)));
    y += ICON + 28.0;
    let old = guide.panel.frame();
    guide.panel.setContentSize(NSSize::new(WIDTH, y));
    let new = guide.panel.frame();
    let origin = NSPoint::new(old.origin.x, old.origin.y + old.size.height - new.size.height);
    guide.panel.setFrameOrigin(origin);
    if guide.pinned {
        // Where the person put it, its top kept: the new place is theirs.
        guide.placed = Some((origin.x, origin.y));
    } else {
        guide.placed = None;
    }
    let changed = text.line != guide.said;
    guide.said = text.line.clone();
    if !first && changed {
        announce(&guide.panel, &text.line);
    }
}

/// VoiceOver says a change of the panel's words.
fn announce(panel: &NSPanel, text: &str) {
    let text = NSString::from_str(text);
    // SAFETY: the key is NSAccessibilityAnnouncementKey, whose value is a string.
    unsafe {
        let info = NSDictionary::<objc2_app_kit::NSAccessibilityNotificationUserInfoKey, AnyObject>::from_slices(
            &[NSAccessibilityAnnouncementKey],
            &[&*text as &AnyObject],
        );
        NSAccessibilityPostNotificationWithUserInfo(panel, NSAccessibilityAnnouncementRequestedNotification, Some(&info));
    }
}

fn toggle_help() {
    GUIDE.with(|cell| {
        if let Some(guide) = cell.borrow_mut().as_mut() {
            let listed = guide.says.map(|said| said.0).unwrap_or(Listed::Missing);
            let open = !guide.help_open.unwrap_or_else(|| flow::help_open(listed));
            guide.help_open = Some(open);
            log::warn!("permission guide: help {}", if open { "opened" } else { "closed" });
            say(guide, listed);
        }
    });
}

/// Copy: this running app's own location on the clipboard, read back to say whether it took. The path is not logged.
fn copy_location() {
    let path = NSBundle::mainBundle().bundlePath();
    let board = NSPasteboard::generalPasteboard();
    board.clearContents();
    // SAFETY: a string for the string type.
    let wrote = unsafe { board.setString_forType(&path, NSPasteboardTypeString) };
    // SAFETY: reading the string type back.
    let back = unsafe { board.stringForType(NSPasteboardTypeString) };
    let ok = wrote && back.is_some_and(|back| back.to_string() == path.to_string());
    log::warn!("permission guide: copied this app's location (read back the same: {ok})");
    GUIDE.with(|cell| {
        if let Some(guide) = cell.borrow_mut().as_mut() {
            guide.copied = Some(ok);
            guide.says = None;
            let listed = listed(guide.permission);
            say(guide, listed);
            // Said as shown: how Copy went, then the next step.
            let text = flow::panel_text(&guide.name, guide.permission, listed, true, Some(ok));
            announce(&guide.panel, &format!("{} {}", text.note, text.line));
        }
    });
}

fn open_settings_pressed() {
    let Some(permission) = open_for() else { return };
    log::warn!("permission guide: the person opens System Settings for {permission:?}");
    if let Some(url) = NSURL::URLWithString(&NSString::from_str(permission.settings_url())) {
        NSWorkspace::sharedWorkspace().openURL(&url);
    }
}

/// Reset Mewla's entry…: a sheet on the panel says what it removes and what follows; only its Reset resets.
fn reset_pressed() {
    let Some(mtm) = MainThreadMarker::new() else { return };
    let Some((permission, name, panel)) =
        GUIDE.with(|cell| cell.borrow().as_ref().map(|g| (g.permission, g.name.clone(), g.panel.clone())))
    else {
        return;
    };
    let id = NSBundle::mainBundle().bundleIdentifier().map(|id| id.to_string()).unwrap_or_default();
    let (title, body) = flow::reset_confirm(&name, permission, &id);
    let alert = NSAlert::new(mtm);
    alert.setMessageText(&NSString::from_str(&title));
    alert.setInformativeText(&NSString::from_str(&body));
    // Return cancels (Cancel is the default button) and so does Escape (below): a reset is only ever the person's click
    // on Reset, which has no key.
    let reset = alert.addButtonWithTitle(&NSString::from_str("Reset"));
    reset.setHasDestructiveAction(true);
    reset.setKeyEquivalent(&NSString::from_str(""));
    let cancel = alert.addButtonWithTitle(&NSString::from_str("Cancel"));
    cancel.setKeyEquivalent(&NSString::from_str("\r"));
    log::warn!("permission guide: Reset asks first for {permission:?}");
    // Escape on the sheet: Cancel (a button holds one key, and Cancel's is Return). Watched while the sheet is up.
    let sheet = alert.window();
    let parent = panel.clone();
    let escape = block2::RcBlock::new(move |event: std::ptr::NonNull<NSEvent>| -> *mut NSEvent {
        // SAFETY: AppKit hands the monitor a valid event.
        let key = unsafe { event.as_ref() };
        if key.keyCode() == ESCAPE && key.window(mtm).is_some_and(|window| *window == *sheet) {
            log::warn!("permission guide: Escape on Reset's sheet");
            parent.endSheet_returnCode(&sheet, objc2_app_kit::NSAlertSecondButtonReturn);
            return std::ptr::null_mut();
        }
        event.as_ptr()
    });
    // SAFETY: the handler returns the event it was given, or null when it took it.
    let monitor = unsafe { NSEvent::addLocalMonitorForEventsMatchingMask_handler(objc2_app_kit::NSEventMask::KeyDown, &escape) };
    let handler = block2::RcBlock::new(move |response: NSModalResponse| {
        if let Some(monitor) = monitor.as_ref() {
            // SAFETY: the monitor addLocalMonitor returned.
            unsafe { NSEvent::removeMonitor(monitor) };
        }
        if response != NSAlertFirstButtonReturn {
            log::warn!("permission guide: the person cancelled Reset for {permission:?}");
            return;
        }
        confirmed_reset(permission);
    });
    // The panel takes the keyboard (without bringing Mewla forward: it is a nonactivating panel), so Return and Escape
    // reach the sheet however Reset… was pressed (a click, the keyboard, VoiceOver).
    panel.makeKeyWindow();
    alert.beginSheetModalForWindow_completionHandler(&panel, Some(&handler));
    log::warn!("permission guide: Reset's sheet is up; the panel is key: {}", panel.isKeyWindow());
}

fn confirmed_reset(permission: Permission) {
    let Some(id) = GUIDE.with(|cell| {
        let mut cell = cell.borrow_mut();
        let guide = cell.as_mut()?;
        guide.resetting = true;
        guide.reset.setEnabled(false);
        Some(guide.id)
    }) else {
        return;
    };
    std::thread::spawn(move || {
        let (step, _) = reset_and_ask(permission);
        dispatch2::DispatchQueue::main().exec_async(move || {
            let Some(mtm) = MainThreadMarker::new() else { return };
            GUIDE.with(|cell| {
                if let Some(guide) = cell.borrow_mut().as_mut() {
                    guide.resetting = false;
                    guide.reset.setEnabled(true);
                    guide.says = None;
                }
            });
            // The same guide goes on (the app watching it keeps its id): the panel says the new line.
            show(mtm, permission, step, id);
        });
    });
}

/// Closes the panel open now, if any, its guide ending `state`. Main thread.
fn close_as(state: GuideState) {
    GUIDE.with(|guide| {
        if let Some(guide) = guide.borrow_mut().take() {
            guide.alive.store(false, Ordering::Relaxed);
            guide.panel.orderOut(None);
            end_id(guide.id, state);
            log::warn!("permission guide: panel {} {}", guide.id, state.id());
        }
    });
}

/// Closes the panel open now for the app (another computer now, or the app is done with it): guide `guide`'s only, where
/// the app names one (an older app names none: whatever is open). Main thread.
pub fn close(guide: Option<u64>) {
    let open = GUIDE.with(|cell| cell.borrow().as_ref().map(|g| g.id));
    if flow::close_applies(open, guide) {
        close_as(GuideState::Closed);
    } else if open.is_some() {
        log::warn!("permission guide: a close for guide {guide:?} leaves panel {open:?} open");
    }
}

/// The permission the panel open now asks for.
pub fn open_for() -> Option<Permission> {
    GUIDE.with(|guide| guide.borrow().as_ref().map(|g| g.permission))
}

/// The grant counts (the daemon's reading, from a fresh process): the panel asking for it closes. Mewla comes to the
/// front only from System Settings, where the person just gave it: from any other app it stays where it is. This app's
/// own reading (`tick`) can lag behind: TCC may answer a running process from what it cached.
pub fn given(mtm: MainThreadMarker, permission: Permission, guide: Option<u64>) {
    let open = GUIDE.with(|cell| cell.borrow().as_ref().map(|g| (g.permission, g.id)));
    if !flow::given_applies(open, permission, guide) {
        if open.is_some() {
            log::warn!("permission guide: given for guide {guide:?} leaves panel {open:?} as it is");
        }
        return;
    }
    close_as(GuideState::Given);
    let front = NSWorkspace::sharedWorkspace().frontmostApplication().and_then(|app| app.bundleIdentifier()).map(|id| id.to_string());
    let back = front.as_deref() == Some(SETTINGS_ID);
    log::warn!("permission guide: {permission:?} given; {}", if back { "back to Mewla" } else { "Mewla stays behind" });
    if back {
        #[allow(deprecated)]
        NSApplication::sharedApplication(mtm).activateIgnoringOtherApps(true);
    }
}

fn tick() {
    let Some(mtm) = MainThreadMarker::new() else { return };
    enum Next {
        Stay,
        Close(GuideState),
        Granted,
    }
    let next = GUIDE.with(|cell| {
        let mut cell = cell.borrow_mut();
        let Some(guide) = cell.as_mut() else { return Next::Stay };
        if !guide.alive.load(Ordering::Relaxed) {
            return Next::Stay;
        }
        // Closed with its close button: the person ended it.
        if guide.shown && !guide.panel.isVisible() {
            return Next::Close(GuideState::Closed);
        }
        let now = listed(guide.permission);
        if now == Listed::Granted {
            return Next::Granted;
        }
        if guide.started.elapsed() > LIMIT {
            return Next::Close(GuideState::Ended);
        }
        let window = settings_window();
        let dialog = dialog_up();
        // What the panel says (its help as `say` shows it), for the app's line to say the same.
        let help = now != Listed::Granted && guide.help_open.unwrap_or_else(|| flow::help_open(now));
        let on = flow::OnScreen { dialog, settings: window.is_some(), listed: Some(now), help };
        guides().set(guide.id, if guide.shown { GuideState::Shown } else { GuideState::Waiting }, Some(on));
        say(guide, now);
        // The person moved it: it stays where they put it from now on.
        if let Some(placed) = guide.placed
            && !guide.pinned
        {
            let frame = guide.panel.frame();
            if flow::moved_by_person(placed, (frame.origin.x, frame.origin.y)) {
                log::warn!("permission guide: the person moved the panel; it stays there");
                guide.pinned = true;
            }
        }
        match window {
            Some(window) => {
                guide.seen = Some(Instant::now());
                if !guide.pinned {
                    let screens: Vec<Rect> = NSScreen::screens(mtm).iter().map(|s| rect(s.visibleFrame())).collect();
                    let main_height = NSScreen::screens(mtm).firstObject().map(|s| s.frame().size.height).unwrap_or(0.0);
                    let window = flow::cocoa_rect(window, main_height);
                    let screen = flow::screen_of(window, &screens).unwrap_or(window);
                    let size = guide.panel.frame().size;
                    let at = flow::place_beside(window, (size.width, size.height), screen);
                    if guide.placed.is_none_or(|p| (p.0 - at.0).abs() > 0.5 || (p.1 - at.1).abs() > 0.5) {
                        guide.panel.setFrameOrigin(NSPoint::new(at.0, at.1));
                        guide.placed = Some(at);
                    }
                }
                if !guide.shown && !dialog {
                    // macOS's dialog opened System Settings: the panel comes up beside it, without taking focus.
                    guide.panel.orderFrontRegardless();
                    guide.shown = true;
                }
                Next::Stay
            }
            // System Settings closed (or gone to another Space) for two seconds after it was there.
            None if guide.seen.is_some_and(|seen| seen.elapsed() > Duration::from_secs(2)) => Next::Close(GuideState::Ended),
            // After macOS's request, no System Settings yet and no dialog of macOS's on screen: the panel comes up by
            // itself where it stands, with its own Open System Settings; nothing opens by itself.
            None if !guide.shown && flow::asked_shows_panel(guide.started.elapsed(), guide.seen.is_some(), dialog) => {
                log::warn!("permission guide: no System Settings and no dialog after macOS's request; the panel comes up");
                guide.panel.orderFrontRegardless();
                guide.shown = true;
                guide.placed = Some((guide.panel.frame().origin.x, guide.panel.frame().origin.y));
                Next::Stay
            }
            None => Next::Stay,
        }
    });
    match next {
        Next::Stay => {}
        Next::Close(state) => close_as(state),
        Next::Granted => {
            if let Some(permission) = open_for() {
                given(mtm, permission, None);
            }
        }
    }
}
