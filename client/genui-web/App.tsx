// The browser's card runtime (client/ui/web/host.js, `mewla.genuiCard`): `nsh package --target web` links an app's
// runtime with only what the app imports, and the Mewla app's own leaves out most of what a card may use. This app
// imports all of `nsh`, `nsh/base` and `nsh/base/plot` (daemon/genui: the modules a card may import), whole, so its
// runtime runs any card that `mewla ui check` passes; scripts/build-web-ui.sh ships that runtime's WebAssembly as
// /card/runtime.wasm. The app itself is never shown.
import * as nsh from "nsh";
import * as base from "nsh/base";
import * as plot from "nsh/base/plot";

const linked = [nsh, base, plot];

nsh.mount(() => <nsh.View>{linked.length === 0 ? null : null}</nsh.View>);
