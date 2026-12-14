//! What the permission guide (permissions.rs) does for a Mac permission, kept apart from AppKit so it is tested on any
//! computer: the step a person's Allow or Fix takes from where Mewla stands in the permission's list, the panel's line,
//! when the panel offers to reset Mewla's own entry, and where the panel goes beside System Settings.
//!
//! The order is the system's own first. Mewla not in the list and not yet asked since it started: macOS's request
//! (`CGRequestScreenCaptureAccess`, `AXIsProcessTrustedWithOptions` with its prompt), which puts Mewla in the list and
//! shows macOS's dialog, whose Open System Settings goes to the list; Mewla opens nothing beside it. In the list
//! switched off, or asked already: System Settings on the list, with the panel. Nothing here removes a row by itself:
//! resetting Mewla's entry is a button the person presses.

/// A permission the guide asks for.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Permission {
    ScreenRecording,
    Accessibility,
}

impl Permission {
    pub fn from_id(id: &str) -> Option<Permission> {
        match id {
            "screen_recording" => Some(Permission::ScreenRecording),
            "accessibility" => Some(Permission::Accessibility),
            _ => None,
        }
    }

    pub fn index(self) -> usize {
        match self {
            Permission::ScreenRecording => 0,
            Permission::Accessibility => 1,
        }
    }

    /// System Settings › Privacy & Security, on this permission's list.
    pub fn settings_url(self) -> &'static str {
        match self {
            Permission::ScreenRecording => "x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture",
            Permission::Accessibility => "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility",
        }
    }

    pub fn tcc_service(self) -> &'static str {
        match self {
            Permission::ScreenRecording => "kTCCServiceScreenCapture",
            Permission::Accessibility => "kTCCServiceAccessibility",
        }
    }

    /// The service's name for `tccutil`.
    pub fn tccutil_service(self) -> &'static str {
        match self {
            Permission::ScreenRecording => "ScreenCapture",
            Permission::Accessibility => "Accessibility",
        }
    }
}

/// Where Mewla stands in a permission's list, as TCC's preflight answers this app.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Listed {
    Granted,
    /// In the list, switched off.
    Off,
    /// Not in the list (never asked, removed with −, or a row of another signature of Mewla).
    Missing,
}

impl Listed {
    pub fn id(self) -> &'static str {
        match self {
            Listed::Granted => "granted",
            Listed::Off => "off",
            Listed::Missing => "missing",
        }
    }
}

/// What the guide does for a person's Allow or Fix.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Step {
    /// The grant counts for this app already: nothing opens (the daemon may still need its restart).
    Granted,
    /// macOS's own request, made now: Mewla is not in the list and has not asked since it started.
    Ask,
    /// macOS asked and Mewla is in the list now: its dialog is the way to System Settings. The panel comes up beside
    /// System Settings once its window is there; nothing else opens.
    Asked,
    /// System Settings on the list, Mewla in it switched off: the switch is the person's.
    TurnOn,
    /// System Settings on the list, Mewla not in it (asked already, or macOS did not add it): the panel to drag it in.
    Add,
}

impl Step {
    pub fn id(self) -> &'static str {
        match self {
            Step::Granted => "granted",
            Step::Ask => "ask",
            Step::Asked => "asked",
            Step::TurnOn => "turn_on",
            Step::Add => "add",
        }
    }

    /// Whether this step opens System Settings itself.
    pub fn opens_settings(self) -> bool {
        matches!(self, Step::TurnOn | Step::Add)
    }
}

/// A click within this long of macOS's request is the same click again (a double click, a second entry pressed at
/// once): it leaves macOS's dialog alone instead of opening System Settings under it.
pub const REPEAT: std::time::Duration = std::time::Duration::from_secs(3);

/// The step from where Mewla stands, `asked` being how long ago this app made macOS's request for it since it started
/// (macOS shows its dialog once: a second request would show nothing, and Mewla never asks in a loop), `dialog_up`
/// whether a dialog of macOS's own is on screen (`DIALOG_OWNERS`): while it is, a press opens nothing under it, however
/// long after the request (on the CI Mac it stayed over a minute).
pub fn first_step(listed: Listed, asked: Option<std::time::Duration>, dialog_up: bool) -> Step {
    match (listed, asked) {
        (Listed::Granted, _) => Step::Granted,
        (_, Some(ago)) if ago < REPEAT => Step::Asked,
        (_, Some(_)) if dialog_up => Step::Asked,
        (Listed::Off, _) => Step::TurnOn,
        (Listed::Missing, Some(_)) => Step::Add,
        (Listed::Missing, None) => Step::Ask,
    }
}

/// After macOS's request, where Mewla then stands: in the list (macOS's dialog is up, or was answered), or still not
/// (a restriction, a row of another signature, a request macOS let go by), which opens the list to add Mewla.
pub fn after_ask(listed: Listed) -> Step {
    match listed {
        Listed::Granted => Step::Granted,
        Listed::Off => Step::Asked,
        Listed::Missing => Step::Add,
    }
}

/// The list in System Settings where Mewla goes, as the person sees it: Screen Recording's pane has two lists (Screen
/// & System Audio Recording on top, System Audio Recording Only below, each with its own +); Mewla's is the top one.
pub fn list_name(permission: Permission) -> &'static str {
    match permission {
        Permission::ScreenRecording => "the top list, Screen & System Audio Recording",
        Permission::Accessibility => "the Accessibility list",
    }
}

/// The panel's line for where Mewla stands now, its help closed.
pub fn instruction(name: &str, permission: Permission, listed: Listed) -> String {
    let list = list_name(permission);
    match listed {
        Listed::Granted => format!("{name} is allowed"),
        Listed::Off => format!("Turn on {name} in {list}."),
        Listed::Missing => format!("Drag {name} into {list}."),
    }
}

/// What the panel says: its line (the one next step), a smaller line under the help's Copy (the other way, or how
/// Copy went), both read out as they show.
#[derive(Debug, PartialEq, Eq)]
pub struct PanelText {
    pub line: String,
    /// Under Copy: the way without a drag, before Copy; how Copy went, after. Empty: nothing shown.
    pub note: String,
}

/// The panel's words for where Mewla stands, whether its help (Can't find Mewla?) is open and how the person's last
/// Copy went (`copied`: None before it). Help closed: the switch (or the drag where Mewla is not listed). Help open:
/// the drag first, Copy the other way; after a Copy that took, the + steps replace the drag (the location is on the
/// clipboard); after one that did not, the drag again and Copy to try again.
pub fn panel_text(name: &str, permission: Permission, listed: Listed, help: bool, copied: Option<bool>) -> PanelText {
    let list = list_name(permission);
    if !help || listed == Listed::Granted {
        return PanelText { line: instruction(name, permission, listed), note: String::new() };
    }
    let drag = format!("Drag {name}'s icon above into {list}.");
    match copied {
        Some(true) => PanelText {
            line: format!("Click + under {list}, press ⇧⌘G, paste with ⌘V, press Return, then Open."),
            note: format!("{name}'s location is copied."),
        },
        Some(false) => PanelText { line: drag, note: format!("Couldn't copy {name}'s location. Try Copy again, or drag the icon.") },
        None => PanelText { line: drag, note: "No drag? Copy, then add it with + under that list.".into() },
    }
}

/// Whether the panel offers to reset Mewla's own entry (`tccutil reset <service> <Mewla's id>`), a button the person
/// presses, never done by itself. Only where the list can show Mewla switched on while it gives nothing: a row of
/// another signature of Mewla (an earlier build signed otherwise, a Mewla Dev). TCC answers no row for such a Screen
/// Recording row, so after macOS was asked and Mewla still reads missing; it answers off for such an Accessibility row,
/// the same as Mewla's own row switched off (macos-permissions.yml probe, `bundle-stale-req`), so when it reads off and
/// was there before: never for the row macOS's request made just now (`made`), which is new and only waits for its
/// switch.
pub fn offers_reset(permission: Permission, listed: Listed, asked: bool, made: bool) -> bool {
    match permission {
        Permission::ScreenRecording => listed == Listed::Missing && asked,
        Permission::Accessibility => listed == Listed::Off && !made,
    }
}

/// How long the panel waits, after macOS's request, for System Settings' window (macOS's dialog opens it) before it
/// comes up by itself with its own Open System Settings: macOS may list Mewla and show no dialog (asked before by a
/// Mewla of the same id, a restriction), and then nothing else would be on screen.
pub const ASKED_WAIT: std::time::Duration = std::time::Duration::from_secs(8);

/// The processes whose windows are macOS's own permission dialogs ("“Mewla” would like to record this computer's
/// screen and audio": universalAccessAuthWarn, seen on macOS 26 for Screen Recording).
pub const DIALOG_OWNERS: [&str; 2] = ["universalAccessAuthWarn", "UserNotificationCenter"];

/// Whether the panel waiting after macOS's request comes up by itself now: System Settings' window not seen yet, no
/// dialog of macOS's on screen (the panel must never cover it: its Deny and Open System Settings are the person's),
/// and `ASKED_WAIT` gone by. It opens nothing by itself: its button is the person's.
pub fn asked_shows_panel(waited: std::time::Duration, settings_seen: bool, dialog_up: bool) -> bool {
    !settings_seen && !dialog_up && waited >= ASKED_WAIT
}

/// A rectangle in Cocoa's coordinates (origin at the bottom left of the main screen, y up), in points.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Rect {
    pub x: f64,
    pub y: f64,
    pub width: f64,
    pub height: f64,
}

impl Rect {
    pub fn new(x: f64, y: f64, width: f64, height: f64) -> Rect {
        Rect { x, y, width, height }
    }

    fn contains(&self, x: f64, y: f64) -> bool {
        x >= self.x && x < self.x + self.width && y >= self.y && y < self.y + self.height
    }

    fn overlap(&self, other: &Rect) -> f64 {
        let w = (self.x + self.width).min(other.x + other.width) - self.x.max(other.x);
        let h = (self.y + self.height).min(other.y + other.height) - self.y.max(other.y);
        if w > 0.0 && h > 0.0 { w * h } else { 0.0 }
    }
}

/// A window-server frame (origin at the top left of the main screen, y down) in Cocoa's coordinates.
pub fn cocoa_rect(cg: Rect, main_height: f64) -> Rect {
    Rect::new(cg.x, main_height - cg.y - cg.height, cg.width, cg.height)
}

/// The screen System Settings' window is on, of `screens` (each screen's visible frame, the main screen first): the one
/// holding the window's centre, else the one it overlaps most, else the main screen. On another display the panel goes
/// there, not to the main screen.
pub fn screen_of(window: Rect, screens: &[Rect]) -> Option<Rect> {
    let (cx, cy) = (window.x + window.width / 2.0, window.y + window.height / 2.0);
    if let Some(screen) = screens.iter().find(|screen| screen.contains(cx, cy)) {
        return Some(*screen);
    }
    let best = screens.iter().map(|screen| (screen.overlap(&window), *screen)).fold(None::<(f64, Rect)>, |best, next| match best {
        Some(b) if b.0 >= next.0 => Some(b),
        _ => Some(next),
    });
    match best {
        Some((area, screen)) if area > 0.0 => Some(screen),
        _ => screens.first().copied(),
    }
}

/// The width of System Settings' sidebar, in points (macOS 26: about 223 from the window's left edge to the list).
pub const SIDEBAR: f64 = 215.0;

/// Where the panel goes beside System Settings' window on its screen, never over the list on the right where Mewla's
/// row, its switch and + are (on a 1024-point screen it once hid the switch, then the start of Mewla's row). In order:
/// right of the window; left of it; over its sidebar, the panel's right edge inside the sidebar; below the window; above
/// it; and only with none of those, at the screen's left edge, over as little of the window as the screen allows. Its
/// top a little below the window's title bar where it sits beside it; always inside the screen.
pub fn place_beside(settings: Rect, panel: (f64, f64), screen: Rect) -> (f64, f64) {
    const GAP: f64 = 12.0;
    const BELOW_TOP: f64 = 64.0;
    let (width, height) = panel;
    let top = settings.y + settings.height - BELOW_TOP;
    let beside_y = (top - height).max(screen.y).min(screen.y + screen.height - height);
    let right = settings.x + settings.width + GAP;
    if right + width <= screen.x + screen.width {
        return (right, beside_y);
    }
    let left = settings.x - GAP - width;
    if left >= screen.x {
        return (left, beside_y);
    }
    let over_sidebar = settings.x + SIDEBAR - width;
    if over_sidebar >= screen.x {
        return (over_sidebar, beside_y);
    }
    let x = (settings.x + settings.width / 2.0 - width / 2.0).max(screen.x).min(screen.x + screen.width - width);
    let below = settings.y - GAP - height;
    if below >= screen.y {
        return (x, below);
    }
    let above = settings.y + settings.height + GAP;
    if above + height <= screen.y + screen.height {
        return (x, above);
    }
    (screen.x, beside_y)
}

/// Whether the panel stands where it was last put: once the person moved it, it stays where they put it.
pub fn moved_by_person(placed: (f64, f64), now: (f64, f64)) -> bool {
    (placed.0 - now.0).abs() > 2.0 || (placed.1 - now.1).abs() > 2.0
}

/// Whether "Can't find Mewla?" starts open: where Mewla is not in the list. Elsewhere it is one press away, for the
/// person who does not see Mewla's row although macOS lists it (a list not drawn, a row scrolled away).
pub fn help_open(listed: Listed) -> bool {
    listed == Listed::Missing
}

/// The panel's controls under its icon and name, as the person meets them.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Control {
    /// The one next step (`panel_text`).
    Line,
    /// Copy Mewla's location: the way in without a drag (the drag is the icon above).
    Copy,
    /// Under Copy: the other way, or how Copy went.
    Note,
    /// "Switched on but still not allowed?" and its Reset.
    Trouble,
    Reset,
    /// Can't find Mewla? / Hide help.
    Help,
    /// Open the list in System Settings: puts the list back where System Settings shows another page.
    Open,
}

/// The panel's controls top to bottom, the order its layout, Accessibility and the keyboard follow (REVIEW-919a184d9).
/// Help closed: the step, then Can't find Mewla?, then Open the list. Help open: the ways in together (the drag above,
/// Copy and its note), Reset where it is offered, then the quiet ones: Open the list and Hide help.
pub fn panel_order(help: bool, reset: bool, note: bool) -> Vec<Control> {
    let mut order = vec![Control::Line];
    if help {
        order.push(Control::Copy);
        if note {
            order.push(Control::Note);
        }
        if reset {
            order.extend([Control::Trouble, Control::Reset]);
        }
        order.extend([Control::Open, Control::Help]);
    } else {
        order.extend([Control::Help, Control::Open]);
    }
    order
}

/// Whether a control is quiet (no bezel, still a button for the keyboard and VoiceOver): putting the list back, and
/// Hide help once the help is open. Can't find Mewla? is a way in while the help is closed, so it keeps its bezel.
pub fn quiet(control: Control, help: bool) -> bool {
    control == Control::Open || (control == Control::Help && help)
}

/// The confirmation before Reset Mewla's entry: what it removes (this app's own entry, for this permission only) and
/// what may follow: macOS may list it again, switched off, or not (the entry the person could not find before); either
/// way the next step is on the panel.
pub fn reset_confirm(name: &str, permission: Permission, id: &str) -> (String, String) {
    let what = match permission {
        Permission::ScreenRecording => "Screen & System Audio Recording",
        Permission::Accessibility => "Accessibility",
    };
    (
        format!("Reset {name}'s {what} entry?"),
        format!(
            "This removes {name} ({id}) from the {what} list on this Mac, and nothing else. If macOS lists {name} again, turn it on. If it doesn't, add {name} from this panel: drag its icon into the list, or copy its location and use + under the list."
        ),
    )
}

/// Whether the app's `{given, guide}` applies to the panel open now: the same permission, and the same guide where the
/// app names one (an older app names none: the permission alone, as before). A late given for an earlier guide never
/// closes a later one's panel nor brings Mewla forward.
pub fn given_applies(open: Option<(Permission, u64)>, permission: Permission, guide: Option<u64>) -> bool {
    match open {
        Some((now, id)) => now == permission && guide.is_none_or(|guide| guide == id),
        None => false,
    }
}

/// Whether the app's close (`{close: id}`, or `{}` from an older app) closes the panel open now (guide `open`).
pub fn close_applies(open: Option<u64>, guide: Option<u64>) -> bool {
    open.is_some_and(|open| guide.is_none_or(|guide| guide == open))
}

/// How a guide (one person's Allow or Fix, by its id) stands, for the app watching it: waiting for System Settings or
/// macOS's dialog, its panel shown, given, or over without the grant: closed by the person (or for another computer),
/// replaced by another guide, or ended by itself (System Settings closed, the time limit).
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum GuideState {
    Waiting,
    Shown,
    Given,
    Closed,
    Replaced,
    Ended,
}

impl GuideState {
    pub fn id(self) -> &'static str {
        match self {
            GuideState::Waiting => "waiting",
            GuideState::Shown => "shown",
            GuideState::Given => "given",
            GuideState::Closed => "closed",
            GuideState::Replaced => "replaced",
            GuideState::Ended => "ended",
        }
    }
}

/// What is on screen for a guide, as its panel last read it (four times a second).
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct OnScreen {
    /// macOS's dialog on screen.
    pub dialog: bool,
    /// System Settings' window on screen.
    pub settings: bool,
    /// Where Mewla stands in the list, as the panel's line says it (None before the panel read it).
    pub listed: Option<Listed>,
    /// The panel's help (Can't find Mewla?) open: its line is the drag (or the + steps), never a switch. Exactly what
    /// the panel shows: the person's choice, else open where Mewla is not listed (`help_open`).
    pub help: bool,
}

/// The guide open now, as the app reads it.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct LiveGuide {
    pub id: u64,
    pub state: GuideState,
    pub on: OnScreen,
}

/// How a guide stands for the app (`app.permissionGuide {guide}`): its state and, while it is the open one, what is on
/// screen; the panel's words (`listed`, `help`) for the app's line to say the same (core/mac/permissionGuide.ts).
pub fn status_reply(state: GuideState, on: OnScreen) -> serde_json::Value {
    serde_json::json!({
        "state": state.id(),
        "dialog": on.dialog,
        "settings": on.settings,
        "listed": on.listed.map(Listed::id),
        "help": on.help,
    })
}

/// Every guide by id: the one under way and how the last few ended. Ids are given in press order, but a press's step
/// is decided off the main thread (macOS's request waits up to 2 s), so decisions can come back out of order: one
/// older than the newest press never takes the panel (`may_show`), it ends replaced, and the newest goes on.
#[derive(Debug, Default)]
pub struct Guides {
    newest: u64,
    live: Option<LiveGuide>,
    ended: Vec<(u64, GuideState)>,
}

/// How many ended guides are remembered (an id the app no longer watches is dropped).
const ENDED_KEPT: usize = 16;

impl Guides {
    pub const fn new() -> Guides {
        Guides { newest: 0, live: None, ended: Vec::new() }
    }

    /// A press: guide `id` under way, waiting, from now on; it is the newest.
    pub fn begin(&mut self, id: u64) {
        self.newest = self.newest.max(id);
        self.live = Some(LiveGuide { id, state: GuideState::Waiting, on: OnScreen::default() });
    }

    /// Whether guide `id`, decided, may show its panel: not when a later press came meanwhile (it ends replaced).
    pub fn may_show(&mut self, id: u64) -> bool {
        if id < self.newest {
            self.end(id, GuideState::Replaced);
            return false;
        }
        true
    }

    pub fn end(&mut self, id: u64, state: GuideState) {
        self.ended.retain(|(other, _)| *other != id);
        self.ended.push((id, state));
        let extra = self.ended.len().saturating_sub(ENDED_KEPT);
        self.ended.drain(..extra);
        if self.live.is_some_and(|live| live.id == id) {
            self.live = None;
        }
    }

    /// The guide open now reads `state` (and what is on screen, where known): only if it is still `id`.
    pub fn set(&mut self, id: u64, state: GuideState, on_screen: Option<OnScreen>) {
        match self.live.as_mut() {
            Some(live) if live.id == id => {
                live.state = state;
                if let Some(on) = on_screen {
                    live.on = on;
                }
            }
            _ if id >= self.newest => {
                self.live = Some(LiveGuide { id, state, on: on_screen.unwrap_or_default() });
            }
            _ => {}
        }
    }

    /// How guide `id` stands, and what is on screen while it is the open one. One not known any more reads replaced.
    pub fn status(&self, id: u64) -> (GuideState, OnScreen) {
        if let Some(live) = self.live.filter(|live| live.id == id) {
            return (live.state, live.on);
        }
        let state = self.ended.iter().rev().find(|(other, _)| *other == id).map(|(_, state)| *state).unwrap_or(GuideState::Replaced);
        (state, OnScreen::default())
    }
}

/// One call of `app.permissionGuide` (main.rs), as the bridge takes it.
#[derive(Clone, Debug, PartialEq, Eq)]
pub enum Call {
    /// `{permission}`: a person's Allow or Fix.
    Ask(Permission),
    /// `{guide: id}`: how that guide stands.
    Status(u64),
    /// `{given, guide?}`: the daemon reads that grant as given.
    Given(Permission, Option<u64>),
    /// `{close: id}`, or `{}` from an older app.
    Close(Option<u64>),
    /// Anything else: answered with an error, and nothing open is touched.
    Invalid(String),
}

/// How the bridge routes a call (main.rs dispatches on it, nothing else): by the exact keys it carries, so a given that
/// names its guide is a given (never the status query its `guide` key also fits), and nothing unknown, misspelt or of
/// the wrong type closes the panel open now. `{}` alone, an older app's close, closes whatever is open.
pub fn route(data: &serde_json::Value) -> Call {
    use serde_json::Value;
    let Some(object) = data.as_object() else { return Call::Invalid("not an object".into()) };
    let mut keys: Vec<&str> = object.keys().map(String::as_str).collect();
    keys.sort_unstable();
    let id = |key: &str| object.get(key).and_then(Value::as_u64);
    let permission = |key: &str| object.get(key).and_then(Value::as_str).and_then(Permission::from_id);
    match keys.as_slice() {
        [] => Call::Close(None),
        ["close"] => id("close").map_or_else(|| Call::Invalid("close: not a guide id".into()), |guide| Call::Close(Some(guide))),
        ["guide"] => id("guide").map_or_else(|| Call::Invalid("guide: not a guide id".into()), Call::Status),
        ["given"] => permission("given").map_or_else(|| Call::Invalid("given: no such permission".into()), |p| Call::Given(p, None)),
        ["given", "guide"] => match (permission("given"), id("guide")) {
            (Some(p), Some(guide)) => Call::Given(p, Some(guide)),
            _ => Call::Invalid("given: no such permission or guide".into()),
        },
        ["permission"] => permission("permission").map_or_else(|| Call::Invalid("no such permission".into()), Call::Ask),
        _ => Call::Invalid(format!("unknown call: {}", keys.join(", "))),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    use std::time::Duration;

    const LONG_AGO: Option<Duration> = Some(Duration::from_secs(60));

    #[test]
    fn mewla_not_in_the_list_is_asked_by_macos_once_then_added_by_hand() {
        assert_eq!(first_step(Listed::Missing, None, false), Step::Ask);
        // Asked already this run: macOS would show nothing, so the list opens with the panel.
        assert_eq!(first_step(Listed::Missing, LONG_AGO, false), Step::Add);
        // The request put Mewla in the list: macOS's dialog leads on, nothing else opens.
        assert_eq!(after_ask(Listed::Off), Step::Asked);
        assert!(!after_ask(Listed::Off).opens_settings());
        // macOS added nothing (a restriction, a row of another signature): the list and the panel.
        assert_eq!(after_ask(Listed::Missing), Step::Add);
        assert!(after_ask(Listed::Missing).opens_settings());
        assert_eq!(after_ask(Listed::Granted), Step::Granted);
    }

    #[test]
    fn in_the_list_switched_off_opens_the_list_and_a_given_grant_opens_nothing() {
        for asked in [None, LONG_AGO] {
            assert_eq!(first_step(Listed::Off, asked, false), Step::TurnOn);
            assert_eq!(first_step(Listed::Granted, asked, false), Step::Granted);
        }
        assert!(Step::TurnOn.opens_settings());
        assert!(!Step::Granted.opens_settings());
        assert!(!Step::Ask.opens_settings());
    }

    #[test]
    fn a_click_again_never_asks_again_nor_opens_settings_under_the_dialog() {
        // Clicks (seconds after the first) and where Mewla stands at each: ask once; a click while macOS's dialog is up
        // leaves it alone; later ones open the list; never a second request.
        let mut asked_at: Option<f64> = None;
        let mut steps = vec![];
        for (at, listed) in [(0.0, Listed::Missing), (0.4, Listed::Missing), (1.0, Listed::Off), (20.0, Listed::Off), (40.0, Listed::Missing)] {
            let step = first_step(listed, asked_at.map(|t| Duration::from_secs_f64(at - t)), false);
            if step == Step::Ask {
                asked_at = Some(at);
            }
            steps.push(step);
        }
        assert_eq!(steps, vec![Step::Ask, Step::Asked, Step::Asked, Step::TurnOn, Step::Add]);
        // macOS's dialog still on screen a minute on: a press again opens nothing under it (the CI Mac, 12-13).
        assert_eq!(first_step(Listed::Off, LONG_AGO, true), Step::Asked);
        assert!(!first_step(Listed::Off, LONG_AGO, true).opens_settings());
        // A dialog up that is not ours to wait for (never asked in this run): the list as usual.
        assert_eq!(first_step(Listed::Off, None, true), Step::TurnOn);
        // Given meanwhile: nothing, whenever.
        assert_eq!(first_step(Listed::Granted, Some(Duration::ZERO), false), Step::Granted);
    }

    #[test]
    fn the_line_says_drag_when_mewla_is_not_in_the_list_and_turn_on_when_it_is() {
        assert_eq!(instruction("Mewla", Permission::Accessibility, Listed::Missing), "Drag Mewla into the Accessibility list.");
        assert_eq!(
            instruction("Mewla", Permission::ScreenRecording, Listed::Off),
            "Turn on Mewla in the top list, Screen & System Audio Recording."
        );
        assert_eq!(instruction("Mewla Dev", Permission::ScreenRecording, Listed::Granted), "Mewla Dev is allowed");
        assert_eq!(Permission::from_id("accessibility"), Some(Permission::Accessibility));
        assert_eq!(Permission::from_id("screen_recording"), Some(Permission::ScreenRecording));
        assert_eq!(Permission::from_id("chrome"), None);
    }

    #[test]
    fn resetting_mewlas_entry_is_offered_only_where_the_list_can_show_it_on_for_nothing() {
        use Permission::{Accessibility, ScreenRecording};
        // Screen Recording: another signature's row reads missing; offered once macOS was asked and still none.
        assert!(offers_reset(ScreenRecording, Listed::Missing, true, false));
        assert!(!offers_reset(ScreenRecording, Listed::Missing, false, false));
        // Mewla's own row switched off: the switch is the fix, never a reset.
        assert!(!offers_reset(ScreenRecording, Listed::Off, true, true));
        assert!(!offers_reset(ScreenRecording, Listed::Off, false, false));
        // Accessibility: a row there before reads off whether Mewla's own switched off or another signature's on.
        assert!(offers_reset(Accessibility, Listed::Off, false, false));
        assert!(offers_reset(Accessibility, Listed::Off, true, false));
        // The row macOS's request made just now: new, it only waits for its switch.
        assert!(!offers_reset(Accessibility, Listed::Off, true, true));
        assert!(!offers_reset(Accessibility, Listed::Missing, true, false));
        for permission in [ScreenRecording, Accessibility] {
            assert!(!offers_reset(permission, Listed::Granted, true, false));
        }
    }

    #[test]
    fn after_macos_request_with_no_dialog_the_panel_comes_up_by_itself() {
        // System Settings came up (macOS's dialog opened it): the panel follows it there, nothing else.
        assert!(!asked_shows_panel(Duration::from_secs(30), true, false));
        // Waiting for the person in macOS's dialog.
        assert!(!asked_shows_panel(Duration::from_secs(3), false, true));
        // macOS's dialog still on screen however long: never over it (the CI Mac, 12-13: the panel hid its Deny).
        assert!(!asked_shows_panel(Duration::from_secs(60), false, true));
        // No window after the wait: macOS showed no dialog, or it was dismissed: the panel with Open System Settings.
        assert!(asked_shows_panel(ASKED_WAIT, false, false));
        assert!(asked_shows_panel(Duration::from_secs(60), false, false));
    }

    #[test]
    fn the_panel_sits_right_of_system_settings_or_left_without_room() {
        let screen = Rect::new(0.0, 0.0, 1512.0, 944.0);
        let panel = (248.0, 210.0);
        let settings = Rect::new(300.0, 200.0, 715.0, 650.0);
        let (x, y) = place_beside(settings, panel, screen);
        assert_eq!(x, 300.0 + 715.0 + 12.0);
        assert_eq!(y, 200.0 + 650.0 - 64.0 - 210.0);
        let wide = Rect::new(700.0, 200.0, 715.0, 650.0);
        assert_eq!(place_beside(wide, panel, screen).0, 700.0 - 12.0 - 248.0);
    }

    #[test]
    fn without_room_beside_it_never_covers_the_list() {
        let panel = (248.0, 210.0);
        // The CI Mac: 1024 wide, System Settings 723 wide at 150 (Cocoa y up). Over the sidebar, its right edge before
        // the list (which starts about 223 in, where Mewla's icon and name begin).
        let small = Rect::new(0.0, 0.0, 1024.0, 768.0);
        let settings = Rect::new(150.0, 87.0, 723.0, 625.0);
        let (x, _) = place_beside(settings, panel, small);
        assert_eq!(x, 150.0 + SIDEBAR - 248.0);
        assert!(x + 248.0 <= 150.0 + 223.0, "the panel covers the start of the list's rows");
        // A window at the screen's left edge: no sidebar fit; below it where there is room.
        let low = Rect::new(0.0, 300.0, 1024.0, 460.0);
        let (x, y) = place_beside(low, panel, small);
        assert!(y + 210.0 <= 300.0 - 12.0 + 0.5, "not below the window: {y}");
        assert!(x >= 0.0 && x + 248.0 <= 1024.0);
        // As tall as the screen and as wide: nowhere clear; the screen's left edge, inside it.
        let full = Rect::new(0.0, 0.0, 1024.0, 768.0);
        let (x, y) = place_beside(full, panel, small);
        assert_eq!(x, 0.0);
        assert!(y >= 0.0 && y + 210.0 <= 768.0);
    }

    #[test]
    fn a_panel_the_person_moved_stays_where_they_put_it() {
        assert!(!moved_by_person((100.0, 200.0), (100.0, 200.0)));
        assert!(!moved_by_person((100.0, 200.0), (101.0, 199.0)));
        assert!(moved_by_person((100.0, 200.0), (160.0, 200.0)));
    }

    #[test]
    fn cant_find_mewla_is_open_where_it_is_missing_and_one_press_away_elsewhere() {
        assert!(help_open(Listed::Missing));
        assert!(!help_open(Listed::Off));
    }

    #[test]
    fn the_panel_gives_one_next_step_for_the_list_it_means_and_what_the_person_just_did() {
        let sr = Permission::ScreenRecording;
        // Help closed: the switch, in the top list (Screen Recording's pane has two, each with a +).
        let closed = panel_text("Mewla", sr, Listed::Off, false, None);
        assert_eq!(closed.line, "Turn on Mewla in the top list, Screen & System Audio Recording.");
        assert!(closed.note.is_empty());
        // Help open: the drag first, Copy the other way; never the switch at the top and the drag below.
        let open = panel_text("Mewla", sr, Listed::Off, true, None);
        assert_eq!(open.line, "Drag Mewla's icon above into the top list, Screen & System Audio Recording.");
        assert_eq!(open.note, "No drag? Copy, then add it with + under that list.");
        // Copied: the + steps replace the drag; a short note says it is copied (no steps twice).
        let copied = panel_text("Mewla", sr, Listed::Off, true, Some(true));
        assert_eq!(copied.line, "Click + under the top list, Screen & System Audio Recording, press ⇧⌘G, paste with ⌘V, press Return, then Open.");
        assert_eq!(copied.note, "Mewla's location is copied.");
        assert!(!copied.note.contains('+'));
        // Copy failed: the drag again, and Copy to try again.
        let failed = panel_text("Mewla", sr, Listed::Off, true, Some(false));
        assert_eq!(failed.line, open.line);
        assert!(failed.note.starts_with("Couldn't copy Mewla's location. Try Copy again"));
        // Accessibility names its own list.
        assert!(panel_text("Mewla", Permission::Accessibility, Listed::Missing, true, None).line.ends_with("into the Accessibility list."));
        // Allowed: nothing to do, whatever the help.
        assert_eq!(panel_text("Mewla", sr, Listed::Granted, true, Some(true)).line, "Mewla is allowed");
    }

    #[test]
    fn a_late_given_or_close_for_an_earlier_guide_leaves_the_panel_open_now_alone() {
        let sr = Permission::ScreenRecording;
        // The person closed guide 3's panel and pressed again: guide 4. Guide 3's late given changes nothing.
        assert!(!given_applies(Some((sr, 4)), sr, Some(3)));
        assert!(given_applies(Some((sr, 4)), sr, Some(4)));
        assert!(!given_applies(Some((sr, 4)), Permission::Accessibility, Some(4)));
        assert!(!given_applies(None, sr, Some(4)));
        // An older app names no guide: the permission alone, as before.
        assert!(given_applies(Some((sr, 4)), sr, None));
        assert!(!close_applies(Some(4), Some(3)));
        assert!(close_applies(Some(4), Some(4)));
        assert!(close_applies(Some(4), None));
        assert!(!close_applies(None, None));
    }

    #[test]
    fn reset_says_what_it_removes_and_what_follows() {
        let (title, body) = reset_confirm("Mewla", Permission::Accessibility, "ai.mewla");
        assert_eq!(title, "Reset Mewla's Accessibility entry?");
        assert!(body.contains("(ai.mewla)") && body.contains("Accessibility list") && body.contains("nothing else"));
        // macOS may not list it again (the entry the person could not find before): never promised, the way in said.
        assert!(!body.contains("macOS then lists"));
        assert!(body.contains("If macOS lists Mewla again, turn it on."));
        assert!(body.contains("If it doesn't, add Mewla from this panel"));
        let (title, _) = reset_confirm("Mewla Dev", Permission::ScreenRecording, "ai.mewla.dev");
        assert_eq!(title, "Reset Mewla Dev's Screen & System Audio Recording entry?");
        assert_eq!(GuideState::Replaced.id(), "replaced");
    }

    #[test]
    fn with_the_help_open_the_ways_in_come_first_and_the_quiet_ones_last() {
        use Control::*;
        assert_eq!(panel_order(false, false, false), vec![Line, Help, Open]);
        assert_eq!(panel_order(true, false, true), vec![Line, Copy, Note, Open, Help]);
        assert_eq!(panel_order(true, true, true), vec![Line, Copy, Note, Trouble, Reset, Open, Help]);
        assert_eq!(panel_order(true, true, false), vec![Line, Copy, Trouble, Reset, Open, Help]);
        // Copy before both quiet ones; every control once.
        for (help, reset, note) in [(true, true, true), (true, false, false), (false, false, false)] {
            let order = panel_order(help, reset, note);
            let at = |c| order.iter().position(|x| *x == c);
            if help {
                assert!(at(Copy) < at(Open) && at(Copy) < at(Help));
            }
            let mut seen = order.clone();
            seen.dedup();
            assert_eq!(seen.len(), order.len());
        }
        assert!(quiet(Open, false) && quiet(Open, true));
        assert!(quiet(Help, true) && !quiet(Help, false));
        assert!(!quiet(Copy, true) && !quiet(Reset, true));
    }

    #[test]
    fn on_a_second_display_the_panel_goes_beside_settings_there() {
        let main = Rect::new(0.0, 0.0, 1512.0, 944.0);
        let second = Rect::new(1512.0, -200.0, 2560.0, 1440.0);
        let settings = Rect::new(2000.0, 300.0, 715.0, 650.0);
        let screen = screen_of(settings, &[main, second]).unwrap();
        assert_eq!(screen, second);
        let (x, _) = place_beside(settings, (248.0, 210.0), screen);
        assert_eq!(x, 2000.0 + 715.0 + 12.0);
        let straddling = Rect::new(1000.0, 100.0, 715.0, 650.0);
        assert_eq!(screen_of(straddling, &[main, second]), Some(main));
        assert_eq!(screen_of(Rect::new(9000.0, 9000.0, 100.0, 100.0), &[main, second]), Some(main));
        assert_eq!(screen_of(settings, &[]), None);
    }

    #[test]
    fn window_server_frames_turn_into_cocoa_frames() {
        let cocoa = cocoa_rect(Rect::new(10.0, 40.0, 700.0, 600.0), 944.0);
        assert_eq!(cocoa, Rect::new(10.0, 944.0 - 40.0 - 600.0, 700.0, 600.0));
    }
    #[test]
    fn an_older_press_decided_late_never_takes_the_panel_from_the_newest() {
        // A, B, A: three presses; the first A's step (macOS's request, a 2 s wait) comes back last.
        let mut guides = Guides::new();
        for id in 1..=3 {
            guides.begin(id);
        }
        assert!(guides.may_show(3));
        let on = OnScreen { dialog: false, settings: true, listed: Some(Listed::Missing), help: true };
        guides.set(3, GuideState::Shown, Some(on));
        assert!(!guides.may_show(2));
        assert!(!guides.may_show(1));
        assert_eq!(guides.status(3), (GuideState::Shown, on));
        assert_eq!(guides.status(1).0, GuideState::Replaced);
        assert_eq!(guides.status(2).0, GuideState::Replaced);
        // A late write for an old guide changes nothing: not its state, not the panel's words (help) the app reads.
        guides.set(1, GuideState::Shown, Some(OnScreen { dialog: true, settings: false, listed: Some(Listed::Off), help: false }));
        assert_eq!(guides.status(3), (GuideState::Shown, on));
    }

    #[test]
    fn a_guide_reads_waiting_from_its_press_and_how_it_ended_after() {
        let mut guides = Guides::new();
        guides.begin(1);
        assert_eq!(guides.status(1), (GuideState::Waiting, OnScreen::default()));
        guides.set(1, GuideState::Shown, None);
        guides.end(1, GuideState::Closed);
        assert_eq!(guides.status(1), (GuideState::Closed, OnScreen::default()));
        // The same id ending again (a confirmed Reset re-shows it) keeps one entry, the last.
        guides.end(1, GuideState::Given);
        assert_eq!(guides.status(1).0, GuideState::Given);
        for id in 2..40 {
            guides.begin(id);
            guides.end(id, GuideState::Ended);
        }
        assert_eq!(guides.status(39).0, GuideState::Ended);
        // Long gone: replaced, so whoever still watches it stops.
        assert_eq!(guides.status(1).0, GuideState::Replaced);
    }
    #[test]
    fn the_status_says_the_panels_words_for_the_apps_line() {
        use serde_json::json;
        // REVIEW-8b48a13f0 2: the main window's line says what the panel says (core/mac/permissionGuide.ts guideLine
        // pins the same list names: "the top list, Screen & System Audio Recording", "the Accessibility list").
        assert_eq!(list_name(Permission::ScreenRecording), "the top list, Screen & System Audio Recording");
        assert_eq!(list_name(Permission::Accessibility), "the Accessibility list");
        let help = OnScreen { dialog: false, settings: true, listed: Some(Listed::Missing), help: help_open(Listed::Missing) };
        assert_eq!(
            status_reply(GuideState::Shown, help),
            json!({"state": "shown", "dialog": false, "settings": true, "listed": "missing", "help": true})
        );
        // Gone, or not read yet: nothing on screen, no words (an app reads null as not said).
        assert_eq!(
            status_reply(GuideState::Replaced, OnScreen::default()),
            json!({"state": "replaced", "dialog": false, "settings": false, "listed": null, "help": false})
        );
    }

    #[test]
    fn the_bridge_routes_each_call_where_it_belongs() {
        use serde_json::json;
        let sr = Permission::ScreenRecording;
        let ax = Permission::Accessibility;
        // REVIEW-8b48a13f0: a given naming its guide went to the status query (its guide key matched first).
        assert_eq!(route(&json!({"guide": 7})), Call::Status(7));
        assert_eq!(route(&json!({"given": "screen_recording"})), Call::Given(sr, None));
        assert_eq!(route(&json!({"given": "screen_recording", "guide": 7})), Call::Given(sr, Some(7)));
        assert_eq!(route(&json!({"given": "accessibility", "guide": 7})), Call::Given(ax, Some(7)));
        assert_eq!(route(&json!({"permission": "accessibility"})), Call::Ask(ax));
        assert_eq!(route(&json!({"close": 7})), Call::Close(Some(7)));
        assert_eq!(route(&json!({})), Call::Close(None));
        // Nothing invalid or unknown closes what is open, nor asks for a status, nor resets.
        for call in [
            json!({"given": "chrome", "guide": 7}),
            json!({"given": "chrome"}),
            json!({"permission": "chrome"}),
            json!({"reset": "accessibility"}),
            json!({"close": "7"}),
            json!({"guide": "7"}),
            json!({"guide": -1}),
            json!({"given": 3}),
            json!({"permission": "screen_recording", "given": "screen_recording"}),
            json!(null),
            json!("screen_recording"),
            json!([1]),
        ] {
            assert!(matches!(route(&call), Call::Invalid(_)), "{call} routed to {:?}", route(&call));
        }
    }

    #[test]
    fn a_call_through_the_bridge_reaches_only_its_own_guide() {
        use serde_json::json;
        let sr = Permission::ScreenRecording;
        // What a routed call does to the panel open now (as permissions::given and permissions::close decide).
        let acts = |call: serde_json::Value, open: Option<(Permission, u64)>| match route(&call) {
            Call::Given(permission, guide) => given_applies(open, permission, guide),
            Call::Close(guide) => close_applies(open.map(|(_, id)| id), guide),
            _ => false,
        };
        // Guide 7, current: its given closes it.
        assert!(acts(json!({"given": "screen_recording", "guide": 7}), Some((sr, 7))));
        // The person closed 7 and pressed again: 8 is open. 7's late given and close leave 8 alone.
        assert!(!acts(json!({"given": "screen_recording", "guide": 7}), Some((sr, 8))));
        assert!(!acts(json!({"close": 7}), Some((sr, 8))));
        assert!(acts(json!({"close": 8}), Some((sr, 8))));
        // Another permission's given leaves it alone.
        assert!(!acts(json!({"given": "accessibility", "guide": 8}), Some((sr, 8))));
        // An older app's calls, naming no guide: the permission's given, and {} closes whatever is open.
        assert!(acts(json!({"given": "screen_recording"}), Some((sr, 8))));
        assert!(acts(json!({}), Some((sr, 8))));
        // Unknown or malformed calls touch nothing.
        for call in [json!({"reset": "screen_recording"}), json!({"close": "8"}), json!({"given": "chrome", "guide": 8}), json!(null)] {
            assert!(!acts(call, Some((sr, 8))));
        }
        // Nothing open: nothing to act on.
        assert!(!acts(json!({"given": "screen_recording", "guide": 7}), None));
    }
}
