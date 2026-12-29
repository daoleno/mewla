import { host, platform } from "nsh";
import type { AppBuild, AppChannel } from "../core/platform";
import { parsePhoneKinds } from "../core/phone/data";
import type { DistributionChannel, UpdateHostInfo } from "../core/update/appUpdate";

const CHANNELS: Partial<Record<DistributionChannel, AppChannel>> = { "github-apk": "github", "play-store": "play", "app-store": "app-store", testflight: "testflight" };

let build: AppBuild = {};

/** Which build this is, as far as its host has said: the connection tells the computer (core/frames.ts). */
export const appBuild = (): AppBuild => build;

/** Asks the host. The app waits for it a moment before it first connects, so that the first connection says it. */
export async function readAppBuild(): Promise<void> {
  if (!host.available() || (platform.os !== "android" && platform.os !== "ios")) return;
  const info = await host.call<UpdateHostInfo>("update.info").catch(() => null);
  const channel = info ? CHANNELS[info.distribution as DistributionChannel] : undefined;
  build = { channel };
  if (platform.os !== "android") return;
  // A build without phone data has no such call; only the Play build is known to be one. Any other failure says nothing.
  const kinds = await host.call("phoneData.status").then((status) => parsePhoneKinds(status)?.map((k) => k.kind), () => (channel === "play" ? [] : undefined));
  build = { channel, phoneKinds: kinds };
}
