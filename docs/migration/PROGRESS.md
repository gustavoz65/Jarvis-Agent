# Progresso

Atualizado a cada fase. O detalhe por componente está em [FEATURE_PARITY.md](FEATURE_PARITY.md).

| Fase | Situação |
|---|---|
| 0. Engenharia reversa | Concluída |
| 1. Fundação Go | Concluída |
| 2. Agent Core | Concluída, em uso com modelos da NVIDIA; falta o Kimi K3.1 Pro |
| 3. Tool Engine | Concluída |
| 4. Memória | Concluída |
| 5. Autonomia | Concluída |
| 6. Automação | Concluída no que é software, com firmware para o ESP32. Falta provar com hardware real |
| 7. Consolidação | Concluída, menos o que a tabela abaixo diz. O que ficou de fora está como ⏸ na [paridade](FEATURE_PARITY.md) |

## O que falta provar

| Item | O que impede | Como provar |
|---|---|---|
| Kimi K3.1 Pro pela NVIDIA | Falta a chave neste ambiente | `JARVIS_LIVE_TEST=1 NVIDIA_API_KEY=… go test -run Live ./internal/llm/nvidia` e uma conversa pela CLI |
| Neon | Rede bloqueada aqui; os testes usam PostgreSQL 16 local e o Compose usa o 17 | `jarvis migrate` e a API apontando para ele |
| Vercel | Rede bloqueada aqui; o handler foi testado localmente | Deploy deste repositório |
| Wake-on-LAN e desligamento | Nenhum computador real disponível | Um gateway na rede de casa |
| Placa ESP32: Wi-Fi, gravação pelo USB, relé | Nenhuma placa disponível; provado no emulador | [Guia do ESP32](../ESP32.md) com uma placa |
| Home Assistant e outros serviços MCP | Nenhum disponível aqui; provado com servidores feitos com o SDK oficial | `jarvis connection add` |
| Brave, Tavily e as vozes do macOS | Faltam chaves, ou um Mac; os testes usam servidores que imitam o formato publicado | `jarvis setup` com a chave de cada um |
| Ver e criar imagens pela NVIDIA | Com defeito lá em dezembro de 2026: toda imagem enviada recebe `503`, e o FLUX recusa qualquer pedido com `CONTENT_FILTERED` | `jarvis setup visão` e `jarvis setup imagem` quando voltarem |
| Microfone com a ElevenLabs | Falta a chave aqui; a captura foi provada com um microfone virtual | Tab na conversa |
| Vozes da Fish Audio | Rede bloqueada aqui; o formato é o das bibliotecas oficiais deles | `jarvis setup` com uma chave |

## Como foi verificado (29 a 31/12/2026)

- `go vet`, `golangci-lint` e `go test -race ./...`, com PostgreSQL e Chromium reais.
- `tests/esp32_test.go`: o firmware em um ESP32 emulado contra a API e o worker, por HTTPS.
- `tests/local_test.go`: instalação, configuração e conversa em uma máquina só, também no Windows, e a conversa em um
  terminal de verdade.
- Clima: o Open-Meteo real, para Cuiabá (`JARVIS_LIVE_TEST=1 go test -run Live ./internal/weather`).
- `internal/tools/screen`: Bloco de Notas e uma janela com botões, campos, menu e diálogo, em um Windows real no CI.
- Modelo local: `ollama pull` do registro oficial, no container que o setup cria, e conversa com um modelo pequeno.
- Visão local (31/12/2026): `qwen3-vl:2b-instruct` pelo setup, em 4 núcleos sem placa de vídeo, leu o texto de uma foto de
  tela em 49 segundos, com 4 GB de memória.
- Conexões MCP por HTTP, por programa local e com login OAuth, contra servidores feitos com o SDK oficial.
- `tests/e2e_test.go`: os binários do servidor e do gateway juntos, do banco vazio até a lâmpada acesa, incluindo recusa e
  aprovação pelo chat, encerramento limpo e worker morto com `kill -9` no meio de um run.
- Imagem Docker construída, e a stack do Compose migrou, conversou e gravou um arquivo aprovado.

## Remoção do Python

Vale para o [fork](https://github.com/gustavoz65/hermes-agent), onde o Python continua; aqui só há Go.
Nada foi removido lá. O critério do [plano](MIGRATION_PLAN.md#quando-remover-python) exige validação com
provedor real, e o Python restante (`gateway`, `cron`, `hermes_cli`) importa os componentes já reescritos.

## Verificado sobre o ambiente externo (29/12/2026)

- `GET https://integrate.api.nvidia.com/v1/models` lista `moonshotai/kimi-k3.1-pro`.
- Sem chave, `POST /v1/chat/completions` responde `401` com corpo de **texto puro**
  (`Unauthorized access`), não JSON. O cliente precisa aceitar isso.
