# RTSPtoImage

RTSP H264 to a JPEG poster and an MJPEG HTTP stream. Decoding uses FFmpeg.

![RTSPtoImage image](doc/demo4.png)

## Recommendation

This is an example of getting pictures from an RTSP stream.

- This is not a production media server.
- For many IP cameras a snapshot HTTP URL is simpler. Dahua example: `http://<IP address>/onvif/media_service/snapshot?channel=0&subtype=0`
- Hardware decode (CUDA, VideoToolbox, VAAPI) is not wired up. MJPEG is capped with `mjpeg_fps` so the process does not encode every camera frame.

## Requirements

Go 1.27 and FFmpeg libraries: libavcodec, libavutil, libswscale. FFmpeg 5 or newer. `avcodec_decode_video2` is not used.

### macOS

```bash
brew install go ffmpeg pkgconf
```

### Debian / Ubuntu

```bash
apt install golang ffmpeg pkg-config gcc libc6-dev libavcodec-dev libavutil-dev libswscale-dev
```

## Run

```bash
git clone https://github.com/deepch/RTSPtoImage
cd RTSPtoImage
go run .
```

Open http://127.0.0.1:8083

`config.json` ships with an empty stream list, so the process starts before a camera is configured.

## Configuration

```json
{
  "server": {
    "http_port": ":8083",
    "debug": false
  },
  "streams": {
    "cam1": {
      "url": "rtsp://user:pass@camera/stream",
      "on_demand": true,
      "mjpeg_fps": 5,
      "jpeg_quality": 75,
      "poster": true
    }
  }
}
```

`on_demand` starts the RTSP session when a viewer opens MJPEG or a snapshot. Without it, the stream connects at startup.

Defaults when a field is omitted: port `:8083`, 5 frames per second, JPEG quality 75, poster on, debug off. Audio is not decoded.

Posters are written to `posters/<name>.jpg`.

## HTTP

| Method | Path | Body |
| --- | --- | --- |
| GET | `/` | stream list and player |
| GET | `/player/:suuid` | same page for one stream |
| GET | `/play/mjpeg/:suuid` | `multipart/x-mixed-replace` MJPEG |
| GET | `/snapshot/:suuid` | latest JPEG, or 404 when the stream or frame is missing |

Unknown stream names return 404.

Stop the process with Ctrl+C. Open connections close within a few seconds.

## Docker

```bash
docker build -t rtsptoimage .
docker run --rm -p 8083:8083 -v "$PWD/config.json:/app/config.json:ro" rtsptoimage
```

## Limitations

Video: H264. Audio: none.

## Team

Deepch - https://github.com/deepch streaming developer

Dmitry - https://github.com/vdalex25 web developer

## Other examples

- [RTSPtoWeb](https://github.com/deepch/RTSPtoWeb)
- [RTSPtoWebRTC](https://github.com/deepch/RTSPtoWebRTC)
- [RTSPtoWSMP4f](https://github.com/deepch/RTSPtoWSMP4f)
- [RTSPtoHLS](https://github.com/deepch/RTSPtoHLS)
- [RTSPtoHLSLL](https://github.com/deepch/RTSPtoHLSLL)

[![paypal.me/AndreySemochkin](https://ionicabizau.github.io/badges/paypal.svg)](https://www.paypal.me/AndreySemochkin) - You can make one-time donations via PayPal. I'll probably buy a ~~coffee~~ tea. :tea:
