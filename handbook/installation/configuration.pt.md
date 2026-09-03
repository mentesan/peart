# Primeira execução e configuração

Tanto o `peart` quanto o `peart-portal` leem o mesmo arquivo de configuração,
`/etc/peart/config.yaml`. Copie do exemplo distribuído e edite; o exemplo não roda como está.

```
sudo install -d -m 0755 /etc/peart
sudo cp config.example.yaml /etc/peart/config.yaml
sudo chmod 0600 /etc/peart/config.yaml
```

O exemplo é deliberadamente recusado pelo validador de configuração: o token de renderização é um
placeholder `CHANGE_ME`, e não há default para o qual ele possa cair em silêncio. Você tem que definir um
valor real.

## Caminhos

Todo caminho abaixo já precisa existir e ser gravável pelo usuário `peart`, exceto o diretório pai de
`master_key_path`, onde o PEART cria a chave no primeiro boot se ela não estiver lá.

```yaml
db_path: /var/lib/peart/db/peart.db
master_key_path: /etc/peart/master.key
evidence_root: /var/lib/peart/evidence
rendition_root: /var/lib/peart/renditions
report_root: /var/lib/peart/reports
logo_root: /var/lib/peart/logos
avatar_root: /var/lib/peart/avatars
installation_root: /var/lib/peart/installation
```

`master_key_path` nunca pode ser igual a, nem ficar dentro de, nenhuma das raízes de dados. O boot recusa
uma configuração que a coloque lá, porque a chave nunca pode acabar no mesmo backup que os dados que ela
protege.

## Endereços de escuta

```yaml
internal:
  listen_addr: ":8080"
portal:
  listen_addr: ":8081"
```

Cada binário lê só a sua própria seção.

## TLS

```yaml
tls: true
accept_insecure_http: false
```

`tls: true` significa que a instalação fica atrás de um proxy reverso que termina TLS, e liga o cabeçalho
Strict-Transport-Security. Deixá-lo `false` recusa subir a menos que `accept_insecure_http` também seja
`true`, então uma instalação em HTTP puro é sempre uma decisão explícita. Ver [TLS e proxy
reverso](tls.md).

## O sidecar de renderização

Para uma instalação systemd ou bare-metal, aponte o renderizador para o endereço de loopback e o
diretório de trabalho local, e defina um token compartilhado real:

```yaml
render:
  base_url: "http://127.0.0.1:8090"
  token: "…"          # openssl rand -hex 32, e o mesmo valor no ambiente do sidecar
  work_root: /var/lib/peart/work
  timeout: 60s
```

O token é o segredo compartilhado que o sidecar confere em toda requisição; gere com
`openssl rand -hex 32` e defina o mesmo valor aqui e no `PEART_RENDER_TOKEN` do sidecar. Os defaults do
compose (`http://peart-render:8090`, `/work`) só resolvem dentro da rede do container.

## Sessões

```yaml
session:
  inactivity_timeout: 1h
  absolute_timeout: 12h
```

Os dois podem ser omitidos, e aí caem para uma hora de inatividade e doze horas absolutas. O timeout de
inatividade não pode passar de um máximo fixo de quatro horas.

## Primeiro acesso

Com a configuração no lugar, suba os serviços (ver [Rodar como serviço](service.md)). No primeiro boot o
PEART gera a chave mestra em `master_key_path`. O primeiro acesso à superfície interna exige criar o
administrador e inscrever o TOTP; não existe credencial padrão.
