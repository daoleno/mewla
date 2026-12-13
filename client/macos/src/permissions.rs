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
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

use objc2::rc::Retained;
use objc2::runtime::{AnyObject, ProtocolObject};
use objc2::{AnyThread, DefinedClass, MainThreadMarker, MainThreadOnly, define_class, msg_send, sel};
use objc2_app_kit::{
    NSAccessibility, NSAccessibilityAnnouncementKey, NSAccessibilityAnnouncementRequestedNotification,
    NSAccessibilityPostNotificationWithUserInfo, NSApplication, NSBackingStoreType, NSButton, NSControlSize, NSDragOperation,
    NSDraggingContext, NSDraggingItem, NSDraggingSession, NSDraggingSource, NSEvent, NSFont, NSImage, NSImageView, NSPanel,
    NSPasteboard, NSPasteboardTypeString, NSRunningApplication, NSScreen, NSTextAlignment, NSTextField, NSView,
    NSWindowStyleMask, NSWindowTitleVisibility, NSWorkspace,
};
use objc2_foundation::{NSArray, NSBundle, NSDictionary, NSNumber, NSObject, NSObjectProtocol, NSPoint, NSRect, NSSize, NSString, NSURL};

pub use crate::permission_flow::{Listed, Permission, Step};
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

        /// Reset Mewla's entry: the person's own press (permission_flow `offers_reset`).
        #[unsafe(method(resetEntry:))]
        fn reset_entry(&self, _sender: Option<&AnyObject>) {
            reset_pressed();
        }

        /// Open System Settings: the panel's own, while System Settings is not on screen (no dialog from macOS, or it
        /// was dismissed, or System Settings was closed).
        #[unsafe(method(openSettings:))]
        fn open_settings(&self, _sender: Option<&AnyObject>) {
            open_settings_pressed();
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

/// The panel open now, on the main thread.
struct Guide {
    permission: Permission,
    name: String,
    panel: Retained<NSPanel>,
    icon: Retained<DragView>,
    title: Retained<NSTextField>,
    line: Retained<NSTextField>,
    copy: Retained<NSButton>,
    hint: Retained<NSTextField>,
    reset: Retained<NSButton>,
    open: Retained<NSButton>,
    _actions: Retained<Actions>,
    alive: Arc<AtomicBool>,
    started: Instant,
    /// Ordered front: after macOS's request the panel waits for System Settings' window (its dialog opens it).
    shown: bool,
    /// When System Settings' window was last seen; None before it first is.
    seen: Option<Instant>,
    placed: Option<(f64, f64)>,
    /// System Settings' window is on screen now.
    settings_now: bool,
    /// What the panel says now: where Mewla stands, Reset offered, Open System Settings shown (None before it first
    /// says anything).
    says: Option<(Listed, bool, bool)>,
    /// A reset the person pressed is under way.
    resetting: bool,
}

thread_local! {
    static GUIDE: RefCell<Option<Guide>> = const { RefCell::new(None) };
}

const WIDTH: f64 = 280.0;
const ICON: f64 = 64.0;
/// How long the panel waits for a grant at most.
const LIMIT: Duration = Duration::from_secs(15 * 60);
const HINT: &str = "No drag? Copy, then + under the list, ⇧⌘G, paste, Return.";
const COPIED: &str = "Copied. Now + under the list, ⇧⌘G, ⌘V, Return.";

/// The panel for a decided step (`decide`). Main thread. The same permission's panel open already is kept where it is
/// and says the step's line; another's is replaced. Opens System Settings itself only where the step does: after
/// macOS's request its dialog leads, and the panel comes up beside System Settings once that window is there.
pub fn show(mtm: MainThreadMarker, permission: Permission, step: Step) {
    if step == Step::Granted {
        if open_for() == Some(permission) {
            close();
        }
        return;
    }
    if step.opens_settings()
        && let Some(url) = NSURL::URLWithString(&NSString::from_str(permission.settings_url()))
    {
        NSWorkspace::sharedWorkspace().openURL(&url);
    }
    if open_for() == Some(permission) {
        GUIDE.with(|cell| {
            if let Some(guide) = cell.borrow_mut().as_mut() {
                guide.started = Instant::now();
                guide.seen = None;
                guide.resetting = false;
                say(guide, listed(permission));
            }
        });
        return;
    }
    close();
    let bundle = NSBundle::mainBundle();
    let bundle_url = bundle.bundleURL();
    let name = bundle
        .objectForInfoDictionaryKey(&NSString::from_str("CFBundleName"))
        .and_then(|value| value.downcast::<NSString>().ok())
        .map(|name| name.to_string())
        .unwrap_or_else(|| "Mewla".into());
    log::warn!("permission guide: panel for {permission:?} ({step:?}, {})", bundle_url.path().map(|p| p.to_string()).unwrap_or_default());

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
    // Settings, nor activate Mewla (a nonactivating panel).
    panel.setBecomesKeyOnlyIfNeeded(false);
    panel.setTitleVisibility(NSWindowTitleVisibility::Hidden);
    panel.setTitlebarAppearsTransparent(true);
    panel.setMovableByWindowBackground(true);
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
    let hint = label(HINT, 11.0, false, true);
    let actions = Actions::new(mtm);
    let button = |text: &str, action| {
        // SAFETY: the target outlives the button (kept in Guide); the selector is one of Actions' methods.
        let button = unsafe { NSButton::buttonWithTitle_target_action(&NSString::from_str(text), Some(&actions), Some(action), mtm) };
        button.setControlSize(NSControlSize::Small);
        content.addSubview(&button);
        button
    };
    let copy = button(&format!("Copy {name}'s location"), sel!(copyLocation:));
    let reset = button(&format!("Reset {name}'s entry"), sel!(resetEntry:));
    let open = button("Open System Settings", sel!(openSettings:));
    reset.setToolTip(Some(&NSString::from_str(&format!(
        "For {name} switched on in the list that still is not allowed: removes {name}'s own entry, then macOS lists it again"
    ))));
    reset.setAccessibilityHelp(Some(&NSString::from_str(&format!(
        "Removes {name}'s own entry from this list, then macOS lists it again to turn on"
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
        permission,
        name,
        panel,
        icon,
        title,
        line,
        copy,
        hint,
        reset,
        open,
        _actions: actions,
        alive: alive.clone(),
        started: Instant::now(),
        shown: false,
        seen: None,
        placed: None,
        settings_now: opens,
        says: None,
        resetting: false,
    };
    say(&mut guide, listed(permission));
    if opens {
        guide.panel.orderFrontRegardless();
        guide.shown = true;
    }
    GUIDE.with(|cell| *cell.borrow_mut() = Some(guide));
    // Four times a second, on the main thread, until the panel closes.
    std::thread::spawn(move || {
        while alive.load(Ordering::Relaxed) {
            std::thread::sleep(Duration::from_millis(250));
            dispatch2::DispatchQueue::main().exec_async(tick);
        }
    });
}

/// The panel's words and controls for where Mewla stands, laid out bottom up; the panel keeps its top where it was.
fn say(guide: &mut Guide, listed: Listed) {
    let asked = asked_ago(guide.permission).is_some();
    let reset = flow::offers_reset(guide.permission, listed, asked, made(guide.permission)) && !guide.resetting;
    let open = !guide.settings_now;
    if guide.says == Some((listed, reset, open)) {
        return;
    }
    let first = guide.says.is_none();
    guide.says = Some((listed, reset, open));
    let text = flow::instruction(&guide.name, listed);
    guide.line.setStringValue(&NSString::from_str(&text));
    let add = flow::offers_add(listed);
    guide.copy.setHidden(!add);
    guide.hint.setHidden(!add);
    guide.reset.setHidden(!reset);
    guide.open.setHidden(!open);
    if add {
        guide.hint.setStringValue(&NSString::from_str(HINT));
    }

    const MARGIN: f64 = 12.0;
    let inner = WIDTH - 2.0 * MARGIN;
    let at = |view: &NSView, y: f64, height: f64| view.setFrame(NSRect::new(NSPoint::new(MARGIN, y), NSSize::new(inner, height)));
    let mut y = MARGIN;
    if open {
        at(&guide.open, y, 24.0);
        y += 24.0 + 6.0;
    }
    if reset {
        at(&guide.reset, y, 24.0);
        y += 24.0 + 6.0;
    }
    if add {
        at(&guide.hint, y, 30.0);
        y += 30.0 + 2.0;
        at(&guide.copy, y, 24.0);
        y += 24.0 + 10.0;
    }
    at(&guide.line, y, 34.0);
    y += 34.0;
    at(&guide.title, y, 17.0);
    y += 17.0 + 4.0;
    guide.icon.setFrame(NSRect::new(NSPoint::new((WIDTH - ICON) / 2.0, y), NSSize::new(ICON, ICON)));
    y += ICON + 30.0;
    let old = guide.panel.frame();
    guide.panel.setContentSize(NSSize::new(WIDTH, y));
    let new = guide.panel.frame();
    guide.panel.setFrameOrigin(NSPoint::new(old.origin.x, old.origin.y + old.size.height - new.size.height));
    guide.placed = None;
    if !first {
        announce(&guide.panel, &text);
    }
}

/// VoiceOver says a change of the panel's line.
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

fn copy_location() {
    let path = NSBundle::mainBundle().bundlePath();
    let board = NSPasteboard::generalPasteboard();
    board.clearContents();
    // SAFETY: a string for the string type.
    unsafe { board.setString_forType(&path, NSPasteboardTypeString) };
    log::warn!("permission guide: copied {path}");
    GUIDE.with(|cell| {
        if let Some(guide) = cell.borrow().as_ref() {
            guide.hint.setStringValue(&NSString::from_str(COPIED));
            announce(&guide.panel, COPIED);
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

fn reset_pressed() {
    let Some(permission) = GUIDE.with(|cell| {
        let mut cell = cell.borrow_mut();
        let guide = cell.as_mut()?;
        guide.resetting = true;
        guide.reset.setEnabled(false);
        Some(guide.permission)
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
            // After the reset macOS asked again: the panel stays (System Settings is open already) and says the line.
            show(mtm, permission, step);
        });
    });
}

/// Closes the panel open now, if any. Main thread.
pub fn close() {
    GUIDE.with(|guide| {
        if let Some(guide) = guide.borrow_mut().take() {
            guide.alive.store(false, Ordering::Relaxed);
            guide.panel.orderOut(None);
        }
    });
}

/// The permission the panel open now asks for.
pub fn open_for() -> Option<Permission> {
    GUIDE.with(|guide| guide.borrow().as_ref().map(|g| g.permission))
}

/// The grant counts (the daemon's reading, from a fresh process): the panel asking for it closes. Mewla comes to the
/// front only from System Settings, where the person just gave it: from any other app it stays where it is. This app's
/// own reading (`tick`) can lag behind: TCC may answer a running process from what it cached.
pub fn given(mtm: MainThreadMarker, permission: Permission) {
    if open_for() != Some(permission) {
        return;
    }
    close();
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
        Close,
        Granted,
    }
    let next = GUIDE.with(|cell| {
        let mut cell = cell.borrow_mut();
        let Some(guide) = cell.as_mut() else { return Next::Stay };
        if !guide.alive.load(Ordering::Relaxed) {
            return Next::Stay;
        }
        // Closed with its close button.
        if guide.shown && !guide.panel.isVisible() {
            return Next::Close;
        }
        let now = listed(guide.permission);
        if now == Listed::Granted {
            return Next::Granted;
        }
        if guide.started.elapsed() > LIMIT {
            return Next::Close;
        }
        let window = settings_window();
        guide.settings_now = window.is_some();
        say(guide, now);
        match window {
            Some(window) => {
                guide.seen = Some(Instant::now());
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
                if !guide.shown {
                    // macOS's dialog opened System Settings: the panel comes up beside it, without taking focus.
                    guide.panel.orderFrontRegardless();
                    guide.shown = true;
                }
                Next::Stay
            }
            // System Settings closed (or gone to another Space) for two seconds after it was there.
            None if guide.seen.is_some_and(|seen| seen.elapsed() > Duration::from_secs(2)) => Next::Close,
            // After macOS's request, no System Settings yet: macOS showed no dialog, or it was dismissed. The panel
            // comes up by itself where it stands, with its own Open System Settings; nothing opens by itself.
            None if !guide.shown && flow::asked_shows_panel(guide.started.elapsed(), guide.seen.is_some(), dialog_up()) => {
                log::warn!("permission guide: no System Settings {:?} after macOS's request; the panel comes up", flow::ASKED_WAIT);
                guide.panel.orderFrontRegardless();
                guide.shown = true;
                Next::Stay
            }
            None => Next::Stay,
        }
    });
    match next {
        Next::Stay => {}
        Next::Close => close(),
        Next::Granted => {
            if let Some(permission) = open_for() {
                given(mtm, permission);
            }
        }
    }
}
