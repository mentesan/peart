# CLI do peart-portal

O `peart-portal` é o binário do portal voltado ao cliente, mantido separado do `peart` de propósito:
é um processo diferente com um entrypoint diferente, então a superfície exposta à internet nunca
alcança um handler interno nem por acidente.

Ele tem um subcomando, e isso é a superfície inteira. Backup, exportação de chave e migração rodam
todos do [`peart`](cli-peart.md), porque o portal não é a superfície dona dos dados.

## Rodando o portal

| Flag | Padrão | O que é |
|---|---|---|
| `-config` | `/etc/peart/config.yaml` | O mesmo arquivo que o `peart serve` lê, cada binário lendo só a própria seção |

```sh
peart-portal serve -config /etc/peart/config.yaml
```

O `peart-portal help` imprime a lista de comandos e o `peart-portal version` imprime a versão, do
mesmo jeito que no outro binário. As flags aceitam um traço ou dois, e invocação que não pode ser
interpretada sai com 2.

## O que ele alcança e o que não alcança

O portal abre o banco em modo somente leitura pela própria string de conexão, não detém a chave
mestra e não tem acesso ao diretório de evidências. Ele serve relatórios liberados e suas
renditions, escopados ao cliente a que a conta pertence, e nada além disso.

Rodar como usuário de sistema próprio é o que transforma esse desenho em algo que o sistema
operacional impõe, em vez de algo que o código promete. Os modos de arquivo que permitem aos dois
binários ler uma mesma configuração, cada um por bits diferentes, estão em
[Configuração](../installation/configuration.md).
