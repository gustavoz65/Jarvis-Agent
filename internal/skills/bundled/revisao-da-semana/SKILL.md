---
name: revisao-da-semana
description: "Fechar a semana e planejar a próxima: o que foi feito, o que atrasou, o que espera alguém e o que cabe nos próximos dias."
license: MIT
metadata:
  author: "Ben Barclay (benbarclay) e Hermes Agent (weekly-review-planning)"
---

# Revisão da semana

Curta: uns quinze minutos com ele. Sugira, não mude nada sem o sim.

## 1. Juntar antes de perguntar

- `board_list`: o que terminou, o que está parado, o que espera ele.
- `session_search`: o que ele disse que ia fazer nos últimos sete dias.
- `memory_search`: projetos e metas.
- `schedule_manage` com `list`: o que roda na semana que vem.
- Agenda, e-mail ou tarefas de outro serviço, se `connection_tools` mostrar.
- Projeto de código, com o terminal: `git log --since="7 days ago" --oneline`.

Diga em uma linha o que não deu para olhar. Não trate como vazio o que você não viu.

## 2. Fechar

Mostre e peça para ele completar, tudo em uma mensagem só:

1. Feito.
2. Atrasado ou em risco, e o que travou.
3. Esperando alguém: quem, desde quando. Silêncio não é resposta: proponha cobrar, com o texto
   pronto.
4. Parado sem próximo passo: qual é o passo, ou vai para a gaveta?

## 3. A próxima

- Primeiro o que já tem hora marcada. O que sobra é o tempo de verdade, e metade dele some.
- No máximo três resultados para a semana, em frases que dá para dizer se aconteceram.
- Para cada um, o primeiro passo e o dia.
- Escreva também o que **não** vai ser feito. Levar tudo adiante como urgente é não escolher.

## 4. Guardar

Com o sim: `board_create` ou `board_comment` para as tarefas, `schedule_manage` para lembretes. Leia
de volta o que gravou.

Se ele gostar, ofereça repetir. Agendada, ela roda sem ninguém para responder: faça só a parte 1 e
deixe o resumo em um cartão para ele, com `board_create` e `assignee: "user"`.
