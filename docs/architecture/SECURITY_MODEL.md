# Modelo de segurança

## Premissa

O modelo de linguagem é um **solicitante não confiável**. Ele pode ser manipulado por uma página, um
arquivo ou o resultado de uma ferramenta. Quem decide é o código, com base no principal autenticado e
na política, nunca no texto.

A fronteira forte continua sendo o isolamento do sistema operacional, como no Hermes
(`SECURITY.md` §2.2). O que está neste documento reduz risco; não substitui um contêiner.

## Fronteiras

| Fronteira | Controle |
|---|---|
| Cliente → API | Bearer token de 256 bits; só o SHA-256 fica no banco. Escopos por token |
| Usuário → usuário | Toda consulta filtra por `user_id`. Recurso alheio responde 404 |
| Modelo → ferramenta | Schema, permissão, política, aprovação, auditoria |
| Subagente → pai | Permissões = interseção com o pai; aprovações sempre negadas |
| Nuvem → casa | Só conexões de saída do gateway; token próprio, preso aos dispositivos dele |
| Conteúdo externo → contexto | Delimitado, com delimitadores neutralizados e aviso de que é dado |
| Sistema → provedor de LLM | Segredos redigidos antes do envio; dados pessoais também, se configurado |

## Política de ferramentas

A decisão mais restritiva vence: `deny` > `ask` > `allow`.

1. **Bloqueio fixo.** Comandos catastróficos são negados sempre. Não há configuração que os libere.
2. **Permissão.** O principal precisa ter todas as permissões da ferramenta.
3. **Regra do usuário** em `tool_policies`, por ferramenta, ou só para aquilo em que ela mexe: `device.turn_on:lamp`. É o que grava quem responde "sempre"; `jarvis rules` mostra e desfaz.
4. **Padrão por efeito:** `read` e `internal` → allow, `write` e `destructive` → ask.
5. **Risco dinâmico** só pode endurecer a decisão.

Sem humano presente (agendamentos, subagentes), `ask` vira `deny`. `destructive` pede aprovação a
cada chamada, mesmo com regra `allow` do usuário.

## Terminal

Desligado por padrão (`JARVIS_TERMINAL_ENABLED`). Quando ligado:

- O comando é analisado por um parser de shell (`mvdan.cc/sh`) e a decisão usa a árvore sintática, não
  regex sobre texto. Aspas, variáveis, substituições e wrappers (`sudo`, `env`, `xargs`, `sh -c`) são
  vistos como estrutura. O que não pode ser analisado, ou cujo nome de comando é dinâmico, exige
  aprovação.
- Só uma lista curta de comandos de leitura roda sem aprovação.
- O ambiente do processo filho é montado do zero: nenhuma variável do agente (chaves, URL do banco) é
  herdada. A pasta pessoal é o workspace, então `git` e `gh` não acham as contas do usuário. Só com
  `JARVIS_TERMINAL_LOGINS=true`, que o `jarvis setup` pergunta, eles usam a pasta pessoal de verdade.
- Diretório de trabalho preso ao workspace, grupo de processos próprio morto no cancelamento, saída
  limitada.

Um processo em segundo plano passa pela mesma análise e sempre pede aprovação. Cada usuário tem até 8 ao
mesmo tempo, por até 24 horas e 64 MB de saída, e só enxerga os seus. Para parar um processo, o agente
confere o número e a hora de início, para não atingir outro que herdou o número.

Isso **não é** um sandbox: um comando aprovado roda com o usuário do processo. Em servidor, rode o
worker em contêiner, sem root e sem montar o que ele não deve ler.

## Cofre de logins

`jarvis vault add` guarda usuário, senha e, se houver, a chave do autenticador. O modelo só vê o nome do login e
o usuário.

- O segredo é cifrado com AES-256-GCM. A chave (`JARVIS_VAULT_KEY`) fica fora do banco, no cofre de senhas do
  sistema quando ele existe. A cifra é presa ao usuário, ao nome e ao site: trocar a linha de lugar no banco não
  a abre.
- `browser.login` preenche só na origem exata do login, sempre `https`, e pede aprovação. A origem é conferida
  de novo dentro do script que escreve no campo, e o texto vai para o campo, não para o foco do teclado.
- Se a página mostrar a senha, ela sai do resultado como `[hidden]`. Isso cobre a senha e as suas formas
  escapadas. Um script que você aprovou ainda pode transformá-la em outra coisa: leia antes de aprovar.
- Perder a chave é perder os logins; não há recuperação.

## Conexões

`jarvis connection add` liga um serviço que fala MCP. O serviço é de terceiros: o que ele responde entra como
conteúdo não confiável, e o que ele diz das próprias ferramentas é só uma alegação.

- Toda ação pergunta antes. Só o usuário afrouxa: ao conectar, pode aceitar que o que o serviço chama de leitura
  rode sem perguntar; e "sempre" vale para uma ação de uma conexão. O que ele marca como destrutivo sempre
  pergunta.
- O agente só alcança as ferramentas que existiam quando o usuário conectou.
- Endereço, comando, cabeçalhos, variáveis e login ficam cifrados com a chave do cofre, presos ao usuário e ao
  nome. A API não os devolve. As credenciais só vão ao mesmo site, e não seguem um redirecionamento.
- Um servidor só conecta a endereços públicos, por `https`, e não executa programas. No computador do usuário,
  `JARVIS_CONNECTIONS_LOCAL` libera os dois.
- Um programa conectado roda com o usuário do processo, sem as credenciais do Jarvis no ambiente. Ele **não**
  fica isolado: conecte só o que você instalaria.

## Tela

Desligada por padrão (`JARVIS_SCREEN_ENABLED`), só no Windows. O agente lê os nomes dos botões e campos, como um
leitor de tela, e o que ele lê vai para o modelo da conversa.

- O pedido de aprovação diz o nome do botão e da janela, não um número. A ação só acontece se o elemento ainda for
  o mesmo, estiver visível e a janela aprovada estiver na frente; se outra aparecer no meio, a digitação para.
- "Sempre" vale para um programa. Terminais, o Explorador, o menu Iniciar e atalhos que saem da janela (tecla
  Windows, Alt+Tab) perguntam toda vez, porque por eles se inicia qualquer coisa. Um programa que roda comandos por
  dentro, como um editor de código, dá esse poder a quem o controla: pense antes de responder "sempre".
- O conteúdo de um campo de senha nunca é lido. Gerenciadores de senha e as janelas de login do Windows são
  recusados. Um texto com cara de credencial não é digitado.

## Scripts

Desligados por padrão (`JARVIS_CODE_SANDBOX`). O sandbox não tem rede, credenciais nem arquivos da máquina,
roda sem privilégios, com o disco só para leitura e limites de memória, processos e tempo. Os testes tentam ler
o ambiente do processo pai, arquivos do host e o socket do Docker, abrir conexões e esgotar os limites.

O que o script quer de fora passa pelas ferramentas, com as regras de sempre. Ligar `code.run` não dá ao
modelo nada que ele já não pudesse pedir.

O isolamento é o do kernel. Para código de desconhecidos, use uma máquina virtual.

## Arquivos

`os.Root` (Go ≥ 1.24) resolve caminhos dentro do workspace no kernel; `..` e links simbólicos que
escapam são recusados sem a corrida entre verificar e usar. Arquivos que costumam guardar segredos
(`.env`, `id_rsa`, `.netrc`, ...) são negados para leitura e escrita.

## Rede

`web.fetch` valida o IP **no momento da conexão**, já resolvido, e a cada redirecionamento. Isso cobre
DNS rebinding. Faixas privadas, loopback, link-local (inclusive metadados de nuvem) e CGNAT são
negadas. O navegador passa pelo mesmo filtro, por um proxy local.

## Imagens

O filtro que troca dados pessoais por marcadores não enxerga dentro de uma imagem. Por isso `vision.analyze` com um
arquivo seu, e `browser.look`, pedem aprovação a cada vez quando o modelo que vê é remoto; com Ollama não pedem.

## Voz

Com a voz do computador, nada sai da máquina e nada fica salvo. Com a de um serviço (`fish`, `elevenlabs`, `openai`), o texto de
cada resposta vai para ele; frases que parecem conter uma credencial não são faladas nem enviadas. Os áudios só ficam
em disco se `JARVIS_SPEECH_KEEP_MB` pedir: em uma pasta que só o usuário lê, com esse limite de tamanho, e `/forget`
os apaga junto com as conversas.

Na Fish Audio qualquer pessoa publica vozes, e na ElevenLabs uma voz pode ser a cópia da de alguém. O `jarvis setup`
mostra o que o serviço diz da voz e só a usa se o usuário confirmar que ela é original ou que o dono permite.

## Microfone

- Só abre por uma ação do usuário (Tab ou `/ouvir`), e a tela mostra enquanto está aberto. Fecha com Esc, depois de dez
  segundos sem fala, ou se só houver ruído.
- Nunca fica aberto enquanto ele fala, para não ouvir a si mesmo.
- O áudio fica só na memória e vai para o serviço escolhido (`JARVIS_LISTEN_PROVIDER`), ou para um da própria máquina.
- O que foi dito vira uma mensagem comum, nunca um comando do programa: "barra sair" não sai.
- A voz não é identificada, então qualquer um na sala pode pedir. Por isso aprovações e respostas de `user.ask` são só
  pelo teclado.

## Prompt injection

- Resultados marcados `Untrusted` são envolvidos em `<untrusted_tool_result>`.
- Um scanner classifica o conteúdo e registra o achado na auditoria. Em conteúdo que vira
  **persistente** (memória, skill, agendamento), o achado bloqueia a gravação.
- A defesa principal é a política: mesmo convencido, o modelo não ganha permissão.

## Privacidade na NVIDIA

Os endpoints de `build.nvidia.com` são de prototipagem. Confira os termos vigentes antes de enviar
dados pessoais ou confidenciais. Por isso, com `nvidia`:

- segredos reconhecíveis são sempre redigidos na saída;
- `JARVIS_LLM_REDACT_PII=true` (padrão) também mascara e-mail, telefone, CPF, CNPJ e cartão;
- para dados sensíveis, troque o provedor (Ollama local, ou NIM próprio) sem mexer no resto.

Redação por padrão é heurística e não substitui a decisão de não enviar o dado.

## Dispositivos

- Comando tem prazo de validade: um "desligar" que ficou na fila não executa horas depois.
- O sucesso é o **estado observado**. Enviar o pacote Wake-on-LAN não basta: só a máquina respondendo
  gera `succeeded`. O que não pôde ser observado termina como `unknown`, nunca como sucesso.
- `computer.shutdown` e `computer.restart` são `destructive`.

## Auditoria

`audit_log` registra decisões de aprovação, mudanças de regra, parada de emergência, suspeitas de injeção,
skills aprovadas ou recusadas e gateways criados ou revogados. O usuário lê a própria trilha em
`GET /v1/audit` (escopo `manage`). As chamadas de ferramenta de cada run, inclusive as negadas, ficam em
`GET /v1/runs/{id}/calls`, com argumentos e resultado.

## Segredos

Somente por variável de ambiente ou arquivo (`*_FILE`, para Docker secrets). A configuração implementa
`slog.LogValuer` e nunca se imprime por inteiro. O banco não guarda credencial em texto puro.

O comando `jarvis` guarda as credenciais no cofre de senhas do sistema; o arquivo de configuração só diz
que elas estão lá. Sem cofre (servidores, WSL), elas ficam nesse arquivo, com modo `0600`, e o setup avisa:
quem lê os arquivos do usuário lê as credenciais. O agente local atende só em `127.0.0.1`, com um token que
é revogado quando o comando termina.

## Limitações conhecidas

- O limitador de taxa é por processo. Em várias réplicas ou em serverless o limite efetivo se
  multiplica; use também o do provedor de borda.
- Não há criptografia em nível de coluna: o conteúdo das conversas depende da criptografia em repouso
  do provedor do banco.
- O sandbox do Chromium não funciona como root: nesse caso ele é desligado e um aviso vai para o log.
  Rode o processo sem root.
