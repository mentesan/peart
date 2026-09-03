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
