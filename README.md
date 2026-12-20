![logo](runnet.png)

# RunNet

**A RecNet emulator with a built-in Tachyon server, written in Go.**

RunNet is the backend that powers [rec.run](https://rec.run), a revival of the 2025 Rec Room client. It speaks the same HTTP API, SignalR notification hub and voice/Tachyon transport that a patched Rec Room client expects, all from a single static binary with zero third-party dependencies.

- **Single binary.** Standard library only. `go build` and you're done.
- **Full service coverage.** Accounts, Auth, API, Rooms, Matchmaking, Econ, Clubs, Chat, Lists, Storage, Images, CDN, Discovery, Leaderboards, Player Settings and more. Every service in the nameserver is routed, and unknown paths fall back to `{}` like the original.
- **Built-in Tachyon server.** A UDP server on the same process handles the stock client's Tachyon handshake and relays Opus voice between players. No separate voice service to run.
- **Built-in admin panel.** Manage accounts, rooms, moderation, the economy, clubs and more from your browser.
- **Flat-file storage.** Records live as plain JSON in `data/`, written atomically. No database to install, and backups are just a tarball.
- **Lightweight.** Roughly 26 MB of RAM idle and an 11 MB stripped binary.

> RunNet is a community preservation project. It is not affiliated with or endorsed by Rec Room Inc.

---

## Quick start

You need [Go](https://go.dev/dl/) 1.23 or newer.

```sh
git clone https://code.recuni.org/rec.run/RunNet
cd RunNet
go build -ldflags="-s -w" -o recrun .
./recrun
```

The server listens on port `8000` by default. Run it from the repo root (or a deployment folder containing `static/`): bundled assets are loaded from `static/` and runtime state is written to `data/`, both relative to the working directory.

The full walkthrough, including HTTPS, Photon and voice setup, is in **[DEPLOYING.md](DEPLOYING.md)**.

---

## Configuration

Config lives in JSON files under `static/`. Files that hold credentials are gitignored, so copy the `.example.json` template to the real name and edit it.

| File | Required | Purpose |
|---|---|---|
| `static/nameserver.json` | **Yes** | Set `baseUrl` to your server's public HTTPS URL. This is how the client discovers every service. |
| `static/photon.json` | Yes, for multiplayer | Your Photon app IDs. Copy from `photon.example.json`. |
| `static/voice.json` | Only for voice chat | Tachyon / voice server settings. Copy from `voice.example.json`. |
| `static/admin.json` | Only for the admin panel | Lists the account IDs allowed to log in to `/admin`. |
| `static/discord.json` | No | Discord webhook integration. Copy from `discord.example.json`. |

**HTTPS is required.** Rec Room refuses plain HTTP, so put RunNet behind a reverse proxy with a valid certificate, or terminate TLS in front of it.

### Photon

Set your app IDs in `photon.json`, or use environment variables instead:

`PHOTON_REALTIME_APP_ID`, `PHOTON_VOICE_APP_ID`, `PHOTON_CHAT_APP_ID`, `PHOTON_REGION`

Photon hosts and ports are configured in your **client patch**, not on the server.

### Tachyon and voice

The Tachyon server shares one UDP port with RunNet's voice relay. It is controlled by `static/voice.json`:

```json
{
  "enabled": true,
  "listenHost": "0.0.0.0",
  "udpPort": 5055,
  "publicHost": "203.0.113.10",
  "serverName": "runnet-voice-1",
  "cluster": "local",
  "idleTimeoutSeconds": 30,
  "maxPeersPerRoom": 32,
  "logPackets": false
}
```

- **`publicHost` must be a raw IP address**, not a hostname. The stock client calls `IPAddress.Parse` on it and fails room load with `FailedToConnectToVoice` otherwise.
- Open `udpPort` (default `5055`) in your firewall.
- If the file is absent or `enabled` is `false`, the voice server is off and `/player/connection-info` hands out empty voice connection info.
- Set `logPackets` to `true` to log every received voice packet when debugging the protocol.

**How it works:** the server never decodes audio. For stock clients it speaks LiteNetLib (Tachyon transport) + the Netcode handshake + the Dissonance protocol inside MLAPI NamedMessages, all on the same UDP port: it assigns each peer a Dissonance ID, stamps that identity onto relayed voice, and forwards audio only between peers that claim a shared Dissonance room. Those room names come from the clients' own ClientState/DeltaChannelState packets (plaintext, unauthenticated claims) — the Tachyon/Netcode handshake itself carries no instance identifier that our server routes by. Unlike a real deployment, where matchmaking assigns a dedicated Tachyon server to each room instance via `voiceConnectionInfo`/`voiceServerId`, this single process serves every instance assigned to it, relaying between peers that share a claimed room and falling back to broadcast-to-all-approved-peers when a peer has no known rooms yet. The voice layers are accept-anyone **for now** (the empty-payload Netcode approval skips the RSA/AES session exchange entirely, and no JWT is checked on the UDP path), so anyone who can reach the UDP port can join voice as any claimed identity. This is temporary until proper Tachyon authentication is figured out — the real encrypted path needs the server private key matching the public key hard-coded in the client (or a patched client), after which handshakes can be actually verified. Login JWTs gate the HTTP API and our separate custom Hello/Voice protocol for our own clients, which shares the port and is discriminated by packet format.

### Environment variables

| Variable | Default | Description |
|---|---|---|
| `PORT` | `8000` | HTTP listen port |
| `HOST` | all interfaces | HTTP listen address |
| `BASE_DIR` | working dir | Overrides where `static/` and `data/` are resolved |
| `JWT_SECRET` | generated | HS256 signing secret. If unset, one is created and persisted in `data/auth/jwt_secret.json`. |
| `ARCHIVE_KEEP` | | How many automatic backups to keep |
| `IMG_SIGNING_KEY` | | Key for signed image URLs |
| `GAME_VERSION` | | Game version override |
| `MAX_NOTIFICATIONS_PER_PLAYER` | | Cap on stored notifications per player |
| `PHOTON_*` | | See [Photon](#photon) |

---

## Running in production

A systemd unit is provided in [`deploy/recrun.service`](deploy/recrun.service). Adjust `WorkingDirectory` and `ExecStart` to wherever you put the binary:

```sh
sudo cp deploy/recrun.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now recrun
```

Your deployment folder only needs the binary and the `static/` directory:

```
RunNet/
├── recrun
├── static/
│   ├── nameserver.json
│   ├── photon.json
│   ├── voice.json      (optional)
│   └── ...
└── data/               (created on first run)
```

### Data and backups

- Runtime state is stored under `data/<category>/<id>.json`, with uploads as plain blob files. Writes are atomic (temp file, fsync, rename).
- On startup and every 12 hours, `data/` is archived to a `.tar.gz` in `archives/`. Use `ARCHIVE_KEEP` to control retention.
- Built-in rooms are seeded from `static/rooms/` and `static/room_subrooms/` on first start.

---

## Admin panel

Browse to `/admin/` on your server. Sections include Dashboard, Accounts, Rooms, Moderation, Economy, Live, Clubs, AI, Data, Audit and Config.

Only accounts listed in `static/admin.json` can sign in.

---

## Project layout

Everything is one `package main` at the repo root.

| Path | What's in it |
|---|---|
| `main.go`, `router.go`, `routes_register.go` | Startup, routing, CORS, mount order, catch-all fallback |
| `routes_<service>.go` | One file per service (auth, accounts, rooms, match, econ, clubs, chat, lists, storage, img, cdn, admin, ...) |
| `voice.go`, `netcode.go` | Tachyon handshake and the UDP voice relay |
| `websocket.go`, `notifications.go` | SignalR notification hub |
| `storage.go`, `dataarchive.go` | Flat-file storage and backups |
| `auth.go` | JWTs and password hashing |
| `roomseeds.go`, `roomimport.go`, `roomdowngrade.go` | Built-in rooms, room import, scene downgrade |
| `static/` | Bundled game data: rooms, store catalogs, configs, images, nameserver |
| `specs/` | OpenAPI specs from [RecFlare](https://recflare.net/docs) |
| `deploy/` | systemd unit |

---

## Credits

- API specs from [RecFlare](https://recflare.net/docs).
- Client decompilation tooling: [Cpp2IL](https://github.com/SamboyCoding/Cpp2IL) (IL2CPP → IL/ISIL recovery) and [ILSpy](https://github.com/icsharpcode/ILSpy) (.NET decompiler). Both were used to decompile the 2025 Rec Room client — the recovered Tachyon and RecNet client code is what made sense of the wire protocols this server's voice support is built on.
- If you use RunNet for your own revival, **please give credit.**

## License

RunNet is released under the **GNU General Public License v3.0**. See [LICENSE](LICENSE) for the full text.
