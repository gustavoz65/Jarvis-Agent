---
name: achar-a-causa
description: "Defeito, teste que falha, erro ou lentidão no código: achar a causa antes de mexer, com um comando que reproduz o problema."
license: MIT
metadata:
  author: "Hermes Agent (systematic-debugging), a partir de obra/superpowers"
---

# Achar a causa

Regra: nenhuma correção antes de saber a causa. Remendo no sintoma esconde o defeito e cria outro.
Vale também quando parece simples e quando há pressa: é aí que o chute mais atrai.

## 1. Um comando que mostra o defeito

Antes de ler código para montar teoria, consiga um comando que **falha por causa deste defeito** e
passa quando ele for corrigido. Ele precisa ser rápido, repetível e específico: "não quebrou" não
serve. Tente nesta ordem:

1. Um teste que falha, no ponto que alcança o defeito.
2. `curl` contra o servidor de desenvolvimento.
3. O programa com uma entrada fixa, comparando a saída com a esperada.
4. A página no navegador (`browser_navigate`, `browser_look`), olhando o que aparece.
5. Uma requisição ou evento gravado, repetido.
6. `git bisect run`, quando funcionava em uma versão conhecida.
7. Versão antiga contra nova, ou uma configuração contra outra.

Rode com `terminal_run`. Se o defeito aparece só às vezes, repita 100 vezes, em paralelo ou com
carga, até a taxa ficar alta o bastante para trabalhar. Se não conseguir reproduzir, junte mais
dados e diga isso; não adivinhe.

## 2. Evidência

- Leia a mensagem de erro e a pilha inteiras: arquivo, linha, código. Muitas vezes a resposta está
  ali.
- `fs_search` pelo texto do erro e por quem chama a função. `fs_read` no trecho certo.
- O que mudou: `git log --oneline -10`, `git diff`, `git log -p --follow -- arquivo`.
- Com várias partes (tela, API, banco), registre o que entra e o que sai de cada uma, rode uma vez e
  veja **onde** quebra. Só depois investigue essa parte.
- Um valor errado no fundo da pilha vem de cima: suba até quem o criou e corrija lá.

## 3. Reduzir e comparar

- Tire entradas, passos e configuração, um por vez, enquanto o comando continua falhando. O que
  sobra é o que importa.
- Ache no mesmo projeto algo parecido que funciona e liste todas as diferenças, até as que "não
  podem importar".

## 4. Hipóteses

- Escreva de 3 a 5, na ordem do mais provável e barato de testar. Cada uma prevê algo: "se for X,
  mudar Y faz Z".
- Mostre a lista ao usuário, se ele estiver presente: ele pode reordenar na hora.
- Teste a primeira com a menor mudança possível, uma variável por vez.
- Registro temporário leva uma marca única, como `[DEBUG-a4f2]`, para achar e apagar tudo depois.
- Falhou? Desfaça e passe para a próxima. Não empilhe correções.

## 5. Corrigir

1. Escreva o teste que reproduz o defeito e veja-o falhar (skill `teste-primeiro`).
2. Faça uma mudança só, na causa. Nada de "já que estou aqui".
3. Rode o teste novo, depois todos.
4. Procure com `fs_search` o mesmo erro em outros lugares e trate todos.

Três correções falharam: pare. O problema deve estar no desenho, não na linha. Explique o que cada
tentativa mostrou e converse com o usuário antes da quarta.

## Antes de dizer que está pronto

- [ ] O comando que falhava agora passa, e você viu os dois resultados.
- [ ] Sabe dizer a causa em uma frase, com arquivo e linha.
- [ ] Existe um teste que falharia sem a correção.
- [ ] Os outros testes passam e nenhum registro temporário ficou.
