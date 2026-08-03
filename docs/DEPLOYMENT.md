# Running and sharing cotuongX

Ordered by cost. The first two are free and cover everything you need until the
game flows are settled; paid hosting is only worth it once you want the board
reachable when your machine is off.

## 0đ — on your own machine

```bash
go run ./cmd/server
```

- Viewer: <http://localhost:8080/view?session_id=demo>
- Lobby: <http://localhost:8080/sessions>
- Board simulator: <http://localhost:8080/simulator>

Anyone on the same Wi-Fi can reach it at `http://<your-lan-ip>:8080`, which is
enough to play against a friend in the same room, or to point a board controller
at it during development.

## 0đ — a public HTTPS link, on demand

A tunnel gives your local server a real `https://` URL that anyone can open. No
account, no card, no server to rent. The link lives as long as the command runs.

```bash
# Terminal 1
go run ./cmd/server

# Terminal 2
cloudflared tunnel --url http://localhost:8080
```

`cloudflared` prints a `https://<random>.trycloudflare.com` URL. Share it, and
people are playing on your machine. Close the terminal and the link is gone.

Install: `winget install Cloudflare.cloudflared` on Windows,
`brew install cloudflared` on macOS, or grab the binary from Cloudflare's
releases page.

**Before you share a tunnel link**, be aware of what is currently exposed:

| Risk | Why | What to do |
|---|---|---|
| Anyone can move for **both** sides | There is no authentication yet (Phase 6) | Only share with people you are playing with |
| The simulator is public | It can inject moves into any session | `COTUONGX_ENABLE_SIMULATOR=false` |
| `/hardware` is unauthenticated | Only if you left the token unset | Set `COTUONGX_HARDWARE_TOKEN` |
| Games vanish on restart | State is in memory (Phase 5) | Expected for now |

A reasonable command for a shared session:

```bash
COTUONGX_ENABLE_SIMULATOR=false \
COTUONGX_HARDWARE_TOKEN=$(openssl rand -hex 32) \
COTUONGX_MAX_SESSIONS=50 \
COTUONGX_LOG_FORMAT=json \
  go run ./cmd/server
```

## 0đ — Docker, still local

```bash
docker compose up --build
```

Same result, but it verifies the exact image CI publishes. Worth doing once
before any real deployment so you find image problems on your own machine.

## ~0đ — free hosting tiers

Only worth it once you want the link to work while your machine is off. All of
these sleep when idle, which means a cold start of several seconds on the first
request — fine for showing someone, annoying for a board in a café.

| Option | Reality |
|---|---|
| Fly.io | Small always-on allowance; needs a card on file even at zero spend |
| Render | Free web service sleeps after inactivity; slow cold start |
| Koyeb / Railway | Free allowances that change often; check before relying on one |
| Oracle Cloud Free Tier | Genuinely always-on ARM VM, no time limit, but signup is fussy |

The image CI publishes is multi-arch, so any of them can run
`ghcr.io/lcv-back/cotuongx:<tag>` directly. Set `COTUONGX_ENABLE_SIMULATOR=false`
and a real `COTUONGX_HARDWARE_TOKEN`.

**Do not deploy publicly for real use until Phase 5 and Phase 6 land.** Without
persistence a restart wipes every game, and without authentication anyone with a
session ID can play both sides of someone else's match.

## Paid, later

A VPS at roughly 100–200k đ/month (Hetzner, DigitalOcean, Vultr, or a Vietnamese
provider) gives an always-on host with no cold start. Worth it when:

- Phase 5 has landed, so games survive a restart, and
- Phase 6 has landed, so seats are protected, and
- there is a physical board that needs a server it can always reach.

At that point the deployment is Docker plus a reverse proxy for TLS. Add a CD job
to `release.yml` that pulls the new image on tag — the release pipeline already
builds and publishes it.

## Configuration reference

Every setting is an environment variable; see the full table in
[API.md](API.md#configuration). The four that matter most for a shared instance:

```bash
COTUONGX_HARDWARE_TOKEN=<random hex>   # required if /hardware is reachable
COTUONGX_ENABLE_SIMULATOR=false        # the simulator can inject moves
COTUONGX_MAX_SESSIONS=50               # caps memory
COTUONGX_LOG_FORMAT=json               # for log aggregation
```
