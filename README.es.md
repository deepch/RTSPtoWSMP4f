[English](README.md) · [Русский](README.ru.md) · [简体中文](README.zh-CN.md) · **Español** · [Português (Brasil)](README.pt-BR.md) · [Deutsch](README.de.md) · [Français](README.fr.md)

# RTSPtoWSMP4f

[![Go 1.26.0](https://img.shields.io/badge/Go-1.26.0-007d9c)](go.mod) [![MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

[Guía](doc/guide.md) · [API](doc/api.md) · [Configuración](config.json) · [Compose](doc/compose.yaml) · [Descargas v1.0.0](https://github.com/deepch/RTSPtoWSMP4f/releases/tag/v1.0.0) (`./rtsptowsmp4f -version`)

**Flujo multimedia** · RTSP → WebSocket → MSE · H.264 / H.265 · AAC / Opus

Reproduce fMP4 con Media Source Extensions. Permite la actualización WebSocket en el proxy.

<p align="center">
  <img src="doc/img/desktop-player.jpg" alt="Player in a desktop browser" width="74%">
  &nbsp;
  <img src="doc/img/mobile-player.jpg" alt="Player on a phone" width="22%">
</p>

## Inicio local · Go 1.26.0+

Usa una fuente de prueba propia. Guarda las credenciales fuera del repositorio. Ejecuta un solo servidor a la vez. Cambia la dirección del ejemplo por tu fuente antes de compartir el servicio.

```sh
git clone https://github.com/deepch/RTSPtoWSMP4f.git
cd RTSPtoWSMP4f
go run . -config config.json
```

### Configuración · [config.json](config.json)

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

Abre la página indicada. Si no hay imagen, comprueba el primer fotograma clave, el códec y el cortafuegos.

<http://127.0.0.1:8083/stream/player/H264_AAC> · [API](doc/api.md) `GET /stream/ws/H264_AAC`

### Docker Compose · Linux

Construye la imagen localmente. El ejemplo de Compose usa la red del anfitrión en Linux. Usa una red privada.

```sh
docker compose -f doc/compose.yaml up --build
```

La dirección de bucle local dentro del contenedor apunta al propio contenedor. Para una fuente del anfitrión, indica una dirección accesible en una copia privada de la configuración.

### Desarrollo

```sh
go test -short ./...
python3 .github/check_docs.py
```

Proyectos relacionados · [RTSPtoWeb](https://github.com/deepch/RTSPtoWeb) · [RTSPtoWebRTC](https://github.com/deepch/RTSPtoWebRTC) · [vdk](https://github.com/deepch/vdk) · [MIT](LICENSE)
