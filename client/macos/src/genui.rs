//! `mewla.genuiCard` (client/ui/chat/genui/contract.ts), as client/android's GenuiCard.kt: an agent's UI card, a TSX
//! module the computer compiled, run in an NSH engine (`AppView`) of its own inside a chat row. The card's VM gets
//! tight limits and, of what NSH can reach, only the host's `genui.*` functions, which this component answers:
//! `genui.size {height}` (the row takes it), `genui.send {…}` (the person pressed something meant for the agent) and
//! `genui.state {…}` (state to keep, handed back as `host.params.params.state` on the next load).
//!
//! Props: `source` (the bundle's JS), `params`, `scheme` (`light` / `dark`: the app's). Events: `size`, `send`,
//! `state`, `ready {ms}` (load to the first size), `error {message}`.

#[cfg(target_os = "macos")]
pub use component::register;

#[cfg(target_os = "macos")]
mod component {
    use std::rc::Rc;
    use std::sync::Arc;
    use std::sync::atomic::{AtomicBool, Ordering};
    use std::time::{Duration, Instant};

    use nsh_platform_macos::{
        AppOptions, AppView, Appearance, Bundle, ComponentContext, Components, Limits, NativeComponent,
    };
    use objc2::MainThreadMarker;
    use objc2::rc::Retained;
    use objc2_app_kit::NSView;
    use serde_json::{Map, Value, json};

    /// What a card may declare and what it is granted: the host's `genui.*` functions, nothing else.
    const CAPABILITIES: &str = r#"{"host":["genui.*"]}"#;
    /// The row's height before the card says how tall it is (an engine lays out in a frame of some size).
    const PLACEHOLDER: f32 = 300.0;

    struct Card {
        ctx: ComponentContext,
        holder: Retained<NSView>,
        app: Option<Rc<AppView>>,
        source: Option<String>,
        params: Value,
        scheme: String,
        loaded: Option<u64>,
    }

    fn digest(text: &str) -> u64 {
        use std::hash::{Hash, Hasher};
        let mut h = std::collections::hash_map::DefaultHasher::new();
        text.hash(&mut h);
        h.finish()
    }

    impl Card {
        fn load(&mut self) {
            let Some(code) = self.source.clone() else { return };
            let key = digest(&code);
            if self.loaded == Some(key) {
                return;
            }
            self.loaded = Some(key);
            if let Some(old) = self.app.take() {
                old.stop();
                old.view().removeFromSuperview();
            }
            let Some(mtm) = MainThreadMarker::new() else { return };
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
            let host = app.host();
            let started = Instant::now();
            let sized = Arc::new(AtomicBool::new(false));
            let ctx = self.ctx.clone();
            host.handle("genui.size", move |call| {
                let height = call.data().get("height").and_then(Value::as_f64).unwrap_or(0.0) as f32;
                ctx.set_size(0.0, height);
                if !sized.swap(true, Ordering::SeqCst) {
                    ctx.emit("ready", json!({ "ms": started.elapsed().as_millis() as u64 }));
                }
                ctx.emit("size", json!({ "height": height }));
                call.resolve(Value::Null);
            });
            let ctx = self.ctx.clone();
            host.handle("genui.send", move |mut call| {
                ctx.emit("send", call.take_data());
                call.resolve(Value::Null);
            });
            let ctx = self.ctx.clone();
            host.handle("genui.state", move |mut call| {
                ctx.emit("state", call.take_data());
                call.resolve(Value::Null);
            });
            let mut params = Map::new();
            params.insert("scheme".into(), json!(self.scheme));
            params.insert("params".into(), self.params.clone());
            host.set_params(params);
            let mut bundle = match Bundle::source(code).with_capabilities_json(Some(CAPABILITIES)) {
                Ok(bundle) => bundle,
                Err(err) => return self.ctx.emit("error", json!({ "message": err })),
            };
            bundle.policy.granted = nsh_engine::parse_capabilities(CAPABILITIES).ok();
            bundle.app_id = Some("ai.mewla.card".into());
            let view = app.view();
            view.setFrame(self.holder.bounds());
            self.holder.addSubview(&view);
            self.ctx.set_size(0.0, PLACEHOLDER);
            app.load(bundle.into());
            self.app = Some(app);
        }
    }

    impl NativeComponent for Card {
        fn view(&self) -> Retained<NSView> {
            self.holder.clone()
        }

        fn set_prop(&mut self, name: &str, value: Option<&Value>) {
            match name {
                "source" => self.source = value.and_then(Value::as_str).map(str::to_string),
                // Read at load: the contract lists `source` last, so a card's props are all here when it loads.
                "params" => {
                    self.params = value.cloned().unwrap_or(Value::Null);
                    return;
                }
                "scheme" => {
                    self.scheme = if value.and_then(Value::as_str) == Some("dark") { "dark".into() } else { "light".into() };
                    if let Some(app) = &self.app {
                        app.set_appearance(if self.scheme == "dark" { Appearance::Dark } else { Appearance::Light });
                        let _ = app.host().send("genui.scheme", json!(self.scheme));
                    }
                    return;
                }
                _ => return,
            }
            self.load();
        }
    }

    impl Drop for Card {
        fn drop(&mut self) {
            if let Some(app) = self.app.take() {
                app.stop();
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
                Box::new(Card { ctx, holder, app: None, source: None, params: Value::Null, scheme: "light".into(), loaded: None })
            }),
        );
    }
}
