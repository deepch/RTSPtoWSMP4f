**English** · [Русский](README.ru.md) · [简体中文](README.zh-CN.md) · [Español](README.es.md) · [Português (Brasil)](README.pt-BR.md) · [Deutsch](README.de.md) · [Français](README.fr.md)

# RTSPtoWSMP4f

[![Go 1.26.0](https://img.shields.io/badge/Go-1.26.0-007d9c)](go.mod) [![MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

[Guide](doc/guide.md) · [API](doc/api.md) · [Configuration](config.json) · [Compose](doc/compose.yaml) · [Downloads v1.0.0](https://github.com/deepch/RTSPtoWSMP4f/releases/tag/v1.0.0) (`./rtsptowsmp4f -version`)

**Media path** · RTSP → WebSocket → MSE · H.264 / H.265 · AAC / Opus

Play fragmented MP4 in a browser with Media Source Extensions. Allow WebSocket upgrades at the proxy.

Watch RTSP cameras in a browser through a WebSocket. The server repackages
the camera's H.264/H.265 and AAC into fragmented MP4 and the page plays it
with Media Source Extensions. One small Go binary, no ffmpeg, no
transcoding, no WebRTC ports to open: everything goes over the HTTP port.

> Lower latency over UDP: [RTSPtoWebRTC](https://github.com/deepch/RTSPtoWebRTC).
> HLS, a REST API and more protocols: [RTSPtoWeb](https://github.com/deepch/RTSPtoWeb).

<p align="center">
  <img src="doc/img/desktop-player.jpg" alt="Player in a desktop browser" width="74%">
  &nbsp;
  <img src="doc/img/mobile-player.jpg" alt="Player on a phone" width="22%">
</p>

- **One port.** Pages and video share the HTTP port, so it works through
  any reverse proxy, VPN or tunnel that passes WebSockets.
- **Instant start.** Always-on cameras keep their last GOP; a new viewer
  gets a picture in about 0.1 s and plays about 0.1–0.3 s behind live.
- **H.264, H.265, AAC, Opus** passed through as fMP4. Audio the browser
  cannot play (G.711) is dropped and the video still plays.
- **RTSP over TCP, UDP or TLS**, MPEG-TS over RTP, reconnects that do not
  interrupt the player.
- **Grid, embed, mobile.** All cameras on one page, a bare player for
  iframes, iPhone support through ManagedMediaSource (iOS 17.1+).

| Guide | Architecture | API |
|---|---|---|
| [install, recipes, UI, embedding, troubleshooting](doc/guide.md) | [diagrams of the data flow and lifecycle](doc/architecture.md) | [the WebSocket protocol, endpoints, a minimal player](doc/api.md) |

## Quick start

Download the archive for your system from
[Releases](https://github.com/deepch/RTSPtoWSMP4f/releases/latest), unpack it, put your camera URL into
`config.json` and start it:

```bash
tar -xzf rtsptowsmp4f_v1.0.0_linux_amd64.tar.gz
cd rtsptowsmp4f_v1.0.0_linux_amd64
./rtsptowsmp4f
```

Open <http://127.0.0.1:8083>.

There are builds for Linux (x86, ARM, MIPS, RISC-V and more), Windows, macOS, FreeBSD,
OpenBSD and NetBSD ([which archive](doc/guide.md#download)).
Each binary is self-contained: the web UI is embedded, nothing else is
needed. `./rtsptowsmp4f -version` prints the version.

Docker, for `linux/amd64`, `linux/arm64` and `linux/arm/v7`:

```bash
docker run -p 8083:8083 -v $PWD/config.json:/app/config.json ghcr.io/deepch/rtsptowsmp4f
```

From source, with Go 1.26 or newer:

```bash
git clone https://github.com/deepch/RTSPtoWSMP4f
cd RTSPtoWSMP4f
make build        # or: go run .
./rtsptowsmp4f -config /etc/rtsptowsmp4f.json
```

## How it works

```mermaid
flowchart LR
    cam["camera"] -- "RTSP" --> hub["relay.Hub<br/>one session per camera"]
    hub --> gop[("GOP cache")]
    gop --> m1["fMP4 muxer"] -- "WebSocket" --> b1["browser<br/>MSE"]
    gop --> m2["fMP4 muxer"] -- "WebSocket" --> b2["browser<br/>MSE"]
```

1. The player opens `ws://server/stream/ws/{name}`. This starts an
   on-demand stream and waits until its codecs are known.
2. The server sends the MIME codecs (`avc1.64001F,mp4a.40.2`), the fMP4
   init segment, then one fragment per video frame.
3. The page creates a `SourceBuffer` for those codecs and appends every
   fragment. It keeps playback close to the live edge and trims what was
   played.
4. A viewer of an always-on stream starts at the newest key frame (the
   stream keeps its last GOP); an on-demand stream starts at the next one.
   A viewer that falls behind skips to a newer key frame, so a slow phone
   never slows the camera or the other viewers.
5. When the camera drops, the server reconnects. With the same codecs the
   WebSocket stays open and the picture continues; with new codecs the
   server closes it and the player starts over with a new init segment.

The code is two packages on top of [vdk](https://github.com/deepch/vdk):

| Package | Job |
|---|---|
| `internal/config` | `config.json`: parse, defaults, validation |
| `internal/server` | pages, WebSocket, packets → vdk `format/fmp4` fragments |
| vdk `av/relay` | RTSP sessions (vdk `format/rtsp`), reconnects, fan-out to viewers |

## Configuration

```json
{
  "server": {
    "http_port": ":8083",
    "cross_origin_domains": []
  },
  "streams": {
    "garage": {
      "url": "rtsp://127.0.0.1:554/Streaming/Channels/101",
      "on_demand": true,
      "disable_audio": false,
      "udp": false,
      "insecure_tls": false,
      "max_viewers": 0,
      "debug": false
    }
  }
}
```

| Key | Meaning |
|---|---|
| `http_port` | listen address, `:8083` or `127.0.0.1:8083` |
| `cross_origin_domains` | origins allowed to use the API and the WebSocket from other sites. Empty: any origin |
| `url` | `rtsp://` or `rtsps://` URL. Percent-encode special characters in the password (`@` → `%40`). Vendor URLs: [guide](doc/guide.md#camera-urls) |
| `on_demand` | connect to the camera only while somebody watches |
| `disable_audio` | do not set up the audio track |
| `udp` | ask the camera for RTP over UDP instead of TCP |
| `insecure_tls` | `rtsps://`: accept the camera's self-signed certificate |
| `max_viewers` | browsers watching at once, 0 for no limit |
| `debug` | log the RTSP dialogue |

Unknown keys are reported at start-up. Without a config file the server
starts with no cameras (play by URL only); `-listen :8083` sets the
address, `-config path` selects the file.

## Endpoints

| Request | Answer |
|---|---|
| `GET /` | redirect to the first stream's player |
| `GET /stream/player/{name}` | player page; `?embed=1` is the bare player for an `<iframe>` |
| `GET /grid` | every camera on one page; `?streams=a,b` picks some |
| `GET /streams` | the streams as JSON |
| `GET /stream/ws/{name}` | the WebSocket |
| `GET /stream/ws?url=rtsp://...` | the WebSocket for any RTSP URL |
| `GET /ws/live?suuid={name}` | the WebSocket at the address of earlier versions |

The message format, close codes and a 40-line player are in
[doc/api.md](doc/api.md). `/stream/ws?url=` connects to whatever URL the
client sends; do not expose it to untrusted networks.

## Limitations

- **Codecs.** Video: H.264, H.265. Audio: AAC, Opus. G.711 and other audio
  is dropped; MJPEG is not supported.
- **H.265 needs browser support**: Safari, Chrome and Edge with a
  hardware decoder. Firefox has none; the player says so. Use H.264 for
  every browser.
- **TCP latency.** A WebSocket is TCP: on a lossy network the picture
  waits for retransmissions instead of skipping. The player catches up
  afterwards. For the lowest latency on bad networks use RTSPtoWebRTC.
- **No recording, no rewind.** The server keeps one GOP per stream.

## Development

```bash
make check        # gofmt, go vet, tests with the race detector
make dist         # release archives for every platform in dist/
make help         # all targets
```

The tests mux real H.264, H.265 and AAC clips and check the output with
`ffprobe` when it is installed, and run the WebSocket against a fake camera.

Publish a GitHub release for a version tag such as `v1.2.3`. The
Release workflow tests, builds the archives for every platform, attaches
them with `SHA256SUMS` to a GitHub release and pushes the Docker image
to `ghcr.io/deepch/rtsptowsmp4f` (tags `1.2.3`, `1.2`, `1`, `latest`).

## License

MIT. Authors: [deepch](https://github.com/deepch) (streaming),
[vdalex25](https://github.com/vdalex25) (web).

## Local setup · Go 1.26.0+

Use a test source you control. Keep credentials outside the checkout. Run one server at a time. Replace the example address with your own source before sharing this service.

```sh
git clone https://github.com/deepch/RTSPtoWSMP4f.git
cd RTSPtoWSMP4f
go run . -config config.json
```

### Local sample · [config.json](config.json)

```json
{
  "server": {
    "http_port": ":8083"
  },
  "streams": {
    "H264_AAC": {
      "on_demand": false,
      "url": "rtsp://127.0.0.1:8554/demo"
    }
  }
}
```

Start [MediaMTX](https://github.com/bluenviron/mediamtx) on the same host, then run this synthetic publisher in a separate terminal. Stop it with Ctrl+C.

```sh
ffmpeg -re -f lavfi -i testsrc2=size=640x360:rate=25 -c:v libx264 -bf 0 -g 25 -f rtsp -rtsp_transport tcp rtsp://127.0.0.1:8554/demo
```

Open the page below. Check the first keyframe, codec support and firewall rules if the player stays blank.

<http://127.0.0.1:8083/stream/player/H264_AAC> · [API](doc/api.md) `GET /stream/ws/H264_AAC`

### Docker Compose · Linux

Build the image locally. The Compose example uses host networking on Linux. Use a private network.

```sh
docker compose -f doc/compose.yaml up --build
```

In a container, loopback points to the container. For a source on the host, use a reachable address in a private copy of the configuration.

### Verify the checkout

```sh
go test -short ./...
python3 .github/check_docs.py
```

Related projects · [RTSPtoWeb](https://github.com/deepch/RTSPtoWeb) · [RTSPtoWebRTC](https://github.com/deepch/RTSPtoWebRTC) · [vdk](https://github.com/deepch/vdk) · [MIT](LICENSE)
