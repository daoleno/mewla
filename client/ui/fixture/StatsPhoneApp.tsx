// Stats opened for scripts/shots/stats-phone.mjs: a phone's browser draws no cat panel (the computer page, the way to
// Stats), so this entry opens Stats itself a moment after the fixture computer is up. Never bundled.
import "./StatsApp";
import { openPage } from "../shell/nav";

setTimeout(() => openPage({ name: "stats" }), 2500);
