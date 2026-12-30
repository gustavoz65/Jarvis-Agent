---
name: vigiar-noticias
description: "Acompanhar empresas, produtos ou um assunto de tempos em tempos e avisar só do que é novo e importa, com a fonte."
license: MIT
metadata:
  author: "Ben Barclay (benbarclay) e Hermes Agent (competitor-news-monitor)"
---

# Vigiar notícias

Para acompanhar, não para uma pergunta única (isso é `pesquisa-com-fontes`). Combina-se uma vez, com
o usuário presente; depois um agendamento repete sozinho.

## Combinar

1. **O quê**: nomes, sites, apelidos, região e língua. E o que **não** interessa.
2. **O que conta como importante**: preço, lançamento, falha de segurança, compra, mudança de lei.
   Peça um exemplo de notícia que valeria o aviso e um que não.
3. **De quanto em quanto tempo**, e se quer notícia de "nada novo".
4. **Fontes**, da mais forte para a mais fraca: site e blog oficial, página de preços, notas de
   versão, página de status, órgão público, imprensa séria. Vaga de emprego e boato são só pista.

Faça uma rodada agora, na frente dele: abra as fontes com `web_search` e `web_fetch` e mostre como
sairia o aviso. Acerte antes de agendar.

## Guardar e agendar

No agendamento ninguém está presente, e gravar arquivo pede aprovação. O quadro não pede: ele é a
memória da vigia.

1. `board_create` com `assignee: "user"` e título "Vigia: assunto". No texto: tudo o que foi
   combinado e a data de hoje como último corte.
2. `schedule_manage`, ação `create`, com um pedido completo, por exemplo:

> Abra a skill vigiar-noticias e faça uma rodada da vigia do cartão 12 do quadro.

Diga ao usuário que o aviso aparece em `jarvis board` e `/quadro`, que ainda não há aviso no
celular, e que o Jarvis precisa estar aberto na hora marcada ou rodando em um servidor (`jarvis
serve`).

## Cada rodada

1. `board_show` no cartão: o combinado, o último corte e o que já foi avisado.
2. Busque desde o último corte, com alguns dias de sobra: página demora a aparecer na busca.
3. Junte o que é o mesmo acontecimento. Dez matérias, um item.
4. Para cada item: é novo? passa no combinado? tem fonte forte? Separe o fato da sua leitura.
5. Tem algo: `board_create` com `assignee: "user"`, `priority: 5` e título com a notícia. No texto:
   o que mudou, quando, por que importa, quão certo é, endereços. Não tem: não crie nada.
6. `board_comment` no cartão da vigia: data desta rodada, o que foi avisado e as fontes que
   falharam. Fonte que não abriu é "não sei", não "nada novo": o corte dela não avança.

Mudar ou parar: `schedule_manage` com `list`, `pause` ou `delete`. O cartão ele guarda com `jarvis
board 12 arquivar`.
