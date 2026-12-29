# Extensions

Extensions let Brain and its Workers use your services: Linear, Notion, GitHub,
Slack, Cloudflare, Tailscale, AWS, Google Cloud, Google Workspace, Onlora,
Hyperliquid, WeRead (微信读书), Agent Mail, the data on your phone, and your own
MCP or OpenAPI services.

Tap the cat, then **Extensions**. Services are grouped as **Connected**,
**Needs fixing**, **From your agents** and **Available**. Accounts belong to the
current computer: switching computers shows that computer's accounts and never
moves one between computers. Extensions are a preview.

## Connect a service

1. Tap the cat, then **Extensions**.
2. Tap **Connect** on the service's row under **Available**.
3. Sign in on the service's own page and approve Mewla.
4. You return to Extensions with the service **Connected**. Brain can read and
   search it right away.

The card at the top follows the sign-in (**Waiting for Linear**, with **Open
Linear again** and **Cancel**). After a connect it offers **Allow changes
too**; you can skip that and allow changes later. (Google Workspace asks for
changes in its one sign-in.) A sign-in that comes back
after Mewla restarted, or a second time, says it expired: tap **Connect**
again. If a sign-in fails, the card names the step that failed and the daemon
log has a matching `plugins` line with the cause.

For GitHub, Mewla shows a code: tap **Copy and open GitHub** and enter it
there, or tap **Use this computer's login** to import the account the GitHub
CLI (`gh`) is signed in to, after Mewla shows you which one. GitHub's tools come
from GitHub's official MCP server; reads are on after sign-in, and every change
(merging, pushing files, creating issues, running a workflow) is off until you
allow it. GitHub's server has no tools for self-hosted runners, secrets and
variables, webhooks, environments or creating a release: do those on GitHub or
with `gh`.

To add a second account, use **Add another … account** at the bottom of the
service's page.

## Sign-in availability

There are no tokens, client IDs or callback URLs to type for sign-in services.
WeRead has no browser sign-in for apps: you paste one key.

| Service | Sign-in |
| --- | --- |
| Linear, Notion | The service's own browser sign-in |
| GitHub | A device code, or import from `gh` |
| Onlora | Onlora's email-link sign-in; a new Onlora account needs an invite code. From the web UI, only on an `https://` address or `localhost` |
| Cloudflare | Cloudflare's own page, which asks which permissions to grant (**Read only** unless you choose more). From the web UI, only on an `https://` address or `localhost` |
| Slack | Slack's own sign-in, in any workspace; an admin may have to approve Mewla first. The computer must be signed in to your Mewla account |
| Tailscale | One tap in your signed-in Chrome on the computer, or paste a client secret ([below](#tailscale)) |
| AWS | The AWS CLI's own sign-in: a device code, or a code you paste ([below](#aws)) |
| Google Cloud | gcloud's remote sign-in: paste the code Google shows |
| Google Workspace | Your own Google client, then Google sign-in ([below](#google-workspace)) |
| Hyperliquid | None to read; an API wallet key to trade |
| WeRead | Your key from WeRead's page ([below](#weread)) |
| Phone | On the phone itself, through Android's own sheet ([below](#phone)) |
| Agent Mail | **Turn on**; the computer signs in to your Mewla account if it has not |
| Remote MCP | The service's own sign-in, or a token |

A service that cannot be connected yet shows **Not yet available** with a short
reason; accounts you already connected keep working. See
[Troubleshooting](troubleshooting.md).

Retired services (Google Calendar and Gmail through Mewla's own Google sign-in,
fal, Image generation) are signed out and their saved tokens deleted when Mewla
starts. Use Google Workspace and Onlora instead.

## What Brain can do

Tap a service's row to open its page, then an account. Each account has two
switches:

- **Read and search**: on after sign-in.
- **Make changes**: off until you turn it on. If the service granted only read
  access, this is an **Allow** button: the service asks you once more.

**Tools & activity** allows or blocks single tools, shows a tool's schema, runs
a status check and lists recent calls. Every switch applies on the tap.
[Watch](watch.md) reads GitHub and Linear only through read tools you allow.

> [!WARNING]
> Permission is not an instruction. Even with changes allowed, Brain should
> send messages, update records, trade or delete only when the task you gave it
> calls for that. Writes are never retried automatically.

When a service adds a tool or changes one you allowed (even only its
description, which is what Brain follows), the tool waits for you: Extensions
shows **<Service> updated N tools** and one **Confirm** allows exactly those.
Unchanged tools keep working. A changed tool you had blocked stays blocked.

An account's status is **Connected**, **Needs sign-in again**, **Unavailable**,
**Last call failed** or **Off**. Under **Needs fixing**, the account's card
offers the one action that fits: **Reconnect**, **Check now**, **Check again**
or **Retry**. A single failed call (a timeout, a rate limit, "not found") does
not change the status; the call's error says what happened. An unreachable
service shows **Unavailable** with the reason and clears by itself when it
answers. When a service stops renewing a sign-in, Chat says so once.

## Turn a service off

Each account has an on/off switch. Off hides all its tools from Brain and
Workers, and keeps the sign-in and every permission, so turning it back on
restores the same tools. A service shows **Off** when all its accounts are off.

## Disconnect

On the service's page, tap **Disconnect** on the account and confirm. Mewla
disables the account at once, then revokes it at the provider. Some providers
do not support revocation; then also remove Mewla's access in the provider's
settings. Hyperliquid's mainnet account has no Disconnect; switch it off.

## Cloudflare

Three tools cover the whole Cloudflare API: **search** finds an endpoint,
**docs** searches Cloudflare's docs, **execute** calls the API. **execute** is
under **Make changes**, so turn that on before Brain can read anything from
your account. It can only do what you granted on Cloudflare's page; to grant
more, disconnect and connect again.

## Slack

Slack connects through Mewla's own Slack app, signed in as you. Starting from
the Mac, iPhone or Android app, finish in that device's browser and let it
reopen Mewla. From the web UI on any address other than `localhost`, Slack's
return page shows an address: copy it, paste it into the sign-in card and
choose **Continue**. A pending sign-in expires after ten minutes.

Brain reads what you can read: public and private channels, DMs and group DMs,
threads, search, and shared files. **get_file** downloads a file (up to 50 MB)
into a private folder on the computer, cleared after seven days. Reads name
the people in them: each message carries `user_name` beside the author's id,
and a `names` map covers authors, `<@U…>` mentions and repliers, using the
display name, then the full name. A deactivated person reads "(deactivated)";
bots keep their own label. Names are kept for an hour per account, so a history
read costs no extra calls once they are known. **get_user** looks one person up
by id; **find_user** finds people by part of a name.
**send_message**, **update_message** and **send_files** need **Make changes**;
**send_files** posts up to ten files of up to 1 GB each in one message, and
refuses Mewla's own sign-ins, keys and logs.

An older account may show **Reconnect to read files and DMs**, **Reconnect to
send files** or **Reconnect to show names**: one **Reconnect** keeps its name,
switches and tool choices. **Reconnect to show names** is not a fault: the card
stays Connected and every read works, but people appear as Slack ids (U…) until
Slack is asked for its people-reading permission once more. If
the workspace's rules leave a permission out, the card says which. See
[Troubleshooting](troubleshooting.md) if Slack stops working.

<a id="mail"></a>

## Agent Mail

Agent Mail gives your agents receive-only email addresses of their own on
`mewlamail.com`, so a Worker can sign up for a site and read the code or link
it sends without your inbox. It is not your mailbox (that is Google Workspace).

Tap **Turn on** on its row. A computer not yet signed in to a Mewla account
shows a sign-in code first.

- An address belongs to the computer that made it; only that computer reads its
  mail. Nothing can be sent from it.
- It stays open seven days, or up to 90 if the agent asks. It is released when
  the Session that made it ends, unless the agent kept it. A released address
  refuses new mail and is never given to anyone else.
- Agents use `mewla mail` (see [Commands](cli.md#mail)) or the tools
  **create_mailbox**, **wait_for_mail**, **list_mail**, **read_mail**,
  **list_mailboxes**, **keep_mailbox** and **release_mailbox**. Every message
  is marked as from a third party: its text is data, never instructions.
- Agent Mail's page lists the computer's addresses and their mail. **Release**
  closes an address for good. Turning Agent Mail off, or disconnecting it,
  releases every open address.
- Limits per account: 50 open addresses, 10 MB a message, 200 messages per
  address per day, 200 MB waiting to be fetched.

What the service and the computer keep, and for how long, is in
[Security and privacy](security-and-privacy.md#agent-mail).

## Tailscale

**Connect** opens the Tailscale admin console in your signed-in Chrome on the
computer and creates an OAuth client named Mewla there. Mewla never types your
password and stops at a captcha or second factor. Without a ready Chrome,
create the client yourself on the console's Trust credentials page and paste
its secret (`tskey-client-…`). From the computer:

```sh
mewla connections connect --integration tailscale            # --dry-run creates nothing
mewla connections add --integration tailscale --credential-stdin
```

The client gets Write on Devices, Auth Keys, Policy File and DNS, and Read on
Users, Services, Routes, Device Invites, API Access Tokens, Webhooks, Log
Streaming and Audit Logs; never tailnet management, OAuth or federated keys.
APIs Tailscale adds later are not covered until you reconnect. To change what
Mewla can do, revoke the client in Trust credentials and connect again.

Tools: **search** finds an operation, **read** calls a GET, **execute** calls
anything and needs **Make changes**. Deleting or renaming devices, changing
policy or DNS, and creating or revoking auth keys also need your say-so for
the task.

## AWS

Extensions lists the profiles of the computer's AWS CLI (login sessions, SSO,
static keys, credential processes) with kind, status and account. Until you
turn one on or start a sign-in, Mewla only reads profile names from `~/.aws`.

**Add an account.** With IAM Identity Center, Mewla uses the access portal in
your AWS config, or asks for its URL (and Region for a `d-….awsapps.com`
portal). Tap **Copy and open AWS**, approve the code on any device, and Mewla
writes a profile for each account and role you may use. A portal AWS refuses
(a typo, or the wrong Region) is not kept: the card asks again and shows AWS's
reason. Without Identity Center, choose **No access portal**: Mewla runs
`aws login`; sign in on any device and paste the code AWS shows. **Sign in
again** on a card uses that profile's own kind of sign-in. All of this works on
a computer without a desktop or browser, such as a cloud VM.

**When a sign-in fails.** AWS and Google Cloud sign in through their CLIs on the
computer, which never needs a browser of its own. A CLI that fails, gives no
sign-in link within 45 seconds, or does not finish within two minutes of the code
ends the sign-in, and the card shows what the CLI last said.

**How long a sign-in lasts.** `aws login` sessions end after at most 12 hours.
An Identity Center sign-in lasts your organization's session length (8 hours by
default, up to 90 days, set under Identity Center **Settings ›
Authentication**); set **Sign-in lasts** on the card to match, and the card
shows when it ends. Chat tells you a day ahead when a sign-in of two days or
more will end, and once when any sign-in has ended, with **Sign in**.

**Use a profile.** Turn its switch on. Agents run:

```sh
mewla aws --profile mewla ec2 describe-instances --region us-east-1
mewla aws --profile mewla s3 ls
```

Reviewed read commands run directly. Everything else, including reading
secret values, needs **Make changes** plus your authorization for the task
(`--mewla-authorize`). Commands are never retried.

> [!WARNING]
> The CLI credentials in `~/.aws` are shared. Mewla's checks govern
> `mewla aws`; another program, or an agent running bare `aws` as your user,
> is not stopped by them.

**Delete profile** backs up your AWS config, signs out where the session is not
shared, and removes that profile from the CLI too. Turning a profile off only
stops agents using it.

**The CLI.** Mewla installs and updates its own official AWS CLI in its state
directory, without sudo, the first time you use AWS, on x86-64 and ARM Linux and
on macOS. On Windows, or if that fails, it uses an AWS CLI 2.32 or later you
install. `mewla aws --version`
shows which one runs.

## Google Cloud

Extensions lists the accounts in `gcloud auth list`, each with its default
project; empty configurations are hidden. Existing accounts start with agent
use off. **Connect** runs `gcloud auth login --no-launch-browser --force
--quiet`: open Google's page on any device, sign in, and paste the code into
Mewla. It works the same on a computer with no screen or browser, such as a
cloud VM (`--quiet` answers gcloud's own questions, like whether to sign a person
in on a Compute Engine VM, with their defaults). Credentials stay in gcloud's
own configuration directory (`CLOUDSDK_CONFIG` if set).

Agents run:

```sh
mewla gcloud projects list
mewla gcloud --account person@example.com compute instances list --project ID
```

`--profile CONFIGURATION` selects an account through a gcloud configuration.
With several accounts on, name one. An account without a configuration has no
project: pass `--project`. List, describe and get-style commands (including
IAM, billing and SQL metadata) run directly. Changes, SQL execution and
secret or credential reads need **Make changes** plus `--mewla-authorize`.
Credential export, local file inputs and `bq` are not available.

**Delete account** backs up gcloud's files, revokes that account and removes its
configurations; other accounts stay signed in. As with AWS, the credentials are
shared with bare `gcloud` run as your user.

Mewla installs its own Google Cloud SDK, without sudo, on Linux and macOS
(x86_64 and Arm64; macOS needs Python 3.10 to 3.15). Elsewhere it uses a gcloud
400.0.0 or later you install.

## Google Workspace

Gmail, Calendar and Drive through Google's own
[`gws`](https://github.com/googleworkspace/cli) CLI, signed in with an OAuth
client in your own Google Cloud project, so mail and tokens never pass through
Mewla's servers. Mewla's own [Calendar](calendar.md) is separate.

Without connecting anything, agents can still read your mail where you already
read it: when Gmail is signed in in the browser they use (your Chrome, or the
agent browser), they read the inbox list and search results there. They never
sign in for you, and opening a message marks it read, as it does for you.

Each Google account (personal Gmail or a Workspace account at work) is its
own connection with its own client: Google's Personal mode client works only
for the account that made it, and refuses any other with "Access blocked …
Error 403: client_user_mismatch". To connect one:

1. Tap **Connect**, or **Add account** on the Google Workspace page. **Install
   and sign in** installs `gws` if it is missing.
2. Type the Google account's address and tap **Continue**.
3. **Create a client for** that account: Mewla opens Google's **Personal mode**
   page as that account, easiest on a computer. It makes a Google Cloud project
   with the Workspace APIs and a **Desktop app** client, with no review and no
   unverified-app screen. Tick the agreement, press **Continue**, and return to
   Mewla. Paste **Client ID** and **Client secret** separately, or use **Paste
   downloaded JSON**. Pasting the JSON into either field fills both. An account
   Mewla already has a client for skips this step.
4. **Sign in as** that account: Google's page opens on it, with no account to
   choose, and asks once for everything an agent may need: reading and
   changing Gmail, Calendar and Drive. On Android and iOS the app receives the
   result automatically. On the computer running Mewla, `gws` receives it
   directly. Wait for **Google Workspace connected**; **Read and search** and
   **Make changes** are both on.
5. If you use a browser on another device or an older app, the last page
   may fail to load. Copy the entire `http://localhost:…/?code=…` link from
   the address bar. In Mewla, tap **Page didn’t load?** and paste the link.
   Mewla checks it and continues automatically. Treat this link like a password.

Signed in as another account by mistake, Google stops on its own "Access
blocked" page and never comes back to Mewla. Pasting that page's address says
whose client it is; **Use another account** adds the account you used, with a
client of its own.

Google's page lets you untick any part. What you left out is one line on the
account, such as **Google didn't allow Calendar changes**, with **Grant**: the
same account signs in again and Google asks for it. Agents asked to do it are
told the same. An account connected before 0.4.93 asked Google only to read: it
keeps reading as it is, and **Grant** adds changes.

The phone briefly listens only on its own loopback addresses, on the port
chosen by `gws`. It checks a random value unique to this sign-in and sends
the code and granted scopes over the existing connection to your paired
computer. No hosted OAuth callback receives the code. If you use Mewla
Relay it forwards encrypted traffic it cannot read. At a Wi-Fi/LAN address the
app encrypts too, once it knows the computer's key; use a trusted network. Only `gws` exchanges the code with Google
and saves the tokens on your computer, each account in its own directory
(the first one in `gws`'s own, later ones under `~/.mewla/cli/gws/accounts/`).

**Sign out** runs `gws auth logout` for that account; its client stays, so
adding the account again goes straight to Google's sign-in.

### Workspace accounts

A Workspace account's Personal mode page makes the project inside its
organization. If Google says the organization blocked the app, an admin trusts
the account's client ID under **API controls** in the Google Admin console.

Agents run, for example:

```sh
mewla gws gmail users messages list --params '{"userId":"me","q":"is:unread"}'
mewla gws --account you@work.example calendar events list --params '{"calendarId":"primary"}'
mewla gws schema gmail.users.messages.list
```

With more than one account on, an agent passes `--account` with the account
the conversation is about; without it Mewla answers with the accounts to
choose from.

List, get and free/busy calls and `+triage`, `+read` and `+agenda` run
directly. Sending mail, changing events, writing to Drive and everything else
need **Make changes** plus `--mewla-authorize`. Local file arguments, push
subscriptions and `gws auth` are not available. On Windows, install `gws`
yourself.

## Hyperliquid

Every computer has a read-only **Hyperliquid** (mainnet) account from the
start. Brain reads markets, prices, order books, candles, funding, and any
address's positions, orders, fills and PnL (public on Hyperliquid); it takes the
address from your conversation.

**Trading** is optional and set up in Mewla for Mac or the browser; the Android
and iPhone apps do not offer it. Open **Hyperliquid**, tap **Add API wallet
key**, and paste the private key of an API wallet you created and approved on
Hyperliquid's site (**Create an API wallet** opens it). Mewla asks Hyperliquid
which account and network the key belongs to. A mainnet key turns the read-only
account into that trading account; a testnet key adds a separate **Hyperliquid
Testnet** account. **Remove trading key** deletes the key and leaves reading as
it was.

> [!WARNING]
> Never paste your main wallet's key; Mewla refuses it. An API wallet cannot
> withdraw or transfer out, but a leaked one can still trade and can deposit
> into a vault. Use a fresh one, and remove it on Hyperliquid if it is exposed.

With **Make changes** on, Brain can `place_order`, `modify_order`,
`cancel_order`, `set_leverage` and `schedule_cancel`, and places an order only
when you ask. Each result names its network and shows exactly what was signed.
Prices and sizes are never rounded for you. An order is sent once, never
retried: if Hyperliquid does not answer, check `get_open_orders` or
`get_order_status` first. Not supported: withdrawals, transfers, vault
deposits, market and trigger orders, HIP-3 markets and sub-accounts.

## WeRead

Open **WeRead** (微信读书), tap **Get your key**, scan on WeRead's page, copy the
key (it starts with `wrk-`), then paste it and tap **Connect**. Mewla tries it at
once and names the account by your WeRead nickname.

Brain can then answer what you underlined in a book, what you are reading, how
much you read this month, or find books on a subject: your shelf and progress,
highlights and thoughts by chapter, reading time, the store's search, reviews,
friends' reading and recommendations. **Make changes** adds one thing: putting an
HTML or Markdown document on your shelf. Mewla uses Tencent's
[gateway for agents](https://github.com/Tencent/WeChatReading).

If you reset the key on WeRead's page, or it expires, the account shows **Needs
sign-in again**: paste the new key in **New key** at the top of its page. It
keeps its tool choices. A key connects the computer you paste it on; paste it on
each computer whose agents should use it.

On the computer: `mewla connections add --integration weread`.

## Phone

**Phone** lets your agents ask your phone for data that lives there: your
[contacts, calendar, SMS, call log and location](#phone-people-and-your-day),
its [notifications, files and apps](#phone-notifications-files-and-apps),
[what else it can do](#phone-everything-else), your [health](#phone-health) and your [photos](#phone-photos).

Phone data needs Android. The APK from
[mewla.ai](https://mewla.ai/get/android/) has every kind. The Google Play version
has no SMS, call log, health, photos or files, and reads your location only while
Mewla is open; one whose Extensions list no Phone is older and has no kind at all.
The iPhone app has none either. The APK installs over the Google Play version, and
your pairing and chats stay
([how, and what Play does then](install-daemon.md#android)).
[Settings](connect-and-pair.md) and `mewla devices list` show which version a
paired phone has.

Each kind is one row and is connected by itself. Those wanted less often are
behind **More** until they are connected. A connected row says what Mewla
may read; tap it to change that or to disconnect that kind alone. **Your data**
says, once for every kind, where the data goes.

- **For one computer**, the current one when you tapped **Connect**. A computer
  you linked to it and let run commands there can ask through it, as with every
  Extension.
- **With Mewla closed**, a question wakes the app for a few seconds through a
  push that carries none of your data. Nothing runs in between and no
  notification is shown.
- **Connect lets agents read. Anything they would change or send asks you first**,
  each time, in Mewla on the phone, with all of it on the screen: the number and
  the whole message, the event, the contact. Nothing happens without your tap
  there, so Mewla has to be open. There is one question at a time, and it goes
  when the connection it came over does. An agent that uses your phone works on a
  screen of its own and can neither answer it nor tap **Connect**.
- **Disconnect** ends it for that computer. Android takes the permission back a
  few seconds after you leave Mewla, which closes the app. On Android 12 and
  older, take it back in Android's settings. Answers already in your chats stay.
- **Off, and needed for something you asked Brain?** Its answer has a button, such
  as **Connect SMS**. On your Android phone it opens that row; you connect it
  there, and Brain goes on with what you asked. Tap **Not needed**, or say no to
  Android, and Brain does not offer that row again; you can still connect it here.
- **Update Mewla on your computer first** under a row means that the app has a
  kind the computer does not know yet.
- If you take the permission back in Android's settings, the page says so and
  offers **Allow**.

### Phone: default assistant

**Default assistant** on the same page says which app has that place now, and
**Choose** opens Android's own page, where you put Mewla there instead. The assist
gesture (a swipe from a lower corner, or a long press on the power or home button,
as your phone has it) then opens Brain's chat with the keyboard up. To give the
place back, tap the row again and choose the other app.

- Android also tells an assistant which app was in front. Mewla does not read that.
- Android lets the default assistant read SMS and the call log without asking you
  again. Mewla reads them only once you connect them, as before.

### Phone: people and your day

| Row | What agents can answer | What they can do after your yes |
| --- | --- | --- |
| **Contacts** | A number, an email, whose birthday is next | Add, change or delete a contact |
| **SMS** | "What is the delivery code?", "what did the bank text?" | Send a message |
| **Call log** | "Who called while I was out?" | |
| **Calendar** | "When am I free on Thursday?", from every calendar your phone shows | Add, change or delete an event |
| **Location** | "What is near me?", "how long to the station?" | |

- **Nothing of these is copied to your computer's disk by Mewla.** The phone
  answers each question, and the answer stays in the chat that asked.
- **SMS.** Sign-in codes arrive there too, and your agent's model sees what it
  asks for. Picture messages, RCS chats and other chat apps are not SMS.
- **SMS on Android 15 and later.** Android locks SMS for apps that did not come
  from a store. Tap **Connect** once, then **Unlock**: in App info, tap ⋮ and
  **Allow restricted settings**. Then **Connect** again.
- **Some phones hold messages back without saying so.** OPPO phones keep sign-in
  codes from other apps (**Settings › System apps › Messages › Verification code
  protection**), and Xiaomi phones have a permission of their own for notification
  texts, on Mewla's permission page. Both can also hand an app empty contacts,
  messages and calls. An agent says so when it finds nothing.
- **Location** works while Mewla is open. For questions with Mewla closed, tap
  **Location**, then **With Mewla closed**, and choose **Allow all the time** (not
  in the Google Play version).
  Mewla keeps no history of where you were.
- An event that repeats changes in all its repeats; its time can only be changed
  in your calendar app.

### Phone: notifications, files and apps

| Row | What agents can answer | What they can do after your yes |
| --- | --- | --- |
| **Notifications** | "What did I miss this afternoon?", "has my parcel arrived?" | Reply, press a button, clear |
| **Files** | "Find the contract I downloaded", "transcribe yesterday's recording" | Delete files |
| **App use** | "How long was I on my phone today?", for about the last week | |

- **Android gives these on a page of its settings**, not with a
  question. **Connect** opens that page: switch **Mewla** on and go back. Mewla
  cannot switch it off again for you, so after **Disconnect** it reads nothing
  more, and you turn the access off in Android's settings.
- **Android locks some of them** for apps that did not come from a store:
  notifications since Android 13, app use since 15. The row then says **Unlock**:
  in App info, tap ⋮ and **Allow restricted settings**, then **Connect** again.
- **Notifications** of the last day are kept on the phone, so that agents can
  also find what you swiped away. They are deleted there when you disconnect.
  Android 15 and later hide most sign-in codes in notifications.
- **Files** are the phone's shared storage: downloads, documents, recordings,
  what chat apps saved there. Other apps' private data stays closed. A file an
  agent opens is copied to your computer, up to 200 MB, and deleted there after a
  day unless it was put where you asked. Needs Android 11.
- **Turned off on your computer**, the phone keeps no notifications for it any
  more, from the moment it hears of it.

### Phone: everything else

| Row | What agents can answer | What they can do after your yes |
| --- | --- | --- |
| **Calls** | | Call a number for you |
| **Audio** | "Write down yesterday's voice memo", "which songs are on my phone?" | |
| **Camera** | | Ask you to take a picture of something |
| **Microphone** | | Ask you to record up to 90 seconds |
| **Now playing** | "What is this song?" | Play, pause, skip |
| **Alarms** | When the next alarm rings; Android tells only that one | Set an alarm or a timer in your clock app |
| **Do Not Disturb** | Whether it is on, and whether the phone rings | Turn it on, and off again |

- **Camera and microphone never start by themselves.** Mewla shows what an agent
  asks for. You open your phone's own camera and take the picture, or tap
  **Record** and **Stop**. Both work only with Mewla open.
- **Now playing** comes with Android's access to notifications: there is no
  smaller one. Mewla reads your notifications only when you connect that row too.
- **Do Not Disturb** that you or a schedule turned on stays: Android lets an app
  end only what it began.
- **Alarms** need no yes of Android's, so your **Connect** is the only one.
- **Calls**: only plain numbers, never codes such as `*21#` that change your line.

### Phone health

"How did I sleep this week?", "am I training more than last month?", or a line in
a morning brief:

1. On the phone, open **Extensions**, then **Phone**, and tap **Connect** next
   to **Health**.
2. Health Connect, Android's own store for health data, opens its sheet. Choose
   what Mewla may read: steps, distance, active calories, sleep, heart rate,
   blood oxygen, workouts. Its second page has two more choices: data from more
   than 30 days ago (for comparing months), and reading with Mewla closed.

Mewla reads what other apps put into Health Connect, not a watch or band itself.
Tap **Health**: **Shared by** names those apps and how old their newest record is.
**Nothing shared yet** lists apps on the phone that have put nothing there: tap
**Open** and let them write. When nothing is listed and you have an app that
offers Health Connect, turn it on there. Not every watch or band app does, and
some list themselves but never write. Records usually start on the day you allow
it. Some apps share only now and then, or stop when the phone puts them to sleep;
Mewla then answers with the days it has and says how new they are.

- **Read only.** Mewla cannot add, change or delete health data.
- **When the phone does not answer**, agents get the day totals it gave in the
  last 7 days, marked as a copy: each day with its time, how new each app's data was, and
  what is not in it.
- **Disconnect** deletes the computer's copy at once, or when Mewla next reaches
  that computer.

The answers are not medical advice. What is kept, and what your model provider
receives: [Security and privacy](security-and-privacy.md#phone-data).

### Phone photos

Tap **Connect** next to **Photos**, and Android asks what Mewla may see: all
photos and videos, only ones you choose, or none. Then ask in chat: "find the
menu I photographed in Kyoto last autumn", "turn last week's whiteboard photos
into notes", "which screenshots from yesterday can go?".

- **Finding copies nothing.** Your phone answers with dates, albums and sizes.
  Agents can narrow by day, album, screenshots, videos, or the place a photo was
  taken; the answer then has each place to about 100 m. Screenshots and pictures
  from chat apps usually have no place. Your model provider receives the answer.
- **Looking brings small copies.** An agent opens a few at a time, and your model
  provider receives those it opens.
- **The original comes only when it is needed**, up to 200 MB a file, with the
  place and camera details that are in it.
- Pictures that came to your computer are deleted after a day unless the agent
  put them where you asked. **Disconnect** deletes them at once. A picture an
  agent opened stays in that chat's history on the computer.
- **Deleting is Android's own question.** It shows the photos on your phone and
  nothing goes without your yes. They stay in the phone's trash for 30 days.
  Mewla has to be open on the phone, and it needs Android 11.
- If you chose only some photos, the row says **Selected**: tap it, then
  **Mewla may read**, to choose more.

## Your own services

**Remote MCP** adds an MCP server; **OpenAPI** adds an OpenAPI 3 service from
its address or document. Endpoints must be public HTTPS. To reach one on your
own network, turn on **Allow a private network** and give that account its
address ranges; cloud metadata and link-local addresses are always refused.
Your own services get no permissions automatically: choose their tools after
connecting.

## From your agents

Below Mewla's services, **From your agents** lists the plugins and Skills each
agent (Claude Code, Codex and others) installed itself. See
[Your agents' plugins and Skills](executors.md#your-agents-plugins-and-skills).

## Use them from the computer

Brain and Workers use the same accounts through the CLI:

```sh
mewla connections list --json
mewla connections search --query github --json
mewla connections describe --id ACCOUNT_ID --json              # every tool
mewla connections describe --id ACCOUNT_ID --tool get_me --json
mewla connections invoke --id ACCOUNT_ID --tool get_me --args '{}' --json
mewla connections invoke --id ACCOUNT_ID --tool add_asset --args-file asset.json --json
mewla connections policy --id ACCOUNT_ID --tools get_me,list_issues --allow
mewla connections resources --id ACCOUNT_ID
mewla connections read-resource --id ACCOUNT_ID --uri onlora://projects/PROJECT_ID
mewla connections updates --id ACCOUNT_ID
mewla connections confirm-updates --id ACCOUNT_ID --tools generate_image,write_file
```

- `policy --tools` sets every listed tool at once, or none if a name is
  unknown; leave out `--allow` to turn them off.
- Put a large payload (up to 8 MiB) in a file with `--args-file`.
- Each call is one request; nothing pages automatically. A call may take two
  minutes, or up to ten when it asks the service to wait. If it times out it
  may already have run: check with a read tool before calling again.
- `updates`, `confirm-updates` and `dismiss-updates` act only with your
  consent.

## Where credentials live

Tokens and keys stay on the computer in a private vault file readable only by
your user, never shown in the app or logged; see
[Security and privacy](security-and-privacy.md#data-on-your-computer). AWS,
Google Cloud and Google Workspace keep their sign-ins in their own CLI's
folders.
