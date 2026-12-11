import { expect, test } from "bun:test";
import { buildAuthorizationHeader, getOrCreateLocalDeviceIdentity } from "./auth";
import { installMemoryPlatform, memoryStore } from "./testing/memoryPlatform";

test("the device key the Expo app stored is the one this app signs with", async () => {
  const secure = memoryStore({
    "mewla.device.v3.id": "phone-1",
    "mewla.device.v3.name": "Pixel",
    "mewla.device.v3.seed": "1".repeat(64),
    "mewla.device.v3.public-key": "2".repeat(64),
  });
  installMemoryPlatform({ secure });
  expect(await getOrCreateLocalDeviceIdentity()).toMatchObject({ deviceId: "phone-1", deviceName: "Pixel" });
});

test("a secure store that can't read the key fails the sign-in and never writes a new key over it", async () => {
  const secure = memoryStore();
  let writes = 0;
  installMemoryPlatform({
    secure: {
      ...secure,
      getItem: () => Promise.reject(new Error("the key that protects it is missing")),
      setItem: async () => void writes++,
    },
  });
  await expect(getOrCreateLocalDeviceIdentity()).rejects.toThrow("missing");
  expect(writes).toBe(0);
});

test("the device key is read from the secure store once, not on every connect (owner 12-11: a hung read held a reconnect 30 s)", async () => {
  const secure = memoryStore({
    "mewla.device.v3.id": "phone-1",
    "mewla.device.v3.name": "Pixel",
    "mewla.device.v3.seed": "1".repeat(64),
    "mewla.device.v3.public-key": "2".repeat(64),
  });
  let reads = 0;
  installMemoryPlatform({ secure: { ...secure, getItem: (key) => (reads++, secure.getItem(key)) } });
  await buildAuthorizationHeader({ daemonId: "a".repeat(64), purpose: "mewla-connect" });
  await buildAuthorizationHeader({ daemonId: "a".repeat(64), purpose: "mewla-connect" });
  expect(reads).toBe(4);
});

test("a read that failed is not kept: the next connect reads the key again", async () => {
  const secure = memoryStore({
    "mewla.device.v3.id": "phone-1",
    "mewla.device.v3.name": "Pixel",
    "mewla.device.v3.seed": "1".repeat(64),
    "mewla.device.v3.public-key": "2".repeat(64),
  });
  let failing = true;
  installMemoryPlatform({ secure: { ...secure, getItem: (key) => (failing ? Promise.reject(new Error("secure.get timed out after 30000 ms")) : secure.getItem(key)) } });
  await expect(getOrCreateLocalDeviceIdentity()).rejects.toThrow("timed out");
  failing = false;
  expect(await getOrCreateLocalDeviceIdentity()).toMatchObject({ deviceId: "phone-1" });
});
