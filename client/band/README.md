# The two counts on a Xiaomi band

Mewla for Android sends how many things need you and how many are in progress to a small app on the band, which writes them to a file a
watch face can read. Made for one person's band: neither the app nor a face is offered anywhere. In Mewla it is an extension, **Xiaomi Band**,
the only one the phone holds and not the computer: a row the phone adds to the Extensions list, with its own page. It is there only on an
Android phone with Xiaomi's app; who finds it under Available is `OFFERED_TO` in `ui/more/extensions/bandState.ts` (now "labs": Early updates on).
Before it is added nothing asks or sends. Remove stops the sending and clears all the phone kept (`mewla_band`); the band's app stays on the
band, with its last numbers, and so does the permission in Xiaomi's app: the person takes those back there.

| Where | What |
|---|---|
| `src/`, `build.sh` | The band app, `ai.mewla` (a Vela quick app, built with aiot-toolkit) |
| `sign.mjs`, `band.test.mjs` | Its signature, made with Node alone, held byte for byte to the toolkit's; the tests |
| `../android/.../band/` | The phone's side: `BandLink` the wire, `BandRules` when to send, `BandSender` the steps, `BandHost` the app's calls |
| `../ui/more/extensions/bandState.ts`, `Band.tsx` | The extension: its row, page, switch and removal |

Build and sign: `gh workflow run client.yml --ref <branch> -f band=app` (`-f band="app and phone"`: with a Mewla of that branch to try it
with), then `gh run download <run> -n mewla-band`. The band's app and the phone's must have one package and one certificate; the
release key is in CI only.

## The messages

- Phone → band `{"t":"num","n":2,"r":3,"id":<ms>}`; band → phone `{"t":"ready"}` when it opens, `{"t":"ack","id":…,"ok":1}` when written.
- The file is `internal://files/link.txt`, for a face `/data/quickapp/files/ai.mewla/link.txt`: `v`, `n`, `r`, `id`, `at` (the band's clock, seconds), one per line.

## When

After each live state Mewla hears, by push or while it is open, and once the notice is posted: at once when a count changed, never twice within
a minute (the last one waits for an alarm, which Android may bring up to 45 s late), unchanged ones after 15 minutes, so that a face can drop
what is older than 30. Not while the band sleeps or is off the wrist, nor in Do Not Disturb. A job keeps the process alive meanwhile, not a
broadcast: Android hands a process its broadcasts one by one, and a push is one. Log tag `MewlaBand`.

## The phone's connection

Android's Binder and nothing else: no class or package of Xiaomi's is in this repository, and none may come in (their SDK carries no
licence). The names below are what its app answers to. Each fact rests on: **M** the interface files of
github.com/OrPudding/XMS_Wearable_SDK_CleanRoom 6483f93 (MIT), read, not copied; **X** Xiaomi's
[interconnect page](https://iot.mi.com/vela/quickapp/zh/features/network/interconnect.html) and its PDF 1.4; **B** seen on a Band 11.

| Fact | |
|---|---|
| Service `com.xiaomi.wearable.XMS_WEARABLE_SERVICE` in `com.mi.health` (China) or `com.xiaomi.wearable`, interface `com.xiaomi.xms.wearable.IWearableInterface` | M, B |
| Calls: 2 permission held?, 4 ask for it, 5 bands, 6 band app there?, 7 open it, 8 asleep (3) or worn (4), 11 send, 12 listen, 14 told once per connection | M, B |
| A call is the interface's name, its fields, then a Binder that hears the outcome (1 the answer, 2 a status) | M, B |
| Status 0 good, -4 band away, -5 and -8 not installed, -6 signature, -7 permission | M |
| Only 5, 2 and 4 are answered before the person has allowed it; so nobody can know whether the band has the app before asking | X |
| Package and signature must be the same on both sides | X |

Not known: whether Xiaomi allows a connection written by others (nothing found for or against), and how the international app behaves.
