---
name: teste-primeiro
description: "Criar função nova, corrigir defeito ou mudar comportamento em código que tem testes: escrever o teste antes e vê-lo falhar (TDD)."
license: MIT
metadata:
  author: "Hermes Agent (test-driven-development), a partir de obra/superpowers"
---

# Teste primeiro

Escreva o teste, veja falhar, escreva o mínimo para passar. Um teste que você nunca viu falhar não
prova nada: pode estar testando a coisa errada.

Fora disto, com o acordo do usuário: protótipo descartável, código gerado, arquivo de configuração.

## O ciclo

**Vermelho.** Um teste pequeno, de um comportamento só. O nome diz o comportamento ("tenta de novo
três vezes"), não a implementação. Se o nome tem "e", são dois testes. Use o código de verdade;
imitação (mock) só para o que é externo ou caro, e nunca no lugar do que está sendo testado.

**Veja falhar.** Rode só ele:

```bash
go test ./pacote -run TestNome -v        # Go
npx vitest run arquivo.test.ts -t "nome" # TypeScript, com Vitest
npx jest arquivo.test.ts -t "nome"       # TypeScript, com Jest
pytest tests/test_x.py::test_nome -v     # Python
```

Ele precisa falhar **pela razão esperada**: a função não existe ou devolve outra coisa. Erro de
digitação não conta. Se passou de primeira, está testando o que já existia: conserte o teste.

**Verde.** O código mais simples que passa. Sem opção extra, sem refatorar o vizinho.

**Veja passar.** O teste novo, depois todos. Se um antigo quebrou, corrija agora. Conserte o código,
não o teste, a não ser que o comportamento tenha mesmo mudado de propósito.

**Limpe.** Com tudo verde: tire repetição, melhore nomes. Se quebrar, desfaça e vá em passos
menores.

## Uma fatia por vez

Não escreva dez testes e depois dez implementações: você testaria um desenho que ainda não conhece.
Um teste, um pedaço de código, e o próximo teste já usa o que você aprendeu.

## O que testar

- O caminho normal, o limite (vazio, zero, um, o máximo) e o erro.
- O que se vê por fora, não a chamada interna: refatorar não deveria quebrar o teste.
- Para defeito: primeiro o teste que o reproduz. Sem a correção ele falha; com ela, passa.
- Difícil de testar costuma ser difícil de usar. Escute isso e melhore o desenho.

## Quando o código já foi escrito antes

Diga isso com clareza. Se for seu e pequeno, recomece pelo teste. Se for do usuário, não apague:
escreva o teste, quebre o código de propósito para ver o teste falhar, e restaure.

## Antes de dizer que está pronto

- [ ] Cada comportamento novo tem teste, e você viu cada um falhar.
- [ ] Todos os testes passam, sem erro nem aviso na saída.
- [ ] Limites e erros estão cobertos.
