# 0011: Conexões MCP por duas ferramentas

**Situação:** aceito

## Contexto

O Model Context Protocol (MCP) é como serviços de terceiros oferecem ferramentas a um agente: Home Assistant,
GitHub, Notion. Um serviço só pode ter mais de cem. O Hermes registra cada uma como ferramenta do agente e, em
serviços que ele hospeda, usa um par "listar e chamar".

Registrar todas custa contexto em toda chamada ao modelo e faz a lista de ferramentas mudar quando um terceiro
muda. A lista de uma sessão fica fixa, para o prefixo do prompt continuar em cache.

## Decisão

- Duas ferramentas fixas: `connection.tools` procura o que existe e mostra os parâmetros de uma;
  `connection.call` a usa. O prompt só cita o nome das conexões.
- A lista de cada serviço é gravada quando o usuário conecta. O que o serviço acrescentar ou mudar depois não
  existe para o agente até `jarvis connection refresh`.
- Toda chamada pergunta antes. As exceções são as do usuário: confiar no que o serviço marca como leitura, e a
  regra "sempre" para uma ação de uma conexão. O que o serviço marca como destrutivo sempre pergunta.
- O login no navegador acontece no terminal do usuário. O servidor recebe só o resultado e o renova.
- Usamos o SDK oficial de Go, preso a `internal/connections`.

## Consequências

- Conectar um serviço grande não encarece as conversas que não o usam.
- O modelo faz uma chamada a mais, para ver os parâmetros. Um erro do serviço por argumento errado volta como
  texto e ele corrige.
- Os outros recursos do protocolo (prompts, resources, pedidos do serviço ao modelo ou ao usuário) ficam de fora.
