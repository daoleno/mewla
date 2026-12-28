// Signs a band app (.rpk) with a key of ours, with nothing but Node: the release key never meets the build tool and its 712 packages.
//   node sign.mjs sign <built.rpk> <key.pem> <certificate.pem> <out.rpk>
//   node sign.mjs verify <signed.rpk> [<SHA-256 of the certificate, hex>]
//
// An .rpk is a zip with a block before its central directory, as an APK has one: "RPK Sig Block 42". It holds two signatures, both
// RSA with SHA-256 (0x0103): one over the digest of the zip's three parts (0x01000101), one over the SHA-256 of each file, named by the
// CRC-32 of its path (0x01000201). META-INF/CERT is a zip signed the same way. The layout was read from aiot-toolkit 2.0.5 (ISC), and
// sign.test.mjs holds this to what that tool writes.
import { createHash, createPrivateKey, createSign, createVerify, X509Certificate } from "node:crypto";
import { readFileSync, writeFileSync } from "node:fs";
import { crc32, deflateRawSync, inflateRawSync } from "node:zlib";
import { fileURLToPath } from "node:url";

const MAGIC = Buffer.from("RPK Sig Block 42"), RSA_SHA256 = 0x0103, WHOLE = 0x01000101, FILES = 0x01000201;
const CERT = "META-INF/CERT", INNER = "hash.json";
const sha256 = (...parts) => parts.reduce((h, p) => h.update(p), createHash("sha256")).digest();
const u32 = (...n) => { const b = Buffer.alloc(4 * n.length); n.forEach((v, i) => b.writeUInt32LE(v >>> 0, 4 * i)); return b; };
const sized = (...parts) => { const body = Buffer.concat(parts); return Buffer.concat([u32(body.length), body]); };

/** The zip's three parts, its block (none when unsigned) and its files. */
function read(zip) {
  let end = zip.length - 22;
  while (end >= 0 && zip.readUInt32LE(end) !== 0x06054b50) end--;
  if (end < 0) throw new Error("not a zip");
  const central = zip.readUInt32LE(end + 16);
  let files = central, block = null;
  if (zip.subarray(central - 16, central).equals(MAGIC)) {
    files = central - 8 - zip.readUInt32LE(central - 24);
    block = zip.subarray(files, central);
  }
  const entries = [];
  for (let at = central; at < end;) {
    if (zip.readUInt32LE(at) !== 0x02014b50) throw new Error("the zip's directory is damaged");
    const size = zip.readUInt32LE(at + 20), name = zip.readUInt16LE(at + 28), more = zip.readUInt16LE(at + 30) + zip.readUInt16LE(at + 32), local = zip.readUInt32LE(at + 42);
    const body = local + 30 + zip.readUInt16LE(local + 26) + zip.readUInt16LE(local + 28);
    entries.push({ path: zip.toString("utf8", at + 46, at + 46 + name), method: zip.readUInt16LE(at + 10), record: Buffer.from(zip.subarray(at, at + 46 + name + more)),
      header: Buffer.from(zip.subarray(local, body)), packed: zip.subarray(body, body + size) });
    at += 46 + name + more;
  }
  return { files: zip.subarray(0, files), central: zip.subarray(central, end), end: Buffer.from(zip.subarray(end)), block, entries };
}

const content = (e) => (e.method === 0 ? e.packed : inflateRawSync(e.packed));

/** The same zip without a block, META-INF/CERT replaced when given. */
function rebuild({ entries, end }, cert) {
  const files = [], central = [];
  let at = 0;
  for (const e of entries) {
    const header = Buffer.from(e.header), record = Buffer.from(e.record);
    let packed = e.packed;
    if (cert && e.path === CERT && !cert.equals(content(e))) {
      packed = e.method === 0 ? cert : deflateRawSync(cert, { level: 9 });
      const sizes = u32(crc32(cert), packed.length, cert.length);
      sizes.copy(header, 14);
      sizes.copy(record, 16);
    }
    record.writeUInt32LE(at, 42);
    files.push(header, packed);
    central.push(record);
    at += header.length + packed.length;
  }
  const tail = Buffer.from(end), size = central.reduce((n, r) => n + r.length, 0);
  tail.writeUInt32LE(size, 12);
  tail.writeUInt32LE(at, 16);
  return Buffer.concat([...files, ...central, tail]);
}

/** The digest of the whole: each part, then the three digests. The end counts as it is without a block. */
function whole(files, central, end) {
  const bare = Buffer.from(end);
  bare.writeUInt32LE(files.length, 16);
  const parts = [files, central, bare].map((p) => sha256(Buffer.from([0xa5]), u32(p.length), p));
  return sha256(Buffer.from([0x5a]), u32(3), ...parts);
}

const digests = (list) => Buffer.concat([u32(RSA_SHA256), ...list.map(({ path, hash }) => {
  const b = Buffer.alloc(6);
  b.writeUInt32LE(crc32(path), 0);
  b.writeUInt16LE(hash.length, 4);
  return Buffer.concat([b, hash]);
})]);

function addBlock(zip, list, key, cert) {
  const { files, central, end } = read(zip), rsa = (data) => createSign("RSA-SHA256").update(data).sign(key);
  const signature = (data) => sized(u32(RSA_SHA256), sized(rsa(data)));
  const signed = Buffer.concat([sized(sized(u32(RSA_SHA256), sized(whole(files, central, end)))), sized(sized(cert.raw)), u32(0)]);
  const signer = sized(sized(signed), sized(signature(signed)), sized(cert.publicKey.export({ type: "spki", format: "der" })));
  const each = digests(list), pair = (id, value) => { const v = Buffer.concat([u32(id), sized(value)]); return Buffer.concat([u32(v.length, 0), v]); };
  const pairs = Buffer.concat([pair(WHOLE, signer), pair(FILES, Buffer.concat([sized(each), signature(each)]))]);
  const size = u32(pairs.length + 24, 0), tail = Buffer.from(end);
  tail.writeUInt32LE(files.length + 8 + pairs.length + 24, 16);
  return Buffer.concat([files, size, pairs, size, MAGIC, central, tail]);
}

const listed = (rpk) => rpk.entries.filter((e) => !e.path.endsWith("/")).map((e) => ({ path: e.path, hash: sha256(content(e)) }));

export function sign(built, keyPem, certPem) {
  const key = createPrivateKey(keyPem), cert = new X509Certificate(certPem);
  if (!cert.checkPrivateKey(key)) throw new Error("the certificate is not this key's");
  const rpk = read(built), old = rpk.entries.find((e) => e.path === CERT);
  if (!old) throw new Error(`no ${CERT} in the package`);
  const inner = rebuild(read(content(old)));
  const zip = rebuild(rpk, addBlock(inner, [{ path: INNER, hash: sha256(inner) }], key, cert));
  return addBlock(zip, listed(read(zip)), key, cert);
}

/** Every digest and signature of a signed package holds, inside META-INF/CERT too; returns the certificate it is signed with. */
export function verify(signed) {
  const check = (zip, list) => {
    const { files, central, end, block } = read(zip);
    if (!block) throw new Error("not signed");
    let at = 0, cert, seen = 0;
    const next = () => { const n = block.readUInt32LE(at), v = block.subarray(at + 4, at + 4 + n); at += 4 + n; return v; };
    const parts = (b) => { const out = []; for (let i = 0; i < b.length;) { const n = b.readUInt32LE(i); out.push(b.subarray(i + 4, i + 4 + n)); i += 4 + n; } return out; };
    const holds = (data, one, by) => { if (one.readUInt32LE(0) !== RSA_SHA256 || !createVerify("RSA-SHA256").update(data).verify(by, one.subarray(8))) throw new Error("a signature does not hold"); };
    for (at = 8; at < block.length - 24;) {
      at += 8;
      const id = block.readUInt32LE(at);
      at += 4;
      const value = next();
      if (id === WHOLE) {
        const [data, signatures, spki] = parts(parts(value)[0]);
        const [digest, certs] = parts(data.subarray(0, -4));
        cert = new X509Certificate(parts(certs)[0]);
        if (!spki.equals(cert.publicKey.export({ type: "spki", format: "der" }))) throw new Error("the key is not the certificate's");
        if (!parts(digest)[0].subarray(8).equals(whole(files, central, end))) throw new Error("the package was changed");
        holds(data, parts(signatures)[0], cert.publicKey);
        seen |= 1;
      } else if (id === FILES) {
        const [each, signature] = parts(value);
        if (!each.equals(digests(list))) throw new Error("a file was changed");
        holds(each, signature, cert.publicKey);
        seen |= 2;
      }
    }
    if (seen !== 3) throw new Error("a signature is missing");
    return cert;
  };
  const rpk = read(signed), inner = content(rpk.entries.find((e) => e.path === CERT));
  const cert = check(signed, listed(rpk));
  if (!check(inner, [{ path: INNER, hash: sha256(rebuild(read(inner))) }]).raw.equals(cert.raw)) throw new Error(`${CERT} has another certificate`);
  return cert;
}

/** The files of a package, for the tests. */
export const files = (rpk) => new Map(read(rpk).entries.map((e) => [e.path, content(e)]));

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const [verb, input, ...rest] = process.argv.slice(2);
  if (verb === "sign" && rest.length === 3) writeFileSync(rest[2], sign(readFileSync(input), readFileSync(rest[0]), readFileSync(rest[1])));
  else if (verb !== "verify") throw new Error("sign <built> <key> <certificate> <out> | verify <signed> [<certificate SHA-256>]");
  const cert = verify(readFileSync(verb === "sign" ? rest[2] : input)), print = cert.fingerprint256.replaceAll(":", "").toLowerCase();
  if (verb === "verify" && rest[0] && rest[0].replaceAll(":", "").toLowerCase() !== print) throw new Error(`signed with another certificate: ${print}`);
  console.log(`signed, RSA ${cert.publicKey.asymmetricKeyDetails.modulusLength}, certificate ${print}`);
}
