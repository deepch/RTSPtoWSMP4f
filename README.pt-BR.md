[English](README.md) · [Русский](README.ru.md) · [简体中文](README.zh-CN.md) · [Español](README.es.md) · **Português (Brasil)** · [Deutsch](README.de.md) · [Français](README.fr.md)

# RTSPtoWSMP4f

[![Go 1.26.0](https://img.shields.io/badge/Go-1.26.0-007d9c)](go.mod) [![MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

[Guia](doc/guide.md) · [API](doc/api.md) · [Configuração](config.json) · [Compose](doc/compose.yaml) · [Downloads v1.0.0](https://github.com/deepch/RTSPtoWSMP4f/releases/tag/v1.0.0) (`./rtsptowsmp4f -version`)

**Fluxo de mídia** · RTSP → WebSocket → MSE · H.264 / H.265 · AAC / Opus

Reproduza fMP4 com Media Source Extensions e permita o upgrade WebSocket no proxy.

<p align="center">
  <img src="doc/img/desktop-player.jpg" alt="Player in a desktop browser" width="74%">
  &nbsp;
  <img src="doc/img/mobile-player.jpg" alt="Player on a phone" width="22%">
</p>

## Início local · Go 1.26.0+

Use uma fonte de teste própria. Guarde as credenciais fora do repositório. Execute um servidor por vez. Substitua o exemplo pela sua fonte antes de compartilhar o serviço.

```sh
git clone https://github.com/deepch/RTSPtoWSMP4f.git
cd RTSPtoWSMP4f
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
      "on_demand": false,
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

<http://127.0.0.1:8083/stream/player/H264_AAC> · [API](doc/api.md) `GET /stream/ws/H264_AAC`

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
