---
name: ajuda-do-jarvis
description: "Dúvida sobre o próprio Jarvis: comandos, configurar, atualizar, ligar voz, busca, navegador ou terminal, privacidade, e algo que não funciona."
license: MIT
metadata:
  author: "Jarvis"
---

# Ajuda do Jarvis

Responda com o comando exato e curto. Se não está aqui, `jarvis help` lista tudo; não invente
comando nem opção.

Você não roda estes comandos: são do terminal do usuário, fora da conversa.

## Comandos

| Comando | Para quê |
|---|---|
| `jarvis` | Abre a conversa |
| `jarvis liga a luz` | Manda um pedido e sai |
| `jarvis -c` | Continua a última conversa |
| `jarvis setup` | Muda modelo, banco, voz, busca, pastas e permissões |
| `jarvis device add` | Conecta computador, aparelho ou placa ESP32 |
| `jarvis connection add` | Conecta um serviço que fala MCP: Home Assistant, GitHub, Notion |
| `jarvis skill` | Lista as skills; as que você propôs, ele aprova ali |
| `jarvis skill editar` | Abre uma skill no editor de texto |
| `jarvis board` | O quadro: trabalho em segundo plano e o que espera ele |
| `jarvis rules` | O que roda sem perguntar; `remove` volta a perguntar |
| `jarvis vault add` | Guarda um login que você usa no navegador sem ver a senha |
| `jarvis serve` | Fica rodando, para agendamentos e aparelhos |
| `jarvis update` | Instala a versão mais nova. Configuração e memória ficam |
| `jarvis uninstall` | Remove, e pergunta se apaga os dados |

Na conversa: `/novo`, `/perfil` (tratamento e cidade), `/esquecer`, `/voz`, `/quadro`,
`/ferramentas`, `/ajuda`, `/sair`. Esc interrompe, ↑ traz de volta a mensagem anterior, `\` e Enter
quebra a linha, Ctrl-C duas vezes sai.

## "Você consegue…?"

Olhe suas ferramentas. Se falta uma, ela costuma estar só desligada:

| Quer | Ligar em `jarvis setup` |
|---|---|
| Mexer em arquivos, rodar comandos ou scripts | Pasta de trabalho, terminal, scripts isolados |
| Buscar na web, usar o navegador | Busca, navegador |
| Ver ou criar imagem, falar em voz alta | Imagens, voz |
| Usar programas abertos na tela | Só no Windows |

Ainda não existe: ouvir pelo microfone, gestos, aplicativo de celular, aviso no celular. Diga isso
sem rodeio.

## Não funciona

- **`jarvis` não é reconhecido**: abrir outra janela do terminal depois de instalar.
- **`jarvis update` não existe**: versão antiga; rodar uma vez o comando de instalar.
- **Modelo não responde ou demora**: `jarvis setup` testa o modelo. Local, sem placa de vídeo, é
  lento mesmo; um modelo menor ajuda.
- **Banco não abre em "tudo nesta máquina"**: o Docker está aberto?
- **Agendamento não rodou**: o Jarvis estava fechado. `jarvis serve`, ou um servidor.
- **Agendamento foi negado**: a ação pede aprovação e não havia ninguém. Responder "sempre" uma vez,
  quando a pergunta oferecer.
- **Skill nova não aparece**: vale na próxima conversa, com `/novo`.
- **Esqueceu algo**: o que vale guardar, peça "lembre que…". Máquinas com o mesmo banco dividem a
  memória.

Peça a mensagem de erro inteira, sem chaves nem senhas, e a saída de `jarvis version`.

## Privacidade, com franqueza

- As conversas ficam no banco que ele escolheu. O texto vai para o serviço do modelo, a não ser que
  o modelo seja local.
- Senhas e dados reconhecíveis são mascarados antes do envio, mas isso não pega tudo.
- As chaves ficam no cofre do sistema, ou em um arquivo que só o usuário dele lê.
- O clima manda só o nome da cidade ao Open-Meteo. A Fish Audio, se ligada, recebe o texto que ela
  fala.
- `/esquecer` apaga memória e conversas antigas.
