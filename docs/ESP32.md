# ESP32: o Jarvis fora de casa, os aparelhos dentro

O Jarvis roda em um servidor (uma VPS). Em casa fica uma placa ESP32 de Wi-Fi, que liga para o servidor por
HTTPS e pergunta o que fazer. Ela não abre porta nenhuma, então não é preciso mexer no roteador nem ter outro
computador ligado.

```
você ──> Jarvis na VPS <── HTTPS ── ESP32 em casa ──> relé (luz, ventilador)
                                         └──────────> PC (Wake-on-LAN ou botão de ligar)
```

**Testado só em emulador.** O firmware completo roda no QEMU da Espressif contra a API de verdade: relé, Wake-on-LAN,
queda do servidor, troca de token. O rádio Wi-Fi, a gravação rápida pelo USB e a parte elétrica ainda não foram
testados em uma placa real.

## 1. Servidor

Na VPS, com Docker e o [`gh`](https://cli.github.com) instalados (`gh auth login` feito) e um domínio apontando para ela:

```bash
gh repo clone gustavoz65/Jarvis-Agent && cd Jarvis-Agent && cp .env.example .env
```

No `.env`, preencha `NVIDIA_API_KEY` e invente uma `POSTGRES_PASSWORD`. Depois:

```bash
docker compose up --build -d
docker compose run --rm --entrypoint jarvis api user create -name voce
docker compose run --rm --entrypoint jarvis api token issue -user ID_DO_USUARIO
```

A API só escuta na própria VPS. O [Caddy](https://caddyserver.com/docs/install) publica com HTTPS e cuida do
certificado. Em `/etc/caddy/Caddyfile`:

```
jarvis.exemplo.com {
	reverse_proxy 127.0.0.1:8080
}
```

No seu computador, rode `jarvis setup` (se ele já estiver configurado, responda `tudo`), escolha **3. Servidor** e informe `https://jarvis.exemplo.com` e o token.

### Levar o que ele já sabe

Se você já usa o Jarvis no computador, as memórias e as conversas podem ir junto. Faça isso **antes** de criar o usuário
e o token: a cópia traz os usuários do computador, e troca os que estiverem lá.

No computador, `jarvis setup copia` faz uma cópia e mostra o arquivo. Mande para a VPS:

```bash
scp CAMINHO_DA_COPIA usuario@ip-da-vps:Jarvis-Agent/copia.gz
```

Na VPS, com o `docker compose up` já feito:

```bash
chmod 644 copia.gz
```

```bash
docker compose run --rm -v "$PWD/copia.gz:/copia.gz:ro" --entrypoint jarvis api setup copia
```

Escolha **Trazer de volta**, depois **Um arquivo de outro lugar**, e informe `/copia.gz`. O seu usuário veio junto, então
falta só o token:

```bash
docker compose run --rm --entrypoint jarvis api user list
```

```bash
docker compose run --rm --entrypoint jarvis api token issue -user ID_DO_USUARIO
```

Apague a `copia.gz` da VPS no fim: ela tem tudo, e o `chmod` deixou qualquer usuário de lá ler. Os logins do cofre e as
conexões só abrem com a chave do computador onde foram gravados; no servidor, adicione de novo.

## 2. Placa

Serve qualquer placa com ESP32, ESP32-C3 ou ESP32-S3 e 4 MB de flash ou mais. Ligue no USB do seu computador e rode:

```bash
jarvis device add
```

Escolha **4. ESP32**. Ele grava o programa, pergunta o Wi-Fi e o que a placa controla, cria um token só para ela e
espera até ela falar com o servidor. Depois disso a placa só precisa de energia, de qualquer carregador USB.

- O Wi-Fi precisa ser de 2,4 GHz.
- Se nada aparecer no USB, troque o cabo: alguns só carregam. No Windows, a placa pode pedir o driver CP210x ou CH340.
- Se a gravação não começar, segure o botão BOOT da placa enquanto ela inicia.
- Os programas publicados em uma release já trazem o firmware. Quem compila o `jarvis` precisa antes de
  `scripts/firmware.sh dev`, que usa Docker, ou de `jarvis device -firmware ARQUIVO add`.
- Um servidor com certificado próprio funciona com `jarvis device -ca ca.pem add`.

Rodar o comando de novo troca a configuração, e o token anterior deixa de valer. `GET /v1/gateways` lista as placas e
`DELETE /v1/gateways/{id}` revoga uma: ela para na hora.

## 3. Ligações

> **Tomada mata.** O lado de 110/220 V do relé deve ser montado com a energia desligada e por quem sabe. Uma tomada
> com relé já fechada em caixa evita esse trabalho.

| Chip | Relé ou botão | Segundo | Sensor |
|---|---|---|---|
| ESP32 | GPIO 26 | GPIO 27 | GPIO 34 (sem resistor interno) |
| ESP32-C3 | GPIO 4 | GPIO 5 | GPIO 3 |
| ESP32-S3 | GPIO 4 | GPIO 5 | GPIO 6 |

São os pinos que o comando sugere, porque ficam quietos enquanto a placa liga. Ao perder energia ou reiniciar, todo
relé volta a desligado.

**Módulo de relé:** `GND` no GND, `IN` no pino, `VCC` nos 5 V. Muitos módulos azuis ligam com 0 V; o comando pergunta.
Se um deles nunca desligar, 3,3 V não basta para ele: tire o jumper `JD-VCC`, ligue `JD-VCC` nos 5 V e `VCC` nos 3,3 V.

**Ligar o PC sem fio nenhum:** Wake-on-LAN, com o PC no cabo de rede e a opção ligada na BIOS e no sistema. Só liga.

**Ligar e desligar pelo botão do PC:** um optoacoplador (PC817) por função, sem unir os dois circuitos:

```
apertar o botão                           ver se está ligado
GPIO 26 ──[330 Ω]── 1 ┐   ┌ 4 ── PWR_SW+   PLED+ ──[330 Ω]── 1 ┐   ┌ 4 ── 3,3 V da placa
                      LED │                                    LED │
GND ─────────────── 2 ┘   └ 3 ── PWR_SW−   PLED− ─────────── 2 ┘   └ 3 ──┬── GPIO 34
                                                                         └──[10 kΩ]── GND
```

O toque é de 0,3 s, que pede ao sistema para desligar como o botão do gabinete faz. Sem saber se o PC está ligado, a
placa não aperta nada, porque faria o contrário do pedido.

## O que ela confirma

| Pedido | O que conta como prova |
|---|---|
| Relé | O pino mudou. Ela avisa que ninguém viu o aparelho em si, a menos que haja um sensor |
| PC | Um serviço dele aceitou conexão, ou a luz de energia acendeu. Ela espera até 2 minutos |

## Segurança

- A placa só fala HTTPS. HTTP só é aceito com um IP da rede local.
- O token dela não lê conversas nem memória: só recebe comandos dos aparelhos que ela mesma anunciou.
- O Wi-Fi e o token ficam na flash da placa **sem criptografia**. Quem levar a placa pode lê-los: revogue o token e
  troque a senha do Wi-Fi.
- Ela confere quem assinou o certificado e o nome do servidor, mas não a data de validade.
