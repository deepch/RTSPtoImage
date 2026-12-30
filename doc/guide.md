# User guide

Everything needed to run RTSPtoImage: install, configure, use the
pictures in pages, scripts and home automation, and fix common problems.
How it works inside is in [architecture.md](architecture.md), the
endpoints in [api.md](api.md).

- [Install](#install)
- [First run without a camera](#first-run-without-a-camera)
- [Camera URLs](#camera-urls)
- [Configuration recipes](#configuration-recipes)
- [The web UI](#the-web-ui)
- [Using the pictures](#using-the-pictures)
- [Running in production](#running-in-production)
- [Troubleshooting](#troubleshooting)

## Install

### Download

Archives for every release are on the
[Releases](https://github.com/deepch/RTSPtoImage/releases/latest) page. Each binary has a minimal FFmpeg
(H.264 and H.265 decoders) built in, so nothing else is needed:

| Archive | For |
|---|---|
| `linux_amd64` | Linux on x86-64 PCs and servers |
| `linux_arm64` | Raspberry Pi 3/4/5 with a 64-bit OS, ARM servers, most ARM NAS |
| `linux_armv7` | Raspberry Pi 2/3/4 with a 32-bit OS, older ARM boards |
| `windows_amd64`, `windows_386` | Windows (`.zip`) |
| `darwin_arm64`, `darwin_amd64` | macOS on Apple silicon, on Intel |

The Linux binaries are fully static: they run on any distribution,
including Alpine and old releases. Each archive holds the binary, a
sample `config.json`, the README and the licenses. Check a download
against `SHA256SUMS`:

```bash
sha256sum -c SHA256SUMS --ignore-missing
```

macOS refuses to start an unsigned program downloaded from the internet;
clear the quarantine flag once:

```bash
xattr -d com.apple.quarantine ./rtsptoimage
```

### Docker

```bash
docker run -d --name cams -p 8083:8083 \
  -v $PWD/config.json:/app/config.json \
  -v $PWD/posters:/app/posters ghcr.io/deepch/rtsptoimage:1
```

Images: `linux/amd64`, `linux/arm64` and `linux/arm/v7`. Tags `latest`,
`1`, `1.0`, `1.0.0` follow the releases; pin a full version for
reproducible deployments. To build the image yourself: `make docker`.

### From source

RTSPtoImage decodes video with FFmpeg's libavcodec through cgo, so a
build needs Go 1.26 or newer and a C compiler. There are two ways to get
FFmpeg into it:

- `make build` links the FFmpeg installed on the machine (FFmpeg 5 or
  newer with headers). The binary then needs those libraries to run.
- `make static` downloads FFmpeg 8.1.4, builds only what RTSPtoImage uses
  (about a minute) and links it in, like the release binaries. x86
  machines need `nasm` for it.

macOS:

```bash
brew install go ffmpeg pkgconf    # nasm instead of ffmpeg for make static
git clone https://github.com/deepch/RTSPtoImage
cd RTSPtoImage
make build
```

Debian, Ubuntu, Raspberry Pi OS:

```bash
sudo apt install golang gcc make pkg-config libavcodec-dev libavutil-dev libswscale-dev
git clone https://github.com/deepch/RTSPtoImage
cd RTSPtoImage
make build
```

Only these three `-dev` packages are needed; the version-numbered
packages from old instructions (`libavcodec-ffmpeg56`) no longer exist.
If the distribution's Go is older than 1.26, install Go from
<https://go.dev/dl/>.

Windows binaries are cross-compiled from Linux with mingw-w64:

```bash
sudo apt install mingw-w64 nasm zip
make dist TARGET_OS=windows TARGET_ARCH=amd64
```

### Without a config file

```bash
./rtsptoimage -listen :8083
```

starts with no cameras; paste an RTSP URL into the bar at the top of the
page.

## First run without a camera

[mediamtx](https://github.com/bluenviron/mediamtx) plus ffmpeg make a test
camera:

```bash
./mediamtx &
ffmpeg -re -f lavfi -i testsrc2=size=1280x720:rate=25 \
  -c:v libx264 -bf 0 -g 50 -pix_fmt yuv420p -f rtsp rtsp://127.0.0.1:8554/test
```

```json
{
  "server": { "http_port": "127.0.0.1:8083" },
  "streams": { "test": { "url": "rtsp://127.0.0.1:8554/test" } }
}
```

Open <http://127.0.0.1:8083>, or `curl -o test.jpg
http://127.0.0.1:8083/stream/snapshot/test`.

## Camera URLs

Credentials go into the URL. Percent-encode special characters in the
password: `@` → `%40`, `:` → `%3A`, `#` → `%23`, `/` → `%2F`.

| Vendor | Main stream | Sub stream |
|---|---|---|
| Hikvision, HiLook | `rtsp://camera.example:554/Streaming/Channels/101` | `.../Channels/102` |
| Dahua, Amcrest, Lorex | `rtsp://camera.example:554/cam/realmonitor?channel=1&subtype=0` | `subtype=1` |
| Reolink | `rtsp://camera.example:554/h264Preview_01_main` | `h264Preview_01_sub` |
| Axis | `rtsp://camera.example/axis-media/media.amp` | `?resolution=640x360` |
| TP-Link Tapo | `rtsp://camera.example:554/stream1` | `stream2` |
| Uniview | `rtsp://camera.example:554/media/video1` | `media/video2` |
| ONVIF cameras | ask the camera: ONVIF Device Manager shows the stream URI | |

`rtsps://` works too (TLS, port 322 by default). The certificate is
verified; for a camera with a self-signed certificate set
`"insecure_tls": true` on that stream.

Prefer the **sub stream** for previews and many cameras: decoding a
640×360 stream costs a fraction of a 4K one.

## Configuration recipes

The full key reference is in the [README](../README.md#configuration).

### Previews on a dashboard

```json
"streams": {
  "front-door": { "url": "rtsp://.../Streaming/Channels/102", "mjpeg_fps": 2, "jpeg_quality": 60 }
}
```

Two pictures per second at quality 60 are about 30 kB/s per viewer for a
sub stream: fine for a wall of thumbnails.

### Smooth MJPEG

```json
"garage": { "url": "rtsp://...", "mjpeg_fps": 15, "jpeg_quality": 80 }
```

MJPEG sends a full JPEG per picture: 15 fps of 720p at quality 80 is
about 5–8 Mb/s per viewer. For real video use RTSPtoWebRTC or RTSPtoHLS.

### Snapshots for a script

```json
"yard": { "url": "rtsp://...", "on_demand": true, "poster": false }
```

The first snapshot connects the camera and waits for a key frame (1–4 s
depending on the camera's GOP); snapshots within the next 10 s are
answered at once. Use an always-on camera (`on_demand: false`) when the
first snapshot must be fast too.

### Posters for a static web server

```json
"server": { "http_port": ":8083", "poster_dir": "/var/www/cams" },
"streams": {
  "lobby": { "url": "rtsp://..." }
}
```

`/var/www/cams/lobby.jpg` is refreshed every 10 s, also without viewers
(only key frames are decoded for it). The file is replaced atomically;
nginx or a sync tool never sees half a picture.

### Cameras that only offer RTP over UDP

The client asks for TCP and falls back to UDP when the camera answers
`461 Unsupported Transport`. To ask for UDP from the start, set
`"udp": true`.

## The web UI

<p align="center">
  <img src="img/desktop-player.jpg" alt="Viewer with the camera list" width="100%">
</p>

**Viewer** (`/stream/player/{name}`, and `/` redirects to the first
camera). The camera list is on the left (a scrolling row on phones). The
badge shows `CONNECTING`, `LIVE` or `OFFLINE`; under the picture are the
resolution, the frame rate, the size of each JPEG and the bitrate. The
buttons on the picture save the current JPEG and switch to fullscreen.
Below are the MJPEG and snapshot addresses with *Copy* buttons, and the
*Connection log*.

The URL bar shows any RTSP URL without adding it to the config (press
`/` to focus it).

<p align="center">
  <img src="img/desktop-grid.jpg" alt="All cameras on one page" width="100%">
</p>

**Grid** (`/grid`, the *All cameras* link). Every camera at once.
`/grid?streams=front-door,garage` shows only those.

<p align="center">
  <img src="img/mobile-player.jpg" alt="Viewer on a phone" width="32%">
  &nbsp;
  <img src="img/mobile-grid.jpg" alt="Grid on a phone" width="32%">
</p>

**Phones.** The layout collapses to one column. MJPEG works in every
mobile browser.

<p align="center">
  <img src="img/desktop-error.jpg" alt="The viewer showing a camera error" width="100%">
</p>

**Errors** are shown with the server's message (here: the camera refused
the connection). The viewer retries every 3 seconds; *Retry now* skips
the wait. When a camera drops while you watch, the badge goes to
`CONNECTING` (*waiting for camera*) and the pictures continue by
themselves after the reconnect.

## Using the pictures

### In a web page

```html
<img src="http://192.168.1.20:8083/stream/mjpeg/front-door" alt="Front door" style="width: 640px">
```

or the viewer without header and list:

```html
<iframe src="http://192.168.1.20:8083/stream/player/front-door?embed=1"
        style="width: 640px; aspect-ratio: 16 / 9; border: 0" allow="fullscreen"></iframe>
```

### Home Assistant

```yaml
# configuration.yaml
camera:
  - platform: mjpeg
    name: Front door
    mjpeg_url: http://192.168.1.20:8083/stream/mjpeg/front-door
    still_image_url: http://192.168.1.20:8083/stream/snapshot/front-door
```

### OBS, VLC, ffmpeg

- OBS: *Media Source*, uncheck *Local File*, input
  `http://server:8083/stream/mjpeg/front-door`.
- VLC: *Open Network Stream* with the MJPEG address.
- A time-lapse, one picture a minute:

```bash
while true; do
  curl -fsS -o "yard-$(date +%Y%m%d-%H%M).jpg" http://server:8083/stream/snapshot/yard
  sleep 60
done
```

### A Telegram bot or similar

Send `http://server:8083/stream/snapshot/{name}` as a photo, or download
it first when the bot service cannot reach your network.

## Running in production

### systemd

```ini
# /etc/systemd/system/rtsptoimage.service
[Unit]
Description=RTSPtoImage
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=/usr/local/bin/rtsptoimage -config /etc/rtsptoimage/config.json
WorkingDirectory=/var/lib/rtsptoimage
StateDirectory=rtsptoimage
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
sudo systemctl enable --now rtsptoimage
journalctl -u rtsptoimage -f
```

Posters go to `/var/lib/rtsptoimage/posters`, the writable state
directory. The server shuts down cleanly on `SIGINT`/`SIGTERM`.

### Behind a reverse proxy

RTSPtoImage has no user accounts. To publish it, put it behind a proxy
that adds TLS and authentication, and keep `http_port` on localhost.
Turn off buffering for MJPEG:

```nginx
location / {
    proxy_pass http://127.0.0.1:8083;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_buffering off;
    proxy_read_timeout 1h;
}
```

`/stream/url` connects to any URL a client sends. Behind a proxy with
authentication that is fine; never expose it on an untrusted network
without one.

## Troubleshooting

Open *Connection log* under the viewer first. Set `"debug": true` on a
stream to log the RTSP dialogue, and on `server` to log every request.

| Symptom | Cause | Fix |
|---|---|---|
| build: `Package libavcodec was not found in the pkg-config search path` | FFmpeg headers or pkg-config missing | install the packages from [Install](#install) |
| build: `avcodec_decode_video2` or `wrap_avcodec_decode_audio4` errors | an old version that used vdk's FFmpeg bindings, removed in FFmpeg 5+ | update; this version uses `avcodec_send_packet` |
| `Unable to locate package libavcodec-ffmpeg56` | old package names | `libavcodec-dev libavutil-dev libswscale-dev` |
| start: `libavcodec.so.NN: cannot open shared object file` | a `make build` binary moved to another machine, or FFmpeg was upgraded | use a release binary or `make static`, or rebuild on that machine |
| *dial tcp ... connection refused* | wrong IP or port, camera off | check the URL with `ffprobe rtsp://...` from the server |
| ... `401 Unauthorized` | wrong credentials or unencoded special characters | percent-encode the password |
| 415, *no H.264 or H.265 video* | MJPEG or MPEG-4 camera stream | switch the camera to H.264 |
| grey or smeared pictures | decoding started without a key frame, or heavy packet loss over UDP | fixed: decoding starts at a key frame; prefer TCP (do not set `udp`) |
| *No start code is found* in the log | an old version passed length-prefixed frames to the decoder | fixed: both framings are handled |
| first snapshot takes seconds | on-demand camera plus long GOP | `on_demand: false`, or an I-frame interval of 1–2 s |
| high CPU | many watched streams at full resolution | use sub streams; lower `mjpeg_fps` does not reduce decoding, only JPEG encoding |
| MJPEG stalls behind nginx | the proxy buffers | `proxy_buffering off` |
