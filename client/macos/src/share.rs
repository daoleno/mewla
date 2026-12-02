//! `app.share {url}`: a link handed to AppKit's share menu (`NSSharingServicePicker`): AirDrop, Messages, Mail.
//! NSH 0.8 moved its `Share` out of the runtime into the nsh-extra nshm (longbridge/nsh#3529); the Mac's one use,
//! Pair a phone's "Send to phone", is this call instead, so client/ui stays free of Rust nshm on every target.
//!
//! The menu opens at the middle of the key window's content, as NSH's own unanchored share menu did, on a later turn
//! of the main queue: the menu tracks in a nested run loop, never inside the task that asked for it. What the person
//! picks is not reported. The picker is held until the next share replaces it (AppKit holds it weakly).

use std::cell::RefCell;

use objc2::{AllocAnyThread, MainThreadMarker, rc::Retained};
use objc2_app_kit::{NSApplication, NSSharingServicePicker};
use objc2_foundation::{NSArray, NSPoint, NSRect, NSRectEdge, NSSize, NSString, NSURL};

thread_local! {
    static OPEN: RefCell<Option<Retained<NSSharingServicePicker>>> = const { RefCell::new(None) };
}

/// The link as a URL AppKit's services take: an absolute URL with a scheme (`mewla://…`, `https://…`).
pub fn parse(url: &str) -> Result<Retained<NSURL>, String> {
    let parsed = NSURL::URLWithString(&NSString::from_str(url)).ok_or_else(|| format!("not a URL: {url}"))?;
    if parsed.scheme().is_none() {
        return Err(format!("not an absolute URL: {url}"));
    }
    Ok(parsed)
}

/// One point at the middle of `bounds`: AppKit reads an empty rect as the whole view, and a menu pointing below a
/// whole window has no room there and opens past its side (NSH's own share menu, longbridge/nsh#2912).
fn middle(bounds: NSRect) -> NSRect {
    NSRect::new(
        NSPoint::new(bounds.origin.x + bounds.size.width / 2.0 - 0.5, bounds.origin.y + bounds.size.height / 2.0 - 0.5),
        NSSize::new(1.0, 1.0),
    )
}

/// Opens the share menu for `url` over the key window (the main window when none is key).
pub fn show(mtm: MainThreadMarker, url: Retained<NSURL>) {
    let app = NSApplication::sharedApplication(mtm);
    let Some(window) = app.keyWindow().or_else(|| app.mainWindow()) else {
        log::warn!("share: no window to open the share menu over");
        return;
    };
    let Some(view) = window.contentView() else {
        log::warn!("share: the window has no content view");
        return;
    };
    // SAFETY: an NSArray of NSURLs is an NSArray of objects, and NSURL takes NSPasteboardWriting, as initWithItems:
    // asks of its items.
    let items: Retained<NSArray> = unsafe { Retained::cast_unchecked(NSArray::from_retained_slice(&[url])) };
    let picker = unsafe { NSSharingServicePicker::initWithItems(NSSharingServicePicker::alloc(), &items) };
    // Below the point on screen: a flipped view's y runs down, so its MaxY edge is the lower one.
    let edge = if view.isFlipped() { NSRectEdge::MaxY } else { NSRectEdge::MinY };
    if let Some(open) = OPEN.take() {
        open.close();
    }
    OPEN.set(Some(picker.clone()));
    picker.showRelativeToRect_ofView_preferredEdge(middle(view.bounds()), &view, edge);
}
