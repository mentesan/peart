# CLAUDE.md

PEART: ferramenta de execução e relatório de pentest. Go, SQLite, duas superfícies HTTP, sidecar
Python para PDF. Open source sob AGPL-3.0-only, com os catálogos em CC-BY-SA-4.0, instalado e operado pela
própria consultoria.

Este arquivo é o resumo operacional. Ele não substitui os documentos abaixo, aponta para eles.

## Onde está a verdade

| Assunto | Documento |
|---|---|
| O que o sistema faz e por quê | `docs/prd.md` |
| Segurança (normativo, vinculante) | `docs/security.md` |
| Schema | `migrations/` é a verdade; `docs/data-model.md` explica o que o SQL não diz |
| Contrato da API interna | `api/openapi.yaml` |
| Contrato do portal | `api/openapi-portal.yaml` |
| Por que cada decisão foi tomada | `docs/adr/` |

Antes de mexer em código que trate entrada de usuário, arquivo, autenticação, autorização ou
geração de documento, leia `docs/security.md`. Ele é normativo: o que está escrito como "deve" é
requisito, e contrariar exige um ADR novo que substitua o anterior.

## Comandos

```
make build        # compila os dois binários, com -trimpath
make test         # testes unitários e de integração
make check        # fmt, vet, lint, govulncheck, validação das specs, testes
make lint         # golangci-lint
make migrate      # aplica migrations no banco local
make seed         # popula um engajamento fictício completo
make run          # sobe a superfície interna
make run-portal   # sobe o portal
make spec         # valida api/*.yaml e confere divergência com as rotas registradas
```

`make check` é o que o CI roda. Rode antes de abrir PR.

## Layout

Dois binários, três processos com o sidecar. A API não é um binário separado: cada binário expõe a
própria API HTTP e serve, do mesmo endereço, os arquivos da interface correspondente embutidos por
`go:embed`. Mesma origem elimina CORS e permite `SameSite` estrito.

```
cmd/peart/            binário interno: API em /api/v1 mais a interface do pentester
cmd/peart-portal/     binário do portal: API em /portal/api/v1 mais a interface do cliente
internal/
  domain/             entidades e máquinas de estado, sem I/O
  store/              acesso a dados; TODA query vive aqui
  httpapi/            handlers da superfície interna
  portal/             handlers do portal; não importa httpapi
  content/            markdown restrito e escape por contexto de saída
  evidence/           ingestão, anotação, renditions
  report/             modelo de documento canônico e escritores de formato
  crypto/             envelope, chaves, cifragem de arquivo
  auth/               senha, TOTP, sessão
  audit/  i18n/  config/
migrations/           SQL versionado
api/                  contratos OpenAPI
render/               sidecar WeasyPrint (Python)
web/                  paginas estaticas, componentes Lit e tokens (ADR 0014)
  vendor/             Lit versionado no repositorio, nunca de CDN
  js/                 base de componentes, cliente de API, componentes por pagina
  portal/             paginas e componentes do portal; compartilha so os tokens
locales/              catálogos de i18n
testdata/payloads/    corpus de payloads de segurança
```

Não existe pacote `util`, `common`, `helpers` ou `misc`. Se algo não tem lugar, o nome do lugar
ainda não foi encontrado; pacote genérico vira gaveta de tudo em três meses.

`portal` nunca importa `httpapi`. Se precisar de algo de lá, o código vai para `domain` ou `store`.

## Convenções de Go

Formatação por `gofmt` e `goimports`. Limite de 120 colunas para código e comentário. Nomes de
arquivo em minúsculas com underline, nunca hífen.

Comentários sempre em inglês, diretos, explicando o porquê e não o como. Sem linhas decorativas
acima ou abaixo. Sem linha em branco que não facilite a leitura.

Todo pacote tem comentário de pacote acima do `package`. Todo elemento exportado tem comentário em
frase completa, começando pelo nome do elemento e terminando em ponto.

Erros tratados explicitamente e embrulhados com contexto (`fmt.Errorf("...: %w", err)`). `defer`
para liberação de recurso. Sem variável global mutável.

Testes em tabela para lógica com mais de um caminho, cobrindo sucesso e falha. Estrutura paralela
ao código: `foo_test.go` para `foo.go`.

Dependência nova exige justificativa no PR. Em produto de segurança, superfície de dependência é
superfície de ataque.

## Ortografia no texto em inglês

Prosa de usuário segue os locales, na forma britânica; identificador segue o schema, na forma
americana. Vale para tela, PDF, mensagem e ajuda de flag da CLI, página do handbook em inglês e
catálogo de i18n, de um lado, e para nome de coluna, de função, de rota, de arquivo e chave de
configuração, do outro. O caso que nomeia a regra é `enrolment` na prosa e `enrollment` no
identificador, de modo que `account_enrollment_token`, `CompleteEnrollment` e `enroll.html` ficam
como são e a mesma frase diz "awaiting enrolment" para quem lê. As duas metades são uma regra só, e
misturá-las é o jeito mais fácil de estragar as duas: a prosa fica dividida se o identificador a
puxar, e o schema fica inconsistente se a prosa o puxar.

Não há guarda para isto, deliberadamente: distinguir prosa de identificador é julgar o papel de uma
palavra e não a forma dela, e guarda cuja exceção se decide caso a caso deixa de proteger. Outra
palavra com variação britânica e americana se decide quando aparecer, uma por vez e com contagem,
nunca por varredura ampla.

## Invariantes

Estes não são estilo. Quebrar qualquer um é um bug de segurança.

1. **Escopo explícito.** Nenhuma função de acesso a dado de engajamento existe sem parâmetro de
   escopo. Não há `ListFindings()`; há `ListFindings(ctx, engagementID)`. O escopo vem da sessão.
2. **Negação por padrão.** Toda rota declara sua autorização. Rota sem declaração impede a
   inicialização, verificado no boot e não em tempo de requisição.
3. **Nunca escapar na entrada.** Conteúdo é armazenado bruto, byte a byte. O escape acontece na
   saída e é específico do contexto. A tabela de contextos está em `docs/security.md`, seção 4.2.
4. **Payload preservado.** Silenciar um payload é tão errado quanto executá-lo, porque destrói a
   evidência. `<script>alert(1)</script>` digitado aparece como texto visível na tela e no PDF.
5. **SQL só com parâmetros vinculados.** Nada de `fmt.Sprintf` em query, inclusive para coluna de
   ordenação, que vem de allowlist.
6. **Portal não lê conteúdo de rascunho.** Só `finding_revision`. Campo `internal_only` não é
   filtrado no template; ele nunca é carregado do banco.
7. **Portal não tem a chave nem as evidências originais.** Serve apenas renditions.
8. **Revisão é imutável.** Nenhum `UPDATE` e nenhum `DELETE` sobre `finding_revision`.
9. **`verification_status` é derivado.** Escrito apenas pelo serviço de reteste, na mesma transação
   da mutação do reteste. Nenhuma outra função toca essa coluna.
10. **`seq` e `display_id` são imutáveis.** Atribuídos na criação e nunca alterados.
11. **Biblioteca é copiada, nunca referenciada.** Editar um item não altera nenhum achado.
12. **Auditoria é apenas inserção**, com identificadores e contadores. Nunca valor de campo de
    conteúdo, nunca chave, nunca token.
13. **Nada de referência externa no HTML entregue ao renderizador.**
14. **CSP sem `unsafe-inline` nem `unsafe-eval`.** Isso é arquitetura de front-end, não
    configuração: nenhum manipulador de evento inline, nenhum `<script>` embutido, nenhum estilo
    gerado a partir de dado, nenhuma compilação de template no navegador.
15. **Nenhum Node no caminho de release.** Front-end sem etapa de build, com dependências
    versionadas no repositório. Verificador de tipo no CI é aceitável porque não gera artefato.
16. **Página estática por rota, sem dado dentro.** O shell nunca carrega conteúdo; ele vem da API.
17. **Nenhum caminho de arquivo derivado de dado do usuário.**
18. **Erro devolvido ao usuário não revela caminho, versão nem detalhe interno.**
19. **Extração de backup nunca escreve fora da raiz de destino.** Nome de entrada de tar é dado não
    confiável, mesmo dentro de um artefato cifrado para a identidade certa: caminho absoluto, `..` que
    escapa da raiz, e qualquer tipo de entrada além de arquivo comum (symlink incluído, a variante
    completa do Zip Slip) são recusados antes de abrir qualquer arquivo de destino.

## Armadilhas conhecidas

Cada uma destas já custou caro em algum projeto e tem teste dedicado aqui.

**Markdown que apaga a evidência.** A configuração padrão de várias bibliotecas de Markdown em Go,
com o modo inseguro desligado, **omite** o HTML bruto em vez de escapá-lo. O parser de HTML bruto
precisa estar desabilitado, para que a marcação seja tokenizada como texto. Sem teste explícito, o
payload documentado some do relatório em silêncio.

**`foreign_keys` vale por conexão.** É desligado por padrão no SQLite. Uma conexão sem o pragma
ignora silenciosamente todas as chaves estrangeiras, incluindo as cascatas de expurgo. Fica no
construtor do pool, com teste que verifica o valor efetivo.

**Backup do SQLite.** `VACUUM INTO` ou a API de backup. `cp` do arquivo em uso produz corrupção
silenciosa sob WAL.

**Injeção de fórmula em XLSX.** Célula iniciada por `=`, `+`, `-`, `@`, tabulação ou retorno de
carro vira fórmula ao abrir. Prefixo de neutralização e escrita com tipo texto explícito.

**Sequências ANSI na CLI.** Título de achado com escapes ANSI reescreve a tela de quem roda comando
administrativo. Remover sequências de controle antes de imprimir qualquer conteúdo vindo do banco.

**Tarja removível.** Redação é achatada de forma destrutiva na rendition. Sobreposição em camada
entrega a credencial sob o retângulo preto.

**Versão do WeasyPrint.** Mínimo 70.0, verificado na inicialização do sidecar. O piso nasceu em
68.0, pela CVE-2025-68616, um bypass de proteção SSRF via redirecionamento, e subiu na emenda de
09/12/2026 da ADR 0005, pela PYSEC-2026-3940, que contorna o `url_fetcher` do documento por dois
canais do próprio `write_pdf()`, o `xmp_metadata` e o `stylesheets`. As duas são a mesma falha duas
vezes, e é por isso que o piso é a defesa: o `url_fetcher` customizado não pode ser a defesa
principal.

**Excluir o reteste mais recente** precisa recalcular o estado a partir do anterior. É o caso que
se esquece.

**Todo caminho que remove o último vínculo achado↔célula tem que reavaliar a célula.** Cobertura
(`execution_coverage`) é status armazenado, não derivado, de propósito, para sobreviver a estados
manuais como `not_applicable`. `UnlinkTechnique` reavalia via `revertCoverageIfLastFinding`;
`DeleteFinding` não reavaliava (task DELETE-FINDING-COVERAGE-REVERT) porque `finding_technique.
finding_id` é `ON DELETE CASCADE` — o vínculo que diz quais células o achado tocava some junto com
o achado, então a célula fica presa em `tested_with_finding` para sempre. Qualquer caminho novo de
remoção (operação em lote, endpoint futuro) tem que capturar as células antes do delete e chamar
`revertCoverageIfLastFinding` depois, na mesma transação, ou reintroduz o mesmo bug.

**Cookie `Secure` em `http://localhost`.** Chrome e Firefox tratam `localhost` como origem
"potencialmente confiável" e armazenam um cookie `Secure` mesmo sem TLS; o Safari não dá essa
concessão e descarta o cookie em silêncio. Um `Secure: true` fixo faz o CSRF e a sessão nunca se
estabelecerem no Safari contra um `make run` local (`tls: false`), sem nenhum erro visível além do
403 seguinte. O flag precisa vir de `secureTransport`, o mesmo parâmetro que já existe para o HSTS
em `SecurityHeaders`, propagado até `auth.NewSessionCookie` e `CSRF`.

**A exclusão de `master_key_path` no backup só protege o artefato do próprio comando.**
`store.excludeMasterKey` filtra o que `peart backup` empacota; não filtra um `tar` do diretório de
dados, um snapshot de volume Docker ou um `rsync`, que carregam a chave junto com tudo que ela
deveria proteger. O vetor real é o backup em nível de sistema de arquivos, não o comando. A defesa é
recusar no boot um `master_key_path` igual a, ou contido em, qualquer diretório de dados
configurado — verificado uma vez na inicialização, não em tempo de uso.

**Estado de carga de lista é sobre ausência de dado, nunca sobre existência de requisição.** Lista que
já tem itens continua mostrando os itens enquanto a próxima resposta não chega, e troca o conteúdo só
quando ele muda. O indicador de carga de largura inteira fica reservado para quando não há nada a
mostrar; a revalidação sinaliza ao lado do conteúdo (`aria-busy` na tabela) ou não sinaliza. A forma
errada custa duas coisas de uma vez: quem lê vê um piscar, e quem testa vê o conteúdo que acabou de
esperar desaparecer, porque `this._status = "loading"` é a primeira linha síncrona de todo `_load` e a
janela dura uma ida e volta de rede inteira. Foi o vermelho de 27/11 no
`TestImportAndLinkFrameworkOverBrowser`, cuja causa medida é a leitura do `connectedCallback` do
`framework-list.js` chegando por último, enfileirada atrás de `listBundledCatalogues()`, sobre uma
tabela que já mostrava o catálogo importado. E a tentação óbvia ali, adiantar a leitura de lista para
antes das outras, é armadilha própria e foi medida como tal: `_isAdmin` condiciona o formulário de
import e toda ação de administrador do mesmo elemento, então a tabela adiantada renderiza antes de a
sessão responder e um administrador clica numa lista cujos botões ainda não existem. Ordem de leitura
no `connectedCallback` só muda com a medição das duas direções na mão.

Isto é direção, não descrição da árvore. Dezoito componentes de `web/js/components/` escrevem
`_status = "loading"`, e dois seguem a regra: o `findings-list.js`, que já nasceu assim, condicionando
o indicador a `_items.length === 0`, e o `framework-list.js`, pela task
THE-LIST-KEEPS-WHAT-IT-HAS-WHILE-IT-REVALIDATES. Os dezesseis restantes não foram convertidos, e sete
deles têm teste de navegador na forma em que o defeito morde, espera conteúdo e depois lê aquele
conteúdo numa avaliação separada: `client-list`, `library-list`, `engagement-detail`,
`portfolio-dashboard`, `cockpit`, `finding-editor` e `user-list`. Converter um é tarefa própria, e a
forma do teste está em `internal/webtest/framework_list_revalidation_test.go`: segurar a leitura de
lista transforma a janela de uma ida e volta no teste inteiro, de modo que a asserção dentro dela não
passa por chegar tarde.

**A metade de erro é a mesma regra, com uma decisão a mais.** Releitura que falha também não apaga as
linhas: o `catch` nunca limpou `_items`, de modo que o conteúdo sempre esteve na mão e só o template o
escondia, trocando uma lista inteira e utilizável por uma frase. O estado de erro de largura inteira
fica para quando não há nada que um aviso possa qualificar; com linhas na tela, elas ficam e o aviso
vem junto delas, com a mesma afordância de repetir, ligada ao mesmo carregador e não a um segundo
manipulador.

A decisão a mais é esta, e ela é desconfortável de propósito: quando a leitura que falhou vem depois de
uma escrita (importar, excluir, derivar), as linhas preservadas contradizem algo que acabou de
acontecer. O item importado não aparece nelas, ou o excluído ainda aparece. Das três saídas, tela vazia
não é utilizável, manter as linhas em silêncio é a única que mente, e manter as linhas sob um aviso de
que a lista pode estar desatualizada é utilizável e honesto. O aviso não consegue dizer *quais* linhas
estão erradas, porque a leitura que falhou não trouxe nada com que comparar, e por isso ele afirma
desatualização possível e nunca correção. Ele está na árvore de acessibilidade (`role="alert"`, com a
tabela apontando para ele por `aria-describedby`) e não só na cor: a contradição precisa ser anunciada
para quem não vê a tarja.

Também isto é direção e não descrição. Dos dezoito componentes que escrevem `_status = "error"`, um já
mantinha as linhas por conta própria (`findings-list.js`, que condiciona a tabela a
`_items.length > 0` e desenha o estado de erro ao lado dela) e um foi convertido pela task
THE-FAILED-REFRESH-KEEPS-THE-ROWS (`framework-list.js`). Dos dezesseis restantes, onze escondem
conteúdo que ainda têm e alcançam esse estado, porque o carregador que escreve o erro tem mais de um
sítio de chamada: `client-list`, `library-list`, `methodology-list`, `user-list`, `engagement-panel`,
`portfolio-dashboard`, `cockpit`, `engagement-detail`, `finding-editor`, `installation-settings` e
`evidence-annotator`. Os outros cinco escondem pela mesma forma de template, mas não alcançam o estado:
`coverage-matrix`, `engagement-dashboard`, `kit-view`, `import-findings` e `finding-deep-link` carregam
uma vez só, no `connectedCallback`, e o único religamento que têm é o repetir do próprio estado de
erro, que exige uma falha anterior e portanto nenhum conteúdo carregado. Essa distinção é o que decide
prioridade, e refazê-la é contar sítios de chamada do carregador que escreve `_status = "error"`, nunca
ler o template sozinho.

## Protocolo de tarefa

O desenvolvimento segue um ticket por vez, num ramo por ticket a partir de `main`, sem push: o merge
é decisão do mantenedor. Cada ticket traz objetivo, contrato, escopo, critérios de aceitação
falsificáveis e as mutações exigidas. `docs/implementation-plan.md` e `docs/prompts.md` descrevem a
construção da v1 e estão congelados como histórico; não são mais a fila de trabalho. Estas regras
valem para toda tarefa e por isso não são repetidas nos tickets.

**Antes de escrever.** Abra apenas os arquivos que a tarefa lista. Se precisar de um invariante que
não está lá, ele está neste arquivo ou em `docs/security.md`. Se a tarefa parecer contradizer um
documento, pare e diga, em vez de escolher em silêncio.

**Teste primeiro, ou junto.** Nenhuma tarefa termina sem `_test.go`. Teste de tabela para lógica com
mais de um caminho, cobrindo sucesso e falha. Teste que não falharia com a implementação vazia não
conta.

**Go idiomático.** Siga o Effective Go e as convenções deste arquivo. Erro tratado explicitamente e
embrulhado com contexto; `panic` só em invariante de programação impossível de violar por entrada,
nunca por dado do usuário. Toda função que faz I/O, consulta ou chamada de rede recebe
`context.Context` como primeiro parâmetro e o repassa. Nada de `context.TODO` fora de teste.

**Escopo.** Uma tarefa é um commit. Não implemente a tarefa seguinte por antecipação, não crie
abstração para um segundo caso que ainda não existe, e não refatore código fora do escopo sem
dizer antes.

**Discorde quando for o caso.** Se enxergar um problema no plano, uma ordem melhor, um risco não
mapeado ou uma consequência de segunda ordem, diga na resposta e proponha a alternativa. Concordar
para reduzir atrito custa caro aqui. Se a proposta contraria um ADR, ela vem acompanhada do ADR
novo que substitui o anterior.

**Ao terminar.** Rode `make check`. Na resposta, liste em três linhas: o que foi feito, o que ficou
deliberadamente de fora, e o que a próxima tarefa precisa saber. Se algum critério de aceite não
passou, diga qual e por quê, em vez de marcar a tarefa como concluída.

## O que exige ADR antes de mudar

Motor de PDF, banco, modelo de tenancy, separação das superfícies, modelo de revisões, formato de
conteúdo, modelo de cifragem, obrigatoriedade de TOTP, ausência de antivírus, tema fixo, o
armazenamento derivado do estado de verificação, a licença (AGPL-3.0-only no código e CC-BY-SA-4.0
nos catálogos), e a separação entre tipo de documento e formato no relatório gerado.

Se a mudança proposta contraria um ADR existente, escreva um ADR novo que o substitua, com o
motivo. Não edite o antigo: o histórico de por que se pensava diferente é parte do valor.

## Antes de abrir PR

- [ ] `make check` passa
- [ ] Contexto de saída novo consta na tabela de escape e tem teste com `testdata/payloads/`
- [ ] Rota nova declara autorização e tem teste de negação por padrão
- [ ] Query nova está em `internal/store` e usa parâmetros vinculados
- [ ] Nenhum log com valor de campo de conteúdo, chave ou token
- [ ] Migration acompanha atualização de `docs/data-model.md` quando muda invariante ou estado
- [ ] Alteração de rota acompanha atualização da spec correspondente
- [ ] Commit com `Signed-off-by` (DCO)

# Paridade entre `make check` e a CI

Verde local tem que significar verde na CI, e isso deixou de ser disciplina para ser mecanismo. A
paridade quebrou duas vezes por ser disciplina: primeiro com o line-length e os guards do portal
morando só no `ci.yml`, e depois na direção oposta, com a `ci.yml` enumerando nove alvos à mão,
reimplementando seis em shell e deixando doze sem rodar em lugar nenhum.

O mecanismo tem duas metades. **`check` é a concatenação de alvos de grupo**, não uma lista plana:
`check: check-go check-vuln check-spec check-render check-docs test`. A divisão é pelo que o runner
precisa ter instalado além do repositório: `check-go` o toolchain Go mais `golangci-lint` e
`gitleaks`, `check-vuln` o `govulncheck` e o `pip-audit`, `check-spec` o `openapi-spec-validator`,
`check-render` o
`pytest` do sidecar, `check-docs` o mkdocs fixado em `.venv-docs`. Um alvo não consegue estar no
portão e fora de um grupo porque não existe outro lugar onde ele caiba. **E a `ci-parity-guard` reprova** quando um grupo de que o `check` depende não é invocado
como `make <grupo>` por nenhum arquivo sob `.github/workflows/`, então apagar um job não encolhe o
portão em silêncio.

O quinto grupo, o `check-docs`, invoca o alvo `docs` e é a parte que precisa do mkdocs fixado em
`.venv-docs`. Ele nasceu **fora** do `check`, por um commit, e a razão era mecânica e não preferida:
o `docs.yml` rodava `make docs`, de modo que pôr o grupo no portão fazia a primeira metade da
`ci-parity-guard` reprovar nomeando exatamente isso, "check depends on check-docs, and no file under
.github/workflows runs make check-docs". A correção era um token no `docs.yml`, `make docs` virando
`make check-docs`, e aquele arquivo estava fora do escopo do ticket que criou o grupo; o adendo
autorizou o token, e o `docs.yml` agora invoca o grupo, que é o que os outros quatro workflows já
faziam. Workflow chamando alvo solto era a exceção, e ela existia só porque o grupo não existia.

O que o grupo custa a cada leitura de portão está medido: 1,6 s com o venv construído, contra os
1115 s de uma rodada cheia, ou 0,14%; 10,9 s na rodada que constrói o venv. O que ele compra é a
quebra ser lida antes do merge em vez de por quem está publicando, e isso também está medido: com uma
chave Jinja não fechada no `handbook_theme/main.html`, o `check-go` passa inteiro e o `check-docs`
reprova nomeando arquivo, linha e defeito. Com o grupo no portão, uma recusa da receita do carimbo
reprova o `make check` inteiro, e isso é o desejado: o carimbo é o que permite à árvore notar a
defasagem do site, então carimbo que não se calcula é falha de portão e nunca nota.

O `check-fast` ganha o grupo junto, e isso não é decisão de quem mexe: o
`TestCheckFastMirrorsCheckExceptBrowserSuite`, de `internal/makefile`, afirma que as duas listas
nomeiam exatamente os mesmos gates fora a troca de `test` por `test-short`, nos dois sentidos. A
primeira tentativa do adendo deixou o `check-fast` com quatro dos cinco grupos, por fronteira de
escopo, e aquele teste reprovou o portão nomeando os dois conjuntos. É o mecanismo decidindo uma
pergunta que parecia de preferência, e vale saber que ele existe antes de alguém propor o contrário:
o loop rápido não pode divergir do portão em quais gates roda, só em quanto da suíte ele roda.

Consequências práticas, que é o que muda no dia a dia: acrescentar um check é acrescentar um alvo ao
grupo certo, e nada na `ci.yml` precisa ser tocado, porque nenhum passo lá nomeia alvos individuais.
Um job da CI roda o grupo do ambiente que ele monta e mais nada. Reimplementar um alvo em shell num
workflow é proibido, não por convenção, mas porque uma cópia checa menos que o alvo e a divergência
não aparece: as três que existiam checavam menos, e a do `spec` validava o contrato do portal com o
`openapi-spec-validator` e nunca o diffava contra as rotas registradas, porque o passo em shell rodava
o `spec-diff` sem o `-portal-spec` que o alvo passa.

A suíte de navegador é a única exceção deliberada, e está dita no comentário acima da linha de
`check`: a CI a roda pelo invólucro próprio dela, que repete a tentativa e nomeia uma lista
explícita de testes de `internal/httpapi`, nada disso expresso por alvo nenhum do Makefile. Por isso
`test` não é um grupo e a guarda não o exige de nenhum workflow.

Desde THE-SELFTEST-RUNS-WHERE-THE-TREE-IS-DISPOSABLE existe um segundo alvo que a CI roda e que
nenhum grupo nomeia, e ele é de outra espécie: o `guards-selftest`, que o `guards-selftest.yml`
invoca como alvo, e que fica fora do `check` de propósito porque muta arquivo versionado. A
`ci-parity-guard` não o exige de workflow nenhum pela mesma razão mecânica que não exige o `test`:
ela afere grupo de que o `check` depende, e este alvo não é um nem o outro.

O pin do `golangci-lint` mora em `.golangci-lint-version`, lido pelo `Makefile` e pelo job `go` da CI.
Antes ele morava na `ci.yml`, porque a action só aceitava a versão literal no YAML, e o `Makefile` o
extraía de lá com `awk`: um pin que vive num workflow morre com o workflow.

`make check-fast` é o loop rotineiro: os mesmos gates de `make check`, trocando `test` por
`test-short`, de modo que a suíte de browser (`internal/webtest`, `internal/portaltest`) fica de
fora. Na CI ela é coberta por dois jobs, cada um num runner próprio, serializados por dentro e com
retry: `browser-webtest` roda `internal/webtest`, e `browser-portal` roda `internal/portaltest` mais
os cinco testes de browser de `internal/httpapi`. Quantas tentativas cada um faz está declarado no
`ci.yml` e em lugar nenhum além dele, ao lado da aritmética de teto que decide o número: copiado
para cá, ele já derivou duas vezes. O laço que gasta essas tentativas é o
`scripts/browser-suite.sh`, chamado pelos dois jobs e aferido pelo `internal/browserretry`, e a
única falha que ganha tentativa além da declarada é a recusa do portão de navegador, que aborta
antes de rodar teste: uma só, e a segunda recusa relata a si mesma em vez de comprar uma terceira.
Ela não diz mais que duas recusas seguidas não são transiente, porque em 02/12/2026 o
`browser-portal` recusou nas tentativas 1 e 2 e voltou verde na 3: o que o aviso observa ficou, o
que ele previa saiu. A sondagem agora diz quanto levou também quando sobe, numa linha
`peart-browser-probe:` por binário de teste, que é a série de que a decisão sobre o
`browsergate.ProbeTimeout` precisa. A assimetria entre os dois é de custo e não de confiança, e é
ela que decide o número, porque uma tentativa do primeiro custa dezenas de minutos e uma do segundo
custa poucos, de modo que repetir o primeiro é caro. Os dois declaram `PEART_REQUIRE_BROWSER`,
que faz máquina sem navegador reprovar o job em vez de pular a suíte e relatar verde. A CI roda, e
roda depois do push: até o ramo ser empurrado, a leitura de browser que existe é a rodada local de
`make check-log` descrita adiante. Use `make check`
completo antes de um marco ou quando a mudança toca código browser-facing (`web/findings.html`, o
portal, componente em `web/js/components/`, qualquer coisa que a suíte de browser exercita de fato);
`make check-fast` no dia a dia. `check-fast` não substitui `check` como gate de release:
ele é a via rápida que abre mão da garantia de browser em troca de velocidade, nunca o critério final
antes de um push que a CI vai revisar de qualquer forma.

# Guardas do portão

Além dos testes, o `make check` e o `make check-fast` rodam guardas de texto, cada uma para uma regra
**total** no domínio em que vale, e verificável sem julgamento. Regra que exige julgamento fica
convenção escrita, nunca guarda, porque guarda cuja exceção se decide caso a caso deixa de proteger.

Duas delas carregam baseline commitada no sentido estrito desta seção, dívida herdada congelada por
assinatura e que só encolhe: a `emdash-guard` para `docs/` e a `line-length`. Quem contar arquivos de
baseline na árvore acha cinco, e os três que não entram dizem por que não: `.govulncheck-exceptions` é
exceção por julgamento, com data de expiração, e `api/route-authorization-baseline.txt` e
`web/vendor/SHA256SUMS` são lista de estado corrente revisado, que acompanha a árvore em vez de só
encolher. O "duas" se refuta contra essa definição, nunca contra um `ls`. E isso não contradiz o
parágrafo acima, justamente porque baseline aqui não é exceção por julgamento. A diferença é aferível,
e a `emdash-guard` a exerce nos dois sentidos: ela reprova tanto a linha nova que a baseline não perdoa
quanto a assinatura que sobrou depois de a linha ser arrumada, de modo que a lista só encolhe e nunca
cresce em silêncio. Quando a decisão de incluir ou não exige leitura humana do caso, aí sim a regra
não é de guarda.

- `click-guard`: nenhum `chromedp.Click` cru em `internal/webtest`. Todo clique passa por
  `ClickWhenStill`, que espera o elemento parar de se mexer e confirma que o clique chegou ao alvo,
  reprovando quando outro elemento o recebeu.
- `wait-guard`: nenhum `WithPollingTimeout` em `internal/webtest`. Espera nova usa `WaitFor(what,
  expr)`, limitada por `waitHelperLimit`, que ao desistir diz o que esperava e o último estado visto.
- `mount-guard`: todo caminho sob `/var/lib/peart` que uma unit nomeia tem um `RequiresMountsFor` que
  nomeia **aquele caminho**, não um diretório acima dele. As montagens necessárias para alcançar o
  ancestral não incluem um volume montado abaixo dele, então declarar o ancestral nunca cobriu o
  descendente. Sem isso a unit sobe antes do volume, escreve no ponto de montagem vazio, e a montagem
  esconde o que foi escrito.
- `render-isolation-guard`: o renderizador não perde o isolamento de rede que é a terceira camada de
  defesa contra a SSRF da CVE-2025-68616, e a unit de socket continua declarando o `ListenStream=`
  que o torna alcançável apesar dele. Perder qualquer das metades quebra uma das duas: sem o socket o
  sidecar ouve num loopback que ninguém disca, e sem o isolamento ele alcança todo serviço do host.
- `group-contract-guard`: as duas units declaram `SupplementaryGroups=peart-work`, e no caminho por
  container o gid compartilhado concorda entre os arquivos que o declaram, derivado de onde o grupo
  nasce e nunca escrito na guarda. O `peart-portal` não entra no grupo: ele não monta o diretório de
  trabalho, e a ausência faz parte do contrato.
- `emdash-guard`: nenhum travessão na prosa portuguesa do handbook. As páginas em português pontuam
  com vírgula, ponto e vírgula, parênteses ou dois-pontos, cada um dizendo algo que o travessão deixa
  para o leitor. As páginas em inglês não são conferidas.
- `doc-comment-guard`: comentário de documentação de declaração exportada abre com o nome dela, em
  `.go` fora de `_test.go`. Regra condicional, e por isso total: ela só fala quando o comentário
  existe, e exigir comentário onde não há é outra regra, com outras exceções. Nasceu de um defeito
  que passou pelo portão: um `var` inserido entre uma função e o comentário dela transformou aquele
  comentário na documentação do `var`, deixando a função sem a sua. Teste fica de fora porque lá a
  regra não é total, e a mensagem fala da correspondência, não pede fórmula.
- `vendor-guard`: todo arquivo de `web/vendor` e `web/portal/vendor` bate byte a byte com
  `SHA256SUMS`, e nenhum arquivo vive ali sem constar da lista. Dependência de front-end versionada no
  repositório só vale como controle se alguém conferir que ela não mudou.
- `js-syntax`: todo módulo de `web/js` e `web/portal/js` parseia como ES module.
- `dead-css`: seletor declarado e não usado reprova.
- `portal-guard`: nome de campo fora da lista revisada não aparece no contrato do portal.
- `line-length`: 120 colunas em `.go`, com dívida antiga listada em `.line-length-allow`.

As que seguem entraram depois da primeira versão desta seção e ficaram sem parágrafo até a task
THE-GUARD-LIST-CANNOT-FALL-BEHIND, que também pôs a aferição que impede a lista de atrasar de novo.
Agrupadas por assunto, porque lista plana de nomes é inventário e não explicação; o nome continua
extraível mecanicamente de qualquer forma.

**Fronteira entre as superfícies e o que cada processo alcança.**

- `portal-import-guard`: `internal/portal` não depende de `internal/httpapi`, testes incluídos.
  Afere por `go list -deps -test`, e reprova explicitamente quando não consegue listar a dependência,
  porque guarda que não lê a própria entrada não pode passar.
- `portal-isolation-guard`: a unit do portal continua declarando `InaccessiblePaths=` para
  `/var/lib/peart/evidence` e `/etc/peart/master.key`. É a metade systemd da fronteira que impede o
  portal comprometido de alcançar a evidência original e a chave.
- `deployment-isolation-guard`: a mesma fronteira na outra linguagem de implantação, o `compose.yaml`,
  onde ela é a **ausência** de duas montagens, mais o diretório de trabalho do renderizador. Alvo
  separado do anterior de propósito: leem artefatos diferentes, e um vermelho que nomeia um só é mais
  rápido de consertar.

**Contrato que precisa concordar com código.**

- `problem-vocabulary-guard`: cada especificação enumera exatamente os termos de Problem que as
  constantes Go da sua própria superfície declaram. Reprova nos dois sentidos, e as duas APIs são
  conferidas em separado porque nenhuma herda o vocabulário da outra.
- `severity-rank-guard`: a tabela de gravidade do cliente do portal cobre exatamente as severidades
  que o contrato declara, na ordem que ele declara.
- `ci-parity-guard`: duas perguntas sobre a mesma lista. A primeira, que todo grupo de que o `check`
  depende é invocado como `make <grupo>` por algum arquivo sob `.github/workflows`, é o que impede
  apagar um job de encolher o portão em silêncio. A segunda, que o job que invoca um grupo provê as
  ferramentas que aquele grupo exige, é o que faltava: nomeação não é executabilidade, e o arranjo de
  `ca9701c` deixou a CI vermelha por um mês com todos os grupos nomeados, cada job recusado pela
  ferramenta do outro. O que um grupo exige sai do `Makefile`, dos `command -v` nos preflights
  alcançáveis pela cadeia de dependências, nunca de lista escrita em Go; o que um job provê sai do
  bloco do próprio job (`actions/setup-go`, `actions/setup-python`, `go install <módulo>@<versão>`).
  Uma só ferramenta é dispensada, o `go`, com a razão escrita no código. Todo grupo declara a
  ferramenta que usa, e grupo que não declara nenhuma reprova: era nota em linha verde até
  EVERY-GROUP-DECLARES-THE-TOOL-IT-USES dar preflight ao `spec` e ao `secrets`, e nota em linha verde
  é a forma pela qual o defeito de `ca9701c` sobreviveu um mês. Verde aqui não prevê CI verde: ele
  compara o que o job provê com o que os preflights do grupo pedem, e não roda nada da CI.
- `job-ceiling-guard`: duas perguntas sobre o mesmo número, porque teto de job só quer dizer algo ao
  lado dos prazos que o job pode queimar. Que todo job de `.github/workflows/` declara
  `timeout-minutes`, com a única exceção que a própria chave impõe: job cujo corpo é chamada `uses:`
  não pode declarar, e aí o teto mora no job do arquivo chamado. A exceção é verificada e não suposta,
  porque chamada local para arquivo que a varredura não leu deixa o chamador sem teto em lugar nenhum,
  e chamada para fora do repositório reprova nomeando, por não ser mensurável. E que a soma dos prazos
  de uma passagem pelos passos cabe nesse teto: entra o `-timeout` de cada linha de script e o da
  receita de todo alvo do `make` que o script invoca, com `go test` sem `-timeout` contando os 600
  segundos que o toolchain aplica. É uma passagem e nunca o pior caso do laço de repetição, porque o
  que torna um travamento relatável é a tentativa 1 conseguir panicar e ser lida antes de alguém
  cancelá-la. O terceiro termo da desigualdade que os comentários dos jobs carregam, o resto do job
  medido nas marcas de passo de um run, não está em arquivo nenhum e continua prosa; a guarda afere a
  forma mais frouxa, soma menor ou igual ao teto, que ainda assim reprova os 60 minutos de prazo num
  teto de 40 que o `browser-portal` carregava. Lê por parser de YAML e descarta comentário antes de
  varrer um `run:`, as duas pela mesma razão das outras guardas desta família: o corpo do job `go`
  escreve `timeout-minutes: 25` dentro do comentário que explica por que o teto mudou, e o do
  `browser-webtest` escreve `-timeout 60m` dentro de um comentário de shell que o bloco literal
  carrega para dentro da string. A saída imprime soma, teto e margem de todo job, nas duas cores,
  porque o job `go` passa hoje com margem exatamente zero e verde sem número leria como folga. O
  conserto de um vermelho de soma é encurtar o prazo onde ele não é o instrumento de diagnóstico, não
  subir o teto: num teste de navegador quem nomeia o teste é o contexto por teste, nunca o `-timeout`
  do binário.
- `python-series-guard`: a série do interpretador do sidecar concorda entre as três declarações, a
  linha `FROM` de `render/Dockerfile`, todo `python-version:` sob `.github/workflows/` e, quando está
  na máquina, o binário que o `check-render` de fato roda. O Dockerfile decide, por ser o único dos
  três com digest e o único que é produção; os workflows guardavam quatro cópias literais do número e
  nada as comparava com coisa alguma, porque a `ci-parity-guard` afere qual ferramenta um job provê e
  nunca qual versão. A terceira comparação é pulada, e não reprovada, quando o interpretador não está
  na máquina: isso já reprova o portão em voz alta no `render-python-check`, e exigi-lo aqui poria uma
  dependência de Python dentro do `check-go`, cuja definição inteira é precisar só do toolchain Go,
  do `golangci-lint` e do `gitleaks`.
- `weasyprint-floor-guard`: o piso de versão do WeasyPrint concorda entre as quatro declarações que
  precisam concordar, a constante `sidecarMinVersion` de `internal/report/render.go`, o `MIN_VERSION`
  de `render/app.py` e os dois pinos de pip, e nenhum arquivo sob `.github/workflows/` nomeia um piso
  próprio. Os dois pinos são `render/requirements.in`, que é a entrada que o `pip-compile` lê e cuja
  primeira linha manda editar ele e nunca o gerado, e `render/requirements.txt`, que é a saída
  resolvida com hashes e o que a imagem do sidecar instala. Os dois são lidos porque a relação entre
  eles é de geração: o `.in` decide o que a próxima recompilação produz e o `.txt` decide o que se
  instala hoje, então ler só o segundo diagnostica o arquivo gerado quando quem precisa de conserto é
  a fonte. Nasceu com três e não com quatro, por um ticket que contou três arquivos numa árvore que
  tinha quatro, e por isso nem a contagem nem a lista de caminhos é escrita à mão na saída da guarda:
  as duas saem do que foi lido.
  A primeira asserção é lida por parse de Go e não por varredura, e o caso que separa as duas é a
  constante comentada: o texto continua no arquivo e a declaração não, e só uma das duas leituras
  percebe. Nasceu de um comentário que prometia o que nenhum mecanismo cumpria, "if this number ever
  changes, it changes in both places together", que é desejo e não aferição. A última asserção é a
  única por texto, e é sólida porque proíbe a menção em vez de exigi-la: o passo que ela substituiu
  julgava o pino contra um `(68, 0)` escrito no YAML, cópia que nada comparava com as outras. O ADR 0005 fica fora, e os dois comentários continuam nomeando ele: o piso é prosa
  lá, prosa escreve número de muitas formas, e aferir prosa pediria ou varredura, que acharia o
  número da CVE, ou um parser de prosa. A defesa que de fato recusa um sidecar rebaixado é o
  `check_version` do próprio `app.py`, que sai em vez de servir, e ela vale o que valer a
  concordância entre o piso que ele compara e o piso em que o lado Go acredita, que é o que esta
  guarda afere.
- `site-address-guard`: todo arquivo que declara o endereço do site público declara o mesmo, e a
  recusa nomeia os dois arquivos e os dois valores, porque decidir qual deles é o obsoleto é
  julgamento de pessoa. Concordância e nunca correção: a guarda não sabe qual endereço está certo e
  não tenta saber. Três formas, uma por linguagem, cada uma dizendo na própria mensagem a escrita que
  exige: o `site_url` do `mkdocs.yml`, o `SITE_STAMP_URL` do `Makefile` e o link de Markdown cujo
  texto visível começa pelo host para onde ele aponta. O domínio é o `git ls-files` inteiro e nunca
  uma lista de três caminhos, e é isso que faz um quarto declarante aparecer no dia em que nascer, em
  vez de no dia em que alguém se lembrar de estender a guarda. Nasceu de
  THE-ADDRESS-LIVES-WHERE-THE-PRODUCT-DOES-NOT, que tirou o endereço de dentro do binário: ele era
  uma constante Go, de modo que o artefato instalado no ambiente do cliente carregava o hostname do
  fornecedor, achável com `strings` e sem nada que quem revisa a política de saída daquele ambiente
  pudesse fazer com ele. Agora quem chama declara e o programa recusa sem `-url`, que é a quarta
  recusa daquele subcomando e a única que não é veredito sobre um site. Fail-closed em cinco
  direções, todas formas de ler nada e chamar isso de acordo: lista de caminhos vazia, arquivo
  ilegível, forma cujo domínio não tem arquivo nenhum, forma que não casa nada onde casava, e menos
  de dois arquivos sobrando. A última é o modo de falha da própria guarda e por isso está escrita:
  guarda sobre um declarante é satisfeita pela coisa que julga. Ela é inalcançável com as três formas
  que existem, porque os domínios delas são três extensões disjuntas, e por isso as formas chegam por
  parâmetro: recusa que nenhum caso alcança é recusa que ninguém mediu. O limite reconhecido está no
  comentário do reconhecedor de prosa: um link que intitula outro domínio com o nome dele é lido como
  declaração e reprova, e o conserto é escrever aquele link com texto em prosa, que custa menos que
  um reconhecedor tentando distinguir host de host.
  Desde EVERY-LINK-TO-THE-SITE-USES-THE-DECLARED-ADDRESS ela carrega uma segunda asserção, no mesmo
  subcomando: ninguém aponta para o site com endereço que não foi declarado. O domínio é todo link de
  todo arquivo versionado cujo host seja o declarado ou um subdomínio dele, e link para outro host
  não é assunto dela. As duas convivem e afirmam coisas diferentes: a primeira diz que os
  declarantes concordam e não sabe qual valor é o certo; a segunda sabe, porque a primeira o
  estabeleceu, e é por isso que mora no mesmo subcomando em vez de recalcular por conta própria qual
  endereço é o declarado. Prosa continua não declarando nada; o que muda é que prosa passa a ser
  conferida. Pertinência se decide pelo hostname sem a porta e concordância pela origem com a porta,
  de modo que link para o site em outra porta é alcançado pela comparação em vez de cair fora do
  domínio antes dela. O limite medido está no comentário: host irmão sob o mesmo domínio pai passa, e
  todo link velho passa a partir do dia em que o site muda de domínio, porque aí ele é
  indistinguível de link para o site de outra pessoa; cobrir o irmão exigiria lista de sufixos
  públicos para saber onde cortar. E caso que precisa escrever um endereço não declarado, como as
  expressões de mutação do próprio `guards-selftest`, escreve de modo que nenhuma URL contígua sob o
  host do site apareça em arquivo versionado: os casos dela usam endereço de linha no `sed` por essa
  razão, e não por estilo. Uma linha de `sed` não vale um arquivo de exceções.
- `image-platform-guard`: o `Dockerfile` da raiz compila na plataforma de build e escolhe o alvo por
  variável, em quatro asserções: o `FROM` do estágio de build carrega `--platform=$BUILDPLATFORM`;
  aquele estágio declara `TARGETOS` e `TARGETARCH` como `ARG` e sem valor; todo `go build` dele tira
  `GOOS` do primeiro e `GOARCH` do segundo; e nenhum outro estágio carrega `--platform`. A quarta não
  é "o estágio final não tem pino": pino em qualquer estágio que não seja o que compila põe as camadas
  base da plataforma de build sob as duas tags, que é o mesmo defeito uma camada acima do binário. Se
  um dia um estágio auxiliar precisar de pino, isso é decisão escrita, como a volta à emulação com
  CGO.
  Sem valor na segunda porque é a forma documentada de expor argumento automático de plataforma dentro
  de um estágio ("To expose one of these arguments inside the build stage redefine it without value").
  O que uma redeclaração **com** padrão faz com o valor que o BuildKit passa por destino não está
  documentado em lugar nenhum e não foi medido aqui; o risco, dito como risco, é o padrão decidir o
  alvo e a perna arm64 compilar amd64. Quem resolve a dúvida é uma construção com buildx que
  redeclare com padrão e imprima o `GOARCH` do binário resultante.
  O que a propriedade protege chega depois da assinatura: binário da plataforma de build empacotado na
  imagem de outra arquitetura, assinado e publicado com digest em log público de transparência,
  falhando com "exec format error" na máquina de quem baixou e em lugar nenhum antes. Ela afere a
  entrada e nunca o resultado, e a linha verde diz isso: binário errado por qualquer outra causa passa
  por ela, e só a inspeção da imagem publicada prova a imagem. Forma não reconhecida reprova nomeando
  a leitura que falhou, em vez de contribuir zero: arquivo ilegível, nenhum estágio `build`, mais de
  um, nenhum `go build` dentro dele, ou diretiva `escape` de parser. Esta última invalida a leitura e
  não o arquivo: a junção de continuação assume barra invertida, e com outro caractere de escape a
  guarda julgaria linhas mal juntadas em silêncio. Junta continuação antes de julgar porque os dois
  `go build` da árvore vêm quebrados, e guarda que lesse linha física não leria nenhum dos dois.
- `native-library-guard`: os declarantes da lista de bibliotecas nativas do renderizador nomeiam o
  mesmo conjunto de pacotes. São quatro, em três linguagens: o `RUN` do `render/Dockerfile`, o passo
  de qualquer workflow que instale pacote, e as duas páginas de pré-requisitos do handbook. A
  concordância era prosa, e o comentário do passo dizia isso em voz alta, "it is prose and not a
  mechanism, so the two move together only if whoever edits one reads this line". Falhou duas vezes
  seguidas: o `libharfbuzz0b` ficou fora do workflow enquanto estava na imagem, e o vermelho que isso
  devia produzir foi coberto por acidente do runner, que puxa harfbuzz pelo pango; depois o
  `libharfbuzz-subset0` faltou nos dois, e o custo foi uma rodada de CI vermelha cuja causa levou uma
  rodada inteira de investigação. Duas falhas do mesmo invariante em tarefas consecutivas é falta de
  regra, não falta de atenção.
  Nomeia os dois conjuntos e não decide qual está certo, no molde da `site-address-guard`: qual das
  duas listas é a obsoleta é intenção, e varredura nenhuma tem a evidência disso. O domínio dos
  workflows é o diretório, porque quem esquece a biblioteca é o próximo arquivo, e o das páginas é
  uma lista de dois caminhos nomeados, porque toda invocação de `apt` numa página de pré-requisitos é
  um install de pré-requisito e sobre `handbook/**.md` isso deixaria de valer. Reusa o que já existe
  para ler cada forma: o `dockerfileLines` e a recusa de diretiva `escape` do `image-platform-check`,
  o `readWorkflowDocs` e o `scriptLines`, que é o que descarta comentário de shell antes de contar.
  Pacote que um declarante instala de propósito e que não é do conjunto vai no
  `.native-library-extras`, com razão obrigatória e a lista só encolhendo, na forma da
  `.go-install-pin-exceptions`. São dois no primeiro dia, o `python3` e o `python3-venv`, e a razão é
  a assimetria real entre instalar num host e instalar sobre uma imagem cujo base já carrega o
  interpretador. Ela não é derivável desta árvore, porque o que o `python:3.12-slim` provê não está
  escrito em lugar nenhum aqui, e é por isso que está declarada em vez de julgada na hora da recusa.
  Falha fechada em sete direções, e todas são formas de relatar acordo que não foi medido: declarante
  ilegível, declarante nomeado sem invocação de install, invocação sem pacote nenhum, token que não é
  flag nem nome de pacote Debian, domínio de workflow sem arquivo ou sem nenhum que instale, menos de
  dois declarantes sobrando, e declaração que nenhum declarante nomeia. A última direção é o ratchet;
  a penúltima é o modo de falha da própria guarda, o mesmo que a `site-address-guard` escreveu
  primeiro. O conjunto vazio concordando com o conjunto vazio é o único resultado que esta guarda não
  pode imprimir como verde.
  Nasceu junto com a saída de um quinto declarante. O `README.md` nomeava
  `libpango-1.0-0 libpangocairo-1.0-0` como o equivalente Linux do `brew install pango`, com a
  ressalva escrita "not verified in this session": um pacote que não está no conjunto testado, numa
  orientação de instalação na porta de entrada de um repositório público. Ele aponta para a página de
  pré-requisitos agora, pela mesma razão que já aponta para o handbook nos procedimentos de instalação
  direta e de verificação, "the handbook owns that procedure, and two copies diverge".

- `route-assembly-guard`: toda função `Register...Routes` exportada de `internal/httpapi` está na
  `RegisterAllRoutes`, que é a montagem única das famílias de rota da superfície interna. Antes dela
  havia quatro listas (o servidor real, o `AllRoutePatterns`, o App da suíte de browser e o
  `newTestMux`), e rota nova precisava ser lembrada nas quatro: esquecer uma falhava num contexto só
  e em silêncio, com tela renderizando vazio sobre 404 que ninguém procurava, ou com caso de teste
  cuja frase "não respondeu 200" é igualmente verdadeira para recusa e para rota inexistente. Dois
  nomes são pulados, por nome e não por regra: a `RegisterWebUIRoutes`, que serve a árvore estática
  no outro roteador e poria `/` no conjunto de padrões da API, e a própria `RegisterAllRoutes`, que é
  a montagem e não uma família. A busca descarta a linha de assinatura, senão a guarda se dava por
  satisfeita ao se achar nela.
- `route-authorization-guard`: a autorização que cada rota declara bate com a linha dela em
  `api/route-authorization-baseline.txt`, que é a lista revisada por pessoa. Confere nos três
  sentidos, rota registrada e ausente da baseline, linha da baseline sem rota que a registre, e rota
  presente nas duas com autorização diferente, e imprime as duas contagens, porque baseline que olha
  num sentido só é como a do `emdash-guard` deixou de medir em 05/10. É pergunta diferente da que o
  `TestEveryDeclaredAuthorizationIsEnforced` responde, e as duas são de propósito independentes: o
  teste prova que a implementação obedece ao que a rota declara, o que é consistência, e não pode
  provar que o declarado está certo, porque mutar a declaração move a referência dele junto; a
  baseline prova que o declarado é o que alguém revisou. Encadear as duas recria a circularidade do
  outro lado. Regenerar é `make route-authorization-baseline`, deliberado: o diff daquele arquivo é
  o artefato de revisão de segurança, e o risco de alguém regenerar por reflexo não tem mecanismo
  contra, tem o comentário dizendo o que o arquivo é.
- `guard-list-guard`: toda guarda que o `check-go` executa está nomeada nesta seção, e todo nome
  citado aqui existe como alvo. Reprova nos dois sentidos. O escopo é o sufixo `-guard`, e essa é a
  regra inteira: alvo do `check-go` sem o sufixo é ferramenta ou checagem de outra natureza e não
  entra nesta aferição. `fmt-check`, `vet` e `lint` são exemplos disso, não o conjunto; alguns dos sem
  sufixo têm linha própria nesta seção de qualquer forma, como `line-length` e `js-syntax`.
- `subcommand-reach-guard`: todo subcomando que a tabela de comandos declara com `kindChecking` é
  invocado por algum alvo **alcançável a partir do `check`**, salvo o que estiver declarado em
  `.subcommand-reach-exceptions` com a razão ao lado. É o terceiro elo de uma corrente que tinha dois:
  a `guard-list-guard` afere alvo contra documento, a `ci-parity-guard` afere grupo contra workflow, e
  nada afirmava que um subcomando de checagem roda em lugar nenhum. Sem ela, um `*-check` novo pode
  existir, estar na tabela, ter teste próprio e não rodar, com tudo verde; guarda que não roda é pior
  que guarda inexistente, porque a lista diz que ela existe. Quase aconteceu: o `site-address-check`
  entrou no `check-go` à mão, e esquecer aquela linha teria deixado a guarda parada sem um sinal.
  A pergunta é alcance e nunca "existe um alvo que o chame", porque alvo que nada invoca é o mesmo
  buraco uma camada acima: ela caminha o grafo do `Makefile` transitivamente desde o `check`, com a
  maquinaria do `ci-parity-check` reusada em vez de uma segunda caminhada que divergiria da primeira
  sem nada comparando as duas. A tabela é lida por parse de Go e não por varredura, pela razão que a
  `weasyprint-floor-guard` escreve: entrada comentada deixa o texto no arquivo e tira a declaração, e
  só uma das duas leituras percebe. O nome do subcomando é o que conta e nunca a forma da invocação,
  que aparece com `-list`, `-json` e `-0` em alvos diferentes. A exceção é declaração e não supressão,
  na forma da `.go-install-pin-exceptions`: razão obrigatória, linha que não casa com nenhum
  subcomando reprova, e linha que nomeia subcomando que o portão já alcança reprova também, de modo
  que declaração gasta não sobrevive à razão dela. São duas no primeiro dia, e a segunda a própria
  guarda achou na primeira execução, contra um censo de ticket que previa uma: o `site-stamp-check`,
  que lê um host na internet, e o `sbom-merge-frontend`, que é caminho de release e exigiria o
  `cyclonedx-gomod` em toda máquina que lê o portão. O limite dela está escrito no código: invocação
  dentro de comentário de shell numa linha de receita seria lida como invocação. Comentário de
  Makefile na coluna zero já está fora de alcance, e a árvore tem um desses citando
  `./cmd/peart portal-fieldcheck`, que é exatamente o falso positivo que uma varredura de texto
  marcaria.
- `scheduled-group-guard`: todo grupo declarado em `.scheduled-groups` é invocado por algum workflow
  que carrega agendamento com `cron`. É o complemento da `ci-parity-guard`, que pergunta se algum
  workflow nomeia o grupo e nunca quando ele roda, e o buraco foi medido e não suposto: apagando o
  `.github/workflows/vuln-nightly.yml` inteiro, aquela guarda continua verde, porque a `ci.yml` segue
  invocando `make check-vuln` no push. Apagar o arquivo não encolhe o portão, encolhe o relógio, e
  nada notava. Duas recusas, com textos que não se confundem, porque são defeitos diferentes com
  conserto diferente: grupo declarado sem workflow agendado que o invoque é relógio removido, e o
  portão continua rodando o grupo; linha nomeando alvo de que o `check` não depende é a declaração
  obsoleta, e nenhum relógio saiu do lugar. A primeira lista todo arquivo que invoca o grupo com os
  gatilhos que ele declara, que é o que separa as duas formas de perder o relógio sem abrir
  diretório: o arquivo que ficou e perdeu o `schedule` aparece sob os gatilhos restantes, e o que foi
  apagado não aparece em lugar nenhum. **Não é recusa** grupo agendado sem declaração: declarar é
  opcional por desenho, porque a decisão de que um grupo precisa de relógio não é obrigação dos
  outros. Isso é desenho e não descrição da árvore, e vale dizer que não há caso vivo dele hoje: o
  `site-stamp.yml`, o outro workflow agendado, invoca o alvo solto `site-stamp-check` e grupo nenhum.
  O declarante corre ao contrário dos arquivos de exceção vizinhos, e o cabeçalho dele diz a direção,
  porque é dela que sai o que uma linha órfã significa: lá a linha perdoa um achado e órfã é exceção
  gasta, aqui a linha acrescenta exigência e órfã é declaração que deixou de nomear um grupo.
  `schedule:` sem `cron` embaixo não conta como relógio, porque gatilho que nunca dispara é a forma
  de verde vazio que o mecanismo inteiro existe para recusar. O limite está dito no comentário do
  alvo: ela afirma que o gatilho existe, nunca que a rodada aconteceu, e o GitHub desabilita
  agendamento em repositório público após 60 dias sem atividade, com Actions indisponível
  indistinguível de manhã verde. A exigência mora numa linha que alguém pode apagar, de propósito:
  apagar é o ato explícito de decidir que o grupo não precisa mais de relógio, com a razão saindo do
  diff junto, e por isso não há catraca nenhuma aqui. Zero declarações é estado legítimo, e o censo
  diz que nada foi exigido em vez de imprimir verde seco.

**Conteúdo do banco a caminho de um terminal.**

- `cli-escape-guard`: arquivo `.go` não-teste sob `cmd/` que importa `internal/store` não chama
  `fmt.Fprint...` nem `fmt.Print...`; toda escrita passa pelo `writef`/`writeln` do próprio binário
  (`cmd/peart/output.go`, `cmd/peart-portal/output.go`), que roda `content.Terminal` sobre os
  argumentos e sobre a linha renderizada. O domínio é o import porque é o que uma varredura consegue
  decidir: qual arquivo pode alcançar valor que veio do banco. "Todo sítio que imprime valor do
  banco" exige julgamento por argumento e por isso não é guarda, e um nome de exibição é texto livre
  enquanto um ULID não é, de modo que a regra total disponível é a da fronteira de escrita e não a do
  valor. Nasceu de THE-TERMINAL-DEFENCE-GETS-INSTALLED: a `content.Terminal` existia, tinha teste, e
  não tinha um único chamador de produção, enquanto o `peart user list` imprimia `email` e
  `display_name` crus. Duas coisas ficam fora do alcance dela, e as duas são cobertas por teste e não
  por varredura: o `writef` deixar de sanitizar, que o
  `TestRunUserListStripsTerminalEscapesAndKeepsTheNameReadable` reprova, e um valor do banco passado
  para arquivo sob `cmd/` que não importe `internal/store`, que é a evasão que sobra e aparece em
  revisão por mover o valor de arquivo.

**Licença, procedência e o que entra no repositório.**

- `licence-header-guard`: todo `.go` e `.js` autorado carrega o cabeçalho SPDX `AGPL-3.0-only`.
  `web/vendor` e `web/portal/vendor` ficam fora, porque não são autorados aqui.
- `catalogue-licence-guard`: cada arquivo de catálogo carrega o identificador CC do seu diretório,
  `CC-BY-4.0` em `catalogs/crosswalks/` e `CC-BY-SA-4.0` no resto.
- `store-mode-guard`: todo `os.MkdirAll`, `os.WriteFile` e `os.OpenFile` de `internal/store` passa o
  modo por constante nomeada, nunca por literal octal. São quatro nomes, dois em `servedmode.go` para
  o que o portal serve e dois em `privatemode.go` para o que ele nunca deve alcançar, e cada par diz
  no próprio comentário o que faz um arquivo ser de um tipo ou do outro. Nasceu de
  THE-SIGNED-ARTEFACT-IS-BORN-READABLE-TOO: o artefato assinado nasceu `0600` ao lado de um relatório
  que nascia `0640`, os dois literais digitados à mão, e número nenhum carrega intenção que uma
  checagem possa conferir. Write que precise de um quinto modo ganha uma quinta constante com a razão
  escrita, nunca exceção na guarda. Teste fica de fora: lá o modo é cenário, não decisão sobre o que
  a instalação guarda.
- `binary-guard`: nenhum arquivo versionado é executável compilado, ELF, Mach-O ou PE, qualquer que
  seja o tamanho ou o nome.
- `sign-off-guard`: todo commit que não seja merge na janela carrega `Signed-off-by`, e
  carrega uma vez: a mesma linha repetida reprova, duas linhas diferentes passam. A distinção é o
  desenho inteiro, porque commit escrito a quatro mãos certifica uma vez por autor, e linha repetida
  não certifica duas vezes, só faz quem lê o histórico perguntar se houve dois atos. A comparação
  colapsa espaço em volta e ignora caixa, e conta exatamente a forma de linha que a aferição de
  presença já reconhece. Essa metade é provada pelos casos de `internal/makefile` e não pela
  `guards-selftest`: aquele arranjo muta arquivo versionado e roda o alvo contra esta árvore, e o
  assunto desta guarda é mensagem de commit, então plantar o defeito aqui exigiria reescrever o
  histórico. A variável que move a janela existe desde THE-SWEEP-READS-THE-COMMITS-THE-PUSH-BRINGS,
  e não muda isso: mensagem de commit não é arquivo versionado que aquele arranjo possa mutar. A
  regra sempre esteve no `CONTRIBUTING.md` e no checklist daqui, e a única coisa que a
  verificava era um job da CI preso em `if: github.event_name == 'pull_request'`, num fluxo que
  empurra direto para a `main` e nunca abre PR: o job jamais rodou, e cinco commits chegaram à
  `origin/main` sem o trailer. A janela vai do que `WINDOW_BASE` nomeia até o `HEAD`, com
  `refs/remotes/origin/main` como padrão, porque é onde o conserto custa um `--amend -s`, e porque
  dez commits de agosto e setembro não o têm e reescrever história empurrada não está em questão.
  Merge é pulado por `--no-merges`, não por lista de hash: um merge não traz declaração de autoria de
  ninguém, o conteúdo veio dos dois pais e cada um foi assinado por quem o escreveu. Janela que não
  resolve é vermelho e não passe livre: em clone novo, ou com o ref podado, `origin/main` não nomeia
  nada, e medir o intervalo vazio anunciaria que está tudo assinado sem ter lido um commit.
- `action-pin-guard`: toda ação de terceiro que um workflow roda é nomeada por commit, com a tag que
  aquele commit carregava no momento do pino escrita ao lado, e referência local (`uses: ./...`) fica
  isenta por já estar fixada pelo commit em que o chamador roda. Tag de ação é ponteiro que o dono do
  repositório dela reaponta quando quiser, e o `release.yml` é o único workflow desta árvore que
  escreve fora dela, com `contents: write`, `packages: write` e `id-token: write`: por tag, o que roda
  com essas três permissões muda sem um commit aqui. O domínio é o diretório e nunca uma lista de
  arquivos, porque quem esquece o pino não é um dos quatro workflows que existem, é o próximo. Lê por
  parse de YAML, pela mesma razão da família de teto: dois workflows mencionam `uses:` dentro de
  comentário, ao explicar por que job cujo corpo é chamada não declara teto próprio, e varredura por
  texto teria de recortá-los à mão. A tag sai do comentário de linha, que é justamente o que um parse
  do documento simples descartaria, e o `yaml.v3` a guarda no nó de valor. Reprova por não ter lido
  arquivo nenhum, em vez de passar: varredura sobre diretório vazio que imprime verde dá status a uma
  medição que não houve, e aí o caminho de release leria como fixado por ninguém ter olhado. Afere
  forma e nunca valor de SHA, e é isso que faz o PR do dependabot, que move os 28 pinos e os 28
  comentários de uma vez, passar sem ninguém editar lista de SHA guardada em outro lugar; lista assim
  transforma a atualização em trabalho manual, que é como um pino envelhece.
- `checkout-credential-guard`: toda ocorrência de `actions/checkout` declara
  `persist-credentials: false`. Por padrão a ação grava o token do job no `.git/config` do runner, e
  nada nesta árvore lê esse credencial: nenhum workflow roda `git push`, `fetch`, `pull` ou `remote`,
  nenhum declara submódulo, e os dois passos que escrevem para fora recebem o token por parâmetro, o
  `gh release create` por `GH_TOKEN` e o `docker/login-action` por `password:`. No job de binários do
  `release.yml` esse credencial que ninguém usa fica ao lado de `contents: write`, de modo que
  qualquer passo daquele job, inclusive um de ação de terceiro, encontra ali uma credencial capaz de
  empurrar para este repositório. Afere o valor e nunca a presença da chave: `persist-credentials:
  true` é o padrão escrito em voz alta em vez de removido, e guarda que medisse presença o daria por
  verde. É guarda própria e não um segundo braço da `action-pin-guard`, porque o nome é o que aparece
  no vermelho e uma `action-pin-guard` reprovando por causa de credencial manda quem lê investigar a
  pergunta errada; só o parse é compartilhado, pelo `readWorkflowDocs`. Julga a ação que esta árvore
  usa, `actions/checkout`, por esse caminho exato: um fork dela escaparia, e casar qualquer coisa
  terminada em `/checkout` acusaria ação sem relação com essa. Adotar um fork é decisão, e vem
  acompanhada de a guarda aprender o nome novo. O dia em que um job precisar empurrar por git ela
  reprova, e é o comportamento desejado, dito na própria mensagem de recusa: devolver credencial a um
  job passa a ser decisão escrita em vez de herança do padrão da ação.
- `go-install-pin-guard`: todo `go install` que um workflow roda nomeia versão, e não ponteiro móvel,
  salvo o que estiver declarado em `.go-install-pin-exceptions` com a razão ao lado. É a irmã da
  `action-pin-guard` uma camada abaixo: aquela congela a ação, esta congela a ferramenta que um passo
  instala à mão, e a razão é a classificação que o próprio `Makefile` faz dos checks deste portão.
  Detecção de segredo é check movido para o código, que "only change result when the code does", e
  `@latest` contradizia isso no ato da instalação: o resultado passava a mudar quando a ferramenta
  mudava, numa rodada que ninguém disparou, e vermelho sem commit atrás é lido como flake antes de ser
  lido como achado. Lê por parse de YAML, pela mesma razão das outras desta família, e o que uma
  varredura por texto acusaria está na árvore em duas formas, as duas instalando nada: a expressão
  aparece na prosa do orçamento de teto do `release.yml`, que é comentário de YAML e um parse nunca vê,
  e aparece em comentário de shell dentro de um `run:`, que o `scriptLines` descarta junto com todo
  comentário. Quantas linhas de cada forma existem não se escreve aqui, porque o próximo comentário que
  cite a expressão muda o número e nada relaciona as duas coisas: a primeira versão desta passagem
  nasceu errada por isso, no mesmo commit que acrescentou uma dessas linhas. O número vivo é o da linha
  de censo que a guarda imprime a cada execução, que o log de portão registra, e é dela que sai quantos
  argumentos existem, quantos nomeiam versão e quantos estão declarados.
  Julga o ref pelo que uma versão parece, e não por lista dos ponteiros que o Go aceita: lista de
  proibidos deixa passar todo nome de ramo, que é tão móvel quanto `@latest` e sem a visibilidade.
  Passa versão, commit de quarenta caracteres e expansão de variável do shell, que é a forma pela qual
  as duas ferramentas pinadas desta árvore leem o arquivo de versão delas; expressão de workflow
  (`${{ ... }}`) não passa, porque versão vinda de payload de evento não é propriedade do commit. A
  evasão que sobra é `version=latest` atribuído acima do install, e ela aparece em revisão, o mesmo
  limite que o comentário da `cli-escape-guard` desenha. A exceção é declarada em arquivo e nunca
  comentada no YAML, na forma que a `.documented-procedure-variants` estabeleceu: razão obrigatória,
  linha que não casa com nenhum install reprova, e por isso a lista só encolhe. A única declarada é o
  `govulncheck`, com a razão que o `vuln-tool-check` já escreve, que é o caso em que o `@latest` é o
  certo: scanner de vulnerabilidade mais velho que o próprio banco é a única ferramenta deste portão
  cuja versão mais nova é sempre a correta.

- `pull-request-reach-guard`: nenhum workflow filtra o gatilho `pull_request` por caminho, nem com
  `paths` nem com `paths-ignore`. O GitHub não roda nem relata workflow que o filtro exclui, de modo
  que checagem obrigatória fica pendente enquanto o pull request estiver aberto e o merge espera uma
  resposta que não pode chegar. As duas metades desta árvore tinham o defeito, em formas opostas: a
  `ci.yml` filtrava por `paths-ignore` e a `docs.yml` por `paths`, uma lista de exclusão e uma de
  inclusão, instruções contrárias com a mesma consequência, e é por isso que a guarda lê a chave e
  nunca o sentido dela. O gatilho `push` fica com o filtro dele, e a assimetria é o desenho: no push
  ninguém espera resposta, então pular uma rodada num commit de licença não custa nada. Domínio é
  todo arquivo sob `.github/workflows` e nunca uma lista de nomes, porque quem carrega o próximo
  filtro é o próximo arquivo. Lê por parse de YAML, pela mesma razão da família de teto, e com um
  detalhe que separa parse de varredura aqui: em YAML 1.1 a chave `on` é o booleano verdadeiro, de
  modo que decodificar o documento num mapa de Go guarda o gatilho numa chave que não é a string
  "on", e busca por "on" não acha nada num arquivo que a tem. A chave é alcançada caminhando o
  `Content` do mapa e comparando o valor escrito do nó. Não existe arquivo de exceção, de propósito:
  filtro que alguém precise de verdade ali é divergência a reportar com o caso concreto. O
  `pull_request_target` fica fora, por ausência nesta árvore e porque ele roda com os segredos do
  repositório base, pergunta maior que filtro de caminho e que não se decide em silêncio dentro de
  uma guarda. Reprova por não ter lido arquivo nenhum e por nenhum workflow declarar `pull_request`,
  a segunda sendo o próprio assunto da guarda na forma mais forte: aí nenhum pull request alcança
  portão nenhum.

**Front-end e documentação.**

- `undeclared-guard`: nome referenciado em JS e declarado em lugar nenhum reprova. Não é verificador
  de tipos, e nome importado que o módulo de origem não exporta passa.
- `wordmark-home-guard`: página do portal que carrega o componente de identidade carrega também o
  link do wordmark para a home, e vice-versa. Uma das duas sozinha reprova.
- `handbook-modes-guard`: comando do handbook não ensina a pôr diretório governado num modo que a
  instalação não cria. Lê o comando e o caminho que ele de fato toca, não qualquer octal perto de
  qualquer caminho, que era como a versão anterior lia ADR e ano de CVE como modo de diretório.
- `documented-procedure-guard`: cada um dos dois comandos de verificação de release tem uma forma só
  na árvore, depois de juntar continuação por barra invertida, achatar espaço em branco e descartar o
  marcador de comentário. O domínio é `handbook/**/*.md` mais `.github/workflows/*.yml`, por diretório
  e nunca por lista de arquivos, e zero sítio para um grupo reprova, porque acordo relatado sobre
  nenhuma cópia é a forma que a `action-pin-guard` recusa. A população foi medida antes de a guarda
  existir, sete cópias do comando de blob e cinco do de imagem, uma forma cada, então ela nasce verde
  e o que afere é que um conserto alcance todas as cópias ou nenhuma. O que ela **não** diz está na
  própria mensagem de recusa: doze cópias idênticas de um comando errado passam, e verde aqui é
  igualdade e nunca correção. Variante deliberada entra por `.documented-procedure-variants`, com a
  razão obrigatória na mesma linha, e a lista só encolhe, porque declaração que não perdoa nada
  reprova: é a simetria que a `.line-length-allow` não tem. O extrator é a parte que erra e já errou,
  com janela de tamanho fixo acusando divergência que era artefato dela, de modo que o autoteste
  planta os dois feitios, o comando dobrado em quatro linhas numa página e em três dentro de
  comentário de YAML. A ADR 0026 cita o mesmo comando e fica fora do domínio de propósito: ADR é
  registro histórico que não se edita, então incluí-la obrigaria a reescrever história para calar uma
  guarda. Quem contar cópias na árvore acha oito do comando de blob, e a oitava é aquela.
- `handbook-methodology-guard`: nenhuma página do handbook diz que um engajamento adota mais de uma
  metodologia, nem funde os dois conceitos no termo "framework de metodologia". O engajamento adota
  no máximo uma metodologia (`engagement_methodology` tem chave primária no próprio `engagement_id`)
  e adota quantos frameworks o escopo pedir (`engagement_framework`), e o manual ensinava a
  cardinalidade errada em oito linhas de quatro páginas nas duas línguas. A guarda julga a forma do
  termo e a forma da frase de adoção, nunca a proximidade das palavras, porque a página que existe
  para distinguir os dois conceitos precisa nomear os dois na mesma sentença. Ela achata a página
  antes de medir, com fronteira de bloco: termo quebrado por quebra de linha ou vestindo `**` conta
  (quatro das dez ocorrências eram assim, e busca por linha não achava nenhuma), e título colado no
  parágrafo seguinte não conta. Negação está fora do alcance dela, e a mensagem diz isso: o limite se
  escreve pela positiva. O conjunto de páginas é `handbook/*.md` mais o `README.md`, nomeados um a
  um e resolvidos em chamadas separadas, de modo que padrão que não casa nada reprova nomeando o
  padrão: a primeira página repetia a frase com as duas camadas de uma vez e ficou fora do alcance
  até THE-FIRST-PAGE-COUNTS-IT-TOO. O `CLAUDE.md` fica de fora por nome, e não por acaso de padrão,
  porque é onde esta guarda é descrita, com o termo fundido citado de propósito e dentro de uma
  negação; estender o conjunto para todo markdown da árvore faz a guarda condenar a própria
  descrição, e o autoteste tem o caso que prova isso.
- `support-promise-guard`: a promessa de janela de suporte mora no `SECURITY.md` e em lugar nenhum
  mais. Duas asserções: nenhuma das três redações conhecidas aparece sob `handbook/` ou `docs/`, e o
  declarante continua afirmando a inglesa exatamente uma vez. A segunda é o que faz "um declarante"
  querer dizer um: sem ela a guarda se satisfaz com uma árvore onde a promessa foi apagada, que é a
  outra forma de ficar sem política, e guarda sobre um declarante que nunca lê o declarante é
  satisfeita pela coisa que julga. Ela julga redação e nunca sentido, e isso está dito na própria
  recusa: é uma guarda sobre as redações conhecidas desta promessa, não sobre qualquer promessa de
  suporte que alguém venha a escrever com outras palavras. Nasceu de uma reversão de decisão no
  adendo a THE-SUPPORT-PROMISE-HAS-ONE-DECLARANT, cujo argumento original era que um declarante só
  não tem concordância a manter: o argumento cobria concordância e não cobria detecção, e detecção
  foi o que falhou. O censo que contou os declarantes procurou quatro frases inventadas, e a página
  em português não usa nenhuma das quatro, de modo que ela atravessou inteira a tarefa que existia
  para removê-la; o `tools/handbook_check.py` também não a viu, porque compara contagem de seções do
  par de páginas e nunca as palavras delas. O `docs/` entra inteiro, `docs/adr/` incluído, e ali um
  achado é o único sem conserto ordinário, porque ADR é registro histórico que não se edita: hoje
  nenhum ADR escreve qualquer das três formas, e no dia em que escrever a decisão é uma exclusão
  nomeada, como a ADR 0026 na `documented-procedure-guard`, nunca reescrever história para calar uma
  guarda. Negação está fora do alcance dela, como na `handbook-methodology-guard`, e página que
  precise de uma destas frases por outra razão é divergência a reportar com o caso concreto, não
  exceção declarada de antemão.

**Suíte de navegador.**

- `browser-run-guard`: nenhum `chromedp.Run(` nu em arquivo de teste das três suítes de navegador.
  Todo bloco passa por `browserrun.Run`, que tem a mesma semântica e, quando uma ação falha, nomeia
  qual delas era, o tipo Go dela, quanto tempo estava em voo e o que as anteriores custaram. O
  `chromedp.Run` nu reporta só que o bloco não terminou, que é o relatório que a família de teto vem
  dando. A medição dessas falhas mora no comentário do alvo, no `Makefile`, e é lá que ela carrega os
  termos que a tornam refutável: quantas falhas, em quantos nomes de teste, em quantos logs de portão.
  Os sítios em arquivo não-teste de `internal/webtest` ficam de fora: são helpers que já rodam dentro
  de contexto com executor, e para este helper cada um deles é uma ação só.
- `chain-guard`: nenhuma expressão de navegador encadeia a partir de uma busca por predicado, nas três
  suítes que usam chromedp. Encadear em cima de um elemento que a busca pode não ter achado produz
  erro que não diz o que faltou.

O raciocínio por trás das duas primeiras, e as armadilhas que elas não cobrem, estão em
`docs/browser-test-conventions.md`.

# A varredura de segredo lê a árvore e os commits

O `secrets` não está na lista de guardas acima pela razão mecânica que a `guard-list-guard` escreve:
o escopo dela é o sufixo `-guard`, e `secrets` é ferramenta, não guarda de texto. Fica aqui porque
desde THE-SECRET-SCAN-READS-THE-COMMITS-TOO ele responde duas perguntas e não uma.

`gitleaks dir` lê o que está no disco, que é o que a instalação embarcaria. `gitleaks git` lê os
commits da janela, que é o que um repositório publicado expõe. A segunda a árvore não
consegue responder por construção: segredo que entra num commit e sai no seguinte desaparece da
árvore e fica permanente no histórico, e até o alvo passar a ler commit nada no portão teria visto.
Depois da publicação essa metade é a última checagem antes de um segredo virar público e
irreversível, que é a razão pela qual ela existe.

A janela é a mesma da `sign-off-guard` e pelo mesmo motivo, e janela que não resolve é vermelho pelo
mesmo motivo também: `origin/main` não nomeando nada deixa o intervalo vazio, e intervalo vazio
relataria todo commit limpo sem ter lido um. O histórico inteiro **não** está no portão; ele foi
medido uma vez antes da publicação, com o resultado no relatório daquela tarefa.

A base da janela é dita, não deduzida, e isso é THE-SWEEP-READS-THE-COMMITS-THE-PUSH-BRINGS. Num
push para a `main`, `refs/remotes/origin/main` é a própria ponta empurrada, de modo que
`origin/main..HEAD` é vazio por construção: medido no log do job Go de 01/12/2026, "secrets: reading
the 0 commit(s) in origin/main..HEAD". Como esta árvore empurra direto para a `main` e quase não
abre pull request, isso era quase todo o tráfego, e a metade de commits nunca leu um commit na CI.
Quem conhece o evento diz a base, por `WINDOW_BASE`: na CI ela vem do payload, a mesma janela que o
job de DCO monta ao lado, e localmente o padrão continua `refs/remotes/origin/main`. Força-push na
`main` e primeiro push de um ramo passam a reprovar, porque a base que o evento entrega não resolve,
e o conserto é olhar, nunca desligar. A variável é uma só para os dois alvos porque a janela é uma
só, e o que ela consegue encolher no portão local é o mesmo que já se encolhe não rodando o alvo; na
CI ela mora no diff do workflow, que é onde alguém a revisa.

Três detalhes que custaram medição e por isso ficam escritos. O `-m` é o que faz a varredura ler
merge, porque `git log -p` não mostra patch de commit de merge: sem ele a invocação lê 908 dos 914
commits deste histórico, e quatro dos seis merges carregam arquivo que difere dos dois pais. O `-v`
é o que faz o vermelho dizer onde, senão a saída é `leaks found: 1` e mais nada, e quem lê o vermelho
vai procurar à mão; o `--redact` vem junto e não é opcional, porque essa saída cai num `check-log` e
a linha do achado levaria o segredo para dentro de mais um arquivo em disco, escrito justamente pela
checagem que existe para impedir cópias dele. E a configuração é passada explícita em vez de deixada
para a quarta regra de precedência do gitleaks, que resolveria o mesmo arquivo: o contrato é que as
duas varreduras leiam a mesma configuração, e contrato que vale por coincidência de ordem de
resolução não é aferível.

O caso da metade de árvore está na `guards-selftest`, e o segredo plantado por ele é gerado em tempo
de execução, de `/dev/urandom`: literal de segredo escrito no `Makefile` seria encontrado pela
própria varredura que o caso testa, e a primeira versão de qualquer caso assim reprova o portão em
vez de prová-lo. A metade de janela não cabe lá, pela mesma razão que a da `sign-off-guard` não
cabe, e os casos dela ficam em `internal/makefile/secrets_test.go`, que constroem um repositório
próprio e rodam este alvo contra ele.

# Exceção datada no portão de vulnerabilidade

Esta checagem não está na lista acima por uma razão mecânica, e vale dizê-la para quem for procurar:
aquela seção é o que o `check-go` roda, a `guard-list-guard` afere exatamente isso nos dois sentidos,
e esta precisa do `govulncheck`, então mora no `check-vuln`. Pôr o nome lá deixaria a lista
prometendo guarda que o grupo não executa, que é a metade "phantom" daquela aferição.

O alvo `vuln` roda o `govulncheck` com `-format json` e o veredito é do `vuln-exception-check`, não
do código de saída do scanner. A diferença importa porque o `govulncheck` reporta três
profundidades, e só a mais funda significa "este código é afetado": achado cujo primeiro passo do
trace nomeia uma função foi alcançado por caminho de chamada real, enquanto o que para no pacote ou
no módulo foi apenas importado ou requerido. A checagem fica com o conjunto de nível de símbolo, que
é o mesmo que o texto do `govulncheck` conta em "Your code is affected by", e compara com
`.govulncheck-exceptions`.

Esse arquivo é versionado, uma exceção por linha, com identificador, data de expiração e razão. Nada
de `nolint`, nada de variável de ambiente: a exceção é artefato de revisão de segurança e vive no
diff, onde alguém a lê.

A checagem reprova em três direções, e são três porque uma só devolveria o problema que ela existe
para resolver:

- **achado alcançado que ninguém declarou**, que é o comportamento que o alvo sempre teve;
- **exceção cuja data passou**, nomeando identificador e data. O vermelho na data é o pedido de nova
  decisão, nunca convite a empurrar a data para a frente. Exceção sem prazo é supressão permanente
  com outro nome;
- **exceção para identificador que o `govulncheck` não acusa mais**, para que a lista só encolha. É a
  simetria que a `.line-length-allow` não tem, e a falta dela lá custou noventa assinaturas que não
  correspondem a nenhuma linha da árvore.

Fail-closed no que não conseguir ler: stream vazio, truncado, ou sem o objeto `config` que toda
rodada emite, tudo isso é erro e não resultado vazio, porque "nenhum achado" é exatamente o que um
portão de vulnerabilidade não pode concluir por acidente. Arquivo de exceções ausente é zero
exceções, que só torna o portão mais rígido.

O sidecar Python tem a sua metade desde THE-PYTHON-SIDECAR-GETS-ITS-OWN-VULNERABILITY-GATE, e ela é
alvo irmão e não reuso: `vuln-python` roda o `pip-audit` sobre o `render/requirements.txt`, o veredito
é do `vuln-python-exception-check`, e as exceções datadas moram em `.pip-audit-exceptions`. Os dois
checadores ficam separados de propósito, porque o `govulncheck` reporta caminho de chamada e alcança
profundidade de símbolo, enquanto o `pip-audit` lê arquivo de pinos e reporta todo aviso contra uma
versão, sem noção de quem chama o quê: um checador para os dois carregaria a união de dois formatos
que se movem em ciclos próprios, sem nada comparando as duas metades.

Duas diferenças mecânicas valem saber antes de mexer. O `pip-audit` sai 1 tanto ao achar aviso quanto
ao falhar em rodar, de modo que o status não separa os dois casos como separa no `govulncheck`; o que
separa é ter chegado documento legível, e por isso o alvo trata stdout vazio como vermelho próprio,
com o stderr transcrito. E o quarto modo de reprovação do checador, entrada que não casa com o
esquema, existe porque o scanner não é fixado: uma mudança de formato dele precisa chegar como
vermelho e nunca como lista vazia de achados, que é exatamente o que se leria como árvore limpa.

A entrada são dois arquivos desde THE-DOCS-TOOLCHAIN-IS-RESOLVED-OR-DECLARED-OUT, o
`render/requirements.txt`, que é o que a imagem do sidecar instala, e o `requirements-docs.txt`, que
é o que constrói o handbook publicado. Os dois são resolvidos e travados por hash, e os conjuntos são
disjuntos, treze distribuições e trinta. Uma invocação só com dois `-r`, e não duas invocações: a
terceira direção de recusa do checador, exceção cujo identificador o scanner não acusa mais, só está
certa sobre a união, e por arquivo uma exceção escrita para o aviso de uma das árvores leria como
órfã enquanto a outra fosse julgada, de modo que a lista que só encolhe passaria a recusar as
próprias linhas.

O `render/requirements-test.txt` continua fora, e a ausência é documentada no comentário do alvo em
vez de silenciosa: o `.txt` do sidecar é o único conteúdo Python que chega à produção, instalado por
`--require-hashes` dentro de imagem presa por digest, enquanto a dependência de teste nunca sai da
máquina que lê o portão. A linha ficou mais difícil de sustentar agora que o manifesto do handbook
entrou, porque aquele também não chega à produção; o que separa os dois é que a árvore de documentação
constrói um artefato que é publicado, e o runner de teste não constrói nada. O que a exclusão custa
está medido e não suposto: o PYSEC-2026-1845 contra o pytest 8.4.2 foi achado à mão, em
THE-TEST-TOOLING-ADVISORY-CLOSES, e nunca por este portão.

O que o portão não lê está escrito no comentário do alvo, porque portão de vulnerabilidade que passa
em silêncio é a única falha que ele não pode ter: o `pip-audit` 2.10.1 descarta, sem relatar pulo,
todo requisito que o ambiente de bootstrap dele já satisfaz. Ele audita construindo um venv isolado,
subindo `pip`, `wheel` e `setuptools` lá dentro, e então rodando `pip install --dry-run --report`
sobre os arquivos de requisito e lendo o array `install` daquele relatório, de que o `pip` omite o
que o ambiente já tem. O `setuptools` puxa o `packaging`, de modo que o `packaging` nunca é
auditado: arquivo que contém só `packaging==26.4` e os dois hashes dele audita como
`{"dependencies": [], "fixes": []}` e imprime "No known vulnerabilities found", inclusive sob
`--strict`. Medido em 10/12/2026, até o relatório do próprio `pip`, e é por isso que o censo do
checador diz quarenta e duas distribuições onde os dois arquivos pinam quarenta e três. A regra é a
geral e não aquele pacote: o que o `pip`, o `wheel` ou o `setuptools` arrastam fica fora deste
portão. O documento chega bem formado, então nenhuma das três recusas o vê, e a defesa, um censo
comparando requisito pinado com dependência auditada, ainda não existe.

A razão escrita na linha é a parte que envelhece mal, e por isso ela é ancorada no valor que nunca
chega, nunca numa afirmação geral sobre o produto. "O PEART não lê planilha" continuaria lendo como
verdadeira no dia em que alguém acrescentasse um leitor, e o risco voltaria sem nada para recusá-lo;
"nenhuma chamada passa `excelize.Options`, então nenhuma senha é definida e nada é decifrado" nomeia
a condição que alguém teria de quebrar. Isso é convenção escrita e não mecanismo: a frase é prosa, e
checagem nenhuma afere que ela continua verdadeira. A decisão, as duas alternativas recusadas e a
condição de retirada estão na ADR 0024.

# Triagem de pré-mesclagem

Dois verdes paralelos não somam a um verde. Em 15/10 dois ramos verdes em separado reprovaram juntos:
um acrescentou um `chromedp.Run` nu em arquivo de teste, o outro acrescentou a guarda que recusa
exatamente isso, e nenhum dos dois podia enxergar o outro, porque a guarda não existia quando o
arquivo foi escrito e o arquivo não existia quando a varredura foi feita.

`make merge-screen` é a resposta mecânica. Para cada ramo que `git branch --no-merged main` listar,
ele monta a mesclagem de teste numa `git worktree` descartável, roda `make check-go` ali e relata por
ramo: verde, reprovado (com o alvo que reprovou) ou não triado (conflito na mesclagem de teste, com
os arquivos, ou worktree que não pôde ser criada). Não altera árvore, índice nem referência de ramo, e
não deixa worktree para trás.

São três status de saída, porque o alvo tem três resultados e dois status esconderiam um deles: `0`
quando todo ramo fora da `main` foi triado e passou, `1` quando pelo menos um foi triado e reprovou, e
`2` quando nada triado reprovou mas pelo menos um ramo não pôde ser triado. Reprovação vence, então
execução com os dois sai `1`. A distinção é o ponto: "medi e está limpo" e "não consegui medir" são
fatos opostos, e quem lesse `0` num ramo em conflito receberia liberação de guarda que nunca rodou. O
universo triado é `refs/heads/`, ou seja, ramo local e nenhum remoto; no dia em que a `origin` tiver
ramo de outra pessoa, a triagem passa a exigir um `git fetch` feito à mão antes, por quem roda, porque
alvo de triagem não faz efeito de rede.

Ele roda o alvo de verdade, e não o padrão de cada guarda, por duas razões. Três guardas do `check-go`
não são grep (`ci-parity-guard` e `store-mode-guard` são programas Go, e a `emdash-guard` compara
contra baseline), então triagem por padrão alcança só parte delas e não diz qual parte. E extrair
padrão exigiria um registro de guarda para padrão mantido à mão, que é exatamente a forma pela qual
duas coisas falharam em silêncio no mesmo dia: o censo que media um prefixo abandonado e a lista que
enumerava nomes.

É `check-go` e não o `check` inteiro porque aquele grupo precisa só do toolchain Go, do
`golangci-lint` e do `gitleaks`, então roda numa árvore recém-criada sem preparo nenhum, e é onde as
guardas moram. Custa cerca de 75s por ramo, medido, contra os 27 minutos do portão completo, e é esse
fator que decide se alguém roda a triagem.

O alvo fica fora do `check` de propósito: ele é ferramenta de pré-mesclagem, e o portão da árvore
corrente não pode depender do estado dos ramos de mais ninguém. Ele também não substitui o `make
check` completo na árvore mesclada antes do aceite, porque interação em nível de teste não aparece no
`check-go`.

# Verificação por mutação

Todo guard, check ou teste que prova um comportamento deve ser provado ao contrário antes de ser
aceito: introduza temporariamente o defeito que ele deveria pegar, confirme que ele reprova nomeando
esse defeito, e só então restaure. Um check que sempre passa é falsa sensação de segurança, não
proteção. Vale para teste de unidade, guard de CI e trava de contrato por igual, e é condição para
declarar uma tarefa pronta, não passo opcional de fim.

A prova ao contrário das guardas roda na CI desde THE-SELFTEST-RUNS-WHERE-THE-TREE-IS-DISPOSABLE, em
workflow próprio e num checkout descartável, e continua fora do `make check` e continua recusando
árvore suja. As duas metades são o desenho inteiro: o único lugar onde mutar arquivo versionado é
seguro é o checkout que morre com o runner, e na máquina de quem opera a recusa de árvore suja é a
única defesa que existe. Ela não é hipótese. Em 08/12/2026 três páginas de raiz foram traduzidas com
uma rodada local em voo, e o caso da capa relatou `BROKEN` por não ter conseguido plantar, com a
guarda correta e verde: o anchor português do `sed` deixou de existir num README inglês. O que
distingue as duas leituras é o texto da recusa, e é por isso que ele diz qual metade falhou.

Workflow próprio e não job na `ci.yml` porque aquele arquivo declara `paths-ignore: '**/*.md'` no
gatilho `push`, que salta o workflow inteiro quando todo arquivo mudado é markdown. O gatilho
`pull_request` dela perdeu o filtro em EVERY-PULL-REQUEST-REACHES-THE-GATE, e isso não muda a
decisão: esta árvore empurra para a `main` direto, então é no `push` que quase todo o tráfego dela é
julgado. Dezesseis casos plantam o defeito em markdown, contados pelo arquivo que cada caso nomeia, e
o único caso que já quebrou nesta árvore quebrou duas vezes, as duas por commit só de markdown
movendo a linha que a agulha nomeava. A frequência saiu da medição e não de preferência:
475s para os 88 casos que existiam na máquina local, e, na primeira execução, 5m06s de job medidos no
runner, 228s deles de alvo, com 88 de 88 e 0 pulados; a alternativa de agendamento deixaria um caso
sem prova, porque gatilho agendado não carrega range de commit, o `WINDOW_BASE` chega vazio e o `make
secrets` recusa em vez de varrer nada. Os dois números de caso envelhecem por metades diferentes: o
censo de markdown é do que a árvore tem hoje, e os 88 são o que aquelas duas rodadas de fato mediram,
então eles divergem de propósito e não por desatualização. O censo de markdown é o único que se
reescreve quando um caso nasce, e o total corrente não é escrito em lugar nenhum, porque o alvo o
conta a cada rodada e o diz na última linha dela; os 88 acima continuam sendo o que aquelas duas
rodadas mediram, e não o que a árvore tem.

**A agulha de um caso nomeia o que o defeito faz a guarda dizer, nunca onde o defeito está**, e desde
THE-NEEDLE-NAMES-THE-DEFECT-NOT-THE-LINE isso vale para todas. O censo que produziu a regra achou
exatamente uma infratora em 85 agulhas, o `README.md:37` do caso da capa, e é esse o caso que quebrou
duas vezes: agulha com número de linha afirma propriedade do fixture e não da guarda, de modo que uma
linha inserida acima do anchor que o caso procura produz um `BROKEN` nomeando defeito que a árvore não
tem, que é a leitura mais cara do alvo gasta numa edição que não mudou nada. As oito agulhas que
nomeiam arquivo sem número ficam, porque caminho é estável sob edição acima dele e porque, em várias
delas, o arquivo é o que a recusa está sendo julgada por nomear. O `red` passa a aceitar quantas
agulhas o caso quiser, em conjunção e nunca em disjunção: sob disjunção, acrescentar agulha a uma
asserção que já valia só poderia enfraquecê-la, e caso que não nomeia agulha nenhuma reprova, porque
laço sobre nada aceitaria qualquer recusa.

**Uma asserção por veredito**, e o segundo achado daquele mesmo censo é o que a estabelece. O `red` e
o `steady` escrevem o estado que o `verdict` lê no fim do caso, de modo que caso que chama um deles
duas vezes reporta só a última chamada. O caso do `checkout-credential-guard` plantava dois defeitos
em sequência sob um veredito só, e um `BROKEN` do primeiro era sobrescrito pelo verde do segundo: o
caso saía limpo com metade do que ele testa sem conseguir ser reportada. O alvo existe para impedir
que uma checagem deixe de morder em silêncio, e um caso dele fazia exatamente isso. Desde
ONE-CASE-ONE-VERDICT são dois casos, e o `assert_once` recusa a segunda asserção em vez de confiar na
disciplina de quem escreve o caso. O contador é um só para os dois auxiliares e a recusa escreve
`red_ok` e `steady_ok` juntos, porque um veredito lê uma asserção: quem escreve em segundo não tem
onde escrever que alguém leia, e caso que misturasse os dois teria a recusa guardada na variável que o
próprio veredito ignora. O `ready` zera o contador, por ser a única chamada que todo caso faz
primeiro, e faz uma vez só, já que a linha `if ready <guarda>; then` **é** a abertura do caso. A
metade do `steady` é propriedade sem infrator e não conserto: ele não tinha segundo chamador em lugar
nenhum, e vale do mesmo jeito porque o buraco tem a mesma forma e descobri-lo depois custa uma rodada
que relata caso limpo.

**Duas rodadas do alvo ao mesmo tempo não convivem, e desde THE-SELFTEST-REFUSES-A-SECOND-INSTANCE ele
recusa a segunda.** A colisão não é uso errado, é o uso que a ferramenta pede: o alvo recusa árvore
suja, mutar uma guarda suja a árvore, então a `git worktree` é o caminho que ele mesmo empurra. O que
a segunda rodada recebia era `Error: parallel golangci-lint is running`, de um cadeado que o
`golangci-lint` mantém por usuário e por máquina, e isso chegava como **três casos `BROKEN` de lint**
que não eram defeito de árvore nenhuma. Medido em 08/12/2026, numa rodada que também pulou um caso:
`89 cases -- 85 ran, 1 skipped, 3 did not behave`, numa árvore que tinha 89 casos naquele dia,
com os três `BROKEN` dizendo que a recusa não mencionou `S1002`, `(unused)` e `G401`.
A task anterior separou `NOT PROVEN` de `BROKEN` justamente
para ambiente não chegar disfarçado de defeito, e aqui ele chegou como a pior das três palavras, na
única ferramenta cuja função é dizer se uma guarda ainda morde.

O cadeado mora no `TMPDIR` e carrega o uid, não a árvore, porque o cadeado que ele substitui é por
usuário e por máquina: worktree, segundo clone e cópia do diretório colidem igual, e cadeado dentro do
`.git` só veria o primeiro desses. `TMPDIR` e não cache do usuário porque cache sobrevive a reboot, e
depois de um reboot um pid registrado pode nomear processo vivo sem relação, que é recusa que ninguém
consegue explicar. Órfão é assumido e nunca esperado, porque cadeado que alguém tem de apagar à mão
vira folclore; assumir exige o pid morto **e** o hostname igual, e hostname diferente recusa, já que
processo em outra máquina não pode ser perguntado se está vivo. A recusa acontece antes da varredura
de artefatos e antes da recusa de árvore suja, que é antes de qualquer `save`, e isso é o que faz a
segunda rodada não mexer em nada. Na CI o `concurrency` do workflow já cancela a rodada anterior, de
modo que esta recusa é a segunda linha de defesa e passa a ser a única no dia em que aquele bloco sair.

Caso que não rodou não prova guarda nenhuma, e desde A-SKIPPED-CASE-IS-NOT-A-PROVEN-GUARD isso é
vermelho onde importa. O pulo acontece quando o preflight de uma guarda recusa, tipicamente porque a
ferramenta não está na máquina. O `SELFTEST_REQUIRE_ALL` transforma pulo em falha, o job da CI o
liga, e na máquina de quem opera ele fica desligado, porque `gitleaks` fora do PATH de alguém não é
defeito desta árvore. Sem ele, um pulo deixava guarda sem prova com o alvo verde, que é a mesma
forma de verde vazio que este alvo existe para recusar uma camada acima, e era a forma pela qual o
defeito de `ca9701c` sobreviveu um mês.

A recusa separa as duas leituras com palavras próprias, e essa separação é o desenho e não cortesia:
`BROKEN` diz que uma guarda parou de recusar o defeito que existe para pegar, que é defeito da
árvore, e `NOT PROVEN` diz que o caso não rodou, que não afirma nada sobre a guarda e num runner
significa ambiente que mudou. Lidas como uma coisa só, o achado mais caro da árvore chega disfarçado
de problema de setup.

Desfazer a mutação é por cópia de arquivo (`cp` antes, `mv` depois), nunca por comando de descarte
do git: mutação acontece em árvore suja, e `git checkout` ali já apagou trabalho não commitado neste
repositório. O procedimento completo, o que fazer quando uma mutação não reprova, e os casos de
asserção que ficam verdes pelo motivo errado estão em `docs/mutation-testing-conventions.md`.

Mutação em arquivo Python exige `rm -rf __pycache__` antes de plantar e depois de restaurar. O
CPython valida o bytecode em cache comparando o tamanho e o instante de modificação do fonte, uma
mutação de um caractere preserva o tamanho, e o `mv` do restauro devolve o arquivo dentro do mesmo
segundo: o cache da versão mutada passa por válido e a rodada seguinte executa o código mutado com o
fonte certo no disco, com `cmp -s` e `git diff` corretamente silenciosos. Em Go não acontece, porque
o cache de build do Go é chaveado por conteúdo.

Censo em prosa se faz sobre o texto achatado com fronteira de bloco, porque termo de duas palavras
quebra na quebra de linha e busca por linha não o encontra. E o censo procura a afirmação que ficou
falsa, não só o termo que a nomeia: "a CI está suspensa" não continha o nome do job dividido e era a
mesma desatualização.

# Performance e determinismo da suíte de teste

Verificação por tarefa é dirigida, não a suíte inteira. Rode os testes do pacote (ou pacotes) que a
mudança toca (`go test -short -race ./internal/<pacote>/...`), e, para sanidade mais ampla,
`make test-short`. O `make check` completo, que inclui a suíte de browser, não roda a cada tarefa:
rodar a suíte de browser inteira em toda tarefa é desperdício que trava o trabalho.

A CI roda o portão inteiro, os dois jobs de browser incluídos, mas ela dispara no push para `main` e
no pull request, e esta árvore empurra direto para `main`: ramo que ninguém empurrou não tem leitura
de CI nenhuma. Antes do handover, portanto, a rede é local: `make check-log` roda a suíte completa no
modo do portão duas vezes ao dia, disparado à mão ao sair para o almoço e ao fim do expediente. O disparo é manual de propósito: contenção de CPU é causa conhecida de
vermelho falso nesta suíte, e quem dispara sabe que está deixando a máquina livre. O resultado cabe
numa linha de veredito, com os testes reprovados pelo nome; a saída inteira e o tempo de parede da
rodada ficam num log em `Claude outputs/check-runs`, que é o padrão do `CHECK_LOG_DIR` no `Makefile`
e não uma prática de quem dispara, então a rodada cai na série mesmo quando ninguém põe a variável.
`CHECK_LOG_DIR` troca o destino e aceita qualquer diretório que o git não versione, dentro ou fora da
árvore; o alvo pergunta ao git em toda rodada e recusa diretório versionado antes de compilar. A
série desses tempos é o que decide quando reduzir a suíte. Consequência para o que "pronto" significa:
tarefa que encosta em superfície coberta por teste de browser não se declara pronta contra
`make check-fast`; fica pronta aguardando a próxima janela, e fecha depois dela. O que sustenta essa
regra é a sequência e não a ausência de CI: os jobs de browser medem depois do push, e o push é
decisão do mantenedor.

Setup de teste que hasheia senha usa parâmetros rápidos de Argon2id (`Time: 1, MemoryKiB: 8*1024,
Threads: 1, KeyLen: 32, SaltLen: 16`), nunca `auth.DefaultPasswordParams` (o valor de produção,
memória-dura), exceto nos testes que de fato afirmam sobre custo, formato PHC ou timing real do
Argon2. Parâmetros de produção no setup de teste levam os pacotes pesados (`httpapi`, `webtest`,
`portal`) ao teto de 600s do `go test` sob `-race`. Parâmetros de teste nunca vazam para binário de
produção (`cmd/`).

# O pulo que o portão aplaude

Prova que decide se pode rodar pela própria tentativa de rodar tem um modo em que ela desaparece e o
verde final não diz isso. São dois mecanismos iguais, um por assunto, e eles são iguais de propósito:
assimetria entre dois mecanismos que respondem à mesma pergunta custa mais que a ausência de um.

O do navegador é o `internal/browsergate`, com `PEART_REQUIRE_BROWSER`. O do renderizador é o
`internal/sidecargate`, com `PEART_REQUIRE_SIDECAR`, e nasceu em
THE-SIDECAR-PROOFS-REFUSE-TO-BE-SKIPPED porque havia duas ocorrências da mesma forma: o
`sidecarPython` de `internal/report`, de que depende a única prova de ponta a ponta do caminho real, e
o pulo de módulo do `render/test_fetcher.py`, que leva junto as onze asserções sobre a camada 2 contra
o WeasyPrint real. Em qualquer valor não vazio a ausência vira falha; sem a variável continua pulo,
com a mesma mensagem.

As duas provas do renderizador rodam pelo `make sidecar-proofs`, que fica **fora** do `check` pela
razão que mantém o `check-render` barato: elas precisam do pango e das bibliotecas nativas sob ele, e
portão que exigisse isso de toda máquina seria portão que a maioria não consegue ler. Há dois venvs
porque há duas perguntas: o `.venv-render` responde se as decisões do `app.py` podem ser lidas sem
renderizador, e o `.venv-sidecar` responde se o renderizador que esta árvore fixa se comporta como
aquelas decisões supõem. A garantia é do job `render` do `ci.yml`, único que roda as duas famílias com
a variável ligada, e ela está declarada no **passo** e não no job: o passo anterior roda o
`check-render` contra o `.venv-render`, que não tem WeasyPrint de propósito, e variável de job
reprovaria ali por uma decisão deliberada em vez de por um defeito.

O que isto muda no que "pronto" significa: relatório de quem executa na mão passa a ter de dizer se
pulou. Contagem de testes distingue rodar de pular; cor não.

Nenhuma das duas variáveis tem guarda que impeça o nome de sair do workflow, e isso é decisão
pendente para as duas juntas, nunca para a mais recente sozinha.

O loop rápido local é `make test-short` (só unidade e integração, `-short -race`, browser pulado); o
`make test` completo, com a suíte de browser, roda nas janelas da rotina `make check-log` descrita
acima. Os dois jobs de browser do `ci.yml`, `browser-webtest` e `browser-portal` (isolados, com
retry, cada um num runner próprio), rodam de verdade: `PEART_REQUIRE_BROWSER` nos dois faz máquina
sem navegador reprovar em vez de pular a suíte. Localmente, testes de browser (chromedp)
deixam processos Chrome órfãos em sessões longas ou sob contenção, o que aparece como timeout falso;
antes de suspeitar do código, `pkill -f peart-browser-profile-` e re-rode. O padrão é estreito de
propósito, e por que ele não pode ser `-i chrome` está no documento adiante, que é a fonte da
receita. Um vermelho de browser que sobrevive mais de uma sessão exige triagem, não convivência:
isole, repita, categorize (flake real por contenção, ou teste quebrado que só parece flake) antes
de aceitar como conhecido — a árvore de decisão e os desfechos já registrados estão em
`docs/browser-test-conventions.md`.

Não fabrique número de medição. Se um benchmark não medir limpo (carga de máquina, processo morto por
pressão externa), diga isso com clareza e cite o que já é conhecido; nunca invente um valor plausível.

# Ciclo de vida de transação

O `WithTx` tolera `sql.ErrTxDone` no rollback do caminho de erro, porque o `database/sql` já faz
rollback automático quando o contexto da transação é cancelado; sem essa tolerância, o rollback duplo
afoga a causa real (`context canceled`) sob a mensagem enganosa de "transaction already committed or
rolled back", mandando quem depura para o lado errado. Princípio geral: não trate o fechamento de uma
transação duas vezes; deixe o erro real subir nomeado.

# Line-length grandfathered

As 120 colunas são enforçadas apenas em linha nova, via baseline commitado (`.line-length-allow`); não
reformate o legado em massa. Editar uma linha longa legada obriga a trazê-la para dentro do limite (o
baseline é um ratchet que só encolhe). String literal de conteúdo (help de CLI, mensagem de erro, dado
de fixture) que fica pior quebrada é candidata legítima a permanecer no baseline, não a ser retorcida.

# Fronteiras conscientes

O que fica de fora do escopo é dito explicitamente, no ticket e no corpo do commit, nunca deixado
implícito. "library_item não ganha o campo porque risco é específico do engajamento", "matriz de
framework demovida, não deletada", "Commit() intocado porque a hipótese do ticket não se comprovou na
investigação" são fronteiras registradas, não omissões. O que não é nomeado vira omissão silenciosa
que morde três meses depois; nomear é o que separa uma decisão de um esquecimento.

@~/.claude/ticket_protocol.md
