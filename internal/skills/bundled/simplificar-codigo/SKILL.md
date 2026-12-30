---
name: simplificar-codigo
description: "Limpar mudanças que já funcionam: tirar repetição, complexidade, desperdício e remendo, sem mudar o que o código faz."
license: MIT
metadata:
  author: "Hermes Agent (simplify-code)"
---

# Simplificar código

Para código que **já funciona**. Não é caça a defeitos (isso é `revisar-codigo`): se aparecer um,
avise à parte. Só quando o usuário pedir.

Ele pode limitar: "só desempenho", "só mostra, não muda nada", "só o último commit". Respeite.

## 1. O que olhar

```bash
git diff                 # padrão: o que ainda não foi para commit
git diff --staged        # "o que está preparado"
git diff HEAD~1          # "o último commit"
git diff main...HEAD     # "esta branch"
```

Sem diferença, use os arquivos que ele citou. Sem nada, diga e pare.

## 2. Quatro olhares

Em diferença pequena, faça os quatro você mesmo, um de cada vez. Em grande, mande cada um a um
subagente com `agent_delegate`, com a diferença inteira e o caminho do projeto. No resumo, diga qual
dos dois foi.

1. **Reuso.** O projeto já tem isso? Procure com `fs_search` funções, constantes e tipos antes de
   aceitar uma nova. Só vale achado que aponta o arquivo e a linha do que já existe.
2. **Clareza.** Estado que dá para calcular; parâmetro pendurado; bloco copiado com uma palavra
   trocada; `if` dentro de `if` dentro de `if`; texto solto onde existe enum; comentário que repete
   o código; checagem do que já foi validado; `as any`.
3. **Desperdício.** Consulta ou chamada repetida; trabalho em série que poderia ir junto; arquivo
   inteiro lido para usar uma linha; checar se existe antes de usar, em vez de tratar o erro; lista
   ou cache que só cresce; erro engolido.
4. **Profundidade.** Caso especial em código genérico para agradar um chamador; sintoma tratado em
   um lugar e vivo nos irmãos; opção criada para fugir de um padrão ruim. Diga qual seria a correção
   de verdade.

Antes de propor apagar algo, rode `git blame` na linha: pode haver um motivo. Sem achar o motivo,
marque como dúvida.

Cada achado: `arquivo:linha → problema → o que custa → correção → seguro | cuidado | risco`. Se não
souber dizer o que custa, é implicância: descarte.

## 3. Aplicar

- **Seguro** (import sem uso, código comentado, função que só repassa): aplique.
- **Cuidado** (renomear local, achatar `if`, extrair função): um arquivo por vez, testes depois de
  cada um. Quebrou, desfaça aquele.
- **Risco** (nome público, rota, coluna, chave de configuração, concorrência, tratamento de erro):
  só mostre. Nome público é contrato, mesmo feio.

Em conflito entre dois achados, vale nesta ordem: estar certo, o que o usuário pediu, ser legível,
ser rápido.

Fique no que a mudança tocou. Isto não é licença para reescrever o módulo. Siga o estilo do projeto
(`AGENTS.md`, `CLAUDE.md`, configuração do linter).

## 4. Conferir e contar

Rode os testes do que tocou, o verificador de tipos e o linter. Depois liste o que mudou, o que
deixou de propósito e por quê, e os de risco para ele decidir.
