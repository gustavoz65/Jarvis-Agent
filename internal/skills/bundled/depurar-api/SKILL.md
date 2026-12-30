---
name: depurar-api
description: "API REST, GraphQL ou webhook com erro (401, 403, 422, 429, 500, CORS, timeout), ou que funciona no Postman e não no código."
license: MIT
metadata:
  author: "eren-karakus0 (rest-graphql-debug, Hermes Agent)"
---

# Depurar API

Ache a camada que falha antes de mexer. Um 200 pode trazer dado errado; um 500 pode ser uma letra na
chave. Siga a ordem e não pule nenhuma.

## 1. Chega lá?

```bash
curl -sS -o /dev/null --connect-timeout 5 -w 'status:%{http_code} dns:%{time_namelookup} conecta:%{time_connect} tls:%{time_appconnect} 1o-byte:%{time_starttransfer} total:%{time_total}\n' https://api.exemplo.com/health
```

Conectar demora: rede, firewall, VPN. Conecta rápido e o primeiro byte demora: o servidor é lento.
Certificado recusado: veja a validade e o nome; não resolva desligando a verificação.

## 2. Quem sou eu?

A chave nunca aparece no comando, no log ou na resposta, e as variáveis do usuário não chegam aos
seus comandos. Teste por um script pequeno, que lê a chave como o projeto lê e mostra só o
resultado:

```js
// teste.mjs, rodado com: node --env-file=.env.local teste.mjs
const chave = process.env.API_TOKEN
const r = await fetch("https://api.exemplo.com/me", { headers: { Authorization: `Bearer ${chave}` } })
console.log(r.status, r.headers.get("content-type"), (await r.text()).slice(0, 500))
```

Ou entregue o comando pronto para ele rodar no terminal dele, com a chave na variável dele.

- Existe e não venceu? É do ambiente certo? Chave de teste em produção é um clássico.
- O esquema é o certo: `Bearer`, `Basic`, `X-Api-Key`?
- Espaço ou quebra de linha no fim da variável.

## 3. O que mandei?

- `Content-Type` combina com o corpo? JSON com `JSON.stringify`; formulário com `FormData`, sem
  escrever o cabeçalho à mão.
- Método, barra no fim, versão no caminho, parâmetro com `encodeURIComponent`.
- Nome e tipo dos campos conforme a documentação, lida com `web_fetch`.

## 4. O que voltou?

Olhe o status e o `content-type` antes de ler como JSON: página de erro em HTML é comum. No `fetch`,
404 e 500 **não** caem no `catch`: confira `res.ok`. No GraphQL o erro vem com status 200: olhe
sempre `errors`.

## 5. Faz sentido?

O registro é o pedido? Datas em qual fuso? Veio tudo, ou só a primeira página (`next_cursor`,
`total`)?

## Pelo status

| Status | Verifique |
|---|---|
| 400, 415 | JSON malformado; `Content-Type` |
| 401 | Cabeçalho ausente, chave vencida, esquema errado |
| 403 | Falta permissão na chave; registro de outro; IP bloqueado; token CSRF |
| 404 | Caminho, versão, ambiente; ou existe e escondem de você |
| 409 | Já existe; versão antiga do registro |
| 422 | O corpo diz qual campo |
| 429 | `Retry-After`; espere cada vez mais, com um pouco de sorteio |
| 500 | Defeito deles, ou uma entrada que não esperavam. Guarde o ID da requisição |
| 502, 503, 504 | Serviço de trás fora ou lento; tente depois |

**CORS** é o navegador que bloqueia, não a API: por isso funciona no Postman. A correção é no
servidor (`Access-Control-Allow-Origin` com a origem certa, e responder ao `OPTIONS`), ou chamar a
API pelo seu próprio servidor, como uma rota do Next.js. Essa segunda também esconde a chave.

**Funciona no Postman e não no código:** `curl -v` igual ao Postman; depois faça o código bater em
`https://httpbin.org/anything` **sem a chave e com dado inventado**, e compare o que cada um mandou.

**Webhook:** responda 200 logo e trabalhe depois. Confira a assinatura sobre o corpo cru, antes de
virar JSON. O mesmo evento chega duas vezes: guarde o ID e ignore a repetição.

**Repetir sem duplicar:** em `POST` que cria ou cobra, mande `Idempotency-Key`. Sem ela, depois de
um timeout consulte antes de mandar de novo.

## No código

- Tempo limite em toda chamada: `AbortSignal.timeout(10_000)` no `fetch`, `context.WithTimeout` no
  Go.
- Valide a resposta na entrada (Zod, struct) em vez de confiar no tipo.
- Repita só o que é seguro repetir: 429, 502, 503, 504 e queda de rede, com limite.

## Resultado

```
Pedido:  POST /v1/users → 422   (ID req_abc123)
Causa:   falta o campo email; a validação recusa antes de gravar
Repetir: curl … (chave trocada por <CHAVE>)
Correção: src/lib/api.ts:42, enviar email; teste em src/lib/api.test.ts
```

Depois da causa, corrija com `teste-primeiro`.
