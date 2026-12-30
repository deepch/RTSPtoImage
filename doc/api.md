# API

Every address RTSPtoImage serves, with examples. Usage is in the
[guide](guide.md), the internals in [architecture.md](architecture.md).

- [Request flow](#request-flow)
- [MJPEG](#mjpeg)
- [Snapshot](#snapshot)
- [Poster](#poster)
- [Errors](#errors)
- [Stream list](#stream-list)
- [Pictures of any RTSP URL](#pictures-of-any-rtsp-url)
- [Pages](#pages)
- [CORS](#cors)

## Request flow

```mermaid
sequenceDiagram
    autonumber
    participant C as Client
    participant S as RTSPtoImage
    participant Cam as Camera
    C->>S: GET /stream/mjpeg/garage
    S->>Cam: RTSP DESCRIBE, SETUP, PLAY (on-demand camera)
    Cam-->>S: H.264 frames
    S->>S: decode, JPEG
    S-->>C: 200 multipart/x-mixed-replace, first picture
    loop mjpeg_fps times per second
        S-->>C: --frame, Content-Length, JPEG
    end
    C->>S: GET /stream/snapshot/garage
    S-->>C: 200 image/jpeg (from the running session)
```

The response starts once the first picture is decoded: right away for a
stream that is already decoded, otherwise after the camera's next key
frame. A request waits up to 20 s.

## MJPEG

```
GET /stream/mjpeg/{name}
```

```http
HTTP/1.1 200 OK
Content-Type: multipart/x-mixed-replace; boundary=frame
Cache-Control: no-store

--frame
Content-Type: image/jpeg
Content-Length: 54112

<JPEG>
--frame
Content-Type: image/jpeg
Content-Length: 53980

<JPEG>
```

- One part every 1/`mjpeg_fps` seconds. A client that reads slower gets
  the newest picture and skips the rest; nothing queues up.
- Every part has a `Content-Length`, so clients can read parts without
  scanning for the boundary.
- The response ends when the stream stops (camera gone for 30 s);
  clients reconnect. A short camera outage only pauses it.
- `X-Accel-Buffering: no` tells nginx not to buffer the stream.

In a page, no script is needed:

```html
<img src="http://192.168.1.20:8083/stream/mjpeg/garage" alt="Garage">
```

## Snapshot

```
GET /stream/snapshot/{name}
```

Returns one `image/jpeg`, normally less than 1 s old (`Last-Modified`
is the time it was taken). The first snapshot of a stream that is not being
decoded starts decoding and waits for the next key frame; the stream then
stays decoded for 10 s, so repeated snapshots are answered at once.

```bash
curl -fsS -o garage.jpg http://192.168.1.20:8083/stream/snapshot/garage
```

```python
import requests
jpeg = requests.get("http://192.168.1.20:8083/stream/snapshot/garage", timeout=30).content
```

## Poster

```
GET /stream/poster/{name}
```

The file `poster_dir/{name}.jpg`, written at a key frame on the first
picture and then at most every 10 s. It is replaced atomically, so other
programs (nginx, a file sync) never read half a picture. Streams with
`"poster": false` answer 404.

| Camera | Poster is refreshed |
|---|---|
| always-on (`on_demand: false`) | every 10 s, also without viewers (key frames only are decoded) |
| on-demand | every 10 s while somebody watches or takes snapshots |

## Errors

Errors are plain text with a status:

| Status | Meaning | Example body |
|---|---|---|
| 404 | no such stream | `stream not found` |
| 415 | the camera sends no H.264 or H.265 video | `decode: no H.264 or H.265 video` |
| 502 | the camera cannot be reached, sends nothing or nothing decodable | `stream codecs are not ready: rtsp rtsp://cam/1: dial tcp 10.0.0.2:554: connect: connection refused` |
| 503 | the server is shutting down | `context canceled` |

The camera's password is never part of a message. After a failed start
the error is repeated for 5 s without dialing the camera again, so
clients that retry in a loop do not hammer it.

## Stream list

```
GET /streams
```

```json
[
  {"name": "front-door", "mjpeg": "/stream/mjpeg/front-door", "snapshot": "/stream/snapshot/front-door",
   "poster": "/stream/poster/front-door", "on_demand": false, "running": true},
  {"name": "garage", "mjpeg": "/stream/mjpeg/garage", "snapshot": "/stream/snapshot/garage",
   "poster": "/stream/poster/garage", "on_demand": true, "running": false}
]
```

`running` tells whether the camera is connected.

## Pictures of any RTSP URL

```
GET /stream/url?url=rtsp%3A%2F%2Fuser%3Apass%40192.168.1.30%2Fstream1
```

```json
{"mjpeg": "/stream/mjpeg/url-3f9a1c0d2b7e4a61", "snapshot": "/stream/snapshot/url-3f9a1c0d2b7e4a61"}
```

**After v1.0.0.** The server keeps up to 1024 dynamic URLs. A link expires after 24 hours
without a request or active session. Register the same URL again to restore
the same link. At capacity, new URLs receive HTTP 503. Configured streams
do not count toward this limit.

The id is a hash of the URL, so the password does not show up in links
or logs. The camera is connected on demand with the default settings
(5 fps, quality 75, no poster). This endpoint makes the server connect
wherever a client asks; keep it behind authentication.

## Pages

| Address | Page |
|---|---|
| `/` | redirects to the first camera, or the URL form without cameras |
| `/stream/player/{name}` | viewer; `?embed=1` without header, list and log |
| `/?url=rtsp://...` | viewer for any URL |
| `/grid` | all cameras; `?streams=a,b` picks some |
| `/player/{name}` | redirect, the address of earlier versions |

## CORS

`<img>` tags load pictures from any site without CORS. Scripts that
`fetch()` pictures (to draw them on a canvas, for example) need the
page's origin in `cross_origin_domains`; empty allows every origin.
