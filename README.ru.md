[English](README.md) · **Русский** · [简体中文](README.zh-CN.md) · [Español](README.es.md) · [Português (Brasil)](README.pt-BR.md) · [Deutsch](README.de.md) · [Français](README.fr.md)

# RTSPtoWSMP4f

[![Go 1.26.0](https://img.shields.io/badge/Go-1.26.0-007d9c)](go.mod) [![MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

[Руководство](doc/guide.md) · [API](doc/api.md) · [Конфигурация](config.json) · [Compose](doc/compose.yaml) · [Загрузки v1.0.0](https://github.com/deepch/RTSPtoWSMP4f/releases/tag/v1.0.0) (`./rtsptowsmp4f -version`)

**Путь медиаданных** · RTSP → WebSocket → MSE · H.264 / H.265 · AAC / Opus

Для воспроизведения fMP4 нужны Media Source Extensions. Разрешите WebSocket Upgrade на прокси.

<p align="center">
  <img src="doc/img/desktop-player.jpg" alt="Player in a desktop browser" width="74%">
  &nbsp;
  <img src="doc/img/mobile-player.jpg" alt="Player on a phone" width="22%">
</p>

## Локальный запуск · Go 1.26.0+

Используйте свой тестовый источник. Храните пароли вне рабочей копии. Запускайте по одному серверу. Перед совместным использованием замените пример адресом своего источника.

```sh
git clone https://github.com/deepch/RTSPtoWSMP4f.git
cd RTSPtoWSMP4f
go run . -config config.json
```

### Конфигурация · [config.json](config.json)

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

Откройте страницу ниже. Если нет изображения, проверьте первый ключевой кадр, поддержку кодека и правила брандмауэра.

<http://127.0.0.1:8083/stream/player/H264_AAC> · [API](doc/api.md) `GET /stream/ws/H264_AAC`

### Docker Compose · Linux

Соберите образ локально. Пример Compose использует сеть хоста в Linux. Работайте в частной сети.

```sh
docker compose -f doc/compose.yaml up --build
```

В контейнере локальный адрес ведёт в сам контейнер. Для источника на хосте укажите доступный адрес в отдельной копии конфигурации.

### Разработка

```sh
go test -short ./...
python3 .github/check_docs.py
```

Связанные проекты · [RTSPtoWeb](https://github.com/deepch/RTSPtoWeb) · [RTSPtoWebRTC](https://github.com/deepch/RTSPtoWebRTC) · [vdk](https://github.com/deepch/vdk) · [MIT](LICENSE)
