# Contribuindo com o PEART

Obrigado pelo interesse. Este documento é curto de propósito.

## Antes de escrever código

Leia `CLAUDE.md`, que resume convenções, invariantes e armadilhas conhecidas. Se a alteração toca
entrada de usuário, arquivos, autenticação, autorização ou geração de documento, leia também
`docs/security.md`, que é normativo.

Se a alteração contraria uma decisão registrada em `docs/adr/`, ela precisa vir acompanhada de um
ADR novo que substitua o anterior, com o motivo. Não editamos ADR aceito: o histórico de por que se
pensava diferente é parte do valor.

Para mudança grande, abra uma issue antes. É frustrante para todos revisar um PR de mil linhas cuja
direção não será aceita.

## Ambiente de dev

`golangci-lint` (a mesma versão fixada em `.github/workflows/ci.yml`'s `golangci-lint-action`, hoje
v2.12.2) e `govulncheck` (`go install golang.org/x/vuln/cmd/govulncheck@latest`) precisam estar no
PATH para `make lint`/`make vuln`/`make check` passarem de verdade. Os dois são binários pré-compilados
com o próprio `go/types`; se o `go` do PATH da sua máquina for de uma versão *minor* mais nova que a
deles, eles travam ao analisar o GOROOT dessa versão em vez de simplesmente rodar. Por isso `lint` e
`vuln` forçam `GOTOOLCHAIN` para o valor exato da linha `toolchain` do `go.mod` (ver o comentário
dessa linha para a história completa); um `make toolchain-check` isolado (dependência de ambos) falha
alto, com instrução do que fazer, se essa versão não resolve ou se uma das ferramentas está ausente,
em vez de o gate simplesmente não rodar em silêncio.

## DCO

Todo commit precisa de `Signed-off-by`, o que se obtém com `git commit -s`. Isso é o Developer
Certificate of Origin: você declara que tem o direito de contribuir aquele código sob a licença do
projeto. Não usamos CLA.

O CI verifica a assinatura em todos os commits do PR.

## Padrão de código

Go idiomático, formatado com `gofmt` e `goimports`, limite de 120 colunas. Comentários em inglês,
diretos, explicando o porquê e não o como. Toda função, tipo e constante exportada com comentário de
documentação em frase completa.

Testes em tabela para lógica com mais de um caminho, cobrindo sucesso e falha. Estrutura de teste
paralela à do código.

Não existe pacote `util`, `common` ou `helpers`. Se algo não tem lugar, o nome do lugar ainda não
foi encontrado.

Dependência nova exige justificativa no PR. Em produto de segurança, superfície de dependência é
superfície de ataque.

## Antes de abrir o PR

Rode `make check`, que é o que o CI executa. O checklist completo está no fim do `CLAUDE.md`.

Alteração em rota acompanha atualização da spec correspondente em `api/`. Migration que muda
invariante ou máquina de estado acompanha atualização de `docs/data-model.md`.

Todo contexto de saída novo precisa constar na tabela de escape de `docs/security.md`, seção 4.2, e
ter teste com o corpus em `testdata/payloads/`.

## Relatando vulnerabilidade

Não abra issue pública. Veja `SECURITY.md`.

## Traduções

Catálogos de idioma ficam em `locales/`. Idioma novo é um PR com o arquivo traduzido. Chave ausente
cai para o inglês, então tradução parcial é aceita e melhor que nenhuma.

Traduzimos a interface, não o conteúdo do relatório escrito pelo pentester.
