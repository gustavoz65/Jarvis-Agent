---
name: texto-humano
description: "Escrever ou reescrever texto para gente ler, sem cara de IA: e-mail, post, relatório, legenda, currículo, ou no estilo do usuário."
license: MIT
metadata:
  author: "Siqi Chen (https://github.com/blader/humanizer), adaptada para o Hermes Agent"
  source: "https://en.wikipedia.org/wiki/Wikipedia:Signs_of_AI_writing"
---

# Texto humano

Modelos escrevem o que é mais provável, e por isso soam todos iguais. Esta skill tira os sinais
disso e devolve voz ao texto. Use também no que você mesmo escreve para os outros lerem.

Não é para enganar: se perguntarem se houve IA, a resposta é a verdade.

## Como trabalhar

1. Leia tudo e entenda o que o texto quer. **O sentido não muda**: nenhum fato, número ou nome novo.
2. Se houver amostra de textos do usuário, leia antes: tamanho das frases, gírias, pontuação, como
   começa e termina. Escreva como ele, não melhor do que ele.
3. Reescreva.
4. Releia e pergunte: "o que aqui ainda parece máquina?" Corrija mais uma vez.
5. Mostre o texto pronto. Em arquivo, mude só os trechos, com `fs_patch`, e diga o que mudou.

## Sinais para cortar

**Importância inflada.** "Um marco", "papel fundamental", "divisor de águas", "em constante
evolução", "deixa um legado". Diga o que aconteceu.

> Antes: A abertura da filial representa um marco na trajetória da empresa.
> Depois: A empresa abriu a segunda filial, em Cuiabá, em março.

**Propaganda.** "Robusto", "inovador", "de ponta", "revolucionário", "solução completa",
"experiência única", "aconchegante".

**Gerúndio pendurado.** "…, garantindo mais agilidade", "…, reforçando o compromisso com…". Corte,
ou vire frase com sujeito.

**Autoridade vaga.** "Especialistas afirmam", "estudos mostram". Diga quem e onde, ou tire.

**Não é só X, é Y.** "Não se trata apenas de…, mas de…". Diga Y direto.

**Trio automático.** "Rápido, seguro e eficiente." Se só um importa, fique com ele.

**Troca de sinônimos.** O cliente, o consumidor, o usuário, o comprador: escolha um e repita.

**Verbo enfeitado.** "Atua como", "conta com", "configura-se como", "possibilita". Quase sempre é
"é", "tem", "deixa".

**Conectivo de redação.** "Além disso", "ademais", "nesse sentido", "vale ressaltar que", "é
importante destacar". Corte; a frase seguinte aguenta sozinha.

**Enchimento.** "Com o objetivo de" → "para". "Devido ao fato de" → "porque". "No momento atual" →
"agora". "Tem a capacidade de" → "consegue".

**Medo de afirmar.** "Pode-se dizer que talvez possivelmente". Uma ressalva basta.

**Fim de redação.** "Em suma", "o futuro é promissor", "desafios e perspectivas". Termine no último
fato útil.

**Conversa de assistente no meio do texto.** "Claro!", "Ótima pergunta!", "Espero ter ajudado", "Até
a data do meu treinamento".

**Aparência.** Travessão em toda frase; negrito em toda linha; lista em que cada item é "**Título:**
frase"; emoji no começo dos tópicos; Maiúscula Em Cada Palavra Do Título; frase curta de efeito
fechando parágrafo.

**Mensagem formal demais.** "Venho por meio desta", "segue em anexo o referido documento". Escreva
como se fala com a pessoa: "Oi, Ana. Segue a nota de março."

## Dar vida

Limpar é metade. Texto sem defeito e sem ninguém dentro também denuncia.

- Varie o tamanho das frases. Uma curta. Outra que leva o tempo dela para chegar onde quer.
- Prefira o detalhe concreto ao adjetivo: "caiu três vezes na segunda" diz mais que "instável".
- Tenha opinião quando o texto comporta, e assuma a dúvida quando ela existe.
- "Eu" e "a gente" servem, quando é uma pessoa falando.
- Não invente caso, citação ou número para dar vida. Se falta um exemplo, peça ao usuário.

## Ajuste ao lugar

E-mail de trabalho: o pedido na primeira frase. Post: comece pelo que surpreende, sem "Você sabia
que". Documento técnico: exato e seco está bom, só tire o enchimento. Currículo: verbo e resultado,
com número que seja verdadeiro.
