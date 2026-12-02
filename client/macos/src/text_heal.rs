//! Texts NSH painted off the main thread are drawn again on it once the window can be seen.
//!
//! NSH (0.6 to 0.8) paints a new text into an IOSurface on its engine thread and shows that surface as the text's
//! content layer's `contents` (`nsh-platform-macos` `text/raster.rs`). It is shown once, at the text's first drawing;
//! after that the text is drawn again only when its content, colors, size or density change. On the owner's MacBook
//! (11-30, 12-02, 0.4.41–0.4.42 on NSH 0.7.2, after an update started the app again in the background) the texts of the
//! window's first batch showed nothing: their boxes laid out, no ink. A drag of the sidebar's divider brought back the
//! texts whose box it resized, the fixed-size ⌘K pill stayed empty, and a dark/light switch (every text recolored) or
//! anything else that draws them again brought all back.
//!
//! So whenever the window can be seen again (the app becomes active, a window comes out from under others, the Mac
//! or its screens wake, a window changes screen or backing scale), every NSH text layer still showing such a surface
//! is marked for display: Core Animation asks NSH's drawer (`NshContentDrawer`) for the text, which it draws from its
//! current state, as it does for any later change. A layer redrawn once holds Core Animation's own backing store, so
//! the pass after it finds only the texts that came since. Layers of any other kind (images, borders, canvas tiles,
//! AppKit's) are left alone: marking a layer with no drawer would empty it.
//!
//! The pass also says what it found: a surface with no ink at all is the stale first paint (a text of only spaces
//! has none either), which the app log carries as evidence for NSH.

use std::cell::Cell;
use std::ffi::{CStr, c_void};

use objc2::rc::Retained;
use objc2::runtime::{AnyObject, NSObject};
use objc2::{MainThreadMarker, MainThreadOnly, Message as _, define_class, msg_send, sel};
use objc2_app_kit::{
    NSApplication, NSApplicationDidBecomeActiveNotification, NSWindowDidChangeBackingPropertiesNotification,
    NSWindowDidChangeOcclusionStateNotification, NSWindowDidChangeScreenNotification, NSWorkspace,
    NSWorkspaceDidWakeNotification, NSWorkspaceScreensDidWakeNotification,
};
use objc2_foundation::{NSNotification, NSNotificationCenter, NSNotificationName};
use objc2_quartz_core::CALayer;

/// The class of the delegate NSH gives a text's (or a canvas's) content layer (`nsh-platform-macos` `view.rs`).
const DRAWER: &CStr = c"NshContentDrawer";

/// What one pass found.
#[derive(Debug, Default, Clone, Copy, PartialEq, Eq)]
pub struct Found {
    /// Layers NSH draws through its drawer.
    pub drawn: usize,
    /// Of those, the ones showing a surface painted off the main thread: marked for display.
    pub painted: usize,
    /// Of those, the surfaces with no ink at all.
    pub blank: usize,
}

/// Marks every layer under `root` (itself too) that NSH's drawer draws and that shows a surface painted off the main
/// thread for display; what it found.
pub fn heal_tree(root: &CALayer) -> Found {
    let mut found = Found::default();
    let mut stack = vec![root.retain()];
    while let Some(layer) = stack.pop() {
        if drawn_by_nsh(&layer) {
            found.drawn += 1;
            if let Some(surface) = surface_of(&layer) {
                found.painted += 1;
                if !has_ink(surface) {
                    found.blank += 1;
                }
                layer.setNeedsDisplay();
            }
        }
        // SAFETY: a getter; the array and its layers are retained while they are read.
        if let Some(sublayers) = unsafe { layer.sublayers() } {
            stack.extend(sublayers.iter());
        }
    }
    found
}

/// Whether NSH's content drawer draws `layer` (its delegate is one).
fn drawn_by_nsh(layer: &CALayer) -> bool {
    layer.delegate().is_some_and(|delegate| {
        let object: &AnyObject = delegate.as_ref();
        object.class().name() == DRAWER
    })
}

/// The IOSurface `layer` shows as its contents, if it shows one.
fn surface_of(layer: &CALayer) -> Option<IOSurfaceRef> {
    // SAFETY: a getter; the object is retained while it is looked at.
    let contents = unsafe { layer.contents() }?;
    let ptr = Retained::as_ptr(&contents) as *const c_void;
    // SAFETY: `contents` is an object, so a CF type (toll-free bridged or not); the type ids are constants.
    let is_surface = unsafe { CFGetTypeID(ptr) == IOSurfaceGetTypeID() };
    // The layer keeps the surface while this pass runs (on the main thread, which alone changes `contents`).
    is_surface.then_some(ptr as IOSurfaceRef)
}

/// Whether any pixel of `surface` (32-bit, alpha in its top byte as NSH's `'BGRA'` rasters are) is not clear.
fn has_ink(surface: IOSurfaceRef) -> bool {
    // SAFETY: the surface is locked read-only while its `height` rows of `bytes_per_row` bytes are read; a surface
    // that will not lock counts as inked (nothing to tell).
    unsafe {
        if IOSurfaceLock(surface, LOCK_READ_ONLY, std::ptr::null_mut()) != 0 {
            return true;
        }
        let base = IOSurfaceGetBaseAddress(surface) as *const u8;
        let (row, width, height) =
            (IOSurfaceGetBytesPerRow(surface), IOSurfaceGetWidth(surface), IOSurfaceGetHeight(surface));
        // From the middle row down, then the top half: a line of text has ink across its middle, so most surfaces
        // answer after one row.
        let ink = !base.is_null()
            && IOSurfaceGetBytesPerElement(surface) == 4
            && (height / 2..height).chain(0..height / 2).any(|y| {
                let line = std::slice::from_raw_parts(base.add(y * row), width * 4);
                line.as_chunks::<4>().0.iter().any(|pixel| pixel[3] != 0)
            });
        IOSurfaceUnlock(surface, LOCK_READ_ONLY, std::ptr::null_mut());
        ink || base.is_null()
    }
}

/// Runs a pass over every window of the app, for `reason`; what it found.
pub fn heal_windows(mtm: MainThreadMarker, reason: &str) -> Found {
    let mut total = Found::default();
    // A window out of sight (closed, a hidden Settings) is left for the occasion it shows on.
    for window in NSApplication::sharedApplication(mtm).windows().iter().filter(|window| window.isVisible()) {
        let Some(layer) = window.contentView().and_then(|view| view.layer()) else { continue };
        let found = heal_tree(&layer);
        total.drawn += found.drawn;
        total.painted += found.painted;
        total.blank += found.blank;
    }
    // The first pass of a run, and any that found a blank picture, go to the app log (warn: the release logger keeps
    // only that for the host's own lines).
    if total.blank > 0 || !LOGGED.replace(true) {
        log::warn!(
            "text heal ({reason}): {} of {} NSH texts showed a picture painted off the main thread, drawn again; {} of those had no ink",
            total.painted,
            total.drawn,
            total.blank
        );
    }
    total
}

thread_local! {
    static LOGGED: Cell<bool> = const { Cell::new(false) };
    /// A pass is due on the main queue: the notifications of one occasion (activation, occlusion, screen) come
    /// together and make one pass.
    static DUE: Cell<bool> = const { Cell::new(false) };
    static INSTALLED: Cell<bool> = const { Cell::new(false) };
}

/// Starts healing on every occasion the window can be seen again (see the module's comment). Once per process.
pub fn install(mtm: MainThreadMarker) {
    if INSTALLED.replace(true) {
        return;
    }
    // SAFETY: NSObject's `init`.
    let observer: Retained<Observer> = unsafe { msg_send![super(Observer::alloc(mtm).set_ivars(())), init] };
    let center = NSNotificationCenter::defaultCenter();
    let workspace = NSWorkspace::sharedWorkspace().notificationCenter();
    // SAFETY: the names are AppKit's constants; the observer lives for the process (leaked below), and `heal:` takes
    // one notification.
    unsafe {
        let names: [(&NSNotificationCenter, &NSNotificationName); 6] = [
            (&*center, NSApplicationDidBecomeActiveNotification),
            (&*center, NSWindowDidChangeOcclusionStateNotification),
            (&*center, NSWindowDidChangeScreenNotification),
            (&*center, NSWindowDidChangeBackingPropertiesNotification),
            (&*workspace, NSWorkspaceDidWakeNotification),
            (&*workspace, NSWorkspaceScreensDidWakeNotification),
        ];
        for (center, name) in names {
            center.addObserver_selector_name_object(&observer, sel!(heal:), Some(name), None);
        }
    }
    let _ = Retained::into_raw(observer);
}

define_class!(
    // SAFETY: NSObject has no subclassing requirements; this one only receives notifications.
    #[unsafe(super(NSObject))]
    #[thread_kind = MainThreadOnly]
    #[name = "MewlaTextHeal"]
    struct Observer;

    impl Observer {
        #[unsafe(method(heal:))]
        fn heal(&self, notification: &NSNotification) {
            if DUE.replace(true) {
                return;
            }
            let reason = notification.name().to_string();
            dispatch2::DispatchQueue::main().exec_async(move || {
                DUE.set(false);
                if let Some(mtm) = MainThreadMarker::new() {
                    heal_windows(mtm, &reason);
                }
            });
        }
    }
);

/// Mewla Dev's proof of the heal (`MEWLA_APP_PROOF_BLANK_TEXT=<seconds>`): that long after launch, every NSH text
/// layer showing a picture painted off the main thread has that picture cleared, as the owner's MacBook showed them
/// (boxes laid out, no ink), until the next occasion heals them. Never set by the release.
pub fn blank_for_proof(seconds: u64) {
    std::thread::spawn(move || {
        std::thread::sleep(std::time::Duration::from_secs(seconds));
        dispatch2::DispatchQueue::main().exec_async(|| {
            let Some(mtm) = MainThreadMarker::new() else { return };
            let mut cleared = 0;
            for window in NSApplication::sharedApplication(mtm).windows().iter() {
                let Some(root) = window.contentView().and_then(|view| view.layer()) else { continue };
                let mut stack = vec![root];
                while let Some(layer) = stack.pop() {
                    if drawn_by_nsh(&layer)
                        && let Some(surface) = surface_of(&layer)
                    {
                        // SAFETY: the surface is locked for writing while its rows are cleared; Core Animation is
                        // then told its contents changed (WebKit's `-[CALayer setContentsChanged]`).
                        unsafe {
                            if IOSurfaceLock(surface, 0, std::ptr::null_mut()) == 0 {
                                let base = IOSurfaceGetBaseAddress(surface) as *mut u8;
                                std::ptr::write_bytes(base, 0, IOSurfaceGetBytesPerRow(surface) * IOSurfaceGetHeight(surface));
                                IOSurfaceUnlock(surface, 0, std::ptr::null_mut());
                                let _: () = msg_send![&*layer, setContentsChanged];
                                cleared += 1;
                            }
                        }
                    }
                    // SAFETY: a getter; the array and its layers are retained while they are read.
                    if let Some(sublayers) = unsafe { layer.sublayers() } {
                        stack.extend(sublayers.iter());
                    }
                }
            }
            log::warn!("text heal proof: cleared {cleared} pictures painted off the main thread");
        });
    });
}

/// `IOSurfaceRef`, as IOSurface.framework's C API takes it.
type IOSurfaceRef = *const c_void;

/// `kIOSurfaceLockReadOnly`.
const LOCK_READ_ONLY: u32 = 1;

#[link(name = "IOSurface", kind = "framework")]
unsafe extern "C" {
    fn IOSurfaceGetTypeID() -> usize;
    fn IOSurfaceLock(surface: IOSurfaceRef, options: u32, seed: *mut u32) -> i32;
    fn IOSurfaceUnlock(surface: IOSurfaceRef, options: u32, seed: *mut u32) -> i32;
    fn IOSurfaceGetBaseAddress(surface: IOSurfaceRef) -> *mut c_void;
    fn IOSurfaceGetBytesPerRow(surface: IOSurfaceRef) -> usize;
    fn IOSurfaceGetBytesPerElement(surface: IOSurfaceRef) -> usize;
    fn IOSurfaceGetWidth(surface: IOSurfaceRef) -> usize;
    fn IOSurfaceGetHeight(surface: IOSurfaceRef) -> usize;
}

#[link(name = "CoreFoundation", kind = "framework")]
unsafe extern "C" {
    fn CFGetTypeID(cf: *const c_void) -> usize;
}

#[cfg(test)]
mod tests {
    use super::*;
    use core_foundation::base::TCFType as _;
    use core_foundation::dictionary::CFDictionary;
    use core_foundation::number::CFNumber;
    use core_foundation::string::CFString;
    use objc2::AnyThread as _;
    use objc2::runtime::ProtocolObject;
    use objc2_foundation::NSObjectProtocol;
    use objc2_quartz_core::CALayerDelegate;

    define_class!(
        // SAFETY: NSObject has no subclassing requirements. Named as NSH's drawer, which this test binary never
        // registers (it runs no app).
        #[unsafe(super(NSObject))]
        #[name = "NshContentDrawer"]
        struct Drawer;

        unsafe impl NSObjectProtocol for Drawer {}
        unsafe impl CALayerDelegate for Drawer {}
    );

    #[link(name = "IOSurface", kind = "framework")]
    unsafe extern "C" {
        fn IOSurfaceCreate(properties: *const c_void) -> IOSurfaceRef;
    }

    /// A 4×2 `'BGRA'` surface, cleared, or with one inked pixel.
    fn surface(inked: bool) -> IOSurfaceRef {
        let number = |n: i64| CFNumber::from(n).as_CFType();
        let properties = CFDictionary::from_CFType_pairs(&[
            (CFString::new("IOSurfaceWidth"), number(4)),
            (CFString::new("IOSurfaceHeight"), number(2)),
            (CFString::new("IOSurfaceBytesPerElement"), number(4)),
            (CFString::new("IOSurfacePixelFormat"), number(0x4247_5241)),
        ]);
        // SAFETY: IOSurface's properties; the surface is locked while one pixel is written.
        unsafe {
            let surface = IOSurfaceCreate(properties.as_concrete_TypeRef() as *const c_void);
            assert!(!surface.is_null());
            assert_eq!(IOSurfaceLock(surface, 0, std::ptr::null_mut()), 0);
            let base = IOSurfaceGetBaseAddress(surface) as *mut u8;
            std::ptr::write_bytes(base, 0, IOSurfaceGetBytesPerRow(surface) * IOSurfaceGetHeight(surface));
            if inked {
                *base.add(IOSurfaceGetBytesPerRow(surface) + 4 + 3) = 0x80;
            }
            IOSurfaceUnlock(surface, 0, std::ptr::null_mut());
            surface
        }
    }

    fn show(layer: &CALayer, surface: IOSurfaceRef) {
        // SAFETY: an IOSurface is an object a layer shows as its contents (NSH's raster.rs does the same).
        unsafe { layer.setContents(Some(&*(surface as *const AnyObject))) };
    }

    #[test]
    fn only_nsh_text_layers_showing_a_painted_surface_draw_again() {
        let drawer: Retained<Drawer> = unsafe { msg_send![Drawer::alloc(), init] };
        let delegate = ProtocolObject::<dyn CALayerDelegate>::from_ref(&*drawer);
        let root = CALayer::new();
        // A text NSH painted off the main thread whose picture shows nothing (the owner's ⌘K), and one with ink.
        let blank = CALayer::new();
        blank.setDelegate(Some(delegate));
        show(&blank, surface(false));
        let inked = CALayer::new();
        inked.setDelegate(Some(delegate));
        show(&inked, surface(true));
        // A text Core Animation already drew through the drawer (no surface), deeper down.
        let drawn = CALayer::new();
        drawn.setDelegate(Some(delegate));
        // A layer with no drawer showing a surface (a canvas tile): marking it would empty it.
        let tile = CALayer::new();
        show(&tile, surface(true));
        let group = CALayer::new();
        group.addSublayer(&drawn);
        group.addSublayer(&tile);
        root.addSublayer(&blank);
        root.addSublayer(&inked);
        root.addSublayer(&group);
        for layer in [&root, &blank, &inked, &drawn, &tile, &group] {
            assert!(!layer.needsDisplay());
        }

        let found = heal_tree(&root);

        assert_eq!(found, Found { drawn: 3, painted: 2, blank: 1 });
        assert!(blank.needsDisplay() && inked.needsDisplay());
        assert!(!drawn.needsDisplay() && !tile.needsDisplay() && !root.needsDisplay() && !group.needsDisplay());
    }
}
