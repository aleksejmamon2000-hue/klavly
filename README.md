# Klavly

Умный ввод для Windows 10/11 (x64). Один файл, установка не нужна.

![Окно Klavly](docs/window.png)

**[Скачать Klavly.exe](https://github.com/aleksejmamon2000-hue/klavly/raw/main/download/Klavly.exe)** (8 МБ). Файл без цифровой подписи, поэтому Windows может показать предупреждение.

- Запуск: `Klavly.exe`. Программа живёт в трее у часов; щелчок по значку открывает окно.
- Настройки и статистика: `%APPDATA%\Klavly`. Набранный текст никуда не записывается и не отправляется.
- Удаление: выключите «Запускать вместе с Windows», выйдите через трей, удалите файл и папку `%APPDATA%\Klavly`.

## Сборка из исходников

Нужен Go 1.24+: `go build -ldflags "-H windowsgui -s -w" -o Klavly.exe .` Тесты движка: `go test ./engine`.

Русский список слов взят из данных Tesseract OCR (Apache License 2.0), английский — из Tesseract и Hunspell en_US (SCOWL).
