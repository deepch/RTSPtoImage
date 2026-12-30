[English](README.md) · [Русский](README.ru.md) · **简体中文** · [Español](README.es.md) · [Português (Brasil)](README.pt-BR.md) · [Deutsch](README.de.md) · [Français](README.fr.md)

# RTSPtoImage

[![Go 1.26.0](https://img.shields.io/badge/Go-1.26.0-007d9c)](go.mod) [![MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

[指南](doc/guide.md) · [API](doc/api.md) · [配置](config.json) · [Compose](doc/compose.yaml) · [下载 v1.0.0](https://github.com/deepch/RTSPtoImage/releases/tag/v1.0.0) (`./rtsptoimage -version`)

**媒体路径** · RTSP → MJPEG / JPEG · H.264 / H.265 → JPEG

提取 JPEG、嵌入 MJPEG 实时画面或将封面保存到磁盘。

<p align="center">
  <img src="doc/img/desktop-player.jpg" alt="Viewer in a desktop browser" width="74%">
  &nbsp;
  <img src="doc/img/mobile-player.jpg" alt="Viewer on a phone" width="22%">
</p>

## 本地运行 · Go 1.26.0+

请使用自己的测试源。将凭据保存在仓库之外，每次只启动一个服务器。 共享服务前请改用自己的媒体源地址。

从源码构建需要 C 编译器、pkg-config 和 FFmpeg 开发库。

```sh
git clone https://github.com/deepch/RTSPtoImage.git
cd RTSPtoImage
go run . -config config.json
```

### 配置 · [config.json](config.json)

```json
{
  "server": {
    "http_port": ":8083"
  },
  "streams": {
    "H264_AAC": {
      "on_demand": true,
      "url": "rtsp://127.0.0.1:8554/demo"
    }
  }
}
```

[MediaMTX](https://github.com/bluenviron/mediamtx) + FFmpeg · localhost

```sh
ffmpeg -re -f lavfi -i testsrc2=size=640x360:rate=25 -c:v libx264 -bf 0 -g 25 -f rtsp -rtsp_transport tcp rtsp://127.0.0.1:8554/demo
```

打开下方页面。若没有画面，请检查首个关键帧、编解码器支持和防火墙规则。

<http://127.0.0.1:8083/stream/player/H264_AAC> · [API](doc/api.md) `GET /stream/snapshot/H264_AAC`

> 动态 URL 上限（1024 条、空闲 24 小时后过期、满时返回 HTTP 503）在 v1.0.0 之后加入。

### Docker Compose · Linux

在本地构建镜像。Compose 示例使用 Linux 主机网络，请在私有网络中运行。

```sh
docker compose -f doc/compose.yaml up --build
```

容器中的回环地址指向容器自身。若媒体源在宿主机，请在私有配置副本中使用可达的地址。

### 开发

```sh
go test -short ./...
python3 .github/check_docs.py
```

相关项目 · [RTSPtoWeb](https://github.com/deepch/RTSPtoWeb) · [RTSPtoWebRTC](https://github.com/deepch/RTSPtoWebRTC) · [vdk](https://github.com/deepch/vdk) · [MIT](LICENSE)
