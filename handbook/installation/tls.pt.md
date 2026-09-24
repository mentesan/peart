# TLS e proxy reverso

Os servidores HTTP do próprio PEART nunca terminam TLS. Uma instalação fica atrás de um proxy reverso que
termina TLS na frente das duas superfícies e encaminha para as portas de loopback delas. Definir
`tls: true` na configuração diz ao PEART que ele está atrás de um proxy desses e liga o cabeçalho
Strict-Transport-Security.

## As duas superfícies

O proxy reverso fica na frente de duas superfícies independentes, idealmente em dois hostnames:

- a superfície interna (`peart`) na `:8080`, alcançável só da rede restrita ou VPN da consultoria,
- o portal (`peart-portal`) na `:8081`, alcançável pelo cliente pela internet.

Mantê-las em hostnames separados (e exposições separadas) espelha a fronteira de confiança sobre a qual a
arquitetura é construída: a superfície interna não deve ser alcançável de onde o cliente alcança o portal.

## O `tls` é uma chave só, para as duas superfícies

O `tls` é uma configuração única do deploy, não uma por superfície. Ligá-lo diz "este deploy está atrás
de algo que termina TLS", e vale igualmente para a superfície interna e para o portal: as duas enviam
Strict-Transport-Security, e cada `public_url` que você definir precisa ser `https`. Não há como pôr o
portal atrás de TLS e deixar a interna em HTTP puro, e isso é deliberado: a interna carrega os achados
ainda não publicados, que são a metade mais sensível do sistema.

## Um túnel é um front válido, para o portal

O proxy não precisa ser um host seu. Um túnel que termina TLS num provedor de borda e alcança a porta de
loopback por dentro (um túnel da Cloudflare, por exemplo) é front legítimo para o **portal**: o cliente
chega à borda por HTTPS, e o host não precisa de nenhuma porta aberta para entrada. Ponha `tls: true` e o
`public_url` do portal no nome público, exatamente como faria com um proxy local.

Não tunele a superfície interna do mesmo jeito. Publicá-la na internet, por túnel ou por porta aberta,
leva a superfície do pentester para onde o navegador do cliente alcança o portal, que é justamente a
fronteira que a arquitetura de dois processos existe para manter. Alcance a interna pela VPN ou pela rede
restrita da consultoria.

Com `tls: true` as duas superfícies ficam atrás de um terminador, e o da interna é local -- nginx ou
Caddy no próprio host, alcançável apenas pela rede restrita.

## Exemplo: um proxy reverso

Um proxy reverso mínimo termina TLS e encaminha para a porta de loopback, passando o protocolo do cliente
para o PEART saber que a requisição chegou por HTTPS. Com o Caddy:

```
portal.example.com {
    reverse_proxy 127.0.0.1:8081
}
internal.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

O Caddy obtém e renova certificados sozinho. Com o nginx, termine TLS num bloco `server` por hostname e
faça `proxy_pass` para `127.0.0.1:8081` e `127.0.0.1:8080`, encaminhando os cabeçalhos usuais
`X-Forwarded-Proto` e `Host`.

## Rodar sem TLS

`tls: false` recusa subir a menos que `accept_insecure_http: true` também esteja definido. Essa
combinação existe para uma instalação em HTTP puro deliberada (um laboratório fechado, um teste local),
nunca como default acidental. Não rode uma instalação real assim; ponha o proxy na frente e defina
`tls: true`.
