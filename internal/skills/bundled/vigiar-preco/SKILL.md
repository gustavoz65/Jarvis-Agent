---
name: vigiar-preco
description: "Acompanhar o preço ou o estoque de um produto, passagem, hotel ou anúncio e avisar quando chegar no valor combinado."
license: MIT
metadata:
  author: "Ben Barclay (benbarclay) e Hermes Agent (product-price-monitor)"
---

# Vigiar preço

"Quanto custa agora" é só `web_search` e `web_fetch`. Esta skill é para avisar **depois**.

## Combinar

1. **O item exato**: endereço da página, modelo, cor, tamanho, voltagem, novo ou usado, vendedor; em
   viagem, datas, pessoas, bagagem, tipo de quarto. Duas versões não podem se confundir.
2. **O gatilho**: valor máximo, em qual moeda, com ou sem frete e taxas, à vista ou parcelado, e se
   precisa ter estoque.
3. **De quanto em quanto tempo.** Uma ou duas vezes por dia bastam quase sempre; insistir faz o site
   bloquear.

Leia o preço agora, com `web_fetch`, ou com `browser_navigate` se a página monta o preço com script.
**Se não conseguiu ler agora, não agende**: diga isso e tente outra loja ou um comparador.

## Guardar e agendar

No agendamento ninguém está presente, e gravar arquivo pede aprovação. O quadro não pede: ele é a
memória da vigia.

1. `board_create` com `assignee: "user"` e título "Preço: item". No texto: item, gatilho, endereço e
   a leitura de hoje, com data e hora.
2. `schedule_manage`, ação `create`, por exemplo:

> Abra a skill vigiar-preco e faça uma rodada da vigia do cartão 7 do quadro.

Diga ao usuário que o aviso aparece em `jarvis board` e `/quadro`, que ainda não há aviso no
celular, e que o Jarvis precisa estar aberto na hora marcada ou rodando em um servidor (`jarvis
serve`).

## Cada rodada

1. `board_show` no cartão: item, gatilho, última leitura boa e último aviso.
2. Leia a página e confira que é **o mesmo item e o mesmo vendedor**. Separe preço, frete, taxas e
   total, e se tem estoque. Página de erro, bloqueio ou captcha é "não sei": anote e termine, sem
   trocar a última leitura boa.
3. Bateu no gatilho e ainda não foi avisado por este preço: `board_create` com `assignee: "user"`,
   `priority: 5` e título "Baixou: item por R$ 3.299". No texto: total e do que é feito, loja,
   estoque, hora da leitura, endereço, e o que ficou em dúvida.
4. `board_comment` no cartão da vigia só quando o preço mudou, avisou ou falhou.

Mesmo preço de novo não é outro aviso; mais baixo ainda, é. Nunca compre nem reserve: quem decide é
o usuário. Preço lido não é preço garantido, e diga isso.

Comprou ou desistiu: `schedule_manage` com `delete`. O cartão ele guarda com `jarvis board 7
arquivar`.
