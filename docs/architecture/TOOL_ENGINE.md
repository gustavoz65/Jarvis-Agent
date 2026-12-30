# Tool Engine

Pacote `internal/tools`.

```go
type Tool interface {
    Definition() Definition
    Execute(ctx context.Context, call Call) (Result, error)
}
```

`Call` leva os argumentos já validados, o ID da chamada (usado como chave de idempotência) e o
principal. Interfaces opcionais acrescentam capacidade sem engordar a principal:

| Interface | Para quê |
|---|---|
| `Assessor` | Risco dinâmico a partir dos argumentos (o terminal analisa o comando) |
| `Scoper` | Recursos lidos e escritos, para o planejador de paralelismo |
| `Narrower` | Diz em que a chamada mexe (o aparelho), para uma regra permanente valer só para isso |
| `Questioner` | A chamada é uma pergunta ao usuário: sempre espera a resposta, que chega em `Call.Answer` |
| `Availability` | A ferramenta só aparece se fizer sentido para o usuário (ex.: ele tem um dispositivo) |

## Definição

| Campo | Uso |
|---|---|
| `ID` | Identificador estável, com namespace: `computer.power_on` |
| `Name` | Nome enviado ao modelo: `computer_power_on` (as APIs não aceitam ponto) |
| `Parameters` | JSON Schema, compilado no registro. Schema inválido impede a inicialização |
| `Permissions` | Permissões exigidas, ex.: `fs:write` |
| `Effect` | `read`, `internal` (só mexe em registros do próprio agente), `write` ou `destructive`; define a política padrão |
| `Location` | `local`, `remote` ou `device` |
| `Idempotent` | Pode ser repetida após uma queda |
| `Untrusted` | O resultado traz conteúdo de terceiros e será delimitado |
| `OnRequest` | Só entra na sessão que a pede pelo ID; economiza contexto nas outras |
| `Timeout`, `MaxResultBytes` | Limites de execução e de contexto |

## Pipeline do Executor

```text
resolver nome → validar schema → avaliar risco → política (allow / ask / deny)
  → reservar execução (idempotência) → executar com timeout e recuperação de panic
  → redigir segredos → delimitar conteúdo não confiável → limitar tamanho → auditar
```

- **Nada roda sem registro.** A linha em `tool_executions` é gravada como `running` antes do handler.
  A chave única é `(run_id, tool_call_id)`.
- **Aprovação** não bloqueia uma goroutine: o executor devolve `ApprovalRequired`, o run passa a
  `waiting_approval` e continua depois, possivelmente em outro processo.
- **A aprovação vale para os argumentos exatos.** Ela guarda o digest dos argumentos; argumentos
  diferentes pedem nova aprovação.
- **Resultado grande** entra no contexto com começo e fim, e o texto completo fica no banco; o modelo
  lê o restante com `tool_output_read`.
- **Erro de ferramenta é dado, não falha do run:** volta ao modelo como
  `{"error": ..., "kind": ...}`.

## Ferramentas desta versão

| ID | Permissão | Efeito | Observação |
|---|---|---|---|
| `fs.read`, `fs.list`, `fs.search` | `fs:read` | read | Presas à raiz configurada por `os.Root` |
| `fs.write`, `fs.patch` | `fs:write` | write | Mesma raiz; pedem aprovação por padrão |
| `terminal.run` | `terminal:exec` | dinâmico | Desligada por padrão; ver o modelo de segurança |
| `process.manage` | `terminal:exec` | dinâmico | Acompanha os processos que o terminal deixou em segundo plano; escrever na entrada deles pede aprovação |
| `code.run` | `code:run` | internal | Desligada por padrão. Python em sandbox, que chama as outras ferramentas; com `allow_changes`, pede aprovação |
| `web.fetch` | `net:fetch` | read | Proteção contra SSRF no nível do dial |
| `vision.analyze` | `media:use`, e `fs:read` ou `net:fetch` | read | Foto de arquivo pergunta antes de ir a um serviço remoto. A imagem é redesenhada: sai pequena e sem EXIF |
| `image.generate` | `media:use`, `fs:write` | write | O que chega é decodificado antes de virar arquivo |
| `speech.synthesize` | `media:use`, `fs:write` | write | Voz do sistema (nada sai da máquina), Fish Audio ou API compatível |
| `web.search` | `net:fetch` | read | SearXNG, Brave ou Tavily. Busca com cara de credencial é negada |
| `browser.navigate`, `browser.extract`, `browser.click`, `browser.type` | `browser:use` | read / write | Desligadas por padrão; exigem Chromium. O pedido de aprovação diz em qual elemento será o clique |
| `browser.script`, `browser.cdp` | `browser:use` | write | JavaScript na página, e comandos do DevTools de uma lista fechada. Presos ao site que foi aprovado |
| `browser.dialog` | `browser:use` | internal | Responde a um diálogo da página. Dispensar é livre; aceitar pede aprovação |
| `browser.login` | `browser:use` | write | Preenche um login do cofre. Só existe com `JARVIS_VAULT_KEY` |
| `screen.look` | `screen:control` | read | Desligada por padrão, só no Windows. Janelas abertas e elementos de uma, pela API de acessibilidade. Uma foto da janela pergunta antes de ir a um modelo remoto |
| `screen.act`, `screen.open` | `screen:control` | write | Clicar, digitar e apertar teclas na janela da última olhada, ou abrir um programa instalado. A regra "sempre" vale para um programa |
| `connection.tools`, `connection.call` | `connection:use` | read / write | Serviços conectados por MCP. Só aparecem se houver uma conexão; ver o [ADR 0011](../adr/0011-conexoes-mcp-por-duas-ferramentas.md) |
| `memory.manage`, `memory.search` | `memory:write`, `memory:read` | write / read | Gravações do modelo nascem como não confirmadas |
| `session.search` | `memory:read` | read | Busca textual em conversas anteriores do próprio usuário |
| `skill.list`, `skill.view`, `skill.propose` | `skills:read`, `skills:propose` | read / internal | Proposta nunca ativa a skill; o usuário lê e decide com `jarvis skill`. As de `internal/skills/bundled` vêm no binário; uma pasta de `JARVIS_SKILL_DIRS` ganha delas, e a versão do usuário ganha de todas |
| `user.ask` | — | internal | Até 5 perguntas, com ou sem opções. Sem ninguém presente, é negada |
| `todo.update` | — | internal | Plano de trabalho da sessão |
| `agent.delegate` | `agent:delegate` | write | Subagentes |
| `schedule.manage` | `schedule:write` | write | Pede aprovação para criar |
| `computer.status`, `computer.power_on`, `computer.restart`, `computer.shutdown`, `device.list`, `device.status`, `device.turn_on`, `device.turn_off` | `device:read`, `device:control` | read / write / destructive | Só aparecem se houver dispositivo com a capacidade |
| `board.show`, `board.list` | `board:read` | read | O quadro do usuário |
| `board.create`, `board.complete`, `board.block`, `board.unblock`, `board.request_review`, `board.request_changes`, `board.heartbeat`, `board.comment`, `board.link`, `board.attach` | `board:write` | internal | Só mexem no quadro. O trabalho do cartão passa pelas permissões de sempre |
| `board.attach_url` | `board:write`, `net:fetch` | internal | Mesma proteção contra SSRF de `web.fetch` |
| `board.attachments` | `board:read` | read / write | Salvar um anexo na pasta de trabalho pede aprovação, como `fs.write` |
| `tool_output.read` | — | read | Continuação de resultado grande |

## Scripts que chamam ferramentas

`code.run` recebe Python e o executa em um sandbox (`docker` ou `bwrap`). O script fala com o agente por
linhas JSON na entrada e na saída do processo, então funciona igual em qualquer sistema. Uma ferramenta chama
outra por `Call.Use`, que passa pelo mesmo Executor:

- Cada chamada é validada, autorizada, registrada e auditada, com o ID `<chamada>::<número>`.
- O que pediria aprovação é negado, porque um script não pode esperar. Com `allow_changes`, o usuário aprova o
  script inteiro antes, lendo o código. Ações destrutivas continuam negadas.
- Um script faz no máximo 50 chamadas e dura no máximo 10 minutos. Um script não inicia outro.
- Cada execução começa do zero. O Hermes mantém um interpretador por conversa; aqui o estado não sobreviveria à
  troca de processo, que é parte do desenho dos runs.

## O quadro

Um cartão do agente é feito em segundo plano por um worker: uma sessão nova, que só conhece o que está no
cartão, nos comentários e no que os cartões anteriores entregaram.

- Um cartão espera em `todo` até todos os que ele depende terminarem. Ciclos são recusados.
- Só a sessão que trabalha em um cartão dá o veredito dele: concluir, pedir revisão ou travar. Se ela sai
  sem veredito, o cartão vai para revisão do usuário, nunca para feito.
- A revisão pode ser do usuário ou de outro worker, que recebe instrução para não confiar no resumo.
- O worker tem no máximo as permissões de quem criou o cartão, e nunca mais do que o usuário tem agora. O que
  exige aprovação é negado, porque ninguém está presente.
- Tirar o cartão do worker cancela a tarefa e o run.
- Limites: `JARVIS_BOARD_WORKERS` cartões ao mesmo tempo (padrão 2), 3 falhas seguidas, 3 travamentos sem o
  usuário, 10 rodadas de revisão, 20 cartões criados por worker em até 3 níveis, 500 cartões abertos.

`board.heartbeat` e `board.request_review` só aparecem para quem trabalha em um cartão.

## Como adicionar uma ferramenta

Implemente `Tool` no pacote do assunto (sob `internal/tools/`, ou junto do domínio, como
`internal/devices/tools.go`) e registre-a em `internal/app/tools.go`. O motor não muda.
