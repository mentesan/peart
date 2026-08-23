# ADR 0008: Cifragem de arquivos com banco em texto claro

Status: Aceito. **Correção em 2026-08-22 (task C-03):** a decisão abaixo lista "arquivos de
evidência, renditions, relatórios gerados e backups" como cifrados por padrão. Das quatro,
evidências (task 3.3) e backups (task C-01) de fato são. Renditions e relatórios gerados **não são
e não podem ser**: os dois são artefatos client-facing, servidos diretamente pelo portal
(`internal/portal`), que nunca detém a identidade mestra por desenho (ADR 0007) — cifrá-los contra
ela os tornaria irrecuperáveis pela própria superfície que precisa entregá-los, o oposto de mais
seguro. Isso não é uma lacuna a fechar: é uma restrição arquitetural que esta decisão original não
tinha reconhecido. `docs/security.md` seções 7.1 e 13 e `docs/security-verification.md` foram
corrigidos para dizer isso explicitamente; o texto original abaixo permanece, sem reescrita, como
registro do que foi decidido e por quê.
Data: 2026-07-31

## Contexto

A cifragem de disco no host (LUKS) foi definida como recomendação opcional, não como requisito,
porque é controle de host e não se pode impor a quem auto-hospeda. Isso significa que a cifragem em
nível de aplicação passa a ser a **única** garantia de proteção em repouso que o PEART pode oferecer
por conta própria.

Cifrar o banco SQLite com as soluções maduras exige CGO, o que elimina a compilação estática e a
compilação cruzada que sustentam o modelo de distribuição (ADR 0004).

Entre os ativos do sistema, as evidências são as que mais frequentemente vazam: prints com
credenciais e tokens escapam por backup mal guardado, compartilhamento mal configurado e cópia para
máquina de desenvolvimento com muito mais frequência do que o arquivo do banco.

## Decisão

Arquivos de evidência, renditions, relatórios gerados e backups são cifrados **por padrão**.
Desligar exige configuração explícita com aviso.

O banco permanece em texto claro, com LUKS recomendado e documentado como o controle que cobre esse
cenário.

Hierarquia de chaves: identidade mestra da instalação, gerada no primeiro boot em arquivo com
permissão 0600; uma identidade por engajamento, com a chave privada cifrada pela mestra e guardada
no banco. A cifragem de arquivo usa uma construção de fluxo já revisada pela comunidade, e não um
encadeamento de AES-GCM montado à mão.

## Alternativas descartadas

**Cifrar o banco com SQLCipher ou equivalente.** Exige CGO, com o custo descrito acima, para
proteger contra um cenário que o LUKS já cobre quando adotado.

**Cifragem por coluna nos campos sensíveis.** Quebra busca e ordenação justamente nos campos onde
elas importam, e traz gestão de chave para dentro de cada query.

**Chave única para toda a instalação.** Mais simples, mas perde a propriedade que justifica a
separação por engajamento: a destruição criptográfica.

## Consequências

Destruir a chave de um engajamento torna o material ilegível **inclusive em backups antigos que a
consultoria já não controla**, o que nenhuma exclusão de linha alcança. Essa é a base do mecanismo
de expurgo por retenção.

A chave mestra não pode estar no mesmo backup que os dados, e o comando de backup recusa incluí-la.
Se estivesse, a cifragem seria teatro.

Perder a chave mestra significa perder todas as evidências, sem recuperação. Há comando explícito de
exportação com aviso, e o primeiro boot instrui o operador.

O `docs/security.md` declara em texto explícito que títulos, descrições técnicas e passo a passo de
exploração ficam legíveis para quem tiver acesso ao arquivo do banco. Para um projeto de segurança
open source, limitação declarada vale mais do que promessa vaga, e a comunidade confere.

Rotação de chave fica fora da v1, declarada no README e não implícita.
