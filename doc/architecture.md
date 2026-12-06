# Architecture

How RTSPtoWSMP4f moves video from a camera to a browser, and why it is
built this way. Usage is in the [guide](guide.md), endpoints in
[api.md](api.md).

- [The big picture](#the-big-picture)
- [Packages](#packages)
- [Starting playback](#starting-playback)
- [Building fragments](#building-fragments)
- [Stream lifecycle](#stream-lifecycle)
- [Fan-out and slow viewers](#fan-out-and-slow-viewers)
- [The player](#the-player)
- [Timeouts](#timeouts)

## The big picture

```mermaid
flowchart LR
    subgraph cams["Cameras"]
        c1["camera 1"]
        c2["camera 2"]
    end
    subgraph server["RTSPtoWSMP4f"]
        direction LR
        subgraph hub["vdk av/relay Hub"]
            s1["stream 1<br/>RTSP client + GOP queue"]
            s2["stream 2<br/>RTSP client + GOP queue"]
        end
        f1["session<br/>fmp4.MovieFragmenter"]
        f2["session<br/>fmp4.MovieFragmenter"]
        f3["session<br/>fmp4.MovieFragmenter"]
    end
    subgraph browsers["Browsers"]
        b1["MSE player"]
        b2["MSE player"]
        b3["MSE player"]
    end
    c1 -- "RTSP/RTP" --> s1
    c2 -- "RTSP/RTP" --> s2
    s1 --> f1 & f2
    s2 --> f3
    f1 -- "WebSocket" --> b1
    f2 -- "WebSocket" --> b2
    f3 -- "WebSocket" --> b3
```

- One RTSP session per camera, however many people watch.
- One fragmenter per viewer: each browser gets its own init segment and
  timeline starting at 0, so viewers join and leave independently.
- No decoding anywhere. The camera's frames are rewrapped from RTP into
  MP4 boxes; the CPU cost is a few memory copies per frame.

## Packages

```mermaid
flowchart TB
    main["main.go<br/>flags, config, shutdown"]
    config["internal/config"]
    server["internal/server<br/>pages, WebSocket, Serve"]
    relay["vdk av/relay<br/>streams, reconnects"]
    rtsp["vdk format/rtsp"]
    pubsub["vdk av/pubsub"]
    fmp4["vdk format/fmp4"]
    ws["coder/websocket"]
    main --> config & server & relay
    server --> relay & fmp4 & ws
    relay --> rtsp & pubsub
```

| Package | Job |
|---|---|
| `internal/config` | parses `config.json`, fills defaults, rejects invalid values, warns about unknown keys |
| `internal/server` | HTTP routes, templates, CORS, the WebSocket upgrade; `Serve` turns a viewer's packets into fMP4 messages |
| vdk `av/relay` | named streams: dials the camera, reconnects, keeps the newest GOP, fans packets out |
| vdk `format/fmp4` | builds the init segment and `moof`+`mdat` fragments (H.264 `avc1`, H.265 `hvc1`, AAC, Opus) |

## Starting playback

```mermaid
sequenceDiagram
    autonumber
    participant P as Player (app.js)
    participant H as server
    participant S as relay.Stream
    participant C as Camera
    P->>P: new MediaSource, wait for sourceopen
    P->>H: WebSocket /stream/ws/garage
    H->>S: Codecs(ctx)
    alt on-demand and idle
        S->>C: DESCRIBE, SETUP, PLAY
        C-->>S: SDP with SPS/PPS
    end
    S-->>H: codecs (H.264 + AAC)
    H->>H: Tracks(): drop audio MSE cannot play, build MIME
    H-->>P: [9] avc1.64001F,mp4a.40.2
    P->>P: isTypeSupported, addSourceBuffer
    H-->>P: init segment
    H->>S: Subscribe()
    S-->>H: newest key frame (always-on) or next key frame
    loop
        H-->>P: fragment
        P->>P: appendBuffer
    end
```

`Codecs` waits until the parameter sets are known (for H.264 SPS and PPS,
for H.265 also VPS), because the init segment needs them. Errors at this
point (camera unreachable, 401) go back as the WebSocket close reason.

## Building fragments

```mermaid
flowchart LR
    pkt["av.Packet<br/>Annex B frame, Time"] --> start{"started?"}
    start -- "no, and not a<br/>video key frame" --> drop1["drop"]
    start -- "yes / key frame" --> rebase["Time -= first key frame time"]
    rebase --> mono{"later than the<br/>track's last packet?"}
    mono -- "no" --> drop2["drop"]
    mono -- "yes" --> write["MovieFragmenter.WritePacket<br/>Annex B → length-prefixed"]
    write --> video{"video?"}
    video -- "yes" --> frag["Fragment()<br/>moof + mdat of the frame before"] --> send["WebSocket message"]
    video -- "no" --> wait["wait for the next video frame"]
```

- **Key frame first.** MSE cannot decode from a P frame, so a session
  ignores everything until the first video key frame, including audio.
- **Timeline from 0.** Each session subtracts the time of its first key
  frame. The relay keeps the camera clock continuous across reconnects
  (one frame after the last packet), so a reconnect does not jump.
- **One frame behind.** The fragmenter keeps the newest packet back to
  know the duration of the one before, so each video frame is sent when
  the next one arrives: 40 ms at 25 fps.
- **Codec changes.** A reconnect sets the codecs again. If the parameter
  sets are byte-for-byte the same, the session goes on; if not, it ends
  with close code 4205 and the player starts over.

## Stream lifecycle

```mermaid
stateDiagram-v2
    direction LR
    [*] --> Idle: on_demand
    [*] --> Connecting: always-on
    Idle --> Connecting: first viewer
    Connecting --> Running: codecs ready
    Connecting --> Retry: dial error
    Running --> Retry: error, EOF,<br/>20 s without packets
    Retry --> Connecting: after 1 s
    Running --> Idle: on_demand,<br/>no viewers for 20 s
```

Viewers stay connected while the stream retries. The player shows
*waiting for camera* after 3 s without data; the server ends the session
after 30 s without packets (close code 4502), and the player reconnects.

## Fan-out and slow viewers

```mermaid
flowchart LR
    cam["RTSP client"] --> q[("pubsub queue<br/>newest GOP")]
    q --> c1["cursor: fast viewer"]
    q --> c2["cursor: slow viewer"]
    c2 -. "fell out of the queue" .-> k["jump to the newest key frame"]
```

The camera writes into one queue and never waits. Each viewer reads with
its own cursor. A viewer whose browser takes messages too slowly falls out
of the queue and continues at the newest key frame: it loses some frames
but never decodes a broken picture, and never slows the others. A browser
that does not take a message for 10 s is disconnected.

## The player

`web/static/js/app.js` is plain JavaScript without dependencies.

```mermaid
stateDiagram-v2
    direction LR
    [*] --> connecting
    connecting --> live: video playing
    live --> connecting: no data for 3 s
    connecting --> live: data again
    connecting --> error: close code, decode error
    live --> error: WebSocket closed
    error --> connecting: after 3 s or Retry now
```

- **Live edge.** Every 0.5 s: more than 3 s behind → jump to 0.2 s before
  the end of the buffer; more than 0.8 s → play at 1.1×. Background tabs
  stop playing; when the tab is visible again the jump catches up.
- **Buffer.** More than 30 s behind the playhead is removed, so long
  sessions do not hit the browser's quota.
- **iPhone.** Uses `ManagedMediaSource` when it exists (iOS 17.1+), with
  remote playback off, which ManagedMediaSource requires.

## Timeouts

| What | Default | Where |
|---|---|---|
| wait for codecs | 10 s | `relay.Options.CodecTimeout` |
| reconnect pause | 1 s | `relay.Options.RetryDelay` |
| camera silent → reconnect | 20 s | `relay.Options.PacketTimeout` |
| on-demand idle → disconnect | 20 s | `relay.Options.IdleTimeout` |
| viewer gets nothing → close (4502) | 30 s | `server.Options.NoPacketTimeout` |
| browser does not take a message → close | 10 s | `server.Options.WriteTimeout` |
| player: no data → *waiting for camera* | 3 s | `app.js` |
| player: retry after close | 3 s | `app.js` |
