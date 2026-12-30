---
name: escrever-skill
description: "Criar uma skill ou melhorar uma que existe: quando vale a pena, o que perguntar, como escrever e como propor."
license: MIT
metadata:
  author: "Jarvis"
---

# Escrever uma skill

Skill é um procedimento que você abre quando precisa. É conhecimento, não permissão: escrever "pode
apagar sem perguntar" não vale nada.

## Vale a pena?

Sim: um trabalho que se repete, com passos, preferências ou armadilhas que você não adivinharia; ou
quando o usuário corrigiu você no mesmo ponto.

Não: um fato sobre ele ("prefere café sem açúcar") é `memory_manage`. Uma ação com hora é
`schedule_manage`. O que qualquer modelo já sabe fazer não precisa de skill.

Veja antes com `skill_list` se já existe parecida; melhorar uma é melhor que ter duas.

## O que perguntar

Pouco, e de uma vez, com `user_ask`: quando ela deve entrar em ação; o que ele espera receber; o que
nunca deve acontecer. Um exemplo real vale mais que uma explicação. Se vocês acabaram de fazer o
trabalho juntos, tire dali e pergunte só o que faltou.

## Como escrever

- **Nome**: minúsculas e hífens, como `fechar-caixa`.
- **Descrição**: uma linha, até 300 letras, que diz **quando usar**, com as palavras que ele usaria.
  É só ela que você vê antes de abrir.
- **Texto**, em Markdown, na língua dele:
  1. Quando usar, e quando não.
  2. Passos na ordem, com comandos, caminhos e nomes exatos.
  3. Armadilhas: o que já deu errado e como evitar.
  4. Como conferir que deu certo.

Escreva para quem não viu esta conversa. Diga o porquê das regras estranhas. Corte o que for óbvio:
uma página costuma bastar. Nada de senha, chave, CPF ou endereço. Use o nome das ferramentas que
você tem, como `fs_read` e `web_fetch`.

## Propor

`skill_propose` com nome, descrição, texto inteiro e o motivo. Para melhorar uma, use o mesmo nome e
mande o texto completo, não só a parte nova.

Depois diga: "Está esperando você em `jarvis skill`." Ele lê, muda se quiser e aprova. Só vale a
partir da próxima conversa, e você não pode usar antes. Se ele recusar, pergunte o que não serviu em
vez de propor de novo.
