# User guide

Everything needed to run RTSPtoWSMP4f: install, configure, use the web
UI, embed a camera in your own page and fix common problems. How it works
inside is in [architecture.md](architecture.md), the endpoints in
[api.md](api.md).

- [Install](#install)
- [First run without a camera](#first-run-without-a-camera)
- [Camera URLs](#camera-urls)
- [Configuration recipes](#configuration-recipes)
- [The web UI](#the-web-ui)
- [Embedding a camera](#embedding-a-camera)
- [Running in production](#running-in-production)
- [Troubleshooting](#troubleshooting)

## Install

### Download

Archives for every release are on the
[Releases](https://github.com/deepch/RTSPtoWSMP4f/releases/latest) page:

| Archive | For |
|---|---|
| `linux_amd64` | Linux on x86-64 PCs and servers |
| `linux_386` | Linux on 32-bit x86 |
| `linux_arm64` | Raspberry Pi 3/4/5 with a 64-bit OS, ARM servers, most ARM NAS and TV boxes |
| `linux_armv7` | Raspberry Pi 2/3/4 with a 32-bit OS, older ARM boards |
| `linux_armv6` | Raspberry Pi Zero and 1 |
| `linux_mips`, `linux_mipsle` | MIPS routers (OpenWrt); soft float, so no FPU is needed |
| `linux_mips64`, `linux_mips64le`, `linux_riscv64`, `linux_loong64`, `linux_ppc64le`, `linux_s390x` | other Linux CPUs |
| `windows_amd64`, `windows_386`, `windows_arm64` | Windows (`.zip`) |
| `darwin_arm64`, `darwin_amd64` | macOS on Apple silicon, on Intel |
| `freebsd_*`, `openbsd_*`, `netbsd_*` | the BSDs; `freebsd_amd64` also for pfSense and OPNsense |

Each archive holds the binary, a sample `config.json`, the README and the
license. Check a download against `SHA256SUMS`:

```bash
sha256sum -c SHA256SUMS --ignore-missing
```

macOS refuses to start an unsigned program downloaded from the internet;
clear the quarantine flag once:

```bash
xattr -d com.apple.quarantine ./rtsptowsmp4f
```

### From source

```bash
git clone https://github.com/deepch/RTSPtoWSMP4f
cd RTSPtoWSMP4f
make build
./rtsptowsmp4f -config config.json
```

The binary has the web UI inside and no dependencies; copy it anywhere.
`make dist` builds the release archives for every platform into `dist/`.

### Docker

```bash
docker run -d --name cams -p 8083:8083 \
  -v $PWD/config.json:/app/config.json ghcr.io/deepch/rtsptowsmp4f:1
```

Images: `linux/amd64`, `linux/arm64` and `linux/arm/v7`. Tags `latest`, `1`, `1.0`, `1.0.0` follow the
releases; pin a full version for reproducible deployments. To build the
image yourself: `make docker`.

Only the HTTP port is needed: video goes over the same connection as the
page.

### Without a config file

```bash
./rtsptowsmp4f -listen :8083
```

starts with no cameras; paste an RTSP URL into the bar at the top of the
page to watch it.

## First run without a camera

[mediamtx](https://github.com/bluenviron/mediamtx) plus ffmpeg make a test
camera with sound:

```bash
./mediamtx &
ffmpeg -re -f lavfi -i testsrc2=size=1280x720:rate=25 -f lavfi -i sine=f=440 \
  -c:v libx264 -profile:v baseline -bf 0 -g 50 -pix_fmt yuv420p \
  -c:a aac -f rtsp rtsp://127.0.0.1:8554/test
```

```json
{
  "server": { "http_port": "127.0.0.1:8083" },
  "streams": { "test": { "url": "rtsp://127.0.0.1:8554/test" } }
}
```

Open <http://127.0.0.1:8083>. The video starts muted (browsers only
autoplay muted video); the speaker button on the picture unmutes it.

## Camera URLs

Credentials go into the URL. Percent-encode special characters in the
password: `@` → `%40`, `:` → `%3A`, `#` → `%23`, `/` → `%2F`.

| Vendor | Main stream | Sub stream |
|---|---|---|
| Hikvision, HiLook | `rtsp://user:pass@ip:554/Streaming/Channels/101` | `.../Channels/102` |
| Dahua, Amcrest, Lorex | `rtsp://user:pass@ip:554/cam/realmonitor?channel=1&subtype=0` | `subtype=1` |
| Reolink | `rtsp://user:pass@ip:554/h264Preview_01_main` | `h264Preview_01_sub` |
| Axis | `rtsp://user:pass@ip/axis-media/media.amp` | `?resolution=640x360` |
| TP-Link Tapo | `rtsp://user:pass@ip:554/stream1` | `stream2` |
| Uniview | `rtsp://user:pass@ip:554/media/video1` | `media/video2` |
| ONVIF cameras | ask the camera: ONVIF Device Manager shows the stream URI | |

`rtsps://` works too (TLS, port 322 by default). The certificate is
verified; for a camera with a self-signed certificate set
`"insecure_tls": true` on that stream.

Prefer the **sub stream** for grids and phones: it is smaller, starts
faster and decodes on any device.

## Configuration recipes

The full key reference is in the [README](../README.md#configuration).

### Home LAN

```json
{
  "server": { "http_port": ":8083" },
  "streams": {
    "front-door": { "url": "rtsp://admin:pass@192.168.1.10/Streaming/Channels/101" },
    "garage":     { "url": "rtsp://admin:pass@192.168.1.11/Streaming/Channels/102", "on_demand": true }
  }
}
```

Always-on (`front-door`) starts instantly for every viewer. On-demand
(`garage`) connects to the camera when somebody opens it and disconnects
20 s after the last viewer leaves; the first picture waits for the
camera's next key frame.

### Watching from the internet

Publish the HTTP port through a reverse proxy with TLS and a password
(see [below](#behind-a-reverse-proxy)). Nothing else is needed: there are
no media ports, and the WebSocket works through Cloudflare, ngrok,
Tailscale Funnel and VPNs. Pages served over `https://` use `wss://`
automatically.

### Many viewers on a weak uplink

Each viewer receives the full camera bitrate. Use the sub stream, or cap
the viewers:

```json
"garage": { "url": "rtsp://.../Channels/102", "max_viewers": 3 }
```

The fourth browser gets *Too many viewers* (close code 4429).

### Cameras that only offer RTP over UDP

The client asks for TCP and falls back to UDP when the camera answers
`461 Unsupported Transport`. To ask for UDP from the start (some cameras
send a broken TCP stream), set `"udp": true`. UDP needs the camera to
reach the server's UDP ports, so keep both on one network.

### Cameras with G.711 audio

MSE plays AAC and Opus, not G.711 (PCMA/PCMU). Such audio is dropped
automatically and the video plays. Switch the camera's audio to AAC to
hear it, or set `"disable_audio": true` to not set up the track at all.

## The web UI

<p align="center">
  <img src="img/desktop-player.jpg" alt="Player with the camera list" width="100%">
</p>

**Player** (`/stream/player/{name}`, and `/` redirects to the first
camera). The camera list is on the left (a scrolling row on phones). The
badge shows `CONNECTING`, `LIVE` or `OFFLINE`; under the picture are the
resolution, the codecs, the bitrate and how far behind the newest frame
the picture is. Hovering the picture shows the buttons: sound (for
streams with audio; video starts muted because browsers only autoplay
muted video), save a snapshot (PNG, taken in the browser),
picture-in-picture and fullscreen.
*Connection log* lists every step, useful when something fails.

The URL bar plays any RTSP URL without adding it to the config (press
`/` to focus it). Such streams are on-demand and forgotten when closed.

<p align="center">
  <img src="img/desktop-grid.jpg" alt="All cameras on one page" width="100%">
</p>

**Grid** (`/grid`, the *All cameras* link). Every camera at once, two per
row on laptops, three on large screens. `/grid?streams=front-door,garage`
shows only those. Each tile is an independent player; *Open* goes to the
full player.

<p align="center">
  <img src="img/mobile-player.jpg" alt="Player on a phone" width="32%">
  &nbsp;
  <img src="img/mobile-grid.jpg" alt="Grid on a phone" width="32%">
</p>

**Phones.** The layout collapses to one column and the buttons are always
visible. Android browsers have MSE; iPhones have it from iOS 17.1 as
ManagedMediaSource, which the player uses. On older iPhones use
RTSPtoWebRTC.

<p align="center">
  <img src="img/desktop-error.jpg" alt="The player showing a camera error" width="100%">
</p>

**Errors** are shown in the player with the server's message (here: the
camera refused the connection). The player retries every 3 seconds;
*Retry now* skips the wait. When a camera drops while you watch, the
badge goes to `CONNECTING` (*waiting for camera*) and the picture
continues by itself when the server has reconnected.

## Embedding a camera

### An iframe

The bare player, without header, list and log:

```html
<iframe src="http://192.168.1.20:8083/stream/player/front-door?embed=1"
        style="width: 640px; aspect-ratio: 16 / 9; border: 0"
        allow="autoplay; fullscreen; picture-in-picture"></iframe>
```

### Your own player

[api.md](api.md#a-minimal-player) has a 40-line player for the WebSocket.
Serve it from another origin by listing that origin in
`cross_origin_domains`.

### Home Assistant and other dashboards

Use the iframe: a *Webpage* card with
`http://server:8083/stream/player/front-door?embed=1`.

## Running in production

### systemd

```ini
# /etc/systemd/system/rtsptowsmp4f.service
[Unit]
Description=RTSPtoWSMP4f
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=/usr/local/bin/rtsptowsmp4f -config /etc/rtsptowsmp4f/config.json
Restart=always
RestartSec=2
DynamicUser=yes
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes

[Install]
WantedBy=multi-user.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now rtsptowsmp4f
journalctl -u rtsptowsmp4f -f
```

The server shuts down cleanly on `SIGINT`/`SIGTERM`. To change the camera
list, edit the config and restart; players reconnect by themselves.

### Behind a reverse proxy

RTSPtoWSMP4f has no user accounts. To publish it, put it behind a proxy
that adds TLS and authentication, and keep `http_port` on localhost. The
proxy must pass WebSocket upgrades:

```nginx
server {
    listen 443 ssl;
    server_name cams.example.com;
    ssl_certificate     /etc/letsencrypt/live/cams.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/cams.example.com/privkey.pem;

    auth_basic           "Cameras";
    auth_basic_user_file /etc/nginx/cams.htpasswd;

    location / {
        proxy_pass http://127.0.0.1:8083;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header Host $host;
        proxy_read_timeout 1h;
        proxy_buffering off;
    }
}
```

Caddy passes WebSockets by default:

```
cams.example.com {
    basicauth { admin <bcrypt-hash> }
    reverse_proxy 127.0.0.1:8083
}
```

`/stream/ws?url=` connects to any URL a client sends. Behind a proxy with
authentication that is fine; never expose it on an untrusted network
without one.

## Troubleshooting

Open *Connection log* under the player first: it shows which step
failed. Start the server with `"debug": true` on a stream to log the RTSP
dialogue.

| Symptom | Cause | Fix |
|---|---|---|
| *stream codecs are not ready: dial tcp ... connection refused* | wrong IP or port, camera off | check the URL with `ffprobe rtsp://...` from the server |
| ... `401 Unauthorized` | wrong credentials or unencoded special characters | percent-encode the password |
| *This browser can't play the stream*, `hvc1...` | H.265 in a browser without an H.265 decoder (Firefox, Chrome without hardware support) | use H.264 (the camera's sub stream often is), or Safari/Edge |
| *Codec not supported* (4415) | no H.264/H.265 video, e.g. MJPEG | switch the camera to H.264 |
| no sound | the video starts muted; or the camera sends G.711 (no speaker button then) | click the speaker button; set the camera's audio to AAC |
| *Too many viewers* | `max_viewers` reached | raise the limit or use the sub stream |
| connects, then *Connection lost* behind a proxy | the proxy does not pass WebSockets or closes idle connections | `proxy_http_version 1.1`, `Upgrade`/`Connection` headers, a long `proxy_read_timeout` |
| black picture, sound fine | the browser cannot decode the profile (4:4:4, 10-bit) | camera: H.264 Main/High 4:2:0; ffmpeg: `-pix_fmt yuv420p` |
| the picture lags more and more | the network is slower than the camera bitrate | use the sub stream or lower the camera bitrate |
| long wait before the first picture | on-demand stream plus long GOP ("smart codec") | `on_demand: false` (the GOP is cached), or an I-frame interval of 1–2 s |
| `461 Unsupported Transport` in the debug log | the camera only offers RTP over UDP | handled automatically; the camera must reach the server's UDP ports |
