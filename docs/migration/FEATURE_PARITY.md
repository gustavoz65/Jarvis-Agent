# Matriz de paridade funcional

**Status:** ✅ implementado e testado · 🟡 parcial · ⬜ não iniciado · ⏸ adiado · 🚫 fora de escopo.

"Testado" significa teste automatizado, com PostgreSQL real quando há banco e Chromium real no navegador.

**Nenhum run foi feito com o modelo real.** Os testes do motor falam por HTTP com um provedor
roteirizado. O que depende da chave da NVIDIA está como 🟡.

## Núcleo

| Componente original | Responsabilidade | Arquivos de origem | Dependências | Equivalente em Go | Estratégia | Critérios de aceitação | Status |
|---|---|---|---|---|---|---|---|
| Agent Loop | Conduzir um turno até a resposta | `agent/conversation_loop.py`, `agent/turn_*.py` | Provedor, ferramentas, sessão | `internal/agent` | Reescrita como máquina de estados persistida | Múltiplas rodadas; ordem dos resultados; sempre termina | ✅ |
| Orçamento | Limitar iterações | `agent/iteration_budget.py` | — | `internal/agent` | Teto obrigatório; soma tokens e tempo | Esgotar gera fechamento com motivo | ✅ |
| Validação de tool calls | Rejeitar chamadas malformadas | `agent/turn_tool_validation.py` | Registro | `internal/agent` | Regras simplificadas, mesma garantia | Argumento cortado nunca executa; três strikes encerram | ✅ |
| Portões contra loop | Deter repetição | `agent/tool_guardrails.py` | — | `internal/agent` | Porte das regras principais | Terceira chamada idêntica não roda | ✅ |
| Paralelismo | Planejar o lote | `agent/tool_dispatch_helpers.py` | — | `internal/agent` | Porte direto do algoritmo | Escritor nunca roda junto de leitor do mesmo caminho | ✅ |
| Provedor de LLM | Falar com o modelo | `agent/transports/chat_completions.py`, `plugins/model-providers/` | HTTP | `internal/llm`, `openaicompat` | Porta neutra + adaptador | Streaming, tool calls, uso, reasoning; **chamada real pendente** | 🟡 |
| NVIDIA NIM + Kimi | Ajustes do fornecedor | `plugins/model-providers/nvidia`, `agent/moonshot_schema.py`, `agent/reasoning_effort.py` | Provedor | `internal/llm/nvidia` | Porte das regras | Schema aceito pelo Kimi; esforço ajustado; **chamada real pendente** | 🟡 |
| Classificação de erros | Decidir a recuperação | `agent/error_classifier.py` | — | `internal/llm` | Taxonomia reduzida | 401, 402, 404, 413, 429, 5xx, estouro de contexto, rede | ✅ |
| Retry e fallback | Sobreviver a falhas | `agent/retry_utils.py`, `agent/turn_api_error.py` | Classificação | `internal/llm/resilient` | Decorador do provedor | Respeita `Retry-After`; troca de provedor; cancela na espera | ✅ |
| Prompt de sistema | Montar e congelar | `agent/system_prompt.py`, `agent/prompt_builder.py` | Memória, skills | `internal/agent` | Camadas estável → contexto → volátil | Bytes idênticos entre chamadas da sessão | ✅ |
| Compactação | Caber na janela | `agent/compaction/` | Modelo auxiliar | `internal/contextwindow` | Poda + resumo estruturado | Par chamada/resultado intacto; falha não perde dados | ✅ |
| Sessões | Persistir conversas | `persistence/`, `hermes_state.py` | SQLite | `internal/conversation`, `repository/postgres` | Novo esquema | Retoma após reinício; isolada por usuário | ✅ |
| Lease de turno | Um executor por sessão | `agent/turn_facade_lease.py` | Banco | `repository/postgres` | Lease + token de cerca | Dono antigo não grava | ✅ |
| Recuperação de queda | Não duplicar efeitos | `session_rules/recovery.py` | Sessão | `internal/agent` | Registro estruturado | Efeito desconhecido não é repetido | ✅ |
| Steer e interrupção | Redirecionar e parar | `agent/interrupt_control.py` | — | `internal/agent` | Entrada durável por run | Steer entra após resultado; cancelar para a ferramenta | ✅ |
| Streaming | Entregar em tempo real | `agent/stream_delivery.py` | Provedor | `transport/http` (SSE) | Eventos tipados | Reconexão por `seq` | ✅ |

## Ferramentas e segurança

| Componente original | Responsabilidade | Arquivos de origem | Dependências | Equivalente em Go | Estratégia | Critérios de aceitação | Status |
|---|---|---|---|---|---|---|---|
| Registro | Descobrir ferramentas | `tools/registry.py`, `tools/toolsets.py` | — | `internal/tools` | Composição explícita | Duplicata e schema inválido falham na inicialização | ✅ |
| Executor | Rodar com controle | `agent/tool_executor.py`, `tools/calls.py` | Aprovação | `internal/tools` | Pipeline único | Timeout, panic, cancelamento, auditoria | ✅ |
| Aprovações | Pedir confirmação | `approval/gate.py` | Sessão | `internal/permissions` | Estado durável, não thread bloqueada | Vale só para os argumentos exatos; expira | ✅ |
| Comandos perigosos | Bloquear ou perguntar | `approval/detection/` | — | `internal/tools/terminal` | Árvore sintática | Bloqueio fixo resiste a aspas, wrappers e substituição | ✅ |
| Arquivos | Ler, gravar, buscar, aplicar patch | `tools/builtin/files/` | — | `internal/tools/filesystem` | `os.Root` | Não escapa da raiz, nem por link | ✅ |
| Terminal | Executar comandos | `tools/terminal_tool.py`, `terminal_backends/` | Aprovação | `internal/tools/terminal` | Só backend local | Ambiente limpo; mata o grupo | ✅ |
| Processos em segundo plano | Comandos longos | `terminal_backends/process_registry.py` | Terminal | `internal/tools/terminal` | Grupo de processos com registro em disco | Listar, ler, escrever e parar; sobra é encerrada | ✅ |
| Web: ler uma página | Extrair texto | `tools/web_tools*.py`, `utils/url_safety.py` | — | `internal/tools/web` | HTTP direto, sem serviço externo | SSRF bloqueado, inclusive em redirect | ✅ |
| Web: buscar | Pesquisar na internet | `tools/web_tools*.py` | Provedor de busca | `internal/tools/web` | SearXNG, Brave ou Tavily | Setup sobe o SearXNG e testa uma busca. Brave e Tavily só contra o formato documentado | ✅ |
| Navegador | Navegar e clicar | `browser/`, `tools/browser_*` | Chromium | `internal/tools/browser` | chromedp | Abre, extrai, clica e digita em Chromium real; não alcança a rede privada | ✅ |
| Injeção | Detectar e delimitar | `approval/threat_patterns.py`, `agent/tool_dispatch_helpers.py` | — | `internal/security` | Porte dos padrões | Delimitador forjado não escapa | ✅ |
| Redação | Ocultar segredos | `agent/redact.py` | — | `internal/security` | Porte reduzido | Formatos conhecidos mascarados | ✅ |
| MCP | Ferramentas de terceiros | `tools/mcp/` | — | `internal/connections` | SDK oficial de Go; duas ferramentas fixas | HTTP, programa local e login OAuth contra servidores reais do SDK | ✅ |
| Execução de código | Python com RPC | `tools/code_execution_tool.py` | Sandbox | `internal/tools/code` | Docker ou bubblewrap | Sem rede, sem arquivos do host, com limites; ferramentas pelas mesmas regras | ✅ |
| Visão, imagem e fala | Multimodal | `tools/vision_tools.py`, `speech/` | Provedores | `internal/tools/media` | Provedor por configuração; voz do sistema sem serviço | Visão com modelo real e voz real; criação de imagem só contra o formato documentado | ✅ |
| Ouvir | Falar com o agente | `hermes_cli/voice.py`, `speech/` | Microfone, serviço de transcrição | `internal/tools/media`, `cmd/jarvis/microphone.go` | Captura do sistema, fim da fala achado aqui, transcrição por serviço | Conversa inteira com microfone virtual no Linux, e a captura do Windows no Wine; **falta a ElevenLabs real, um microfone físico e um Mac** | 🟡 |
| Vídeo, música, voz ao vivo pelo servidor | Multimodal | `tools/video_generation_tool.py`, `speech/` | Provedores | — | — | — | ⏸ |

## Memória e autonomia

| Componente original | Responsabilidade | Arquivos de origem | Dependências | Equivalente em Go | Estratégia | Critérios de aceitação | Status |
|---|---|---|---|---|---|---|---|
| Memória curada | Fatos no prompt | `tools/memory_tool*.py` | Arquivos | `internal/memory` | PostgreSQL + procedência | Lote atômico; orçamento; recusa credencial | ✅ |
| Memória semântica | Busca por significado | plugins externos | — | `internal/memory` + pgvector | Novo | Funciona sem pgvector (só texto) | ✅ |
| Busca em sessões | Recordar conversas | `tools/session_search_tool.py` | FTS5 | `internal/memory` | FTS do PostgreSQL | Nunca devolve conversa de outro usuário | ✅ |
| Revisão em segundo plano | Aprender após o turno | `agent/background_review.py` | Memória, skills | — | Tarefa `memory.review` | — | ⏸ |
| Skills | Conhecimento reutilizável | `tools/skills_tool.py`, `skills/` | — | `internal/skills` | Mesmo formato `SKILL.md` | Lê as skills do Hermes sem alteração (181 dos 185 `SKILL.md`; o resto é de outro sistema ou não tem metadados) | ✅ |
| Criação de skills | Agente propõe | `tools/skill_manager_tool.py`, `tools/skills_guard.py` | Skills | `internal/skills` | Versão + revisão obrigatória | Proposta não é carregável antes de aprovada | ✅ |
| Skills de fábrica | Vêm com a instalação | `skills/` | Skills | `internal/skills/bundled` | 18, em português, dentro do binário; `jarvis update` atualiza, e a versão do usuário vale no lugar | Todas abrem, só citam ferramentas e skills que existem, e aceitam edição | 🟡 as outras do Hermes entram por `JARVIS_SKILL_DIRS`; as de jailbreak e invasão ficaram fora de propósito |
| Curador e hub | Manutenção e distribuição | `agent/curator.py`, `tools/skills_hub*.py` | Skills | — | — | — | ⏸ |
| Subagentes | Delegar | `agent/subagents/` | Loop | `internal/subagents` | Sessão filha + `errgroup` | Permissão ≤ pai; cancelamento propaga | ✅ |
| Agendamentos | Rodar no tempo | `cron/` | Loop | `internal/scheduler` | Avança antes de disparar | Um disparo por slot com vários workers | ✅ |
| Quadro kanban | Dividir trabalho longo, com dependências e revisão | `tools/kanban_tools.py`, `hermes_cli/kanban_db*.py` | Banco, fila | `internal/board` | Trava por usuário, worker por cartão | Cartão com duas rodadas de revisão, worker que falha, cancelamento no meio | ✅ |
| Fila de trabalho | Tarefas duráveis | `hermes_cli/kanban_db*.py` | Banco | `internal/tasks` | `SKIP LOCKED` + lease | Worker morto: tarefa recuperada | ✅ |
| Cópia de segurança | Não perder o que ele sabe | `hermes_cli/backup.py` | Banco | `internal/repository/postgres`, `internal/tasks` | Uma por dia, de um instante só; sete dias | Volta em outro banco, de um PC para o servidor; cópia estragada não muda nada; esquecer apaga também dela | ✅ |
| Parada de emergência | Pausar trabalho novo | `agent/estop.py` | — | `internal/tasks` | Chave no banco | Worker não pega tarefa nova | ✅ |

## Integrações

| Componente original | Responsabilidade | Arquivos de origem | Dependências | Equivalente em Go | Estratégia | Critérios de aceitação | Status |
|---|---|---|---|---|---|---|---|
| API de runs | Execução por HTTP | `gateway/platforms/api_server*.py` | Loop | `transport/http` | Contrato próprio, `/v1/runs` | Idempotência, eventos, aprovação, steer, cancelar | ✅ |
| CLI | Uso no terminal | `cli.py`, `hermes_cli/` | API | `cmd/jarvis` | Conversa com streaming, markdown, fila de mensagens, menus e aprovação; roda o agente em si mesmo ou usa um servidor; instalador de um comando | `jarvis` abre a conversa, `jarvis PEDIDO` manda direto, `jarvis setup` configura | ✅ |
| Função na Vercel | API sem servidor | não existe | Neon | `api/index.go`, `vercel.json` | Mesmo handler, runs em fatias | Handler testado localmente; **deploy real pendente** | 🟡 |
| Gateway de chat | Telegram, Slack e outros | `gateway/`, `plugins/platforms/` | API | — | Um adaptador por vez | — | ⏸ |
| Dispositivos | Automação física | não existe no núcleo | — | `internal/devices`, `internal/gateway`, `cmd/gateway` | Novo | Resultado observado, não envio. Provado com aparelhos HTTP e TCP simulados na rede local; **hardware real pendente** | 🟡 |
| ESP32 | Relés e PC sem outro computador na casa | não existe no núcleo | — | `firmware/esp32`, `internal/esp32` | Novo, em C com ESP-IDF; o comando `jarvis` grava e configura | Provado no emulador da Espressif, não em placa real | 🟡 |
| MQTT, infravermelho | Aparelhos específicos | não existe no núcleo | — | drivers de `internal/gateway` | Contrato HTTP pronto | — | ⏸ |
| ACP | Editores | `acp_adapter/` | Loop | — | — | — | ⏸ |
| Desktop, TUI, dashboard | Interfaces | `apps/`, `ui-tui/`, `web/` | — | — | — | — | 🚫 |
| Atualizador, cobrança, portal | Produto da Nous | `hermes_cli/update_cmd*`, `agent/billing_*` | — | — | — | — | 🚫 |
| Trajetórias e avaliação | Pesquisa | `batch_runner.py`, `evals/` | — | — | — | — | 🚫 |

## Ferramenta por ferramenta

As 41 ferramentas de `_HERMES_CORE_TOOLS` (`tools/toolsets.py`, commit `b0f071dd`): 38 têm equivalente, 1 tem
equivalente parcial e 2 não têm.

| Hermes | Jarvis | Situação |
|---|---|---|
| `read_file`, `write_file`, `patch`, `search_files` | `fs.read`, `fs.write`, `fs.patch`, `fs.search` | ✅ |
| `terminal`, `process_manage` | `terminal.run`, `process.manage` | ✅ só no próprio computador ou contêiner; segundo plano só em Linux e macOS |
| `clarify` | `user.ask` | ✅ a pergunta pausa o run e sobrevive a um reinício |
| `web_extract` | `web.fetch` | ✅ |
| `memory`, `session_search`, `todo_list` | `memory.manage` e `memory.search`, `session.search`, `todo.update` | ✅ |
| `skills_list`, `skill_view` | `skill.list`, `skill.view` | ✅ |
| `delegate_task`, `cronjob_manage` | `agent.delegate`, `schedule.manage` | ✅ |
| `skill_manage` | `skill.propose` | 🟡 o agente só propõe; quem lê, ativa e edita é o usuário, com `jarvis skill` |
| `browser_exec` | `browser.navigate`, `browser.extract`, `browser.click`, `browser.type`, `browser.script` | ✅ o código livre é JavaScript na página, com aprovação; com `code.run` se junta a Python |
| `web_search` | `web.search` | ✅ SearXNG, Brave ou Tavily |
| `execute_code` | `code.run` | ✅ sempre em sandbox; cada execução começa do zero |
| `vision_analyze`, `image_generate`, `text_to_speech` | `vision.analyze`, `image.generate`, `speech.synthesize` | ✅ no navegador, `browser.look` |
| `computer_use` (controlar a tela) | `screen.look`, `screen.act`, `screen.open` | 🟡 só no Windows; falta macOS e Linux |
| `browser_cdp`, `browser_dialog`, `browser_vault` | `browser.cdp`, `browser.dialog`, `browser.login` | ✅ comandos do DevTools de uma lista fechada; o cofre guarda logins e códigos, não cartões nem endereços |
| `manage_connections` | `connection.tools`, `connection.call` | 🟡 o agente procura e usa; quem conecta é o usuário, com `jarvis connection`. Os conectores hospedados pela Nous dependem da conta deles |
| 14 ferramentas `kanban_*` | 14 ferramentas `board.*` | ✅ um quadro por usuário; quem trabalha nos cartões é um agente em segundo plano, sem perfis nem worktrees |

Só no Jarvis: `fs.list`, `tool_output.read` e as de dispositivos (`computer.*`, `device.*`). As ferramentas que
os clientes e plugins do Hermes acrescentam (desktop, plataformas de chat, vídeo) não estão na conta.
