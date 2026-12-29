# Connect and pair

Choose how phones and browsers reach this computer, pair them, and revoke
them. Each device needs an **address** and a one-time **pairing**.

```sh
mewla address list   # every address
mewla pair           # a one-time pairing code
mewla web            # open the web UI in this computer's browser, paired
mewla devices list   # who has access
```

## Choose an address

| Address | Use it when | Start with |
| --- | --- | --- |
| [Remote access](#remote-access) | Any network, nothing to set up | `mewla login` |
| [Wi-Fi/LAN](#wi-fi-or-lan) | Phone and computer share a trusted network | `mewla --lan` |
| [Tailscale](#tailscale) | Private access from anywhere | `mewla -addr "$(tailscale ip -4):9876"` |
| [HTTPS tunnel or reverse proxy](#https-tunnel-or-reverse-proxy) | Your own HTTPS address, no VPN app | `mewla`, then `mewla address add https://…` |
| This computer (`http://127.0.0.1:9876`) | A browser on the same computer | `mewla` |
| [Mewla Relay](#mewla-relay) | You run your own relay | `mewla` with a `relay.json` |

Mewla detects this computer's own, Wi-Fi/LAN and Tailscale addresses at each
start. What each exposes: [Security and privacy](security-and-privacy.md).

### Wi-Fi or LAN

```sh
mewla --lan
```

Listens on every IPv4 interface, port `9876`: use it only on a network you
trust. The app encrypts its connection with the computer's own key; with an
older app or Mewla it is plain HTTP. A firewall or Wi-Fi client isolation can block the phone.

### Tailscale

1. Install [Tailscale](https://tailscale.com/docs/install) on the computer and
   the phone, signed in to the same tailnet, with access rules that let the
   phone reach the computer.
2. Start Mewla on the Tailscale address only (`mewla --lan` also works, but
   opens the local network too):

   ```sh
   mewla -addr "$(tailscale ip -4):9876"
   ```

3. Check that the phone can open `/health` at that address, then run
   `mewla pair`.

For HTTPS, put `tailscale serve` in front of `127.0.0.1:9876` and add its
`https://…ts.net` address as below.

### HTTPS tunnel or reverse proxy

1. Run `mewla` (loopback only).
2. Point the tunnel at `http://127.0.0.1:9876`. With Cloudflare, follow
   [Create a tunnel (dashboard)](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/get-started/create-remote-tunnel/)
   and add a **Published application** route to that URL; the domain must be
   on your Cloudflare account.
3. Check that `https://mewla.example.com/health` opens on the phone, then:

   ```sh
   mewla address add https://mewla.example.com
   mewla pair
   ```

Any HTTPS reverse proxy works if it:

- forwards the whole origin, with no path restriction (`https://example.com/mewla` does not work);
- keeps the original `Host` header (nginx: `proxy_set_header Host $host;`);
- passes WebSocket upgrades.

> [!WARNING]
> The hostname is reachable from the internet unless you add an access layer.
> `/health` answers without authentication; everything else needs pairing.
> Cloudflare Access login pages are not supported. Keep pairing links private.

## Pair

```sh
mewla pair
```

It shows a QR code for the phone, when it expires, and a short link for a
browser on this computer. The code works once, for one device, and expires
after 15 minutes. The first `mewla` with nothing paired shows it by itself.

- The QR uses Mewla Relay when it is set up, otherwise the best address:
  HTTPS, then Tailscale, then Wi-Fi/LAN.
- `mewla pair https://mewla.example.com` uses that address.
- `mewla pair --details` also prints the `mewla://` link to paste into the
  app and every browser link.
- With a custom state directory, pass the same `-state-dir`.

A computer you reach only over SSH:
[Set up a computer over SSH](install-daemon.md#set-up-a-computer-over-ssh).

### On the phone

- **First computer:** on the first screen, tap **Scan the code**. **Paste a
  pairing link** is on the next one.
- **Another computer:** tap the cat, then **Pair** beside **Computers**. Scan the code,
  paste the link and tap **Pair**, or **Pick QR image** for a screenshot.
  Opening a `mewla://` link also works.

**Pair this phone?** shows the computer's name and the address the app will
use. Check the address, then tap **Pair and grant access**, and **Open Brain**.

The app connects to one computer at a time. To switch, tap the cat and tap
**Use** beside another under **Computers** (each shows **Online**, **Offline**
or **Pair again**); the previous computer's Sessions, Brain, Work and Calendar
are cleared from the app. Tapping a computer's row opens its page without
switching. To rename a computer or change its address, open its page and then
**Name, address and rules** (or tap the name at the top of the cat's
page).

### In a browser

On the computer running Mewla:

```sh
mewla web
```

It opens `http://127.0.0.1:9876` in your browser, paired on first use, and
prints the computer's other addresses. With `--print`, over SSH or without a
display, it only prints them and a one-time link. Over SSH, forward the port
first (`ssh -L 9876:127.0.0.1:9876 <computer>`) and open the link on your own
computer.

The web UI is served only on this computer and at HTTPS addresses, never over
plain Wi-Fi/LAN or Tailscale HTTP. It has the phone's Brain, Sessions, terminal
and uploads, but no QR scanning, push notifications or in-app browser. It keeps
its device key in the browser's storage, weaker than the phone's keychain, so
pair only browser profiles you control. On a phone's browser it has the app's
phone layout (the floating header, the tray under it); a tablet's browser has
the app's tablet layout, and a browser with a mouse keeps the desktop's at any
width.

A browser page reaches only the computer that served it; for another computer,
open that computer's address.

In Mewla for Mac, **This Mac** needs no pairing. It pairs other computers like
the phone: tap **Pair** beside **Computers** and paste the link, or open a `mewla://` link.

## Add another browser

1. On a paired phone or computer, tap the cat, then **Add a browser** (on the
   computer: `mewla devices add`). It stays open for five minutes.
2. In the new browser, open the computer's HTTPS address and tap **Pair this
   browser**. It shows a six-digit code.
3. Type the code on the paired device, or on the computer:

```sh
mewla devices approve 482913
```

One browser gets in each time. Closing the sheet, **Deny**, five wrong codes or
`mewla devices cancel` refuses anyone still waiting. While **Add a browser** is
closed the computer takes no request at all: a stranger who finds the address
(it is public, see [Security](security-and-privacy.md#remote-access-account))
raises nothing on your devices. `mewla devices pending` lists who waits, never
their code.

The address on the sheet is a link: tap it to open it here, long press or the
copy icon to copy it, the share icon to send it to the other device.

The sheet shows each waiting browser by its browser and system ("Chrome on
macOS"), its address and how it reached the computer (remote access, local
network, Tailscale or this computer). Once any phone or browser is paired,
your other devices show **New device paired** with the same details and
**Revoke**.

## Manage addresses

```sh
mewla address list
mewla address add https://mewla.example.com
mewla address remove https://mewla.example.com
```

`list` shows each address, its kind, and its source: **detected** at start
(refreshed each start), **added** by you, **mewla login**, or **seen** (learned
by an older version). Changes apply without a restart.

## Phones and apps: rename, revoke, clear

The cat page lists the computer's phones and apps, on a phone, in a browser and
in the Mac app alike: one row each, with when it was last active. Devices not
active this week are under **Earlier**. Tap a row to open the device's page:
what it is (a browser names itself, for example "Chrome on macOS"), its
version, when and from where it was paired, and when it was last seen. There
you can:

- **Rename** it: tap its name or **Rename**. The name stays when the same device
  pairs again.
- **Revoke access**, after a yes. The device loses access at once and the page
  closes; a toast offers **Undo** for a few seconds, and the computer can bring
  the device back for two minutes. A restart ends that.

Devices a Session removed in the last week are listed under **Removed**, then
leave the list by themselves. **Clear** takes them off at once. The audit log
below is not touched.

## Revoke a device

```sh
mewla devices list
mewla devices revoke -id <device-id>
```

Revoking removes the device's key and closes its connections. Revoking one of
your other computers also ends the link this computer opens to it. `mewla devices
log` (or `-id <device-id>`) shows who asked to pair and from where, who was let
in, and what each device did: when it connected, from where, and what it used.
The log is kept after a revoke, in `device-audit.jsonl` in the state
directory. Browsers show as
`Mewla Web (...)`. **Remove computer** in a computer's details in the app asks
that computer to revoke the phone; if it is offline, the phone forgets it but
the key stays trusted until you revoke it here.

## Remote access

```sh
mewla login                  # sign in at the page and code it shows
mewla login -email you@example.com   # type the code from your email here
mewla pair                   # the phone QR now uses remote access
mewla login -name studio     # rename: https://studio-c0ffee.m.mewla.ai
mewla logout                 # turn remote access off
mewla logout -delete-account # and delete your account
```

### Signing in

The sign-in page (`https://connect.mewla.ai/device`) shows the same code as
the computer, phone or terminal that started it, and offers the ways the
service has turned on: **Google**, **Apple**, **GitHub** and **email** (a
six-digit code, good for 10 minutes and 5 tries). The app has a button for each; Apple's shows on iPhone, iPad and Mac.
On a computer with no browser, open the link on your phone, or use
`mewla login -email`. `-with google` (or `apple`, `github`, `email`) opens the
page on one of them.

One person has one account, whichever way they sign in:

- A way you signed in with before finds its account again. The GitHub accounts
  made before Google and email keep working unchanged.
- A new way joins an existing account when both carry the same email address
  and the provider has verified it (Google, Apple, GitHub's verified primary
  address, or an email code). An unverified address never joins, and neither
  does an address two accounts share.
- Otherwise, add it by hand from a signed-in computer: **Settings ›** the
  computer **› Mewla account › Add a way to sign in**, or `mewla account add`.
  `mewla account` lists the ways and `mewla account remove google` takes one
  off; an account keeps at least one.

`mewla login` gives this computer an HTTPS address such as
`https://quiet-otter-3f9a.m.mewla.ai` that phones and browsers reach from any
network. The computer only connects outward: no port, VPN or domain. The first
`mewla` offers it.

- Every device still pairs; the account finds the computer but does not
  unlock it.
- Certificates are public in Certificate Transparency logs, so the address is
  not secret. The default name is random words, never your hostname; choose a
  `-name` you are happy to publish. Old names stay in the logs. You can rename
  three times a day.
- Paired phones keep working after a rename; a browser pairs again at the new
  address.
- `mewla address list` and `mewla doctor` show the address, the relay
  connection and the certificate.

Friends (**Settings › General › Friends**) signs the computer in to the same account
without turning remote access on. While Friends is on, `mewla login` turns
remote access on without a second sign-in, and `mewla logout` turns it off but
keeps the account signed in.

`mewla logout -delete-account` asks you to type the account name, then deletes
the account and every computer on it. What the service keeps:
[Remote access account](security-and-privacy.md) and the
[privacy policy](https://mewla.ai/privacy/).

## Mewla Relay

Remote access runs on Mewla Relay. To run your own, put a `relay.json` in the
state directory (operator guide: `docs/internal/mewla-relay.md` in the
repository).

A phone or the Mac app paired through the relay goes straight to the computer
when it can reach it on Wi-Fi/LAN or Tailscale, and uses the relay otherwise;
the computer's page shows which. Browsers always use the HTTPS address.
`mewla -loopback-only` turns the direct path off. How the direct path is
protected: [Security and privacy](security-and-privacy.md).

If something does not connect, see
[Troubleshooting](troubleshooting.md#the-phone-cannot-connect).
