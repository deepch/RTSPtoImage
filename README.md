# RTSPtoImage

Turn RTSP cameras into pictures: a live MJPEG stream for any `<img>` tag,
a JPEG snapshot URL, and a poster file on disk that stays current. The
server decodes H.264 and H.265 with FFmpeg's libavcodec and encodes JPEG
at the rate you choose.

> Live video with sound: [RTSPtoWebRTC](https://github.com/deepch/RTSPtoWebRTC),
> [RTSPtoWSMP4f](https://github.com/deepch/RTSPtoWSMP4f),
> [RTSPtoHLS](https://github.com/deepch/RTSPtoHLS).

<p align="center">
  <img src="doc/img/desktop-player.jpg" alt="Viewer in a desktop browser" width="74%">
  &nbsp;
  <img src="doc/img/mobile-player.jpg" alt="Viewer on a phone" width="22%">
</p>

- **MJPEG** at `/stream/mjpeg/{name}`: works in every browser, in
  `<img src>`, Home Assistant, OBS, dashboards and old devices, without
  JavaScript.
- **Snapshots** at `/stream/snapshot/{name}`: one current JPEG, for
  scripts, bots, thumbnails and machine learning.
- **Posters** in `posters/{name}.jpg`, refreshed every 10 s, for web
  servers that only serve files.
- **H.264 and H.265**, any resolution and pixel format FFmpeg decodes
  (4:2:0, 4:2:2, 10-bit).
- **Cheap when idle.** A stream is fully decoded only while somebody
  watches; for posters only key frames are decoded.
- **Viewer** with camera list, play by URL, grid, frame rate, embed mode.

| Guide | Architecture | API |
|---|---|---|
| [install, recipes, embedding, troubleshooting](doc/guide.md) | [diagrams of the data flow and lifecycle](doc/architecture.md) | [MJPEG, snapshot and poster URLs, errors, examples](doc/api.md) |

## Quick start

Download the archive for your system from
[Releases](https://github.com/deepch/RTSPtoImage/releases/latest), unpack it, put your camera URL into
`config.json` and start it:

```bash
tar -xzf rtsptoimage_v1.0.0_linux_amd64.tar.gz
cd rtsptoimage_v1.0.0_linux_amd64
./rtsptoimage
```

Open <http://127.0.0.1:8083>, or put
`<img src="http://127.0.0.1:8083/stream/mjpeg/{name}">` into any page.

The release binaries for Linux (x86-64, ARM64, ARMv7), Windows (x64, x86)
and macOS (Apple silicon, Intel) have a minimal FFmpeg built in: nothing
else to install ([which archive](doc/guide.md#download)). The Linux ones
are fully static and run on any distribution. `./rtsptoimage -version`
prints the version.

Docker, for `linux/amd64`, `linux/arm64` and `linux/arm/v7`:

```bash
docker run -p 8083:8083 -v $PWD/config.json:/app/config.json \
  -v $PWD/posters:/app/posters ghcr.io/deepch/rtsptoimage
```

From source, with Go 1.26 or newer and a C compiler. `make build` links
the FFmpeg installed on the machine (FFmpeg 5 or newer with headers),
`make static` builds the minimal FFmpeg and links it in:

```bash
# macOS: brew install go ffmpeg pkgconf
# Debian, Ubuntu: sudo apt install golang gcc pkg-config libavcodec-dev libavutil-dev libswscale-dev
git clone https://github.com/deepch/RTSPtoImage
cd RTSPtoImage
make build        # or: make static
./rtsptoimage -config /etc/rtsptoimage.json
```

## How it works

```mermaid
flowchart LR
    cam["camera"] -- "RTSP" --> hub["relay.Hub<br/>one session per camera"]
    hub --> dec["libavcodec<br/>H.264 / H.265"]
    dec --> enc["JPEG encoder<br/>mjpeg_fps"]
    enc -- "multipart" --> img["&lt;img&gt;, browsers, OBS"]
    enc -- "image/jpeg" --> api["scripts, bots"]
    enc -- "file" --> disk["posters/name.jpg"]
```

1. The first MJPEG viewer or snapshot request starts decoding the stream
   (and connects an on-demand camera). It is answered as soon as the
   first picture exists.
2. Every frame is decoded, because P-frames depend on the frames before
   them; JPEG is encoded only `mjpeg_fps` times per second.
3. MJPEG viewers get each new JPEG; slow viewers skip pictures instead
   of falling behind.
4. 10 s after the last viewer or snapshot, decoding stops. Always-on
   cameras with a poster keep decoding key frames only, so that the
   poster stays current at little CPU cost.

| Package | Job |
|---|---|
| `internal/config` | `config.json`: parse, defaults, validation |
| `internal/server` | pages, MJPEG, snapshots, posters, one decoding session per watched stream |
| `internal/decode` | cgo bindings to libavcodec and libswscale |
| vdk `av/relay` | RTSP sessions, reconnects, GOP cache, fan-out |

## Configuration

```json
{
  "server": {
    "http_port": ":8083",
    "cross_origin_domains": [],
    "poster_dir": "posters",
    "debug": false
  },
  "streams": {
    "garage": {
      "url": "rtsp://user:password@192.168.1.10:554/Streaming/Channels/101",
      "on_demand": true,
      "mjpeg_fps": 5,
      "jpeg_quality": 75,
      "poster": true,
      "udp": false,
      "insecure_tls": false,
      "debug": false
    }
  }
}
```

| Key | Meaning |
|---|---|
| `http_port` | listen address, `:8083` or `127.0.0.1:8083` |
| `cross_origin_domains` | origins allowed to fetch the pictures from scripts on other sites (CORS). Empty: any origin. `<img>` tags work without it |
| `poster_dir` | where posters are written, default `posters` |
| `debug` (server) | log every HTTP request |
| `url` | `rtsp://` or `rtsps://` URL. Percent-encode special characters in the password (`@` → `%40`). Vendor URLs: [guide](doc/guide.md#camera-urls) |
| `on_demand` | connect to the camera only while somebody watches |
| `mjpeg_fps` | pictures per second for MJPEG, 0.1–30, default 5 |
| `jpeg_quality` | 1–100, default 75 |
| `poster` | write `poster_dir/{name}.jpg`, default `true`. For always-on cameras it is refreshed every 10 s even without viewers |
| `udp` | ask the camera for RTP over UDP instead of TCP |
| `insecure_tls` | `rtsps://`: accept the camera's self-signed certificate |
| `debug` (stream) | log the RTSP dialogue |

Unknown keys are reported at start-up. Without a config file the server
starts with no cameras (pictures by URL only); `-listen :8083` sets the
address, `-config path` selects the file.

## Endpoints

| Request | Answer |
|---|---|
| `GET /stream/mjpeg/{name}` | `multipart/x-mixed-replace` MJPEG stream |
| `GET /stream/snapshot/{name}` | one JPEG, at most 1 s old |
| `GET /stream/poster/{name}` | the poster file |
| `GET /play/mjpeg/{name}`, `GET /snapshot/{name}` | the same, at the addresses of earlier versions |
| `GET /streams` | the streams and their picture URLs as JSON |
| `GET /stream/url?url=rtsp://...` | MJPEG and snapshot URLs for any RTSP URL |
| `GET /stream/player/{name}` | viewer page; `?embed=1` is the bare picture for an `<iframe>` |
| `GET /grid` | every camera on one page; `?streams=a,b` picks some |

Details and examples: [doc/api.md](doc/api.md). `/stream/url` connects to
whatever URL the client sends; do not expose it to untrusted networks.

## Limitations

- **No sound**, it is a picture server. Audio is not even requested from
  the camera.
- **CPU.** Decoding costs CPU while somebody watches. Measured on an
  Apple M-series laptop: about 15 % of one core per watched 720p 25 fps
  stream (decoding plus 5 JPEG/s), 6 % in total for five cameras decoded
  in the background for posters. Use the camera's sub stream for many
  cameras.
- **No hardware decoding**; libavcodec decodes in software.
- **MJPEG** is bandwidth-hungry (each picture is a full JPEG) and has no
  timing; it is meant for previews, not for smooth video.
- **cgo**: binaries are built per platform. Release builds exist for
  Linux, Windows and macOS; for other systems build from source.

## Development

```bash
make check        # gofmt, go vet, tests with the race detector
make test-static  # the tests against the minimal FFmpeg of the releases
make dist         # release archive for this platform in dist/
make help         # all targets
```

The tests decode H.264 and H.265 clips with libavcodec and run the
server against a fake camera, reading MJPEG, snapshots and posters over
HTTP.

A release is a tag: `git tag v1.2.3 && git push origin v1.2.3`. The
Release workflow builds and tests on Linux (Alpine, static), macOS and
Windows (mingw-w64), attaches the archives with `SHA256SUMS` to a GitHub
release and pushes the Docker image to `ghcr.io/deepch/rtsptoimage`
(tags `1.2.3`, `1.2`, `1`, `latest`).

## License

MIT. Uses [FFmpeg](https://ffmpeg.org) (LGPL 2.1+): `make build` links
it dynamically; release binaries and the Docker image link FFmpeg 8.1.4
statically, built from the unmodified source by
[tools/ffmpeg/build.sh](tools/ffmpeg/build.sh) (the license text is in each
archive). To relink with another FFmpeg, build from source.
Authors: [deepch](https://github.com/deepch) (streaming),
[vdalex25](https://github.com/vdalex25) (web).
