// Six computers paired, for the switch between them (imported first by QuickSwitchApp.tsx). Invented names.
import { Storage } from "nsh";
import { SIX } from "./sixComputers";
import { storage } from "./scenario";

const servers = SIX.map((c, i) => ({ id: `s${i + 1}`, name: c.name, url: `ws://127.0.0.1:${i + 1}/ws`, daemonId: c.id, daemonPublicKey: "b".repeat(64) }));
for (const [key, value] of Object.entries({ ...storage, "mewla:v3:servers": JSON.stringify(servers), "mewla:v1:recent_computers": '["s1","s3","s2"]' })) void Storage.setItem(key, value);
