# CLI do peart

O `peart` é o binário da superfície interna. Cada subcomando tem suas próprias flags; rode
`peart <comando> -h` para as flags exatas de cada um. Os comandos que um operador usa com frequência estão
agrupados primeiro.

## Rodar e atualizar

| Comando | O que faz |
|---|---|
| `serve` | Roda a superfície interna. Lê `--config` (padrão `/etc/peart/config.yaml`). |
| `migrate` | Aplica todas as migrações pendentes, ou nenhuma, e em seguida importa as técnicas e metodologias embarcadas. Seguro rodar de novo. Aceita `--config` ou `--db`. |
| `version` | Imprime a versão. |

O processo de serviço confere a versão do schema na subida e recusa rodar contra um banco desatualizado;
migrar é o passo explícito e separado `migrate` (ver [Atualização](../installation/upgrading.md)).

## Dados e chaves

| Comando | O que faz |
|---|---|
| `backup` | Escreve um artefato de backup cifrado. Exige a chave mestra (`-key`, ou `master_key_path` em `-config`); `-out` é obrigatório. Recusa incluir a chave mestra no artefato. |
| `backup-roundtrip` | Verifica um ciclo completo de backup e restore, para confirmar que os backups são recuperáveis. |
| `export-key` | Exporta uma cópia legível da chave mestra (`-key`, `-confirm`). Guarde separada do backup de dados. |
| `fsck` | Confere a consistência dos dados. |

## Contas

| Comando | O que faz |
|---|---|
| `user` | Administra contas (convidar, resetar). Emite um link de inscrição de uso único montado a partir do `public_url` configurado da superfície; sem ele, imprime o token cru com uma instrução em vez de um host fabricado. |

## Configuração e desenvolvimento

| Comando | O que faz |
|---|---|
| `config` | Valida e inspeciona a configuração. |
| `seed` | Popula um engajamento de demonstração. Só desenvolvimento; não toca em contas internas nem em TOTP. |

Os subcomandos restantes (`spec-diff`, `portal-fieldcheck`, `sbom-merge-frontend`, `i18n-check`, `js-syntax`) são auxiliares de
desenvolvimento e CI, invocados pelos alvos do `make` e não por um operador; ver
[Segurança do ciclo de desenvolvimento](../security/sdlc.md) para o que eles guardam.
