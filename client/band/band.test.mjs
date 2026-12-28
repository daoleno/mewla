// The built band app, as the band runs it, and its signature: BUILT=<built.rpk> KEYS=<folder with its key> node --test band.test.mjs
// (KEEP_KEY=<folder> ./build.sh <built.rpk> makes both.)
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { after, test } from "node:test";
import { pathToFileURL } from "node:url";
import { files, sign, verify } from "./sign.mjs";

const dir = mkdtempSync(join(tmpdir(), "band-")), built = readFileSync(process.env.BUILT), pem = (d, n) => readFileSync(join(d, `${n}.pem`));
after(() => rmSync(dir, { recursive: true, force: true }));

test("signed again with the tool's own key, the package is the tool's, byte for byte", () => {
  assert.ok(sign(built, pem(process.env.KEYS, "private"), pem(process.env.KEYS, "certificate")).equals(built));
});

test("signed with a 4096 bit key out of a p12, as CI does it", () => {
  const ssl = (...a) => execFileSync("openssl", a, { cwd: dir, stdio: "pipe" });
  ssl("req", "-x509", "-newkey", "rsa:4096", "-nodes", "-days", "1", "-subj", "/CN=test", "-keyout", "k.pem", "-out", "c.pem");
  ssl("pkcs12", "-export", "-inkey", "k.pem", "-in", "c.pem", "-name", "test", "-passout", "pass:x", "-out", "k.p12");
  ssl("pkcs12", "-in", "k.p12", "-passin", "pass:x", "-nodes", "-nocerts", "-out", "private.pem");
  ssl("pkcs12", "-in", "k.p12", "-passin", "pass:x", "-nokeys", "-clcerts", "-out", "certificate.pem");
  const signed = sign(built, pem(dir, "private"), pem(dir, "certificate")), cert = verify(signed);
  assert.equal(cert.publicKey.asymmetricKeyDetails.modulusLength, 4096);
  const before = files(built), now = files(signed);
  assert.deepEqual([...now.keys()], [...before.keys()]);
  for (const [path, bytes] of now) if (path !== "META-INF/CERT") assert.ok(bytes.equals(before.get(path)), path);
  writeFileSync(join(dir, "signed.rpk"), signed);
  execFileSync("unzip", ["-tq", join(dir, "signed.rpk")]);
  // One changed byte anywhere is found.
  for (const at of [70, Math.floor(signed.length / 2), signed.length - 30]) {
    const other = Buffer.from(signed);
    other[at] ^= 1;
    assert.throws(() => verify(other), undefined, `byte ${at}`);
  }
});

// --- the band, as far as the app uses it
const page = files(built).get("pages/index/index.js");
writeFileSync(join(dir, "page.mjs"), page);
const { default: load } = await import(pathToFileURL(join(dir, "page.mjs")));
const FILE = "internal://files/link.txt", NUM = { t: "num", n: 2, r: 3, id: 1766612345678 };

function band({ disk = {}, online = true, readLate = false, writeFails = false, diagnosis = { status: 0 } } = {}) {
  const b = { disk, sent: [], closed: 0, timers: [] };
  let read;
  const conn = {
    getReadyState: (o) => o.success({ status: online ? 1 : 2 }),
    diagnosis: (o) => (diagnosis.code ? o.fail("no", diagnosis.code) : o.success(diagnosis)),
    send: (o) => { b.sent.push(JSON.parse(JSON.stringify(o.data))); o.success(); },
  };
  const mods = {
    "system.interconnect": { instance: () => conn },
    "system.app": { terminate: () => b.closed++ },
    "system.file": {
      readText: (o) => { read = () => (o.uri in disk ? o.success({ text: disk[o.uri] }) : o.fail("no file", 301)); if (!readLate) read(); },
      writeText: (o) => { if (writeFails) return o.fail("io", 300); disk[o.uri] = o.text; o.success(); },
    },
  };
  globalThis.$app_require$ = (n) => mods[n.replace("@app-module/", "")];
  const out = {}, exp = {};
  load({ setTimeout: (f) => b.timers.push(f), clearTimeout() {} }, null, null, out, null);
  out.entry(exp);
  b.vm = Object.assign(Object.create(exp.default), exp.default.data);
  b.vm.onInit();
  return Object.assign(b, { conn, lateRead: () => read(), text: () => disk[FILE] });
}

test("it is Mewla's: the package's name", () => {
  assert.equal(JSON.parse(files(built).get("manifest.json")).package, "ai.mewla");
});

test("first opening: a file without numbers, and ready", () => {
  const b = band();
  assert.deepEqual(b.sent, [{ t: "ready" }]);
  assert.match(b.text(), /^v=1\nn=\nr=\nid=\nat=\d+\n$/);
  assert.deepEqual([b.vm.line, b.vm.phone], ["准备好了", "手机已连上"]);
});

test("numbers are written, answered, shown, and the app goes back to the face", () => {
  const b = band();
  b.conn.onmessage({ data: JSON.stringify(NUM) });
  assert.match(b.text(), /^v=1\nn=2\nr=3\nid=1766612345678\nat=\d+\n$/);
  assert.deepEqual(b.sent.at(-1), { t: "ack", id: NUM.id, ok: 1 });
  assert.deepEqual([b.vm.need, b.vm.run], ["2 等你", "3 件在飞"]);
  b.timers.forEach((f) => f());
  assert.equal(b.closed, 1);
});

test("anything else is not written", () => {
  const b = band(), before = b.text();
  for (const m of ["", "x", "{}", "null", { t: "num" }, { ...NUM, n: -1 }, { ...NUM, r: undefined }, { ...NUM, r: 1.5 }, { ...NUM, n: 10000 }, { ...NUM, n: "2" }, { ...NUM, id: 0 }]) b.conn.onmessage({ data: m });
  assert.equal(b.text(), before);
  assert.equal(b.sent.length, 1);
});

test("numbers that come before the first look are not lost; a file it cannot write is said on both sides", () => {
  const late = band({ readLate: true });
  late.conn.onmessage({ data: NUM });
  late.lateRead();
  assert.match(late.text(), /\nn=2\n/);
  const broken = band({ writeFails: true });
  broken.conn.onmessage({ data: NUM });
  assert.equal(broken.vm.line, "写不了文件");
  assert.deepEqual(broken.sent.at(-1), { t: "ack", id: NUM.id, ok: 0, err: "300" });
});

test("the phone does not take it for Mewla's: the number of the refusal stays on the screen", () => {
  const no = (o) => band({ online: false, ...o }).vm.phone;
  assert.equal(no({ diagnosis: { status: 1001 } }), "手机连不上 1001");
  assert.equal(no({ diagnosis: { status: 1000 } }), "手机连不上 1000");
  assert.equal(no({ diagnosis: { code: 204 } }), "手机连不上 204");
  assert.equal(no({ diagnosis: { code: 1006 } }), "等手机");
  assert.equal(no({ diagnosis: { status: 0 } }), "手机已连上");
});
