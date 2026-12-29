# ADR 0010: Firmware do ESP32 em C, o resto em Go

**Status:** aceito · 29/12/2026

## Contexto

O servidor pode ficar em uma VPS, e a casa não deve precisar de um computador ligado para acender uma luz. Uma placa
ESP32 pode falar o protocolo do gateway direto com o servidor, desde que faça Wi-Fi **e** TLS: o token viaja em toda
requisição.

O projeto é em Go. O TinyGo compila para o ESP32 e já tem Wi-Fi nele (`espradio`), mas sem TLS.

## Decisão

O firmware (`firmware/esp32`) é em C, com o ESP-IDF da Espressif, e faz só o papel de gateway. Gravação, configuração e
testes são em Go (`internal/esp32`, `jarvis device add`), e as releases embutem o firmware pronto.

## Consequências

- Quem usa não instala nada da Espressif. Quem compila o firmware precisa só de Docker.
- Existe um trecho do projeto fora de Go, pequeno e atrás do mesmo protocolo HTTP. Dá para trocá-lo por TinyGo quando
  houver TLS lá, sem mudar o servidor.
- O QEMU da Espressif roda o firmware de verdade nos testes, mas sem rádio: Wi-Fi e parte elétrica exigem uma placa.
