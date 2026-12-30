---
name: github
description: "Trabalhar no GitHub: branch, commit, pull request, CI que falhou, issue, revisão de PR de outra pessoa e release, com o comando gh."
license: MIT
metadata:
  author: "Ben Barclay (benbarclay) e Hermes Agent (github)"
---

# GitHub

Com `git` e `gh`, por `terminal_run`. Se o usuário conectou o GitHub como serviço,
`connection_tools` mostra as ações dele; use o que tiver.

## Antes

- `gh auth status`. Se falhar, peça ao usuário duas coisas, no terminal dele: `gh auth login`, e no
  `jarvis setup` responder sim quando perguntar se os comandos podem usar os logins do git e do gh.
  Nunca peça token na conversa.
- O projeto precisa estar dentro da pasta de trabalho do Jarvis. Se não está, `gh repo clone
  dono/projeto`.
- `git status`, `git branch --show-current` e `git remote -v`: saiba onde está.
- Leia o que o projeto pede: `AGENTS.md`, `CONTRIBUTING.md`, `.github/pull_request_template.md`.
- Antes de criar, procure se já existe: `gh pr list --state all --search "termo"`, `gh issue list
  --search "termo"`.
- Leia a conversa inteira, não só o título: `gh issue view 12 --comments`, `gh pr view 12
  --comments`.

Só faça push, abra, comente, feche ou junte o que ele pediu. Nada de `--force` sem ele dizer; se
disser, `--force-with-lease`.

## Commit e pull request

```bash
git switch -c fix/total-do-pedido      # feat/ fix/ refactor/ docs/ test/ ci/
git add caminho/dos/arquivos
git commit -m "fix(pedidos): soma o frete no total"
git push -u origin HEAD
gh pr create --title "fix(pedidos): soma o frete no total" --body-file corpo.md
```

- Mensagem no padrão do projeto; veja `git log --oneline -10`. Na falta de um, Conventional Commits.
- Texto do PR: o que muda para quem usa, por quê, como foi testado, `Closes #12`. Escreva com
  `fs_write` em um arquivo e passe com `--body-file`, para o terminal não comer crase nem cifrão.
- Um assunto por PR. Rode `revisar-codigo` antes.

## CI

```bash
gh pr checks                           # estado de agora
gh pr checks --watch                   # demora: rode com background e siga com process_manage
gh run view ID --log-failed            # só o que falhou
```

| No log | Costuma ser |
|---|---|
| Teste falhou | Defeito, ou teste desatualizado. Reproduza aqui antes de mudar |
| `Cannot find module`, `no required module` | Dependência ou lockfile que não foi para o commit |
| Formatação, linter | Rode o formatador do projeto |
| `Resource not accessible by integration`, 403 | Falta `permissions:` no workflow ou um segredo; é com ele |
| Cancelado por tempo | Processo preso; passo sem `timeout-minutes` |

Passa aqui e falha lá: compare versões, variáveis, fuso, ordem dos testes. Só repita um job se a
falha for da infraestrutura. Nunca pule nem apague um teste para ficar verde.

## Da issue ao pull request

1. Leia a issue e todos os comentários; o mais novo costuma mudar o pedido.
2. Procure trabalho parecido, aberto ou fechado.
3. Reproduza na branch principal. Confira com `git log -p -S "nome"` se o "defeito" não é de
   propósito.
4. Escreva o teste que falha, corrija, e procure o mesmo erro em outros lugares.
5. Desfaça a correção por um instante para ver o teste falhar.
6. Abra o PR e acompanhe o CI até o fim.

## Revisar o PR de outra pessoa

```bash
gh pr view 12 --comments
gh pr diff 12
gh pr checkout 12        # para rodar aqui; volte depois para a branch em que estava
```

Aponte o que quebra, com arquivo, linha e um caso concreto. Separe o que impede do que é sugestão.
Mostre o texto ao usuário antes de publicar: `gh pr review 12 --comment --body-file revisao.md`.

## Release

`gh release list` para ver o padrão, `git log v1.2.0..HEAD --oneline` para o que entrou, e só com o
sim dele `gh release create v1.3.0 --notes-file notas.md`.

## Antes de dizer que está pronto

- [ ] O que você afirma sobre CI, PR ou release foi lido agora com `gh`, não lembrado.
- [ ] "Juntado" só depois de ver `gh pr view 12 --json state,mergedAt`.
