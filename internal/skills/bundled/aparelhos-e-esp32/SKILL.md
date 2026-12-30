---
name: aparelhos-e-esp32
description: "Conectar computador, relé, lâmpada ou placa ESP32 ao Jarvis, e descobrir por que um aparelho não responde."
license: MIT
metadata:
  author: "Jarvis"
---

# Aparelhos e ESP32

Quem conecta é o usuário, no terminal dele. Você explica, confere com `device_list` e ajuda quando
falha.

## Qual caminho

| O que ele tem | Caminho |
|---|---|
| Este computador (desligar, reiniciar) | `jarvis device add`, opção 1 |
| Outro computador na rede (ligar) | `jarvis device add`, opção 2. Cabo de rede, e Wake-on-LAN ligado na BIOS e no sistema |
| Aparelho com endereço HTTP | `jarvis device add`, opção 3. Responde ao GET com `{"state":"on"}` ou `"off"` e aceita um PUT igual |
| Placa ESP32 com relé | `jarvis device add`, opção 4 |
| Lâmpada ou tomada Tuya, Zigbee, Alexa | Home Assistant, e depois `jarvis connection add` |

O Jarvis em um servidor fora de casa não enxerga a rede da casa. Quem faz a ponte é a placa ESP32,
que liga para ele, ou uma máquina ligada em casa. Não abra porta no roteador.

## Placa ESP32

1. ESP32, C3 ou S3, com 4 MB ou mais. Wi-Fi só de **2,4 GHz**.
2. Ligue no USB e rode `jarvis device add`, opção 4. Ele grava o programa, pergunta o Wi-Fi e o que
   a placa controla.
3. Depois disso ela só precisa de energia. Rodar de novo troca a configuração e cancela a anterior.

| Chip | Relé | Segundo relé | Sensor |
|---|---|---|---|
| ESP32 | GPIO 26 | GPIO 27 | GPIO 34 |
| ESP32-C3 | GPIO 4 | GPIO 5 | GPIO 3 |
| ESP32-S3 | GPIO 4 | GPIO 5 | GPIO 6 |

Módulo de relé: `GND` no GND, `IN` no pino, `VCC` nos 5 V. Muitos ligam com 0 V; o comando pergunta
isso. Ao faltar energia, todo relé volta desligado.

**Tomada mata.** Não ensine a mexer em 110 ou 220 V com a rede ligada. Desligar o disjuntor, e quem
faz a parte da rede elétrica é quem sabe. Para quem não sabe, tomada com relé pronta de fábrica.

## Não responde

Comece por `device_list` e pela ação de consulta do aparelho, quando existir: último contato e
estado. Depois, uma pergunta por vez:

| O que acontece | Verifique |
|---|---|
| Nenhum aparelho responde | Quem faz a ponte está ligado? O Jarvis está aberto em casa (`jarvis serve`)? A placa tem luz? |
| A placa não aparece no USB | Cabo só de carga: troque. Windows pode pedir o driver CP210x ou CH340 |
| A gravação não começa | Segurar o botão BOOT enquanto ela liga |
| Conectou e sumiu | Wi-Fi mudou de senha ou é de 5 GHz; longe do roteador; carregador fraco |
| O relé estala e a lâmpada não acende | É na fiação ou na lâmpada, não no Jarvis |
| O relé faz o contrário | Liga com 0 V: rode `jarvis device add` de novo e responda isso |
| O relé nunca desliga | 3,3 V não bastam para o módulo. Jumper `JD-VCC` fora, `JD-VCC` nos 5 V e `VCC` nos 3,3 V |
| O computador não liga | Wake-on-LAN desligado na BIOS ou no sistema; cabo; tomada cortada |
| Liga e diz que não confirmou | Ele demora mais que o limite para abrir a rede. Consulte de novo |

Uma mudança por vez, e teste com o aparelho na frente dele. Só diga que funciona depois de ver a
resposta do aparelho e, se não há sensor, de ele confirmar com os olhos.
