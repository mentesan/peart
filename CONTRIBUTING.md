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

`golangci-lint` e `govulncheck` (`go install golang.org/x/vuln/cmd/govulncheck@latest`) precisam
estar no PATH para `make lint`/`make vuln`/`make check` passarem de verdade. Os dois são binários
pré-compilados com o próprio `go/types`; se o `go` do PATH da sua máquina for de uma versão *minor*
mais nova que a deles, eles travam ao analisar o GOROOT dessa versão em vez de simplesmente rodar.
Por isso `lint` e `vuln` forçam `GOTOOLCHAIN` para o valor exato da linha `toolchain` do `go.mod`
(ver o comentário dessa linha para a história completa). `golangci-lint` precisa além disso ser
exatamente a versão fixada em `.golangci-lint-version` (hoje 2.12.2), o arquivo que o `Makefile` e o
job `go` da CI leem os dois, em vez de um deles extrair o valor do outro: uma
versão diferente pode ativar ou desativar linters inteiros que o CI não roda, ou vice-versa, e um
`make lint` local verde nada dizer sobre concordar com o CI. Cada um desses alvos pede só a
ferramenta que usa: `lint` depende de `lint-tool-check`, `vuln` depende de `vuln-tool-check`, e os
dois dependem de `toolchain-pin-check`, que é a metade comum. Eles falham alto, com instrução do
que fazer, se o toolchain pinado não resolve, se `golangci-lint` está na versão errada, ou se a
ferramenta do alvo está ausente -- em vez de o gate simplesmente não rodar, ou rodar contra o alvo
errado, em silêncio. Numa máquina de desenvolvimento as duas estão instaladas, e aí
`make toolchain-check` roda os dois preflights de uma vez: é o que vale rodar antes de começar.

O portão pede outras duas ferramentas, que não têm a ver com o pin do toolchain e por isso não entram
naquele preflight: `gitleaks`, que o alvo `secrets` usa dentro do `check-go`, e
`openapi-spec-validator` (`pip install openapi-spec-validator`), que o alvo `spec` usa dentro do
`check-spec`. Cada um tem o seu preflight, `secrets-tool-check` e `spec-tool-check`, que recusa dizendo
o comando de instalação. Nenhum dos dois depende do `toolchain-pin-check`: o `gitleaks` lê arquivos e o
validador é Python, e nenhum dos dois analisa um GOROOT, que é a única razão pela qual o pin do
toolchain existe.

O `gitleaks` tem pino próprio, que é outra coisa: ele precisa ser exatamente a versão de
`.gitleaks-version` (hoje 8.30.1), instalada por `go install
github.com/zricethezav/gitleaks/v8@v8.30.1`. A razão é a mesma do `golangci-lint`, e está dita na
classificação que o `Makefile` faz: detecção de segredo é um check movido para o código, que só muda de
resultado quando o código muda, e com `@latest` ele também mudava quando a ferramenta mudava. O
`secrets-tool-check` compara a versão instalada com a do arquivo e recusa na divergência, lendo a
versão do build info do binário, porque `gitleaks version` não reporta número num build feito por `go
install`. Quem mantém o `govulncheck` em `@latest` de propósito é o alvo `vuln`, e essa exceção está
declarada em `.go-install-pin-exceptions` com a razão escrita, onde a `go-install-pin-guard` a lê.

Os testes do sidecar de renderização rodam com `make check-render`, que cria `.venv-render` a partir
de `render/requirements-test.txt` na primeira vez e depois só roda o `pytest`. Python 3 com `venv`
basta: o WeasyPrint de propósito não entra nesse venv, porque `render/app.py` só o toca dentro de
funções e o teste o substitui por um dublê, então você não precisa de cairo nem de pango para rodar o
portão. Se faltar o `python3`, o alvo falha dizendo isso e o que instalar, em vez de passar sem ter
rodado.

Se você quiser um override local do Compose, não o chame de `compose.override.yaml` nem de nenhum dos
outros três nomes que o Compose mescla sozinho (`compose.override.yml`,
`docker-compose.override.yaml`, `docker-compose.override.yml`): o `deployment-isolation-guard` recusa
esses quatro, porque um arquivo que entra no projeto sem flag e sem menção no `compose.yaml` muda os
serviços que a checagem acabou de ler. Dê a ele qualquer outro nome e passe explícito,
`docker compose -f compose.yaml -f local.yaml up`, que é a forma suportada pelo próprio Compose e a
única em que o que você roda está escrito na linha de comando.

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

Rode `make check` -- mas o verde dele não é o mesmo que o verde do CI. Cobre fmt, line-length,
`go vet`, lint, sintaxe de JS, segredos, `govulncheck`, validação e diff de spec, os guardas de
contrato do portal e do vendor, a suíte de testes completa (browser incluído) e i18n-check. Não
cobre três jobs que só o CI roda: `dco` (assinatura `Signed-off-by` em cada commit do PR -- um `git
commit` sem `-s` só aparece aqui), `schema` (aplica as migrations, todas, num banco limpo, de ponta
a ponta; `make check` só compara nulabilidade contra o que a migration já produziu, nunca aplica
nenhuma) e `render` (compila o sidecar Python e confere o pin mínimo do WeasyPrint). `make check`
verde é o filtro rápido antes de abrir o PR, não substituto de esperar o próprio CI. O checklist
completo está no fim do `CLAUDE.md`.

Duas costuras aceitas nessa paridade, não bugs, vale ter em mente. `govulncheck` local roda sob o
toolchain exato que `go.mod` fixa (comentário da linha `toolchain` tem a história completa),
enquanto o `setup-go` do CI flutua para o patch 1.26.x mais novo disponível -- concordam hoje; se
divergirem, `make vuln` fica vermelho primeiro, e a correção é subir o pin, não silenciar o gate. E
o job de browser do CI tem retry limitado: um teste que falha numa minoria das vezes pode passar no
retry, então CI verde nem sempre quer dizer "nenhuma regressão de browser," só "não reproduziu em
três tentativas" -- vale olhar os logs de retry de vez em quando, não confiar cegamente neles.

`spec` valida os dois OpenAPI e roda `spec-diff`, mas esse diff rota-versus-contrato não é
`-strict`: uma rota declarada na spec e nunca registrada no código passa, só com aviso. Só a metade
de nulabilidade (contrato contra o schema que a migration produz) sempre reprova. Não é paridade
estrita entre contrato e implementação.

Alteração em rota acompanha atualização da spec correspondente em `api/`. Migration que muda
invariante ou máquina de estado acompanha atualização de `docs/data-model.md`.

Campo novo em `api/openapi-portal.yaml` precisa entrar também em `api/portal-field-allowlist.txt`,
no mesmo PR: `make portal-guard` reprova qualquer nome de campo do contrato do portal que não esteja
nessa lista revisada, de propósito -- fronteira de segurança fail-closed, não checklist opcional.
`make portal-allowlist` lista os campos que o contrato declara hoje, para conferir contra o arquivo
antes de editar.

Todo contexto de saída novo precisa constar na tabela de escape de `docs/security.md`, seção 4.2, e
ter teste com o corpus em `testdata/payloads/`.

## Como a alteração entra em `main`

Quem tem acesso de escrita no repositório empurra direto. Quem não tem contribui por fork e pull
request, que é o caminho de qualquer contribuição externa.

O portão inteiro roda no pull request, inclusive quando ele vem de um fork. Os quatro workflows de
`.github/workflows/` declaram `permissions: contents: read` no topo, nenhum usa
`pull_request_target`, e o único que eleva privilégio é o de release, por job e com a razão escrita
na linha. Quer dizer: um PR de fork executa tudo e não recebe segredo nenhum do repositório.

Antes do merge, duas coisas: CI verde e `Signed-off-by` em cada commit. O job `dco` roda tanto no
pull request quanto no push para `main`, de propósito, e não só no primeiro. `make check` local é o
filtro rápido, não substituto de esperar o CI, pela razão da seção anterior.

Revisão e merge são do mantenedor. O que faz um PR ser fácil de aceitar é o que já está escrito
acima: escopo de uma coisa só, portão verde antes de abrir, o porquê no corpo do commit, e ADR novo
quando a alteração contraria um aceito.

A versão longa está no handbook, em `handbook/contributing/how-changes-land.md`: o que um PR de fork
recebe e o que não recebe, por que o push direto não é uma porta privada, e o que muda no dia em que
alguém ligar checagem obrigatória na proteção de branch.

## Relatando vulnerabilidade

Não abra issue pública. Veja `SECURITY.md`.

## Traduções

Catálogos de idioma ficam em `locales/`. Idioma novo é um PR com o arquivo traduzido. Chave ausente
cai para o inglês, então tradução parcial é aceita e melhor que nenhuma -- `make i18n-check` só
avisa sobre a lacuna, não reprova, para um idioma que ainda não está em `locales/COMPLETE`.

`locales/COMPLETE` lista os idiomas que já alcançaram paridade total com `en.json` e prometeram não
regredir: uma vez que o seu idioma chegue a 100%, adicione-o lá no mesmo PR que fecha a última
lacuna -- daí em diante `make i18n-check` reprova o build se uma chave nova em `en.json` ficar sem
tradução correspondente, em vez de só avisar.

Traduzimos a interface, não o conteúdo do relatório escrito pelo pentester.
