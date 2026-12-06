# HTTP and WebSocket API

Everything is on the HTTP port. There is no authentication; put the server
behind a proxy that adds it (see the [guide](guide.md#behind-a-reverse-proxy)).

- [Flow](#flow)
- [The WebSocket](#the-websocket)
- [Close codes](#close-codes)
- [GET /streams](#get-streams)
- [A minimal player](#a-minimal-player)
- [CORS and origins](#cors-and-origins)

## Flow

```mermaid
sequenceDiagram
    autonumber
    participant B as Browser
    participant S as Server
    participant C as Camera
    B->>S: GET /stream/ws/garage (Upgrade: websocket)
    S->>C: RTSP DESCRIBE, SETUP, PLAY (if not running)
    C-->>S: SPS/PPS, frames
    S-->>B: [9] "avc1.64001F,mp4a.40.2"
    S-->>B: init segment (ftyp + moov)
    loop every video frame
        C-->>S: frame
        S-->>B: fragment (moof + mdat)
    end
    B-xS: close tab
    S->>C: TEARDOWN after 20 s without viewers (on-demand)
```

## The WebSocket

| URL | Stream |
|---|---|
| `/stream/ws/{name}` | a stream from `config.json` |
| `/stream/ws?url=rtsp%3A%2F%2F...` | any RTSP URL, on demand, forgotten when the last viewer leaves |
| `/ws/live?suuid={name}`, `/ws/{name}` | the same as `/stream/ws/{name}`, at the addresses of earlier versions |

All messages from the server are binary:

| # | Content |
|---|---|
| 1 | byte `9`, then the codecs parameter of the MIME type as UTF-8, for example `avc1.64001F,mp4a.40.2` or `hvc1.1.6.L120.90` |
| 2 | the init segment: `ftyp` + `moov` with one video track and at most one audio track |
| 3… | one media segment per video frame: `moof` + `mdat` with that frame and the audio up to it (the first also has a `styp`) |

Build the MIME type as `video/mp4; codecs="<message 1>"`, check it with
`MediaSource.isTypeSupported` and append messages 2, 3, … to one
`SourceBuffer` in order. The first fragment starts with a key frame;
timestamps start at 0 and never go back, also across camera reconnects.

The server ignores messages from the browser. It answers WebSocket pings.

## Close codes

Errors before or during streaming close the WebSocket with a code and a
reason (the error text):

| Code | Meaning |
|---|---|
| 1000 | normal end (server shutting down) |
| 4404 | no such stream (also HTTP 404 before the upgrade) |
| 4415 | no H.264/H.265 video in the stream |
| 4429 | `max_viewers` reached |
| 4502 | camera not reachable, or no packets for 30 s; the reason has the camera error, e.g. `stream codecs are not ready: ... 401 Unauthorized` |
| 4205 | the camera changed codecs; connect again for a new init segment |
| 4500 | other errors |

The built-in player reconnects 3 s after any close.

## GET /streams

```bash
curl http://127.0.0.1:8083/streams
```

```json
[
  {"name": "front-door", "on_demand": false, "running": true, "viewers": 2},
  {"name": "garage", "on_demand": true, "running": false, "viewers": 0}
]
```

`running` is true while the server is connected or connecting to the
camera; `viewers` counts open WebSockets.

## A minimal player

```html
<video id="v" autoplay muted playsinline controls></video>
<script>
const server = 'ws://192.168.1.20:8083';
const name = 'front-door';
const video = document.getElementById('v');
const MS = window.ManagedMediaSource || window.MediaSource; // iOS 17.1+ has the first
video.disableRemotePlayback = true;

const ms = new MS();
video.src = URL.createObjectURL(ms);
ms.addEventListener('sourceopen', () => {
  const ws = new WebSocket(`${server}/stream/ws/${encodeURIComponent(name)}`);
  ws.binaryType = 'arraybuffer';
  const queue = [];
  let sb;
  const next = () => { if (sb && !sb.updating && queue.length) sb.appendBuffer(queue.shift()); };
  ws.onmessage = (e) => {
    const data = new Uint8Array(e.data);
    if (!sb) { // first message: 9 + codecs
      const mime = `video/mp4; codecs="${new TextDecoder().decode(data.slice(1))}"`;
      if (!MS.isTypeSupported(mime)) return console.error('cannot play', mime);
      sb = ms.addSourceBuffer(mime);
      sb.mode = 'segments';
      sb.addEventListener('updateend', next);
      return;
    }
    queue.push(data);
    next();
  };
  ws.onclose = (e) => console.log('closed', e.code, e.reason);
});
// stay at the live edge
setInterval(() => {
  const b = video.buffered;
  if (b.length && b.end(b.length - 1) - video.currentTime > 2) video.currentTime = b.end(b.length - 1) - 0.2;
}, 1000);
</script>
```

[`web/static/js/app.js`](../web/static/js/app.js) adds reconnects, buffer
trimming, statistics and error display.

## CORS and origins

With `cross_origin_domains` empty, any site may call `/streams` and open
the WebSocket. With a list, only those origins may; the WebSocket handshake
from another origin is refused with 403.

```json
"cross_origin_domains": ["https://dashboard.example.com"]
```
