# Endurecimento do host

O PEART defende suas próprias superfícies, mas alguns controles são do host e não podem ser impostos pela
aplicação. Esses são os que o operador possui.

## A postura de sandbox em que o PEART é suportado

As três units distribuídas rodam sob o sandbox do systemd, e o PEART é suportado com tudo ligado. Você não
precisa afrouxar diretiva nenhuma para o produto funcionar. Se descobrir que precisa, isso é defeito a
relatar, não drop-in a escrever. O que cada um dos quatro encontrados assim imprimia, e o que
segura cada correção, está em [Quando a causa é uma diretiva de
endurecimento](sandbox-symptoms.md).

As três units carregam `NoNewPrivileges=yes`, `ProtectSystem=strict`, `ProtectHome=yes`, `PrivateTmp=yes`,
`PrivateDevices=yes`, `ProtectKernelTunables=yes`, `ProtectKernelModules=yes`, `ProtectControlGroups=yes`,
`RestrictNamespaces=yes`, `RestrictRealtime=yes`, `RestrictSUIDSGID=yes`, `LockPersonality=yes`,
`SystemCallArchitectures=native` e `SystemCallFilter=@system-service`.

O renderizador carrega mais, porque é ele que interpreta conteúdo escrito por um atacante:
`PrivateNetwork=yes`, `IPAddressDeny=any`, `MemoryDenyWriteExecute=yes`, um segundo `SystemCallFilter`
subtraindo `@privileged`, `@resources` e `@obsolete`, e o `MemoryMax=1G` com `TasksMax=256` que limitam
uma renderização descontrolada.

O que cada serviço pode escrever é diferente, e a diferença é o desenho. O `peart` escreve em qualquer
lugar sob `/var/lib/peart`. O `peart-portal` escreve só em `db`, lê `renditions` e `reports`, e não
enxerga `evidence` nem a chave mestra. O `peart-render` não escreve em lugar nenhum da árvore de dados:
`/var/lib/peart/work` é montado só para leitura para ele, então o processo que interpreta HTML hostil tem
apenas o próprio `PrivateTmp` para escrever.

Duas partes desta postura são do host e não da unit, e são suportadas do mesmo jeito: as três contas de
serviço são usuários de sistema sem diretório pessoal criado, e o volume de dados pode ser montado
`nosuid`.

Leia a lista como promessa. Mudança que precise afrouxar uma destas é quebra dela, e deve chegar até você
como decisão com razão, não como drop-in que você escreve no seu host.

## Cifragem de disco para o banco

O banco é texto claro por desenho (ver [Cifragem](../security/encryption.md)). A cifragem de disco no host,
LUKS, é o controle recomendado e documentado para o banco em repouso. É responsabilidade do operador,
porque é um controle de host, e é o controle compensatório sobre o qual toda a decisão de banco-em-claro se
apoia. Se você fizer um passo de endurecimento, faça esse.

## Exposição de rede

As duas superfícies têm exposição diferente por desenho, e o host deve impô-la. O portal (`peart-portal`) é
alcançável pelo cliente pela internet; a superfície interna (`peart`) deve ser alcançável só da rede
restrita ou VPN da consultoria, nunca de onde o cliente alcança o portal. Ambos ficam presos ao loopback e
atrás de um proxy reverso que termina TLS, então o firewall e o proxy são o que de fato decidem quem
alcança qual superfície.

## O isolamento do sidecar de renderização

O renderizador processa HTML derivado de conteúdo hostil e não pode alcançar a internet nem o endpoint de
metadados da nuvem. No systemd isso é `PrivateNetwork=yes` e `IPAddressDeny=any` no `peart-render.service`;
no caminho por container é a rede `internal` sem rota para fora. É um requisito, não um botão de ajuste, e
removê-lo reabre em silêncio uma superfície de server-side request forgery. Não afrouxe.

## Arquivo de chave e permissões

A chave mestra mora fora do diretório de dados, modo `0600`, do usuário que roda, então um backup dos dados
nunca pode contê-la. Mantenha assim, e guarde a cópia exportada (ver
[Backup e restore](backup-restore.md)) em local separado do backup dos dados. Uma chave no mesmo lugar que
os dados que ela protege torna a cifragem um teatro.
