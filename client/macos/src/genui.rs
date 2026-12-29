//! `mewla.genuiCard` (client/ui/chat/genui/contract.ts), as client/android's GenuiCard.kt: an agent's UI card, a TSX
//! module or an answer the computer compiled, run in an NSH engine (`AppView`) of its own inside a chat row. The card's
//! VM gets tight limits and, of what NSH can reach, only the host's `genui.*` functions, which this component answers:
//! `genui.size {height}` (the row takes it), `genui.send {…}` (the person pressed something meant for the agent),
//! `genui.state {…}` (state to keep, handed back as `host.params.params.state` on the next load and to the next version),
//! `genui.image {query}` (a picture for its words: the app sends pictures as `genui.images`) and `genui.error` (what its
//! error boundary caught). An `<Html>` part (`genui.html`) is not drawn on the Mac yet: its place says so.
//!
//! Props: `scheme`, `params` (`{state, answered, images}`, read at load), `answered`, `pictures`, `zoom` (the windows'
//! zoom, which NSH gives this engine no share of: it is a view of its own), `htmlPage`, `slot` and
//! `source` (the bundle's JS, last). A new `source` is a newer version of a card still being written: it loads behind
//! the one shown, starts from the state the person left, and takes its place once it has laid out. Events: `size`,
//! `send`, `state`, `image`, `ready {ms}` (load to the first size), `error {message}`.

#[cfg(target_os = "macos")]
pub use component::register;

#[cfg(target_os = "macos")]
mod component {
    use std::cell::RefCell;
    use std::collections::HashMap;
    use std::rc::{Rc, Weak};
    use std::sync::atomic::{AtomicU64, Ordering};
    use std::time::{Duration, Instant};

    use nsh_platform_macos::{
        AppOptions, AppView, Appearance, Bundle, ComponentContext, Components, Limits, NativeComponent,
    };
    use objc2::MainThreadMarker;
    use objc2::rc::Retained;
    use objc2_app_kit::{NSAutoresizingMaskOptions, NSView};
    use serde_json::{Map, Value, json};

    /// What a card may declare and what it is granted: the host's `genui.*` functions, nothing else.
    const CAPABILITIES: &str = r#"{"host":["genui.*"]}"#;
    /// The row's height before the card says how tall it is (an engine lays out in a frame of some size).
    const PLACEHOLDER: f32 = 120.0;

    /// One engine of a card: the bundle's digest, its view, the height it laid out at.
    struct Engine {
        serial: u64,
        key: u64,
        app: Rc<AppView>,
        height: f32,
        laid_out: bool,
        /// The card's state this engine started from, and whether it is a version started again for a newer one.
        from: Map<String, Value>,
        again: bool,
    }

    struct Inner {
        id: u64,
        ctx: ComponentContext,
        holder: Retained<NSView>,
        shown: Option<Engine>,
        next: Option<Engine>,
        source: Option<String>,
        params: Value,
        pictures: Value,
        scheme: String,
        zoom: f32,
        sized: bool,
        started: Instant,
        /// The card's state as its engines last told it: a new version starts from it.
        kept: Map<String, Value>,
    }

    struct Card(Rc<RefCell<Inner>>);

    static SERIALS: AtomicU64 = AtomicU64::new(1);

    thread_local! {
        /// The cards that run, by id, for what their engines tell them on the main thread.
        static CARDS: RefCell<HashMap<u64, Weak<RefCell<Inner>>>> = RefCell::new(HashMap::new());
    }

    fn digest(text: &str) -> u64 {
        use std::hash::{Hash, Hasher};
        let mut h = std::collections::hash_map::DefaultHasher::new();
        text.hash(&mut h);
        h.finish()
    }

    /// Runs `then` on the main thread with the card `id`, if it still runs.
    fn on_main(id: u64, then: impl FnOnce(&mut Inner) + Send + 'static) {
        dispatch2::DispatchQueue::main().exec_async(move || {
            let Some(card) = CARDS.with(|cards| cards.borrow().get(&id).and_then(Weak::upgrade)) else { return };
            then(&mut card.borrow_mut());
        });
    }

    impl Inner {
        fn load(&mut self) {
            let Some(code) = self.source.clone() else { return };
            let key = digest(&code);
            if self.shown.as_ref().is_some_and(|e| e.key == key) || self.next.as_ref().is_some_and(|e| e.key == key) {
                return;
            }
            if let Some(old) = self.next.take() {
                drop_engine(old);
            }
            let Some(engine) = self.start(code, key) else { return };
            if self.shown.is_none() {
                self.started = Instant::now();
                if !self.sized {
                    self.ctx.set_size(0.0, PLACEHOLDER * self.zoom);
                }
                self.shown = Some(engine);
            } else {
                // Behind the one shown, unseen, until it has laid out.
                engine.app.view().setAlphaValue(0.0);
                self.next = Some(engine);
            }
        }

        fn start(&mut self, code: String, key: u64) -> Option<Engine> {
            let mtm = MainThreadMarker::new()?;
            let limits = Limits {
                memory_bytes: 64 << 20,
                load_budget: Duration::from_secs(5),
                call_budget: Duration::from_secs(1),
                max_nodes: 20_000,
                ..Limits::default()
            };
            let options = AppOptions {
                app_id: "ai.mewla.card".into(),
                limits,
                appearance: if self.scheme == "dark" { Appearance::Dark } else { Appearance::Light },
                ..AppOptions::default()
            };
            let app = AppView::new(mtm, options);
            app.set_ui_scale(self.zoom);
            let host = app.host();
            let (id, serial) = (self.id, SERIALS.fetch_add(1, Ordering::Relaxed));
            host.handle("genui.size", move |call| {
                let height = call.data().get("height").and_then(Value::as_f64).unwrap_or(0.0) as f32;
                on_main(id, move |card| card.sized(serial, height));
                call.resolve(Value::Null);
            });
            host.handle("genui.send", move |mut call| {
                let data = call.take_data();
                on_main(id, move |card| card.said(serial, "send", data));
                call.resolve(Value::Null);
            });
            host.handle("genui.state", move |mut call| {
                let data = call.take_data();
                on_main(id, move |card| card.state_of(serial, data));
                call.resolve(Value::Null);
            });
            host.handle("genui.image", move |mut call| {
                let data = call.take_data();
                on_main(id, move |card| card.ctx.emit("image", data));
                call.resolve(Value::Null);
            });
            // An `<Html>` part: not drawn on the Mac yet (its place shows a note from the frame).
            host.handle("genui.html", move |call| call.resolve(Value::Null));
            // What the card's error boundary caught. (AppView has no error listener as Android's NshView has: an
            // exception in a handler is logged, not reported.)
            host.handle("genui.error", move |mut call| {
                let message = call.take_data().get("message").and_then(Value::as_str).unwrap_or("the card failed").to_string();
                on_main(id, move |card| card.said(serial, "error", json!({ "message": message })));
                call.resolve(Value::Null);
            });
            // The state the person left: what the app knew when it gave this version, and what the engines told since.
            let mut input = self.params.as_object().cloned().unwrap_or_default();
            let mut state = input.get("state").and_then(Value::as_object).cloned().unwrap_or_default();
            state.extend(self.kept.clone());
            input.insert("state".into(), Value::Object(state));
            if !self.pictures.is_null() {
                input.insert("images".into(), self.pictures.clone());
            }
            let mut params = Map::new();
            params.insert("scheme".into(), json!(self.scheme));
            params.insert("params".into(), Value::Object(input));
            host.set_params(params);
            let mut bundle = match Bundle::source(code).with_capabilities_json(Some(CAPABILITIES)) {
                Ok(bundle) => bundle,
                Err(err) => {
                    self.ctx.emit("error", json!({ "message": err }));
                    return None;
                }
            };
            bundle.policy.granted = nsh_engine::parse_capabilities(CAPABILITIES).ok();
            bundle.app_id = Some("ai.mewla.card".into());
            let view = app.view();
            view.setFrame(self.holder.bounds());
            // The card's engine fills its row as the row takes the card's height: an engine left at the frame it was
            // loaded at (the placeholder) laid out and painted only that much of a taller card.
            view.setAutoresizingMask(NSAutoresizingMaskOptions::ViewWidthSizable | NSAutoresizingMaskOptions::ViewHeightSizable);
            self.holder.addSubview(&view);
            LIVE.with(|live| {
                let mut live = live.borrow_mut();
                if !live.iter().any(|v| std::ptr::eq(&**v, &*self.holder)) {
                    live.push(self.holder.clone());
                }
            });
            heal_soon();
            app.load(bundle.into());
            Some(Engine { serial, key, app, height: 0.0, laid_out: false, from: self.kept.clone(), again: false })
        }

        fn sized(&mut self, serial: u64, height: f32) {
            if let Some(engine) = self.shown.as_mut().filter(|e| e.serial == serial) {
                engine.height = height;
                engine.laid_out = true;
                self.shown_size(height);
            } else if let Some(engine) = self.next.as_mut().filter(|e| e.serial == serial) {
                engine.height = height;
                engine.laid_out = true;
                self.swap();
            }
        }

        fn swap(&mut self) {
            let Some(incoming) = self.next.take() else { return };
            if !incoming.again && incoming.from != self.kept {
                // The person moved the card after this version started: it starts again from that, once (a card whose
                // own timer moves its state would otherwise start every version again and never show one).
                drop_engine(incoming);
                self.load();
                if let Some(next) = self.next.as_mut() {
                    next.again = true;
                }
                return;
            }
            incoming.app.view().setAlphaValue(1.0);
            let height = incoming.height;
            if let Some(outgoing) = self.shown.replace(incoming) {
                drop_engine(outgoing);
            }
            self.shown_size(height);
        }

        fn shown_size(&mut self, height: f32) {
            // The card says its height in its own points; its row takes the platform's.
            self.ctx.set_size(0.0, height * self.zoom);
            if !self.sized {
                self.sized = true;
                self.ctx.emit("ready", json!({ "ms": self.started.elapsed().as_millis() as u64 }));
            }
            self.ctx.emit("size", json!({ "height": height }));
        }

        fn is_shown(&self, serial: u64) -> bool {
            self.shown.as_ref().is_some_and(|e| e.serial == serial)
        }

        fn said(&mut self, serial: u64, event: &str, data: Value) {
            if self.is_shown(serial) {
                self.ctx.emit(event, data);
            }
        }

        fn state_of(&mut self, serial: u64, data: Value) {
            // Only the version shown speaks for the person: one loading behind it starts from this.
            if !self.is_shown(serial) {
                return;
            }
            if let Some(state) = data.get("state").and_then(Value::as_object) {
                self.kept = state.clone();
            }
            self.ctx.emit("state", data);
        }

        fn engines(&self) -> impl Iterator<Item = &Engine> {
            self.shown.iter().chain(self.next.iter())
        }
    }

    fn drop_engine(engine: Engine) {
        engine.app.stop();
        engine.app.view().removeFromSuperview();
    }

    thread_local! {
        /// The views of the cards that run (main thread), and whether a heal pass is scheduled.
        static LIVE: RefCell<Vec<Retained<NSView>>> = const { RefCell::new(Vec::new()) };
        static HEALING: std::cell::Cell<bool> = const { std::cell::Cell::new(false) };
    }

    /// A card's texts drawn again on the main thread (text_heal.rs). On the runner's Mac a card engine's texts painted
    /// while off screen or past its first frame (a card scrolled into view, one that grew) showed no ink until redrawn,
    /// so while cards run, their layers are passed over every 0.7 s: a text redrawn once holds Core Animation's own
    /// backing store, so a pass finds only the texts that came since and costs a walk of the cards' layers.
    fn heal_soon() {
        if HEALING.with(|h| h.replace(true)) {
            return;
        }
        let Ok(when) = dispatch2::DispatchTime::try_from(Duration::from_millis(700)) else { return };
        let _ = dispatch2::DispatchQueue::main().after(when, || {
            HEALING.with(|h| h.set(false));
            let any = LIVE.with(|live| {
                let live = live.borrow();
                for view in live.iter() {
                    if let Some(layer) = view.layer() {
                        crate::text_heal::heal_tree(&layer);
                    }
                }
                !live.is_empty()
            });
            if any {
                heal_soon();
            }
        });
    }

    impl NativeComponent for Card {
        fn view(&self) -> Retained<NSView> {
            self.0.borrow().holder.clone()
        }

        fn set_prop(&mut self, name: &str, value: Option<&Value>) {
            let mut card = self.0.borrow_mut();
            match name {
                "source" => card.source = value.and_then(Value::as_str).map(str::to_string),
                // What the person sent from the card: it may show itself done.
                "answered" => {
                    for engine in card.engines() {
                        let _ = engine.app.host().send("genui.answered", value.cloned().unwrap_or(Value::Null));
                    }
                    return;
                }
                "pictures" => {
                    card.pictures = value.cloned().unwrap_or(Value::Null);
                    for engine in card.engines() {
                        let _ = engine.app.host().send("genui.images", card.pictures.clone());
                    }
                    return;
                }
                // Read at load: the contract lists `source` last, so a card's props are all here when it loads.
                "params" => {
                    card.params = value.cloned().unwrap_or(Value::Null);
                    return;
                }
                "zoom" => {
                    card.zoom = value.and_then(Value::as_f64).unwrap_or(1.0) as f32;
                    for engine in card.engines() {
                        engine.app.set_ui_scale(card.zoom);
                    }
                    if let Some(height) = card.shown.as_ref().filter(|e| e.laid_out).map(|e| e.height) {
                        card.shown_size(height);
                    }
                    return;
                }
                "scheme" => {
                    card.scheme = if value.and_then(Value::as_str) == Some("dark") { "dark".into() } else { "light".into() };
                    let dark = card.scheme == "dark";
                    for engine in card.engines() {
                        engine.app.set_appearance(if dark { Appearance::Dark } else { Appearance::Light });
                        let _ = engine.app.host().send("genui.scheme", json!(if dark { "dark" } else { "light" }));
                    }
                    return;
                }
                _ => return,
            }
            card.load();
        }
    }

    impl Drop for Card {
        fn drop(&mut self) {
            let mut card = self.0.borrow_mut();
            CARDS.with(|cards| cards.borrow_mut().remove(&card.id));
            LIVE.with(|live| live.borrow_mut().retain(|v| !std::ptr::eq(&**v, &*card.holder)));
            if let Some(engine) = card.next.take() {
                drop_engine(engine);
            }
            if let Some(engine) = card.shown.take() {
                drop_engine(engine);
            }
        }
    }

    pub fn register(components: &Components) {
        components.register(
            "mewla.genuiCard",
            Rc::new(|ctx: ComponentContext| -> Box<dyn NativeComponent> {
                let mtm = MainThreadMarker::new().expect("native components are made on the main thread");
                let holder = NSView::new(mtm);
                holder.setAutoresizesSubviews(true);
                let id = SERIALS.fetch_add(1, Ordering::Relaxed);
                let inner = Rc::new(RefCell::new(Inner {
                    id,
                    ctx,
                    holder,
                    shown: None,
                    next: None,
                    source: None,
                    params: Value::Null,
                    pictures: Value::Null,
                    scheme: "light".into(),
                    zoom: 1.0,
                    sized: false,
                    started: Instant::now(),
                    kept: Map::new(),
                }));
                CARDS.with(|cards| cards.borrow_mut().insert(id, Rc::downgrade(&inner)));
                Box::new(Card(inner))
            }),
        );
    }
}
