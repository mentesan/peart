# CLI do peart-portal

O `peart-portal` é o binário do portal voltado ao cliente, mantido separado do `peart` de propósito: é um
processo diferente com um entrypoint diferente, então a superfície exposta à internet nunca alcança um
handler interno nem por acidente.

| Comando | O que faz |
|---|---|
| `serve` | Roda o portal. Lê o mesmo arquivo `--config` que o `peart` (padrão `/etc/peart/config.yaml`), mas cada binário lê só a sua própria seção dele. |
| `version` | Imprime a versão. |

O portal abre o banco em modo somente leitura pela string de conexão, não detém a chave mestra, e não tem
acesso ao diretório de evidências. Ele serve só relatórios liberados e suas renditions, escopados ao
cliente a que a conta pertence. Não tem subcomandos de dados nem de chave, porque não é a superfície que
os possui; backup, exportação de chave e migração rodam todos do `peart`.
