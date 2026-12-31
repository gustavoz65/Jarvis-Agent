<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/jarvis-dark.svg">
    <img src="docs/images/jarvis-light.svg" alt="Jarvis" width="640">
  </picture>
</h1>

Agente de IA pessoal em Go, para falar pelo terminal: `jarvis liga o pc`. Ele conversa, usa ferramentas, lembra o
que você pede, trabalha em segundo plano e controla a casa. Funciona inteiro em uma máquina só, ou em um servidor
fora de casa com um ESP32 dentro dela.

| O que ele faz | Exemplo de pedido |
|---|---|
| Controla computadores, relés e aparelhos com HTTP | `jarvis desliga o pc do escritório` |
| Usa serviços que falam MCP, como o Home Assistant | `jarvis apaga as luzes da sala` |
| Usa os programas abertos na tela (Windows) | `jarvis abre o bloco de notas e escreve a lista de compras` |
| Lê e escreve arquivos, roda comandos e scripts isolados | `jarvis organiza esta pasta por mês` |
| Busca na web, lê páginas e usa um navegador | `jarvis acha o manual da minha impressora` |
| Vê e cria imagens | `jarvis o que tem na foto.jpg?` |
| Ouve pelo microfone e responde em voz alta | Tab na conversa, e falar |
| Agenda, divide o trabalho e segue sem você | `jarvis todo dia às 8h resume as notícias` |
| Sabe a hora e o clima da sua cidade | `jarvis bom dia` |

Cada linha depende do que você ligar no `jarvis setup`. Chamar pelo nome sem tocar no teclado e usar pelo celular
ainda não existem.

| Quero saber | Leia |
|---|---|
| O que já funciona e o que falta | [Lista de funções](docs/migration/FEATURE_PARITY.md) e [progresso](docs/migration/PROGRESS.md) |
| Como ligar um ESP32 a um servidor fora de casa | [Guia do ESP32](docs/ESP32.md) |
| O que protege o sistema | [Modelo de segurança](docs/architecture/SECURITY_MODEL.md) |
| Como está organizado | [Arquitetura](docs/architecture/GO_TARGET_ARCHITECTURE.md) |
| Como um pedido é executado | [Agent Engine](docs/architecture/AGENT_ENGINE.md) e [ferramentas](docs/architecture/TOOL_ENGINE.md) |

## Instalar e usar

Linux e macOS:

```bash
gh api repos/gustavoz65/Jarvis-Agent/contents/install.sh -H 'Accept: application/vnd.github.raw' | sh
```

Windows, no PowerShell:

```powershell
gh api repos/gustavoz65/Jarvis-Agent/contents/install.ps1 -H 'Accept: application/vnd.github.raw' | Out-String | Invoke-Expression
```

O `gh` ([GitHub CLI](https://cli.github.com), com `gh auth login` feito) é necessário enquanto o
repositório for privado. O instalador baixa a última release e confere o checksum. Se não houver release,
compila o código, e para isso precisa do Go.

No Windows, a ferramenta de comandos usa o shell do [Git for Windows](https://git-scm.com), o Git Bash.
Sem ele, o agente funciona sem essa ferramenta. Processos em segundo plano só existem no Linux e no macOS.

### Atualizar e desinstalar

```bash
jarvis update      # instala a versão mais nova por cima; as configurações e a memória ficam
jarvis uninstall   # pergunta se remove só o programa, ou também tudo o que ele guarda na máquina
```

Se a sua versão ainda não tem `jarvis update`, rode de novo o comando de instalar.

### Comandos

| Comando | O que faz |
|---|---|
| `jarvis` | Abre a conversa; na primeira vez, configura |
| `jarvis liga o pc` | Manda o pedido e sai |
| `jarvis -c e a impressora` | Continua a última conversa |
| `jarvis setup` | Mostra o que funciona, e muda uma parte de cada vez |
| `jarvis board` | O quadro: o que ele faz em segundo plano e o que espera você |
| `jarvis device` | Os aparelhos; `add` conecta um |
| `jarvis connection` | Os serviços conectados por MCP; `add` conecta um |
| `jarvis vault` | Os logins que ele pode usar no navegador, sem ver a senha; `add` guarda um |
| `jarvis skill` | As [skills](#skills): lista, abre, e decide sobre as que ele propôs |
| `jarvis skill editar` | Muda uma skill que já existe, no seu editor de texto |
| `jarvis rules` | O que ele faz sem perguntar; `remove` volta a perguntar |
| `jarvis help` | Todos os comandos |

Dentro da conversa, `/` mostra os comandos:

| Comando | O que faz |
|---|---|
| `/novo` | Começa outra conversa |
| `/perfil` | Como ele trata você, e a sua cidade |
| `/voz` | Fala as respostas em voz alta, ou para de falar |
| `/ouvir` | Abre o [microfone](#falar-com-ele); Tab também abre |
| `/acesso` | Acesso total: roda as ações sem perguntar, menos as que podem destruir algo; de novo desliga |
| `/esquecer` | Apaga o que ele lembra e as conversas antigas |
| `/quadro` | O quadro |
| `/ferramentas` | O que ele pode usar nesta conversa |
| `/sair` | Sai |

| Tecla | O que faz |
|---|---|
| Enter | Envia. Se ele estiver respondendo, a mensagem espera na fila |
| `\` e Enter | Quebra a linha |
| ↑ | Traz de volta a mensagem da fila, ou as anteriores |
| Tab | Com a caixa vazia, abre o microfone |
| Esc | Interrompe a resposta, ou fecha o microfone |
| Ctrl-C duas vezes | Sai |

### Falar com ele

Aperte Tab e fale. Quando você para, ele escreve o que ouviu, responde, e o microfone abre de novo para a próxima
pergunta. Ele fecha com Esc, ou depois de dez segundos sem ninguém falar. Enter envia sem esperar a pausa, e começar
a digitar volta para o teclado.

- **Quem entende a fala:** a [ElevenLabs](https://elevenlabs.io), com a mesma chave da voz (ela precisa da permissão
  Speech to Text), ou um serviço com a API da OpenAI, como um Whisper no seu computador. O `jarvis setup microfone`
  escolhe e testa.
- **O que falta:** no Linux ele grava com o `parec` ou o `arecord`; no macOS, com o `rec` ou o `ffmpeg`, e isso ainda
  não foi testado em um Mac.
- **Aprovação continua no teclado:** ninguém confirma uma ação falando.

Com a voz ligada, uma resposta longa vira um resumo de uma ou duas frases na fala; na tela ela aparece inteira. O
`jarvis setup voz` muda isso.

### Configurar

`jarvis setup` começa com uma escolha:

| Opção | Banco | Modelo |
|---|---|---|
| 1. Seus serviços | Você cola a conexão (Neon ou outro PostgreSQL). Máquinas com o mesmo banco dividem memória e conversas | Você cola a chave da NVIDIA ([build.nvidia.com](https://build.nvidia.com)) ou de outro serviço |
| 2. Tudo nesta máquina | O Jarvis sobe um contêiner PostgreSQL | O Jarvis sobe um contêiner Ollama e baixa o modelo, ou você cola uma chave |
| 3. Servidor | Só o endereço de um Jarvis que já está no ar, e um token | |

Com o Jarvis já configurado, `jarvis setup` testa o que está ligado e mostra um painel:

```text
O que está configurado
   1 ✓ Banco de dados  nesta máquina, no Docker
   2 ✓ Modelo          NVIDIA · nvidia/nemotron-3-ultra-550b-a55b
   3 ✓ Modelo reserva  NVIDIA · moonshotai/kimi-k3.1-pro
   4 ✓ Arquivos        /home/voce/jarvis
   5 ✓ Comandos        ligado, com os seus logins do git e do gh
   6 – Scripts Python  desligado
   7 ✗ Busca na web    Brave Search
                       o motivo aparece aqui
   ...
```

O número de uma parte muda só ela, e o resto fica como está; Enter mantém cada valor gravado. `testar` testa de novo e
`tudo` passa por todas as perguntas, como na primeira vez. Para ir direto a uma parte: `jarvis setup voz`,
`jarvis setup modelo`, `jarvis setup busca`. O teste da voz só consulta o serviço, sem falar, então não gasta crédito.

Um teste que demora pode ser pulado com Ctrl-C. Se o Docker estiver fechado, o Jarvis abre o Docker Desktop e espera por
ele, tanto no setup quanto ao abrir a conversa.

**Modelo reserva:** se o principal falhar, ou passar 45 segundos sem dar sinal, o reserva responde e a conversa avisa.
Na primeira vez, o setup chama vários ao mesmo tempo e sugere o que respondeu primeiro.

**Ver imagens:** `jarvis setup visão` pergunta quem olha.

| Quem | Para onde vai a imagem | O que pede |
|---|---|---|
| Um modelo do serviço que você já usa | Para o serviço, e por isso ele pede a sua permissão a cada vez | Só a chave |
| Um modelo nesta máquina, `qwen3-vl:2b` no Ollama | Nenhum lugar | Docker, uns 6 GB de download, que ocupam 10 no disco, e 4 GB de memória livre. Sem placa de vídeo, perto de um minuto por imagem |

O setup mostra uma imagem vermelha ao modelo antes de gravar. Se ele não enxerga, não fica gravado.

**Cópia de segurança:** uma vez por dia, memórias, conversas, agendamentos e quadro vão para um arquivo, e ficam os dos
últimos sete dias. `jarvis setup copia` faz uma agora, muda a pasta e traz uma de volta. Serve também para
[levar tudo para um servidor](docs/ESP32.md#levar-o-que-ele-já-sabe). O arquivo não tem senha: deixe onde só você abre.

As credenciais vão para o cofre de senhas do sistema (Keychain, Credential Manager ou Secret Service).
Onde ele não existe, ficam em um arquivo que só o seu usuário lê, e o setup avisa. Uma variável de
ambiente sempre vale mais que o que foi gravado.

Nas opções 1 e 2 o agente roda dentro do próprio comando, então agendamentos e tarefas só andam enquanto
ele está aberto. Em uma máquina que fica ligada, use `jarvis serve`.

### Aprovar

Ações que mudam algo aparecem com os argumentos exatos e esperam o seu sim. Em algumas dá para responder "sempre", e
a regra vale só para aquilo: ligar aquela lâmpada, usar aquela ação de um serviço, mexer naquele programa.
`jarvis rules` mostra e desfaz. O que pode apagar algo, desligar um computador ou iniciar outros programas pergunta
toda vez.

## Servidor com Docker

Requer uma chave da NVIDIA, ou um Ollama (`JARVIS_LLM_PROVIDER=ollama`).

```bash
cp .env.example .env   # preencha NVIDIA_API_KEY
docker compose up --build -d
docker compose run --rm --entrypoint jarvis api user create -name voce
docker compose run --rm --entrypoint jarvis api token issue -user ID_DO_USUARIO
```

Para guardar logins e conexões, o servidor precisa também de `JARVIS_VAULT_KEY` no `.env`: crie com
`openssl rand -base64 32` e guarde uma cópia, porque sem ela eles não abrem.

O token aparece uma única vez. Para conversar, use a opção 3 do `jarvis setup` com
`http://localhost:8080` e esse token.

## Servidor sem Docker

Requer Go (versão em [`go.mod`](go.mod)) e PostgreSQL 15 ou mais novo, com `unaccent`. O pgvector é
opcional.

```bash
export DATABASE_URL='postgres://jarvis:jarvis@localhost:5432/jarvis?sslmode=disable'
export NVIDIA_API_KEY=...
go run ./cmd/jarvis migrate
JARVIS_EMBEDDED_WORKER=true go run ./cmd/api
```

| Binário | Papel |
|---|---|
| `cmd/api` | API HTTP e streaming (SSE) |
| `cmd/worker` | Runs em fila, tarefas, agendamentos e manutenção. Pode rodar em várias cópias |
| `cmd/gateway` | Fica na rede de casa e executa comandos de dispositivos |
| `cmd/jarvis` | O comando `jarvis`: conversa, configuração e administração. `jarvis help` lista os comandos |

Todas as variáveis estão em [`.env.example`](.env.example). Valor inválido impede a inicialização.

## Ferramentas

| Grupo | Como ligar |
|---|---|
| Arquivos | `JARVIS_WORKSPACE=/caminho`: o agente não sai desse diretório |
| Scripts Python isolados | `JARVIS_CODE_SANDBOX=docker` (ou `bwrap`), e a permissão `code:run` no usuário |
| Terminal e processos em segundo plano | Também `JARVIS_TERMINAL_ENABLED=true`, e a permissão `terminal:exec` no usuário. Para os comandos acharem as suas contas do `git` e do `gh`, `JARVIS_TERMINAL_LOGINS=true`; o `jarvis setup` pergunta |
| Busca na web | `JARVIS_SEARCH_PROVIDER=searxng`, `brave` ou `tavily`. O `jarvis setup` sobe um SearXNG local, sem chave |
| Navegador | `JARVIS_BROWSER_ENABLED=true`, a permissão `browser:use` e um Chromium instalado |
| Logins no navegador | `jarvis vault add` guarda a senha cifrada. O agente preenche com a sua aprovação e nunca a vê |
| Ver imagens | `jarvis setup visão`, ou `JARVIS_VISION_MODELS=ollama:qwen3-vl:4b` com qualquer `provedor:modelo` que veja. Serve também para a foto da página no navegador |
| Criar imagens | `JARVIS_IMAGE_PROVIDER=nvidia` ou `openai`, com `JARVIS_IMAGE_MODEL` |
| Voz | `/voz` na conversa: ele fala as respostas. A voz é escolhida no `jarvis setup`: uma do computador, ou uma da [Fish Audio](https://fish.audio) ou da [ElevenLabs](https://elevenlabs.io), que recebem o texto das respostas. Com esses serviços, uma frase repetida pode sair do disco, sem nova chamada (até 200 MB). Serve também um serviço com a API da OpenAI (`JARVIS_SPEECH_PROVIDER=openai`) |
| Microfone | Ligado quando a voz é da ElevenLabs; senão, `jarvis setup microfone` ou `JARVIS_LISTEN_PROVIDER=openai`, com `JARVIS_LISTEN_BASE_URL` |
| Leitura de páginas, memória, plano, perguntas a você, skills, subagentes, agendamentos | Ligadas por padrão |
| Programas na tela | Só no Windows: `JARVIS_SCREEN_ENABLED=true` e a permissão `screen:control` no usuário. O `jarvis setup` pergunta |
| Outros serviços: Home Assistant, GitHub, Notion e o que mais fale MCP | `jarvis connection add`, com o endereço ou o comando que o serviço dá |
| Dispositivos | `jarvis device add` |

Permissões mudam com `jarvis user permit`. A API e o worker executam runs, então precisam da mesma
configuração e do mesmo workspace. A imagem Docker não traz Chromium: para o navegador, rode os
binários no sistema ou monte a sua imagem.

Um comando de terminal aprovado roda com o usuário do processo. O contêiner é o isolamento; não monte
nele o que o agente não deve ler.

## Skills

Uma skill é um texto que ensina um jeito de trabalhar. O Jarvis vê o nome e a descrição de todas, e abre a que
serve para o pedido. Estas vêm com o programa, e o `jarvis update` traz as novas versões:

| Grupo | Skills |
|---|---|
| Programação | `achar-a-causa`, `teste-primeiro`, `revisar-codigo`, `simplificar-codigo`, `github`, `docker`, `depurar-api` |
| Pesquisa e texto | `pesquisa-com-fontes`, `texto-humano`, `vigiar-noticias`, `vigiar-preco` |
| Dia a dia | `ata-de-reuniao`, `documento-em-tarefas`, `revisao-da-semana` |
| Casa | `rotinas-da-casa`, `aparelhos-e-esp32` |
| O próprio Jarvis | `ajuda-do-jarvis`, `escrever-skill` |

- **Criar:** peça na conversa, como "cria uma skill para o meu relatório de sexta". Ele escreve e propõe, e só
  usa depois que você ler e aceitar no `jarvis skill`.
- **Mudar:** `jarvis skill editar` abre o texto no Bloco de Notas, no Windows, ou no `nano`. A variável
  `EDITOR` escolhe outro. A sua versão de uma skill que veio com o programa vale no lugar dela e não se perde
  na atualização; no `jarvis skill` você volta para a original.
- **Quando vale:** a mudança conta a partir da próxima conversa.

O formato é o `SKILL.md` do Hermes, então as dele também servem:
`JARVIS_SKILL_DIRS=/caminho/hermes-agent/skills,/caminho/hermes-agent/optional-skills`.

## Dispositivos

Com o Jarvis instalado na sua máquina, um comando conecta o que ele vai controlar: este computador (desligar e
reiniciar), outro da rede (ligar por Wake-on-LAN) ou um aparelho com endereço HTTP, como um ESP32 com relé.

```bash
jarvis device add
```

Depois é pedir: `jarvis ligue o pc do escritório`. A máquina controla os aparelhos enquanto o Jarvis estiver
aberto nela; `jarvis serve` deixa rodando.

Lâmpadas e tomadas de fabricantes (Tuya, Zigbee) não têm driver próprio. O caminho é o
[Home Assistant](https://www.home-assistant.io), que fala com quase todas: ligue nele a integração "MCP Server" e
conecte o Jarvis com `jarvis connection add`. Isso ainda não foi testado com um Home Assistant de verdade.

Com o servidor fora de casa, em uma VPS, um ESP32 em casa fala direto com ele e controla relés e o PC, sem outro
computador ligado. O mesmo comando grava e configura a placa pelo USB: veja o [guia do ESP32](docs/ESP32.md).

No lugar da placa, um gateway pode rodar em uma máquina da rede, como um Raspberry Pi:

```bash
jarvis gateway add -user ID_DO_USUARIO -name casa     # na instalação do servidor; mostra o token uma vez
JARVIS_URL=https://sua-api JARVIS_GATEWAY_TOKEN=jvg_... JARVIS_GATEWAY_CONFIG=casa.yaml gateway
```

O formato de `casa.yaml` e o contrato para aparelhos próprios estão em
[Protocolo de dispositivos](docs/architecture/DEVICE_PROTOCOL.md).

## Vercel e Neon

`vercel.json` publica o mesmo handler como função.
**Este caminho foi testado só localmente**, chamando o handler: nenhum deploy real foi feito.

- Configure `DATABASE_URL` (a string com pool do Neon) e `NVIDIA_API_KEY` no projeto. Rode
  `jarvis migrate` da sua máquina, com a string direta, sem pool.
- Uma função é cortada em 60 s, então cada run é fatiado em 50 s e continua em outra requisição. Tarefas,
  agendamentos e runs em segundo plano precisam de um `cmd/worker` em algum lugar.
- Não há disco persistente: deixe arquivos, terminal e navegador desligados, na função e no worker que
  a acompanha.

## Privacidade

Os endpoints de build.nvidia.com são para prototipagem: leia os termos vigentes antes de enviar dado
pessoal ou confidencial. Segredos reconhecíveis e dados como e-mail, telefone, CPF e cartão são
mascarados antes do envio, mas isso é heurística. Para conversas sensíveis, use um modelo local.

O microfone só abre quando você manda, e a tela mostra enquanto ele está aberto. A gravação vai para o serviço que você
escolheu e não fica salva neste computador.

A previsão do tempo vem do [Open-Meteo](https://open-meteo.com) (CC BY 4.0), que recebe só o nome da cidade. É grátis
para uso não comercial. Sem cidade no `/perfil`, a abertura não consulta nada. `JARVIS_WEATHER_URL` aponta para um servidor seu.

## Desenvolvimento

Os testes usam PostgreSQL de verdade; sem `JARVIS_TEST_DATABASE_URL` eles são pulados. O usuário precisa
poder criar bancos.

```bash
docker compose up -d db
export JARVIS_TEST_DATABASE_URL='postgres://jarvis:jarvis@localhost:5433/jarvis?sslmode=disable'
export JARVIS_TEST_CHROME=/usr/bin/google-chrome   # opcional
go vet ./... && go test -race ./...
```

Para testar contra o modelo real, que consome a sua cota:
`JARVIS_LIVE_TEST=1 NVIDIA_API_KEY=... go test -run Live ./internal/llm/nvidia`.

Uma tag `v*` publica os binários que os instaladores baixam, com o firmware do ESP32 dentro (`scripts/firmware.sh` e
`scripts/release.sh`). O firmware só é compilado se mudou: a release traz também o `firmware_*.tar.gz` dele, que a
seguinte reaproveita. `scripts/firmware.sh dev emulator` prepara os testes da placa, que rodam no QEMU.

Uma ferramenta nova implementa `tools.Tool` e é registrada em `internal/app`; o motor não muda.

## Licença

MIT. O Jarvis nasceu como uma reengenharia do [Hermes Agent](https://github.com/NousResearch/hermes-agent), da Nous
Research. Os avisos estão em [`LICENSE`](LICENSE) e [`NOTICE`](NOTICE).
