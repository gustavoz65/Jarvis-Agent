# ADR 0009: Repositório próprio

**Status:** aceito · 29/12/2026 · substitui o [ADR 0001](0001-modulo-go-em-subdiretorio.md)

## Contexto

O agente nasceu em `jarvis/`, dentro do [fork do Hermes](https://github.com/gustavoz65/hermes-agent). Ele não importa nada do Python e tem
testes, imagem e CI próprios.

## Decisão

O módulo passa a viver na raiz deste repositório, como `github.com/gustavoz65/jarvis-agent`. Os commits
vieram com autoria, datas e mensagens; só os caminhos dos arquivos mudaram.

## Consequências

- O fork continua sendo a referência de comportamento para a matriz de paridade.
- Remover o Python deixa de ser uma etapa deste repositório.
- `LICENSE` e `NOTICE` mantêm os avisos do Hermes, porque textos e regras dele foram adaptados.
