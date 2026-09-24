# Atualização

Mudanças de schema do banco são migrações forward-only, e o processo **recusa subir contra um banco
desatualizado** em vez de migrar em silêncio no boot. Então uma atualização é sempre: pegar a nova
versão, rodar a migração, reiniciar. Faça backup antes.

## Backup antes

```
peart backup -config /etc/peart/config.yaml -out /caminho/do/artefato-pre-upgrade
```

O artefato é cifrado e exclui a chave mestra (ver [Diretório de dados e backups](data-and-backups.md)).

## Rodar a migração

O `peart migrate` aplica todas as migrações pendentes, ou nenhuma: ele nunca deixa o banco pela metade,
então é sempre seguro rodar de novo. Ele cria o banco se não existir e não muta nada sozinho no boot;
migrar é um passo explícito.

Bare-metal / systemd:

```
sudo systemctl stop peart peart-portal
sudo -u peart peart migrate --config /etc/peart/config.yaml
sudo systemctl start peart-render peart peart-portal
```

Container:

```
docker compose pull
docker compose run --rm peart migrate
docker compose up -d
```

## Por que o processo recusa um banco desatualizado

A superfície interna confere a versão do schema na subida e recusa rodar se o banco está atrás, em vez de
migrar por conta própria. Isso é deliberado: uma migração automática no boot é o tipo de passo que muda
dado em silêncio num reinício que ninguém pretendia como atualização. Tornar a migração um comando
explícito e rodado à parte deixa o reinício previsível e permite o backup acontecer primeiro.

## O sidecar de renderização agora sobe por um socket

Só para instalações bare-metal; o caminho por container não muda. O sidecar é iniciado pelo
`peart-render.socket`, que abre o `127.0.0.1:8090` no host e entrega o socket ouvindo a um serviço que
continua sem rede própria. Habilite o socket e pare de habilitar o serviço:

```
sudo cp deploy/systemd/*.service deploy/systemd/*.socket /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl disable peart-render.service
sudo systemctl enable --now peart-render.socket
```

O `disable` importa tanto quanto o resto: um serviço ainda habilitado sozinho sobe sem o socket, faz bind
no loopback privado dele, e volta a ficar inalcançável.

Se você contornou o sidecar inalcançável com um drop-in que punha `PrivateNetwork=no` e
`IPAddressAllow=localhost`, remova-o na mesma passada, com `sudo systemctl revert peart-render.service`.
Enquanto não remover, o processo que interpreta HTML derivado de conteúdo hostil continua alcançando todo
serviço no loopback do host, incluindo a API interna do PEART.

## Depois de atualizar

Confirme que os serviços estão saudáveis (no caminho por container, `docker compose ps` deve mostrar
`peart-render` como `Up (healthy)` antes de a geração de relatório funcionar), e que um relatório ainda
renderiza pelo sidecar.
