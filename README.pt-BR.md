[English](README.md) · [Русский](README.ru.md) · [简体中文](README.zh-CN.md) · [Español](README.es.md) · **Português (Brasil)** · [Deutsch](README.de.md) · [Français](README.fr.md)

# RTSPtoImage

[![Go 1.26.0](https://img.shields.io/badge/Go-1.26.0-007d9c)](go.mod) [![MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

[Guia](doc/guide.md) · [API](doc/api.md) · [Configuração](config.json) · [Compose](doc/compose.yaml) · [Downloads v1.0.0](https://github.com/deepch/RTSPtoImage/releases/tag/v1.0.0) (`./rtsptoimage -version`)

**Fluxo de mídia** · RTSP → MJPEG / JPEG · H.264 / H.265 → JPEG

Extraia um JPEG, incorpore vídeo MJPEG ou grave uma capa em disco.

<p align="center">
  <img src="doc/img/desktop-player.jpg" alt="Viewer in a desktop browser" width="74%">
  &nbsp;
  <img src="doc/img/mobile-player.jpg" alt="Viewer on a phone" width="22%">
</p>

## Início local · Go 1.26.0+

Use uma fonte de teste própria. Guarde as credenciais fora do repositório. Execute um servidor por vez. Substitua o exemplo pela sua fonte antes de compartilhar o serviço.

A compilação exige compilador C, pkg-config e bibliotecas de desenvolvimento do FFmpeg.

```sh
git clone https://github.com/deepch/RTSPtoImage.git
cd RTSPtoImage
go run . -config config.json
```

### Configuração · [config.json](config.json)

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

Abra a página abaixo. Se não houver imagem, confira o primeiro quadro-chave, o codec e o firewall.

<http://127.0.0.1:8083/stream/player/H264_AAC> · [API](doc/api.md) `GET /stream/snapshot/H264_AAC`

> O limite de URLs dinâmicas (1024 entradas, 24 horas de inatividade, HTTP 503 ao lotar) foi adicionado após a v1.0.0.

### Docker Compose · Linux

Crie a imagem localmente. O exemplo do Compose usa a rede do host no Linux. Use uma rede privada.

```sh
docker compose -f doc/compose.yaml up --build
```

Dentro do contêiner, o endereço de loopback aponta para o próprio contêiner. Para uma fonte no host, use um endereço acessível em uma cópia privada da configuração.

### Desenvolvimento

```sh
go test -short ./...
python3 .github/check_docs.py
```

Projetos relacionados · [RTSPtoWeb](https://github.com/deepch/RTSPtoWeb) · [RTSPtoWebRTC](https://github.com/deepch/RTSPtoWebRTC) · [vdk](https://github.com/deepch/vdk) · [MIT](LICENSE)
