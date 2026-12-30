---
name: docker
description: "Contêineres, imagens, volumes, redes e Docker Compose: subir, achar por que caiu, liberar espaço e melhorar um Dockerfile."
license: MIT
metadata:
  author: "sprmn24 (docker-management, Hermes Agent)"
---

# Docker

Tudo por `terminal_run`, sem `-it`: não há terminal interativo. Comece por `docker version` e
`docker ps -a`.

## Dia a dia

```bash
docker compose up -d --build            # sobe, reconstruindo o que mudou
docker compose ps                       # estado e saúde
docker compose logs --tail 100 api      # sem -f, que não termina
docker compose exec -T api printenv NODE_ENV
docker compose run --rm -T api npm test
docker compose config -q                # confere o arquivo
docker inspect --format '{{.State.ExitCode}} {{.State.OOMKilled}} {{.State.Error}}' NOME
docker stats --no-stream
```

`docker compose config` sem `-q` e `docker inspect` inteiro mostram senhas de variáveis de ambiente.
Peça só o campo que precisa.

## Caiu ou não sobe

1. `docker ps -a`: código de saída. 0 terminou sozinho; 1 erro do programa; 137 morto, quase sempre
   por memória; 139 falha de segmento; 126 ou 127 comando sem permissão ou que não existe.
2. `docker logs --tail 100 NOME`.
3. `docker inspect` nos campos de estado, portas e montagens.
4. Para entrar no lugar do programa: `docker run --rm --entrypoint sh IMAGEM -c "ls -la /app"`.

| Sinal | Causa | O que fazer |
|---|---|---|
| Porta já em uso | Outro processo | `docker ps`, `ss -ltnp` ou `netstat -ano`; troque a porta de fora |
| Sobe e ninguém conecta | O programa escuta em `127.0.0.1` dentro do contêiner | Escute em `0.0.0.0`; confira `-p fora:dentro` |
| Um serviço não acha o outro | Usou `localhost` | O nome do serviço é o endereço: `db:5432` |
| Banco recusa no começo | Ainda não estava pronto | `healthcheck` nele e `depends_on: condition: service_healthy` |
| Permissão negada no volume | Usuário de dentro é outro | `--user`, ou o dono certo na pasta |
| Mudou o `.env` e nada | O contêiner é o antigo | `docker compose up -d`, não `restart` |
| Sem espaço | Imagens e cache | Abaixo |

## Espaço

Olhe antes: `docker system df -v`. Do mais seguro ao mais perigoso:

```bash
docker builder prune           # cache de construção
docker image prune             # imagens sem nome
docker container prune         # contêineres parados: confira a lista antes
docker image prune -a          # toda imagem sem contêiner; baixa de novo depois
```

`docker volume prune`, `docker compose down -v` e `docker system prune --volumes` **apagam dados de
banco**. Só com o sim do usuário, com os volumes listados por nome e, se for banco, depois de um
`pg_dump` conferido.

## Dockerfile

- Duas etapas: uma constrói, a outra leva só o resultado.
- Dependências antes do código (`COPY package*.json` e `npm ci`, ou `go.mod` e `go mod download`),
  para o cache valer.
- Versão fixa na base, imagem pequena, `.dockerignore` com `node_modules`, `.git` e `.env`.
- `USER` que não seja root. Segredo nunca em `ARG`, `ENV` ou `COPY`: fica na imagem. Use
  `--mount=type=secret`.
- `CMD ["programa"]` com colchetes, para o sinal de parar chegar nele.

## Conferir

Subiu: `docker compose ps` saudável, `docker compose logs --tail 20` sem erro e uma requisição de
verdade na porta. Limpou: `docker system df` antes e depois.
