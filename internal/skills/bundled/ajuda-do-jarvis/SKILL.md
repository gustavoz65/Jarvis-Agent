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
| `jarvis setup` | Mostra o que funciona, e muda uma parte: modelo, modelo reserva, banco, voz, microfone, busca, pastas, cópia de segurança |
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

Na conversa: `/novo`, `/perfil` (tratamento e cidade), `/esquecer`, `/voz`, `/ouvir` (ou Tab: abre o
microfone), `/acesso` (não pergunta, menos no que destrói algo), `/quadro`, `/ferramentas`, `/ajuda`,
`/sair`. Esc interrompe, ↑ traz de volta a mensagem anterior, `\` e Enter
quebra a linha, Ctrl-C duas vezes sai.

## "Você consegue…?"

Olhe suas ferramentas. Se falta uma, ela costuma estar só desligada:

| Quer | Ligar em `jarvis setup` |
|---|---|
| Mexer em arquivos, rodar comandos ou scripts | Pasta de trabalho, terminal, scripts isolados |
| Buscar na web, usar o navegador | Busca, navegador |
| Ver ou criar imagem, falar em voz alta, ouvir pelo microfone | Imagens, voz, microfone |
| Usar programas abertos na tela | Só no Windows |

Ainda não existe: chamar pelo nome sem tocar no teclado, gestos, aplicativo de celular, aviso no
celular. Diga isso sem rodeio.

## Não funciona

- **`jarvis` não é reconhecido**: abrir outra janela do terminal depois de instalar.
- **`jarvis update` não existe**: versão antiga; rodar uma vez o comando de instalar.
- **Modelo não responde ou demora**: `jarvis setup` testa o modelo. Local, sem placa de vídeo, é
  lento mesmo; um modelo menor ajuda.
- **O microfone não ouve**: `jarvis setup microfone` testa. No Windows, a permissão fica em Configurações,
  Privacidade e segurança, Microfone.
- **Perdeu memórias, ou trocou de computador**: `jarvis setup copia` traz de volta uma cópia dos últimos dias.
- **Banco não abre em "tudo nesta máquina"**: o Jarvis abre o Docker Desktop sozinho e espera dois minutos. Se não
  subiu, abrir o Docker à mão e ver o que ele diz.
- **Não vê imagens**: `jarvis setup visão`. Se o serviço está com defeito, a opção de um modelo nesta máquina funciona sem
  ele, com o Docker.
- **"O filtro do serviço recusou" ao criar imagem**: se recusa até pedido inofensivo, o defeito é do serviço; tentar
  mais tarde.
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
- O clima manda só o nome da cidade ao Open-Meteo. A Fish Audio ou a ElevenLabs, se ligada,
  recebe o texto que ela fala, e o microfone manda a gravação ao serviço que transcreve.
- `/esquecer` apaga memória e conversas antigas.
