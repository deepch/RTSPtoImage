# RTSPtoImage

RTSP H264 camera in. Three outputs: a browser page, an MJPEG URL, and a JPEG file.

![Player page: stream list on the left, live picture on the right](doc/player.png)

## Start

macOS:

```bash
brew install go ffmpeg pkgconf
```

Debian / Ubuntu:

```bash
sudo apt install golang ffmpeg pkg-config gcc libc6-dev libavcodec-dev libavutil-dev libswscale-dev
```

FFmpeg 5 or newer.

```bash
git clone https://github.com/deepch/RTSPtoImage
cd RTSPtoImage
```

Put the camera in `config.json`. The name on the left of the page is the key (`demo1`, `cam1`, whatever you write).

```json
{
  "server": {
    "http_port": ":8083"
  },
  "streams": {
    "demo1": {
      "url": "rtsp://user:pass@192.168.1.20/Streaming/Channels/101",
      "on_demand": true
    },
    "demo2": {
      "url": "rtsp://user:pass@192.168.1.21/Streaming/Channels/101",
      "on_demand": true
    }
  }
}
```

```bash
go run .
```

Open http://127.0.0.1:8083

For a stream named `demo1`:

| What | URL |
| --- | --- |
| Page | http://127.0.0.1:8083/player/demo1 |
| Live MJPEG | http://127.0.0.1:8083/play/mjpeg/demo1 |
| One JPEG | http://127.0.0.1:8083/snapshot/demo1 |
| File on disk | `posters/demo1.jpg` |

```bash
curl -f -o shot.jpg http://127.0.0.1:8083/snapshot/demo1
```

The file in git has `"streams": {}`, so a fresh clone starts with an empty list. That is intentional. The log line `http listen :8083` means the process is up.

Ctrl+C stops it.

## Config

```json
{
  "server": {
    "http_port": ":8083",
    "debug": false
  },
  "streams": {
    "demo1": {
      "url": "rtsp://user:pass@192.168.1.20/stream",
      "on_demand": true,
      "mjpeg_fps": 5,
      "jpeg_quality": 75,
      "poster": true
    }
  }
}
```

| Field | Default | |
| --- | --- | --- |
| `url` | | RTSP address. User and password go in the URL. |
| `on_demand` | `false` | `true` connects only while a page, MJPEG, or snapshot is open. `false` connects at startup. |
| `mjpeg_fps` | `5` | How often a new JPEG is encoded. The stream itself is still read in full, otherwise P-frames break. |
| `jpeg_quality` | `75` | `1`…`100`. |
| `poster` | `true` | Write `posters/<name>.jpg` on the first frame and on keyframes. |
| `http_port` | `:8083` | |
| `debug` | `false` | RTSP and HTTP request logs. |

Audio is dropped. A second camera is a second key in `streams`.

An unknown name returns 404. `/snapshot` waits up to 5 seconds for the first frame, then returns `no frame`.

## Docker

There is no published image. Build it locally:

```bash
docker build -t rtsptoimage .
docker run --rm -p 8083:8083 \
  -v "$PWD/config.json:/app/config.json:ro" \
  rtsptoimage
```

Posters stay inside the container unless you also mount a directory on `/app/posters`.

## No picture

`demo1 stream try connect` and then an error is the dial. Check the URL from the same machine with `ffplay` or VLC before blaming the page.

`snapshot` returns `no frame` when the TCP connection worked but no decoded picture arrived in 5 seconds. The page stays blank for the same reason: `/play/mjpeg/...` sends nothing until the first JPEG.

The build fails looking for `libavcodec` when the FFmpeg headers are missing. Install the packages in [Start](#start). The program does not use `avcodec_decode_video2`.

## Limits

H264 only. No audio, no H265, no CUDA. Cameras are added by editing `config.json`, not in the browser.

Many cameras already have a snapshot URL, and that is less work than decoding RTSP. Dahua:

```text
http://<camera>/onvif/media_service/snapshot?channel=0&subtype=0
```

## Tests

```bash
go test -cover ./...
```

That covers 97.0% of statements. The figure includes the publish loop, the viewer page, MJPEG, snapshots, and one real H264 picture. It does not include a live camera or FFmpeg allocation failures.

## Authors

Deepch — https://github.com/deepch

Dmitry — https://github.com/vdalex25

## Other examples

- [RTSPtoWeb](https://github.com/deepch/RTSPtoWeb)
- [RTSPtoWebRTC](https://github.com/deepch/RTSPtoWebRTC)
- [RTSPtoWSMP4f](https://github.com/deepch/RTSPtoWSMP4f)
- [RTSPtoHLS](https://github.com/deepch/RTSPtoHLS)
- [RTSPtoHLSLL](https://github.com/deepch/RTSPtoHLSLL)

[![paypal.me/AndreySemochkin](https://ionicabizau.github.io/badges/paypal.svg)](https://www.paypal.me/AndreySemochkin) — You can make one-time donations via PayPal. I'll probably buy a ~~coffee~~ tea. :tea:
