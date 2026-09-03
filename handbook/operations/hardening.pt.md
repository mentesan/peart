# Endurecimento do host

O PEART defende suas próprias superfícies, mas alguns controles são do host e não podem ser impostos pela
aplicação. Esses são os que o operador possui.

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
