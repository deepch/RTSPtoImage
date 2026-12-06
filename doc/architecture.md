# Architecture

How RTSPtoImage turns a camera into pictures. Usage is in the
[guide](guide.md), endpoints in [api.md](api.md).

- [The big picture](#the-big-picture)
- [Packages](#packages)
- [A decoding session](#a-decoding-session)
- [What gets decoded](#what-gets-decoded)
- [Stream lifecycle](#stream-lifecycle)
- [The viewer](#the-viewer)
- [Timeouts](#timeouts)

## The big picture

```mermaid
flowchart LR
    subgraph cams["Cameras"]
        c1["camera 1"]
        c2["camera 2"]
    end
    subgraph server["RTSPtoImage"]
        direction LR
        subgraph hub["vdk av/relay Hub"]
            s1["stream 1"]
            s2["stream 2"]
        end
        d1["session 1<br/>libavcodec + JPEG"]
        d2["session 2<br/>libavcodec + JPEG"]
    end
    subgraph out["Clients"]
        i1["&lt;img&gt; MJPEG"]
        i2["curl snapshot"]
        f1["posters/1.jpg"]
    end
    c1 -- "RTSP" --> s1 --> d1
    c2 -- "RTSP" --> s2 --> d2
    d1 --> i1 & f1
    d2 --> i2
```

Decoding is the expensive part, so it happens once per stream, however
many clients there are: one session decodes, encodes JPEG at
`mjpeg_fps`, and every MJPEG viewer and snapshot request takes the newest
JPEG from it.

## Packages

```mermaid
flowchart TB
    main["main.go<br/>flags, config, shutdown"]
    config["internal/config"]
    server["internal/server<br/>pages, routes, sessions"]
    decode["internal/decode<br/>cgo: libavcodec, libswscale"]
    relay["vdk av/relay"]
    rtsp["vdk format/rtsp"]
    main --> config & server & relay
    server --> relay & decode
    relay --> rtsp
```

| Package | Job |
|---|---|
| `internal/config` | parses `config.json`, fills defaults, validates |
| `internal/server` | routes, templates, CORS; `sessions` starts and stops one decoding session per stream |
| `internal/decode` | H.264/H.265 to YUV 4:2:0 pictures; any input pixel format is converted with libswscale |
| vdk `av/relay` | camera sessions, reconnects, GOP cache, fan-out |

`internal/decode` takes frames as the RTSP client delivers them (Annex B
or length-prefixed NAL units), sends the SPS/PPS (and VPS) before every
key frame and feeds libavcodec through `avcodec_send_packet` /
`avcodec_receive_frame` (FFmpeg 5 and newer).

## A decoding session

```mermaid
sequenceDiagram
    autonumber
    participant C as Client
    participant H as server
    participant S as session
    participant R as relay.Stream
    C->>H: GET /stream/mjpeg/garage
    H->>S: open (start if not running)
    S->>R: Codecs() (connects an on-demand camera)
    R-->>S: H.264
    S->>R: Subscribe() (starts at the cached key frame)
    loop frames
        R-->>S: frame
        S->>S: decode, JPEG when due
    end
    S-->>H: first picture
    H-->>C: multipart, picture after picture
```

- The relay starts every subscriber at a key frame (an always-on camera
  replays its cached GOP), so the decoder never sees P-frames without
  their reference, which is what used to give grey pictures.
- A slow session (a busy CPU) makes the relay skip to the next key frame
  instead of queueing.
- A camera reconnect continues the session. New codec parameters (the
  camera's resolution changed) reopen the decoder.

## What gets decoded

```mermaid
flowchart LR
    pkt["video frame"] --> w{"somebody watching?<br/>(MJPEG viewer, or a<br/>snapshot in the last 10 s)"}
    w -- "yes" --> all["decode every frame"]
    w -- "no" --> key{"key frame?"}
    key -- "yes" --> one["decode it"]
    key -- "no" --> skip["skip"]
    all --> due{"1 / mjpeg_fps<br/>since the last JPEG?"}
    due -- "yes" --> jpeg["encode JPEG,<br/>wake the viewers"]
    one --> jpeg
    jpeg --> poster{"key frame and<br/>10 s since the<br/>last poster?"}
    poster -- "yes" --> file["write the poster"]
```

- JPEG is encoded on a fixed schedule, so the rate is exactly
  `mjpeg_fps` as long as the camera sends at least that many frames.
- A session that only keeps a poster current decodes one frame per GOP:
  for a 2 s GOP at 25 fps that is 1 frame in 50.
- When a viewer arrives the session switches to every frame at the next
  key frame (a decoder cannot start in the middle of a GOP).

## Stream lifecycle

```mermaid
stateDiagram-v2
    direction LR
    [*] --> Background: always-on camera<br/>with poster
    [*] --> Stopped: otherwise
    Stopped --> Watched: MJPEG viewer<br/>or snapshot
    Background --> Watched: MJPEG viewer<br/>or snapshot
    Watched --> Background: 10 s idle,<br/>always-on with poster
    Watched --> Stopped: 10 s idle
    Watched --> Stopped: camera silent 30 s<br/>or no picture
```

| State | Decodes | Camera |
|---|---|---|
| Stopped | nothing | disconnected 20 s later if on-demand |
| Background | key frames, poster every 10 s | connected |
| Watched | every frame, JPEG at `mjpeg_fps` | connected |

A background session that fails (camera unreachable) retries every 3 s
and answers requests in between with the error.

## The viewer

`web/static/js/app.js` reads the MJPEG stream with `fetch()` rather than
an `<img>`: it can then show the server's error message, the frame rate,
the size of each JPEG and a stalled camera, and save the current picture.

```mermaid
stateDiagram-v2
    direction LR
    [*] --> connecting
    connecting --> live: first picture
    live --> connecting: no picture for 3 s
    connecting --> live: pictures again
    connecting --> error: HTTP error
    live --> error: stream ended
    error --> connecting: after 3 s or Retry now
```

## Timeouts

| What | Default | Where |
|---|---|---|
| decoding after the last viewer or snapshot | 10 s | `server.Options.IdleTimeout` |
| camera sends nothing → end session | 30 s | `server.Options.NoPacketTimeout` |
| wait for the first picture | 20 s | `server.Options.FirstPicture` |
| frames arrive but none decodes → error | 10 s | `session.feed` |
| failed start answered from memory | 5 s | `failCache` |
| poster refresh | 10 s | `PosterEvery` |
| background session retry | 3 s | `session.run` |
| on-demand camera idle → disconnect | 20 s | `relay.Options.IdleTimeout` |
| reconnect pause | 1 s | `relay.Options.RetryDelay` |
| viewer: retry after an error | 3 s | `app.js` |
