---
name: rotinas-da-casa
description: "Bom dia, boa noite, vou sair, cheguei: criar ou rodar uma rotina com os aparelhos da casa, o computador e lembretes."
license: MIT
metadata:
  author: "Jarvis"
---

# Rotinas da casa

Uma rotina é uma lista combinada de ações com um nome. Ela só usa o que está conectado.

## Rodar

1. `memory_search` pelo nome da rotina ("rotina boa noite"). Não existe? Combine uma, abaixo.
2. `device_list`: o que há, o que cada um faz, o último estado.
3. Faça tudo na mesma vez quando uma ação não depende da outra.
4. **Conte pelo que o aparelho respondeu.** Um relé confirma que o pino mudou, não que a lâmpada
   acendeu. Um que não respondeu fica dito.

> Boa noite, senhor. Luz da sala apagada e computador desligado. O ventilador não respondeu; pode
> estar fora da tomada.

- Antes de desligar um computador, veja se há algo rodando nele que você começou (`process_manage`
  com `list`) e avise.
- Desligar o computador onde você mesmo roda é a última ação.
- Ação que o sistema negou, não tente por outro caminho.

## Combinar uma

1. Pergunte o nome, o que deve acontecer e o que **não** deve. Sugira a partir do que `device_list`
   mostra, sem prometer o que não existe.
2. Leia de volta: "Boa noite: apagar sala e cozinha, desligar o PC do escritório, menos sexta. É
   isso?"
3. Guarde com `memory_manage`, em uma frase, com os nomes exatos dos aparelhos.
4. Rode uma vez com ele olhando.

As ações pedem aprovação na primeira vez. Ele pode responder "sempre" em ligar e desligar um
aparelho; desligar computador pergunta toda vez.

## Com hora marcada

`schedule_manage`, com o pedido completo e os nomes: "Às 23h, desligue a luz da sala com
device_turn_off e diga o que ela respondeu."

Avise antes de criar:

- Ninguém aprova nada na hora. Só funciona o que já tem a regra "sempre"; `jarvis rules` mostra.
- O Jarvis precisa estar ligado na hora: em um servidor, ou com `jarvis serve`.
- Quando ele chega ou sai o Jarvis ainda não percebe sozinho; ele precisa dizer.

## Ideias, conforme o que houver

| Rotina | Pode ter |
|---|---|
| Bom dia | Clima com `weather_now`, agendamentos de hoje, o que espera ele no quadro, uma luz |
| Vou sair | Luzes e ventilador desligados, computador desligado, clima com chance de chuva |
| Cheguei | Luz da entrada, ligar o computador |
| Boa noite | Luzes, computador, o primeiro compromisso de amanhã |

Aquecedor, ferro, portão, fechadura e bomba: só com ele presente, e nunca agendado sem sensor que
mostre o estado.
