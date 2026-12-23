//! The Dock's click on Mewla with no window up (the close button hides it) shows Mewla's window and nothing else.
//!
//! NSH 0.11's `applicationShouldHandleReopen:hasVisibleWindows:` also orders its own host window front when AppKit says
//! no window is visible (longbridge/nsh#6715). An app that opens its own windows, as `ui/mac` does, never fills that
//! window: an empty one came up beside Mewla's. NSH's handler is told a window is visible, so it only delivers `reopen`,
//! as 0.10 did; what it does when its engine is gone does not read that argument. Fixed by longbridge/nsh#7582: this
//! file goes with the first NSH that has it.

use std::cell::Cell;
use std::ffi::c_void;
use std::sync::OnceLock;

use nsh_platform_macos::objc2;
use objc2::rc::Retained;
use objc2::runtime::{AnyObject, Bool, Imp, NSObject, Sel};
use objc2::{MainThreadMarker, MainThreadOnly, define_class, msg_send, sel};
use objc2_app_kit::{NSApplication, NSApplicationDidFinishLaunchingNotification};
use objc2_foundation::{NSNotification, NSNotificationCenter};

type Handler = unsafe extern "C-unwind" fn(*mut AnyObject, Sel, *mut c_void, Bool) -> Bool;

/// NSH's own handler, called by [`handle_reopen`].
static NSH: OnceLock<Handler> = OnceLock::new();

thread_local! {
    static INSTALLED: Cell<bool> = const { Cell::new(false) };
}

unsafe extern "C-unwind" fn handle_reopen(this: *mut AnyObject, cmd: Sel, app: *mut c_void, _visible: Bool) -> Bool {
    // SAFETY: AppKit's own arguments, handed to the method this one stands in for.
    NSH.get().map_or(Bool::NO, |nsh| unsafe { nsh(this, cmd, app, Bool::YES) })
}

/// Before `run_app`, once per process: NSH sets its delegate there, so the handler is replaced once launching finished.
pub fn install(mtm: MainThreadMarker) {
    if INSTALLED.replace(true) {
        return;
    }
    // SAFETY: NSObject's `init`.
    let observer: Retained<Observer> = unsafe { msg_send![super(Observer::alloc(mtm).set_ivars(())), init] };
    // SAFETY: AppKit's constant; the observer lives for the process (leaked below), and `launched:` takes one notification.
    unsafe {
        NSNotificationCenter::defaultCenter().addObserver_selector_name_object(&observer, sel!(launched:), Some(NSApplicationDidFinishLaunchingNotification), None);
    }
    let _ = Retained::into_raw(observer);
}

define_class!(
    // SAFETY: NSObject has no subclassing requirements; this one only receives a notification.
    #[unsafe(super(NSObject))]
    #[thread_kind = MainThreadOnly]
    #[name = "MewlaReopen"]
    struct Observer;

    impl Observer {
        #[unsafe(method(launched:))]
        fn launched(&self, _notification: &NSNotification) {
            let Some(delegate) = NSApplication::sharedApplication(self.mtm()).delegate() else { return };
            let delegate: &AnyObject = (*delegate).as_ref();
            let Some(method) = delegate.class().instance_method(sel!(applicationShouldHandleReopen:hasVisibleWindows:)) else { return };
            // SAFETY: both functions have the method's signature, `-(BOOL)(NSApplication *, BOOL)`; this runs on the
            // main thread, where AppKit calls the method, and once.
            unsafe {
                let ours: Imp = std::mem::transmute::<Handler, Imp>(handle_reopen);
                let _ = NSH.set(std::mem::transmute::<Imp, Handler>(method.implementation()));
                method.set_implementation(ours);
            }
        }
    }
);
