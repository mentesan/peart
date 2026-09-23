# PEART — Plano de implementação

> Este documento é **histórico**, congelado em 13/08/2026. Ele descreve a sequência de tarefas que
> construiu a v1, e não o sistema de hoje: as tarefas foram todas concluídas, e o que veio depois
> nasceu de tickets fora deste plano. Para o estado atual, veja `docs/prd.md`, `docs/data-model.md`,
> `docs/security.md` e `docs/adr/`.

Sequência de microetapas para construir a v1. Cada tarefa é um commit, tem saída definida e
critério de aceite verificável por comando, não por opinião.

Os prompts prontos para colar estão em `docs/prompts.md`, um por tarefa. As regras permanentes de
execução estão no `CLAUDE.md`, seção "Protocolo de tarefa", e por isso não se repetem em cada
prompt.

---

## Como este plano foi ordenado

Duas regras governam a ordem, e nenhuma delas é "do mais fácil para o mais difícil".

**Risco primeiro.** Uma tarefa vem antes quando pode invalidar suposições das seguintes. O
comportamento da biblioteca de Markdown, a existência de FTS5 no driver escolhido e o custo do
primeiro tema em CSS são desconhecidos que ficam mais caros quanto mais tarde forem descobertos.
Todos os três estão na fase 0.

**Fronteiras antes de volume.** O verificador de autorização declarada vem antes da segunda rota, e
não depois da quadragésima. A separação das superfícies vem antes de qualquer handler do portal. É
mais barato construir dentro da fronteira do que reauditar depois.

Sobre o fatiamento: a unidade é uma capacidade verificável com teste, não meio arquivo. Quebrar
abaixo disso produz código incoerente, porque o agente perde a unidade de sentido. Quando um arquivo
fica grande, ele nasce em duas tarefas por razões de coesão, não por contagem de linhas.

**Trilhas paralelas.** As tarefas marcadas com ⇉ não dependem do restante da fase e podem correr em
paralelo, inclusive por outra pessoa.

---

## Estado atual

Já existe e não deve ser reescrito:

| Artefato | Situação |
|---|---|
| `docs/` completo, `api/*.yaml`, as duas migrations | Prontos e validados |
| `catalogs/peart-web-baseline-1.0-en.yaml` | Semente original, 70 casos de teste |
| `testdata/payloads/payloads.yaml` | 36 vetores, validado estruturalmente |
| `internal/content/` | Escrito, **nunca compilado**. A tarefa 0.2 é validá-lo |
| `render/`, `compose.yaml`, `deploy/systemd/`, CI, Makefile | Prontos |

Módulo: `github.com/mentesan/peart`. Piso de Go: 1.26. Já aplicados em `go.mod`, `README.md`,
`compose.yaml` e nas três units.

---

## Fase 0: fundação e descoberta de risco

O objetivo desta fase não é produzir funcionalidade, é descobrir cedo o que pode dar errado.

| # | Tarefa | Saída | Critério de aceite |
|---|---|---|---|
| 0.1 | Esqueleto compilável | `go.mod` resolvido, layout de pacotes, `make check` verde | `make check` passa com o pacote `content` e nada mais |
| 0.2 | **Validar `internal/content`** | Correções em `markdown.go` | `go test ./internal/content/` verde, incluindo os 36 vetores |
| 0.3 | Fechar lacunas do `content` | `xlsx` writer helper, testes de fronteira | Cobertura dos contextos da tabela de segurança seção 4.2 |
| 0.4 ⇉ | Spike do tema em CSS | `web/theme/` e um HTML de fixture | PDF gerado com badges, tabela, imagem larga e bloco longo quebrando de página |
| 0.5 ⇉ | Confirmar FTS5 | Nota de decisão ou ADR | Resposta escrita, com plano B se faltar |

A tarefa 0.2 é a mais importante da fase. Ela responde se a configuração do goldmark preserva HTML
bruto como texto ou o descarta em silêncio, que é a armadilha registrada no ADR 0012.

---

## Fase 1: domínio, sem I/O

Lógica pura, testável sem banco e sem rede. É onde as regras do produto viram código.

| # | Tarefa | Saída | Critério de aceite |
|---|---|---|---|
| 1.1 | Tipos e enums do domínio | `internal/domain/types.go` | Valor inválido é recusado na conversão, com erro |
| 1.2 | Máquina de verificação | `internal/domain/verification.go` | Os cinco casos da tabela mais reaberto e lista vazia |
| 1.3 | Identificadores | `internal/domain/ids.go` | `display_id` estável, sequência monotônica, ULID ordenável |
| 1.4 | Snapshot canônico e hash | `internal/domain/revision.go` | Mesma entrada produz o mesmo hash; ordem de campo não afeta |
| 1.5 | Diff de campos entre revisões | `internal/domain/revision.go` | Diff corresponde exatamente aos campos alterados |
| 1.6 | Resolução de perfil | `internal/domain/profile.go` | Exceção por achado sobrescreve o padrão do perfil |
| 1.7 | Estado de publicação | `internal/domain/publication.go` | Os três estados derivam corretamente das duas colunas |

---

## Fase 2: persistência

| # | Tarefa | Saída | Critério de aceite |
|---|---|---|---|
| 2.1 | Abertura e pragmas | `internal/store/db.go` | Teste confirma `foreign_keys` efetivo na conexão do pool |
| 2.2 | Runner de migrations | `internal/store/migrate.go` | Aplica em ordem, é idempotente, registra versão |
| 2.3 | Base do store | `internal/store/store.go` | Transação com rollback em erro; nenhuma query fora do pacote |
| 2.4 | Cliente, engajamento, ativo | `internal/store/engagement.go` | Toda leitura exige escopo; código do engajamento é imutável |
| 2.5 | Achado, criação e leitura | `internal/store/finding.go` | `seq` e `display_id` atribuídos uma vez e nunca alterados |
| 2.6 | Publicação transacional | `internal/store/publish.go` | Publicar sem alteração não cria revisão; incompleto é recusado |
| 2.7 | Trava de edição | `internal/store/lock.go` | Trava vencida é assumida; liberação forçada é auditada |
| 2.8 | Reteste e recomputação | `internal/store/retest.go` | Estado recalculado na mesma transação, inclusive ao excluir |
| 2.9 | Cobertura e ação em massa | `internal/store/coverage.go` | Linha `manual` sobrevive; resposta informa preservadas |
| 2.10 | Auditoria | `internal/store/audit.go` | Apenas inserção; `detail` sem valor de campo de conteúdo |
| 2.11 | Comando `fsck` | `cmd/peart/fsck.go` | Detecta divergência de estado derivado e evidência ausente |
| 2.12 | Backup e restore | `internal/store/backup.go` | Ciclo completo verificado; chave nunca entra no artefato |

A tarefa 2.6 é a mais delicada da fase. Ela materializa o ADR 0006 e é onde uma implementação
apressada faz a edição vazar para o cliente.

---

## Fase 3: criptografia e evidências

| # | Tarefa | Saída | Critério de aceite |
|---|---|---|---|
| 3.1 | Chave mestra e envelope | `internal/crypto/keys.go` | Gerada no primeiro boot com modo 0600; nunca no banco |
| 3.2 | Chave por engajamento | `internal/crypto/engagement.go` | Destruir a chave torna o material ilegível |
| 3.3 | Cifragem de arquivo | `internal/crypto/file.go` | Fluxo revisado, não AES-GCM encadeado à mão |
| 3.4 | Ingestão de evidência | `internal/evidence/ingest.go` | Magic bytes, limite de megapixels, reencode, metadados removidos |
| 3.5 | Anotação | `internal/evidence/annotation.go` | Formas persistidas como dado; hash detecta rendition obsoleta |
| 3.6 | Rendition destrutiva | `internal/evidence/rendition.go` | Região tarjada não existe no arquivo entregue |
| 3.7 | Expurgo | `internal/store/purge.go` | Auditoria do expurgo sobrevive ao expurgo |

O critério da 3.6 precisa de teste que examine os pixels, não a existência do arquivo.

---

## Fase 4: autenticação

| # | Tarefa | Saída | Critério de aceite |
|---|---|---|---|
| 4.1 | Senha | `internal/auth/password.go` | Argon2id com parâmetros configuráveis; comparação em tempo constante |
| 4.2 | Sessão | `internal/auth/session.go` | Token só como hash; rotação na autenticação; invalidação em massa |
| 4.3 | TOTP | `internal/auth/totp.go` | Segredo cifrado; códigos de recuperação só como hash e de uso único |
| 4.4 | Limitação de taxa | `internal/auth/ratelimit.go` | Erro e tempo de resposta idênticos para conta inexistente |
| 4.5 | Primeiro boot | `internal/auth/bootstrap.go` | Nenhuma rota servida antes do administrador com TOTP ativo |
| 4.6 | Contas e inscrição | `internal/auth/account.go`, `cmd/peart/user.go` | Segunda conta interna criável por CLI, com link de inscrição |

A 4.6 existe porque sem ela o produto não atende equipe de duas pessoas: o primeiro boot cria um
administrador e não havia caminho nenhum para o segundo. A CLI vem antes da rota de propósito, para
destravar operação e recuperação de conta sem depender da interface.

---

## Fase 5: superfície interna

| # | Tarefa | Saída | Critério de aceite |
|---|---|---|---|
| 5.1 | **Roteador com autorização declarada** | `internal/httpapi/router.go` | Rota sem declaração impede a inicialização |
| 5.2 | Erros em problem+json | `internal/httpapi/problem.go` | Nenhum erro vaza caminho, versão ou identificador interno |
| 5.3 | Middleware base | `internal/httpapi/middleware.go` | Cabeçalhos de segurança, CSRF, auditoria de acesso |
| 5.4 | Paginação por cursor | `internal/httpapi/page.go` | Cursor opaco, estável, sem item duplicado entre páginas |
| 5.5 | Rotas de engajamento e ativo | `internal/httpapi/engagement.go` | Conformidade com a spec; negação por padrão testada |
| 5.6 | Rotas de achado | `internal/httpapi/finding.go` | Escopo obrigatório em toda consulta |
| 5.7 | Publicação e revisões | `internal/httpapi/publish.go` | `unchanged: true` quando nada mudou |
| 5.8 | Reteste e disposição | `internal/httpapi/retest.go` | Estado de verificação não é gravável por nenhuma rota |
| 5.9 | Cobertura | `internal/httpapi/coverage.go` | Ação em massa devolve escritas e preservadas |
| 5.10 | Upload e download de evidência | `internal/httpapi/evidence.go` | Tipo do cliente ignorado; anexo com `nosniff` |
| 5.11 | Conformidade de contrato | `cmd/peart/specdiff.go`, `.github/workflows/ci.yml` | Divergência entre rotas e spec falha o build **no CI**, não só no `make check` |
| 5.12 | Usuários, membros e contatos | `internal/httpapi/admin.go` | Papéis, vínculo com engajamento, contatos e logotipo do cliente |

A 5.11 só está concluída quando o job `spec` do CI chamar o `spec-diff`. Hoje ele roda apenas o
validador e dois `grep`, então a garantia da PRD seção 17 seria ficção até alguém rodar `make check`
na mão.

A 5.1 vem antes de qualquer rota de negócio. Construir quarenta rotas e depois introduzir a
verificação significa auditar quarenta rotas.

---

## Fase 6: portal do cliente

| # | Tarefa | Saída | Critério de aceite |
|---|---|---|---|
| 6.1 | Processo e conexão somente leitura | `cmd/peart-portal/`, `internal/portal/db.go` | Teste prova que escrita pelo portal falha |
| 6.2 | Sessão do portal | `internal/portal/auth.go` | Cookie e caminho distintos da superfície interna |
| 6.3 | Leitura de engajamento e achado | `internal/portal/read.go` | Campo interno nunca é selecionado do banco |
| 6.4 | Isolamento entre clientes | teste dedicado | Acesso a outro cliente devolve "não encontrado" e é auditado |
| 6.5 | Serviço de renditions | `internal/portal/evidence.go` | Processo sem a chave; original inalcançável por qualquer rota |

---

## Fase 7: geração de relatório

| # | Tarefa | Saída | Critério de aceite |
|---|---|---|---|
| 7.1 | Modelo de documento canônico | `internal/report/model.go` | Filtragem do perfil resolvida uma vez, não por formato |
| 7.2 | Gerador de HTML | `internal/report/html.go` | Nenhuma referência externa possível na saída |
| 7.3 | Cliente do sidecar | `internal/report/render.go` | Diretório de job criado e destruído; timeout tratado |
| 7.4 | Fila de geração | `internal/report/queue.go` | Assíncrono, com estado consultável e falha registrada |
| 7.5 | Manifesto de entrega | `internal/report/manifest.go` | Revisões incluídas e SHA-256 do artefato |
| 7.6 | Exportação XLSX | `internal/report/xlsx.go` | Nenhuma célula inicia fórmula; tipo texto explícito |
| 7.7 | Markdown e kit | `internal/report/markdown.go` | Cerca dimensionada pelo conteúdo |
| 7.8 | Determinismo | teste dedicado | Duas gerações sobre as mesmas revisões produzem conteúdo idêntico |

---

## Fase 8: interface web

Lit em light DOM, sem build e sem aplicação de página única: o servidor entrega uma página estática
por rota, sem dado dentro, e cada página busca o que precisa na API. Ver ADR 0014.

A CSP proíbe `unsafe-inline` e `unsafe-eval`, o que é restrição de arquitetura e não configuração.

| # | Tarefa | Saída | Critério de aceite |
|---|---|---|---|
| 8.1 | Shell de página e tokens | `web/` com `go:embed` | Nenhum script embutido nem manipulador inline |
| 8.2 | Vendorizar Lit e base de componentes | `web/vendor/`, `web/js/base.js` | Light DOM; versão fixada e no SBOM; nada de CDN |
| 8.3 | Cliente de API | `web/js/api.js` | Erro problem+json e CSRF tratados em um só lugar |
| 8.4 | Página de componentes | `web/components.html` | Severidade por cor **e** por rótulo textual |
| 8.5 | Teste de navegador em Go | `internal/webtest/` | chromedp headless contra o servidor real, sem Node |
| 8.6 | Lista de achados | `web/findings.html` e componentes | Filtro por severidade, classe e estado |
| 8.7 | Detalhe e editor com trava | `web/finding.html` e componentes | Quem edita; renovação da trava; estado não salvo |
| 8.8 | Fluxo de publicação | componente de publicação | Campos alterados exibidos após publicar |
| 8.9 | Cobertura em massa | `web/coverage.html` e componentes | Informa escritas e preservadas; sem travar a tela |
| 8.10 | Anotação de evidência | componente de canvas | Tarja marcada como redação, não como retângulo |
| 8.11 | Roteador e middleware do portal | `internal/portal/router.go`, `internal/portal/middleware.go` | Rota sem autorização declarada impede a inicialização; cópia própria, nunca import de `httpapi` |
| 8.12 | Rotas HTTP do portal | `internal/portal/handlers*.go` | Toda rota do contrato responde; `spec-diff` cobre as duas superfícies sem divergência |
| 8.13 | Processo servindo HTTP | `cmd/peart-portal/serve.go` | `peart-portal` escuta e responde `/healthz` de verdade, não só abre o banco |
| 8.14 | Páginas do portal | `web/portal/` | Nada compartilhado além dos tokens CSS |

---

## Fase 9: catálogo, idioma e lançamento

| # | Tarefa | Saída | Critério de aceite |
|---|---|---|---|
| 9.1 | Importador de catálogo | `internal/framework/import.go` | Campo desconhecido recusado; âncoras YAML recusadas |
| 9.2 | Congelamento após adoção | `internal/store/framework.go` | Catálogo adotado é imutável; derivação cria cópia |
| 9.3 ⇉ | Conversor ASVS | `tools/asvs-import/` | Reexecução produz arquivo idêntico |
| 9.4 ⇉ | Conversor WSTG | `tools/wstg-import/` | Reexecução produz arquivo idêntico |
| 9.5 | Catálogos de interface | `locales/`, `internal/i18n/` | Chave ausente cai para inglês e é registrada |
| 9.6 | Idioma do relatório | `internal/report/labels.go` | Independente do idioma da interface |
| 9.7 | Dados de demonstração | `cmd/peart/seed.go` | Engajamento fictício completo, com achados publicados |
| 9.8 | Configuração | `config.example.yaml`, `internal/config/` | Despejo de configuração mascara valor sensível |
| 9.9 | Autenticação da superfície interna | `internal/httpapi/auth.go`, `internal/httpapi/middleware.go` | Login, TOTP e sessão respondem por HTTP; middleware popula `Actor` a partir de sessão real |
| 9.10 | Processos de produção | `cmd/peart/serve.go`, `cmd/peart/migrate.go`, `cmd/peart/backup.go` | `peart serve`, `peart migrate` e `peart backup` existem e funcionam; systemd e compose sobem sem editar comando ou flag |
| 9.11 | Release | workflow de release | Binários assinados, SBOM, imagem por digest |
| 9.12 | Perfis de relatório | `migrations/`, `internal/store/profile.go`, `internal/httpapi/profile.go` | Instalação nova já tem executivo, técnico completo e reteste; perfil embutido não é editável nem apagável |
| 9.13 | Biblioteca de achados | `internal/store/library.go`, `internal/httpapi/library.go` | Editar um item não altera nenhum achado já criado a partir dele |
| 9.14 | Rotas HTTP de cadeia de ataque | `internal/httpapi/attackchain.go` | Severidade autorada pelo pentester, nunca derivada; negação por padrão testada |
| 9.15 | Adoção e importação de framework por HTTP | `internal/store/framework.go`, `internal/httpapi/framework.go` | Framework adotado por uma rota real fica imutável; import HTTP recusa o que o importador de arquivo já recusa |
| 9.16 | Expurgo de engajamento | `internal/httpapi/engagement.go` | Após expurgo nenhuma consulta retorna dado do engajamento; auditoria registra a operação |
| 9.17 | Completar autenticação da superfície interna | `internal/httpapi/auth.go` | Troca da própria senha exige a senha atual; reset por admin encerra as sessões existentes do usuário |
| 9.18 | Download de relatório e leitura de auditoria | `internal/httpapi/reports.go`, `internal/httpapi/audit.go` | Download recusa relatório ainda não gerado; listagem de auditoria é paginada e só leitura |
| 9.19 | Ajuste pontual de achado por HTTP | `internal/httpapi/finding.go` | `PUT/DELETE .../severity-adjustment`, `PUT .../mappings` e `GET /evidence/{id}/rendition` registrados |
| 9.20 | Inscrição do primeiro administrador | `internal/store/account.go`, `internal/httpapi/auth.go`, `api/openapi.yaml`, `web/` | Instalação sem administrador só serve a tela de configuração inicial; conta ativa exige TOTP confirmado; sessão já sai estabelecida ao final |
| 9.21 | Página de login da superfície interna | `internal/httpapi/webui.go`, `web/index.html` | Sessão válida cai no painel; sem sessão cai no login; painel lista as páginas que já existem |
| 9.22 | Resgate de convite e reset por link | `internal/httpapi/auth.go`, `web/` | Convidado com link ativa a própria conta; mesma tela resgata reset de senha e de TOTP |

A 9.20 a 9.22 existem porque um teste real de instalação (`docker compose up` e, à parte,
`make run`/`make run-portal`) revelou que a superfície interna não tem como autenticar ninguém pela
interface: `internal/httpapi/webui.go` já documenta, desde a tarefa 8.1, "there is no session or
login page yet for an authenticated gate to redirect an anonymous request to", e `cmd/peart/seed.go`
documenta que criar conta é "a separate concern from this command" -- `make seed` nunca cria
credencial nenhuma, de propósito. A lógica de negócio para as três existe e está testada
(`internal/auth/bootstrap.go`, `internal/auth/account.go`), mas nada a chama: nem rota HTTP, nem
contrato em `api/openapi.yaml`, e para o bootstrap do primeiro admin nem sequer a camada de
`internal/store` (`HasAdminAccount`, `CreateInactiveAdmin`, `ActivateAdminWithTOTP` não existem). A
9.20 vem primeiro porque, sem ela, não existe conta nenhuma para logar -- `docs/ux-flows.md` seção 3
já descreve o fluxo completo, passo a passo. A 9.21 depende da 9.20 só para ter o que testar de
ponta a ponta, mas é código independente. A 9.22 fecha o mesmo mecanismo de token
(`account_enrollment_token`) que a 9.17 já reaproveitou três vezes no backend (inscrição, TOTP
perdido, reset de senha) sem nunca ganhar uma tela para o lado de quem recebe o link.

A 9.19 ficou de fora do levantamento que gerou a 9.12–9.18: `spec-diff` continua listando essas três
rotas como não registradas depois da 9.15. `internal/httpapi/finding.go` já documenta duas delas como
fora de escopo desde a tarefa 5.6: `findingPatch.applyTo` carrega `SeverityAdjusted` e `Mappings` do
registro atual sem tocar no corpo da requisição, então hoje não existe nenhuma rota HTTP que grave
esses dois campos num achado real (a cópia de item de biblioteca é o único caminho que os popula,
indiretamente). `GET /evidence/{id}/rendition` também segue sem rota, documentado desde a tarefa 5.10.
Nenhuma bloqueia a geração de relatório, mas "severidade autorada pelo pentester" — o mesmo princípio
que já vale para cadeia de ataque — fica sem rota própria para achado avulso até a 9.19 existir.

A 9.9 e a 9.10 existem porque nenhuma tarefa anterior fechou o gap aberto desde a 4.2:
`internal/httpapi/actor.go` já documentava, desde então, "no session-to-request middleware exists
yet". A superfície interna nunca ganhou rota de login própria — ao contrário do portal (Fase 6),
que tem `internal/portal/handlers_auth.go` completo — e `cmd/peart` nunca ganhou um comando `serve`;
`internal/webtest` só funciona hoje porque cria sessão direto via `store.CreateSession`, sem HTTP,
o que nenhum usuário real pode fazer. Lançar um binário assinado que não autentica ninguém não é um
release, é teatro. A 9.9 vem antes da 9.10 pela mesma razão que a 5.1 veio antes das rotas de
negócio: `cmd/peart serve` juntando rotas sem sessão real seria infraestrutura em torno de um
buraco, não a correção dele.

A 9.12 a 9.18 existem por uma auditoria de pontas soltas feita depois da 9.11, comparando
`api/openapi.yaml`, `web/js/api.js` e os critérios de saída da v1 (`docs/prd.md` seção 20) contra as
rotas de fato registradas em `cmd/peart/serve.go`. O padrão nas seis é o mesmo: o contrato e o
cliente HTTP já preveem a funcionalidade, às vezes até a camada de domínio ou `internal/store` já
existe (`internal/store/attackchain.go` e `internal/store/purge.go` estão completos e sem nenhuma
rota que os chame; `internal/store/framework.go` documenta a própria lacuna: "adopting a framework
(PUT /engagements/{id}/frameworks) has no store method of its own yet"), mas nenhuma tarefa do plano
chegou a construir o handler HTTP. A 9.12 vem primeiro porque bloqueia a funcionalidade central do
produto: sem nenhum `report_profile` cadastrável, `POST /engagements/{id}/reports` nunca tem um
`profile_id` válido para apontar, e nenhum relatório sai. `docs/prd.md` seção 10 já diz que a
instalação deve trazer três perfis prontos (executivo, técnico completo, reteste) — isso nunca foi
seed de nenhuma migration.

---

## Fase 10: administração pela interface

| # | Tarefa | Saída | Critério de aceite |
|---|---|---|---|
| 10.1 | Menu de navegação e cadastro de cliente/engajamento | `web/js/components/nav-menu.js`, `web/clients.html`, componente de criação de engajamento | Menu presente e navegável em toda página autenticada; cliente e engajamento criados pela interface aparecem no painel sem tocar a API diretamente |
| 10.2 | Gestão de usuários | `web/users.html` | Convite gera link de `enroll.html` pronto para copiar; reset de senha e de TOTP disponíveis por usuário a partir da lista |

A Fase 10 existe porque um teste real de ponta a ponta pela interface -- criar um cliente, um
engajamento, convidar uma segunda conta -- não tinha caminho nenhum fora de `make seed` ou chamada
direta à API, mesmo com toda a camada HTTP já pronta e testada (`POST /clients`, `POST
/engagements`, `POST /users`, reset de senha e de TOTP em `internal/httpapi/users.go`). O próprio
prompt da tarefa 9.21, em `docs/prompts.md`, já previa isso -- "com sessão, populate `<nav
class="app-nav">` com links reais para as páginas que já existem" -- mas o que foi construído
(`PeartEngagementPanel`) só ligou `findings.html`/`coverage.html` por engajamento específico, sem
menu persistente e sem tela nenhuma para criar o que aparece no painel. A 10.1 fecha essa lacuna
de uma vez, entregando o menu junto com o primeiro par de páginas que justificam sua existência,
em vez de uma tarefa abstrata de menu sem destino. A 10.2 depende da 10.1 só para herdar o item de
menu que a leva; é o mesmo mecanismo de token que a 9.22 já sabe resgatar, faltando apenas quem o
gera pela interface -- hoje só existe via `POST /users` chamado direto, cuja resposta
(`enrolment_url`) é hoje só o token cru, não uma URL, um nome que a 10.2 deve corrigir ao consumi-lo.

---

## Fase 11: fluxo principal do pentester pela interface

| # | Tarefa | Saída | Critério de aceite |
|---|---|---|---|
| 11.1 | Criação de achado e do ativo que ele referencia | `web/js/components/findings-list.js`, componente novo de criação | Achado novo criado do zero ou a partir de item da biblioteca; ativo pode ser criado inline quando o engajamento ainda não tem nenhum |
| 11.2 | Responsável do engajamento e troca da própria senha | `web/js/components/engagement-panel.js`, componente novo de perfil | Campo responsável presente na criação e edição do engajamento; usuário troca a própria senha exigindo a senha atual |
| 11.3 | Metodologia: vínculo ao engajamento e catálogo | `web/methodologies.html` (novo), `web/js/components/engagement-panel.js` | Engajamento adota um framework pela interface; catálogo lista os frameworks existentes e permite importar um novo |
| 11.4 | Biblioteca de achados | `web/library.html` (novo) | Item de biblioteca criado e editado pela interface; usá-lo para popular um achado não altera achados já criados a partir dele |
| 11.5 | Conta de portal (cliente) | `internal/auth/account.go`, `internal/store/account.go`, `internal/httpapi/users.go`, `web/js/components/user-list.js` | Administrador cria conta `kind: client` vinculada a um cliente pela interface; a conta consegue entrar pelo portal |
| 11.6 | Avatar de usuário | `internal/httpapi/users.go`, `web/js/components/user-list.js` | Upload, leitura e remoção de avatar seguem o mesmo padrão já testado do logo de cliente |

A Fase 11 existe por uma auditoria feita pelo próprio operador, testando a interface construída na
Fase 10 pela primeira vez com uma conta real: criar cliente e engajamento funciona, mas nada depois
disso tem caminho pela interface, mesmo com a camada HTTP pronta e testada há fases -- `POST
/engagements/{id}/findings` (Fase 5), `PUT /engagements/{id}/frameworks` e `GET /frameworks` (tarefa
9.15, 9.1-9.4), `internal/store/library.go`/`internal/httpapi/library.go` (tarefa 9.13), `POST
/auth/password` (tarefa 9.17). `web/js/components/finding-editor.js` já documenta a própria lacuna
ao exigir `?id=` na URL: edita um achado que já existe, nunca cria um. A 11.1 vem primeiro porque
bloqueia o valor central do produto -- sem achado nenhum, não há o que publicar, revisar ou incluir
num relatório -- e descobriu, ao ser investigada, uma segunda lacuna dentro dela mesma:
`FindingInput.asset_id` é obrigatório e não existe tela nenhuma para criar ou listar ativos também,
então a 11.1 cobre os dois. A 11.2 agrupa dois itens pequenos e independentes só por conveniência de
sequência, ambos usando campos que a API já aceita (`EngagementInput.lead_user_id`, `POST
/auth/password`) sem nenhuma tela que os exponha. A 11.5 é
diferente das outras: `auth.CreateAccount` só sabe criar conta interna, e o próprio comentário de
`createUserHandler` já documenta isso como lacuna deliberada de escopo desde a tarefa 5.12 -- "Fase
6's job", nunca cumprida --, então essa tarefa precisa de código novo em `internal/auth` e
`internal/store` antes de qualquer tela, ao contrário das outras cinco. A 11.6 é a única onde nem a
coluna staged em `migrations/0001_init.sql` (`avatar_path`) nunca ganhou rota nenhuma -- inclusive
comparado com o logo de cliente, que tem o fluxo completo (upload, leitura, remoção) desde a Fase 5.

---

## Fase 12: página de detalhe e edição do engajamento

| # | Tarefa | Saída | Critério de aceite |
|---|---|---|---|
| 12.1 | Detalhe e edição do engajamento, gestão de ativos | `web/engagement.html` (novo), componente novo de detalhe, `web/js/components/engagement-panel.js`, `web/js/labels.js` | Título, status, datas, fuso, locale do relatório, escopo e metodologia editáveis pela interface; ativos criados, editados e removidos a partir do engajamento, não apenas ao criar um achado |
| 12.2 | Catálogo de metodologia empacotado com a instalação | `catalogs/` (novo pacote Go embutido), `internal/httpapi/framework.go`, `web/js/components/framework-list.js` | `catalogs/*.yaml` (semente original mais WSTG e ASVS derivados, já existentes no repositório) embutidos no binário e importáveis com um clique pela tela de Metodologias, sem exigir acesso a shell ou ao código-fonte |

A Fase 12 existe por uma auditoria do próprio operador, testando o painel construído na Fase 11 com
uma conta real: criar cliente e engajamento funciona, atribuir responsável e vincular metodologia
funcionam (tarefas 11.2 e 11.3), mas o engajamento em si não tem nenhuma tela própria -- `PATCH
/engagements/{id}` aceita título, status, datas, fuso, locale do relatório, escopo e metodologia
desde a Fase 5, e nenhum deles tem campo na interface. `internal/httpapi/engagement.go` também já
expõe `PATCH`/`DELETE /engagements/{id}/assets/{assetId}`, mas `web/js/components/finding-create.js`
(tarefa 11.1) só sabe criar um ativo, nunca editar ou remover um, e só o faz como um passo secundário
dentro da criação de achado, nunca como sua própria tela. `web/js/components/engagement-panel.js` já
resolve o problema oposto -- ele lista `findings.html?engagement=` e `coverage.html?engagement=`
como links de saída para páginas que já existem -- então a 12.1 segue o mesmo padrão: uma página nova
que os dois formulários pequenos e independentes reunidos aqui compartilham a URL `?id=` a mesma
convenção que o portal já usa para sua própria página de detalhe (`web/portal/js/components/
engagement-detail.js`), embora as duas telas não compartilhem nenhum código entre si (ADR 0007).

Deliberadamente fora do escopo desta tarefa, cada um documentado ao final do commit como lacuna
separada, porque nenhuma tela em lugar nenhum os alcança hoje: `GET`/`PUT /engagements/{id}/members`
(quem é membro vê o engajamento, docs/security.md seção 3.4 -- sem tela, um pentester convidado não
tem como ganhar acesso a engajamento nenhum pela interface), `POST /engagements/{id}/purge`, achados
em cadeia (`attack_chain`) e geração/listagem de relatório gerado (`generateReport`,
`listGeneratedReports`). O último é o mais grave: uma ferramenta de relatório de pentest sem botão
nenhum para gerar um relatório pela interface é uma lacuna que merece sua própria fase, não um item
a mais dentro desta.

A 12.2 nasceu da mesma conversa, de uma pergunta direta: "já existe uma metodologia de teste? vamos
disponibilizá-la já na instalação?" `docs/framework-format.md` (seções 6 a 8) já projetava a resposta
inteira havia tempo -- um catálogo semente original sob Apache-2.0 mais catálogos derivados do WSTG e
do ASVS oficiais, cada um com `source.license`/`source.attribution` e `catalogs/LICENSE-CATALOGS`
declarando a atribuição exigida pela CC BY-SA 4.0 -- e os três arquivos já existiam, convertidos e
testados (`internal/framework/import_test.go` já importa os três a cada `make check`), só nunca
tinham ficado alcançáveis por uma instalação real: `cmd/peart seed` lê `catalogs/` do disco por um
caminho relativo, o que só funciona rodando de dentro do repositório clonado, e o estágio final do
`Dockerfile` nunca copia esse diretório para a imagem -- uma instalação Docker, o caminho suportado
principal, não tinha absolutamente nenhum jeito de alcançá-los. Embutir `catalogs/*.yaml` no próprio
binário, o mesmo padrão que `locales/`, `migrations/` e `web/` já usam para seus próprios arquivos, é
o que resolve isso para qualquer forma de instalação de uma vez. Escrever ao migrar a suíte de testes
de `POST /frameworks/bundled` uma segunda vez também revelou um bug real e pré-existente em
`POST /frameworks/import`: reimportar a mesma identidade (`family`+`version`+`locale`) devolvia 500
em vez de 409, porque `storeErrorProblem` nunca mapeava `store.ErrFrameworkIdentityConflict` -- corrigido
no mesmo commit, já que a função é compartilhada pelas duas rotas.

---

## Fase 13: fluxo de achado durante o pentest ativo

| # | Tarefa | Saída | Critério de aceite |
|---|---|---|---|
| 13.1 | Desfazer no anotador de evidência | `web/js/components/evidence-annotator.js` | Cada forma desenhada (retângulo, flecha, texto, tarja) ou removida pode ser desfeita, com pilha de tamanho limitado |
| 13.2 | Achado expansível/contraível na listagem | `web/js/components/findings-list.js` | Cada linha expande para mostrar o conteúdo completo do achado (resumo, descrição técnica, notas internas); mais de um achado pode ficar expandido ao mesmo tempo |
| 13.3 | Área de criação sempre visível abaixo da listagem | `web/findings.html`, `web/js/components/finding-create.js` | Formulário de criação fica abaixo da listagem, sempre visível, sem o botão que hoje o esconde |

Nasceu de feedback real testando a Fase 12: "os Findings ficaram interessantes, mas precisamos
melhorar umas coisas." Os três itens são independentes entre si -- cada um toca um componente
diferente -- agrupados numa fase só porque nasceram da mesma rodada de teste, não por dependência
técnica.

A 13.1 exige uma pilha de desfazer (`_undoStack`) com tamanho máximo, a mesma preocupação de memória
que a própria operadora antecipou ("podemos trabalhar com número limitado, se for um problema"): sem
limite, uma sessão de anotação longa cresceria sem parar. Refeito (redo) fica fora do escopo -- não
foi pedido, e adicionar a pilha inversa sem um caso de uso real seria a generalização especulativa
que este projeto evita.

A 13.2 precisa buscar o achado completo sob demanda ao expandir uma linha pela primeira vez
(`GET /findings/{id}`), não de uma vez para a lista inteira: `FindingSummary`, o que
`GET /engagements/{id}/findings` já devolve, não carrega os campos de conteúdo, e buscá-los para
cada linha de uma lista longa seria desperdício para o caso comum de nunca expandir a maioria. O
pedido é explícito sobre múltiplos achados abertos ao mesmo tempo -- "pode deixar expandido algum
achado anterior para avaliar cadeias de ataques" -- então o estado é um `Set` de ids expandidos, não
um único id (um acordeão clássico, que fecha o anterior ao abrir outro, não atenderia o pedido).
Mostra todo o conteúdo, inclusive campos internos (`exploitation_steps`, `objection_draft`, etc.):
esta é a tela do próprio pentester, não o portal, então CLAUDE.md invariante 6 não se aplica aqui.

A 13.3 é deliberadamente modesta: reposiciona o formulário e remove o botão que hoje o esconde atrás
de um clique, mas não tenta embutir a colagem de prints e o formulário completo de conteúdo (que já
existem em `finding.html`, junto com `peart-evidence-annotator`) dentro do próprio fluxo de criação.
Fazer isso exigiria decidir se a criação passa a acontecer inteiramente inline -- uma mudança de
arquitetura maior, que merece sua própria conversa antes de começar, não uma suposição embutida
nesta tarefa. O redirecionamento para `finding.html` após criar continua exatamente como está.

---

## Fase 14: gaps de administração e a metodologia como guia do pentest

| # | Tarefa | Saída | Critério de aceite |
|---|---|---|---|
| 14.1 | Instalação recusa subir com schema desatualizado | `cmd/peart/serve.go`, `cmd/peart-portal/serve.go`, `internal/store/migrate.go` | Um binário que encontra uma migration pendente recusa iniciar com uma mensagem clara, em vez de subir e falhar silenciosamente só na primeira query que toca a coluna nova |
| 14.2 | Edição de cliente pela interface | `web/js/components/client-list.js` | `PATCH /clients/{id}` (existente) tem um formulário real; salvar reflete na própria listagem |
| 14.3 | Desativar usuário, com guarda contra o último admin | `internal/httpapi/users.go`, `internal/auth/account.go`, `web/js/components/user-list.js` | Cada linha tem um botão que chama `PATCH /users/{id}` com `is_active: false`; `DeactivateAccount` recusa no servidor quando o alvo é o último administrador com `is_active = true`, não só na interface |
| 14.4 | Excluir usuário sem histórico | `internal/httpapi/users.go`, `internal/store/account.go`, `web/js/components/user-list.js` | Nova `DELETE /users/{id}`: exclui de fato uma conta nunca referenciada por nenhuma FK `RESTRICT`; para qualquer outra, devolve um erro claro em vez de deixar a violação de chave estrangeira estourar como erro interno |
| 14.5 | Consulta aos itens de uma metodologia importada | `web/js/components/framework-list.js` | Expandir uma metodologia na listagem mostra seus test cases (`GET /frameworks/{id}/test-cases`, já existente) |
| 14.6 | Cabeçalho condensado | `web/shell.css`, todo `web/*.html` | Título da tela cabe no cabeçalho azul ao lado de "PEART", sem quebrar em tela de notebook (~1366px) |
| 14.7 | Copiar metodologia para editar | `internal/httpapi/framework.go`, `internal/store/framework.go`, `web/js/components/framework-list.js` | Nova rota de cópia cria uma metodologia e test cases independentes da origem; a cópia tem edição de metadados e test cases; a metodologia original nunca é alterada |
| 14.8 | Metodologia como roteiro para o achado | `web/js/components/finding-create.js`, `web/js/components/finding-editor.js`, `web/js/components/coverage-matrix.js` | Criar um achado permite escolher um test case de origem (`origin_test_case_id`, já existente ponta a ponta); a matriz de cobertura oferece uma ação para criar um achado a partir de um test case específico; o vínculo aparece na tela do achado só para o pentester |
| 14.9 | Fluxo de achado começando pela evidência | `internal/httpapi/finding.go`, `internal/store/finding.go`, `web/js/components/finding-create.js`, `web/js/components/evidence-annotator.js` | Nova `DELETE /findings/{id}` (já declarada na spec, nunca registrada); um achado em construção pode receber prints antes de qualquer campo de conteúdo estar preenchido, e "apagar tudo" o exclui de fato, evidências incluídas |

Nasceu de uma rodada de teste real depois da Fase 13, com sete relatos distintos numa única
mensagem. Dois deles ("Could not load users" e Lead não atribuível, em criação e em engajamento
existente) não entram nesta lista porque não são gap de interface: são o mesmo bug, raiz única,
já diagnosticado -- `ListAccounts` seleciona `avatar_mime` (migration 0008, tarefa 11.6), e uma
instalação que rodou `git pull` sem rodar `make migrate` depois quebra `GET /users` com "no such
column: avatar_mime". `engagement-panel.js` chama essa mesma rota para popular o seletor de Lead,
tanto na criação quanto por linha, e engole o erro num `catch` que deixa a lista vazia -- por isso
os dois sintomas juntos. A correção imediata é operacional (`make migrate`); a 14.1 é o que impede
essa classe inteira de bug de voltar a acontecer em silêncio da próxima vez que uma migration for
esquecida.

As tarefas 14.2, 14.3, 14.5 e 14.8 (a metade de "escolher um test case") repetem um padrão que já
apareceu nas Fases 12 e 13: rota testada e funcionando no backend, nenhuma tela chamando. Não é
nova arquitetura, é dívida de interface que ficou para trás enquanto o backend avançava mais rápido.
Em particular, `finding.origin_test_case_id` já existe de ponta a ponta -- coluna, `FindingInput`,
resposta da API, e já excluído da resposta do portal (`internal/portal/read.go`, comentário próprio)
-- então CLAUDE.md invariante 6 já está garantido pelo backend antes mesmo desta tarefa existir; o
trabalho aqui é só expor um seletor e mostrar o valor de volta.

A 14.3 encontrou uma lacuna real ao investigar o pedido: `auth.DeactivateAccount` hoje não tem
nenhuma guarda contra desativar o último administrador ativo -- faria isso sem reclamar, e a
instalação ficaria sem ninguém capaz de convidar uma conta nova (toda rota de convite é
`AdminOnly()`). A operadora já nomeou essa proteção explicitamente ("menos o último administrador
ativo"); ela tem que valer no servidor, contando administradores ativos na mesma transação da
desativação, não só esconder o botão na interface, que qualquer chamada direta à API contornaria.

A 14.4 é a única rota nova desta metade: não existe hoje nenhum jeito de excluir uma conta. Toda FK
de `user_account` é `ON DELETE RESTRICT` (lead de engajamento, autoria de achado, geração de
relatório, e mais), então a exclusão só pode ter sucesso para uma conta que nunca tocou um
engajamento de verdade -- exatamente a condição que a própria operadora descreveu ("sem pentest
vinculado"). A rota tenta o `DELETE` e traduz a violação de chave estrangeira num erro de validação
claro, em vez de deixar o SQLite estourar como erro interno.

A 14.7 decide um ponto que a operadora deixou em aberto ("cópia/edição"): framework é catálogo
global à instalação (ADR 0003), já adotado por engajamentos reais, com linhas de `coverage` e de
`finding.origin_test_case_id` apontando para seus test cases. Editar um framework importado no
lugar mudaria silenciosamente o que todo engajamento que já o adotou está vendo -- o mesmo problema
que o invariante 11 já resolveu para a biblioteca de achados, com a mesma solução: cópia, nunca
edição do original. "Editar uma metodologia" nesta tarefa sempre quer dizer editar uma cópia
independente, criada por esta mesma tarefa; a origem fica imutável.

A 14.9 é a mais arriscada das nove, e a única que exige uma rota nova capaz de destruir dado de
verdade. O relato era específico: começar pelo print, colar dois ou três, às vezes cancelar e
apagar tudo, às vezes preencher a descrição e continuar investigando depois. Hoje isso é impossível
de construir como está: `POST /findings/{id}/evidence` exige um `finding_id` real no caminho, e não
existe `DELETE /findings/{id}` nenhum -- está na spec, nunca foi registrada em código (o próprio
`spec-diff` do `make check` já apontava isso, sem que nada dependesse até agora). Esta tarefa cria
essa rota, decide quando o achado subjacente nasce (no primeiro print colado, ou no título digitado,
o que vier primeiro -- nunca exigindo os dois de uma vez antes de existir algo para editar), e faz
"apagar tudo" ser uma exclusão de verdade, achado e evidências juntos, não um registro vazio
abandonado na listagem.

---

## Fase 15: continuação dos gaps de interface, achado sem sair da listagem

| # | Tarefa | Saída | Critério de aceite |
|---|---|---|---|
| 15.1 | Seletor de idioma da interface | `internal/i18n/`, `internal/store/account.go`, `internal/httpapi/auth.go`, `web/js/components/profile.js` | `PATCH /auth/locale` valida contra `i18n.AvailableLocales`; trocar o idioma recarrega a página e usa o catálogo pt-BR, completo e testado desde a Fase 9 mas inalcançável por nenhuma conta real |
| 15.2 | Navegação só por teclado no login | as duas cópias de `PeartLoginForm` | Foco automático no campo de e-mail ao carregar a tela; Enter envia cada etapa (credenciais, código TOTP) sem exigir clique de mouse |
| 15.3 | `db_path` e demais caminhos lidos de `config.yaml` | `cmd/peart/migrate.go`, `cmd/peart/seed.go`, `cmd/peart/backup.go`, `cmd/peart/fsck.go`, `Makefile` | Os quatro comandos aceitam `-config`, o mesmo arquivo que `peart serve` lê, com prioridade para flag explícita quando dada; `make migrate`, `make seed`, `make backup`, `make backup-roundtrip` e `make fsck` não divergem mais do banco, da raiz de evidência nem da chave mestra que o servidor usa de fato |
| 15.4 | Excluir cliente, excluir achado rascunho, mensagem de validação real | `web/js/components/client-list.js`, `web/js/components/finding-editor.js`, `web/js/api.js`, `internal/portal/problem.go` | `DELETE /clients/{id}` (existente desde a tarefa 10.1) ganha botão na listagem; achado nunca publicado pode ser excluído a partir do editor; toda mensagem de erro de validação, nas duas superfícies, mostra o motivo real (`errors[]`), não mais o texto genérico "validation failed" que ~56 pontos de chamada em `internal/httpapi` repetiam |
| 15.5 | Layout compacto: campos curtos em uma linha, menu retrátil | `web/js/components/finding-create.js`, `web/js/components/nav-menu.js`, `web/js/components/findings-list.js`, `web/shell.css` | Ativo, Severidade, Classe e item de biblioteca ficam lado a lado em Novo Achado, reaproveitando a grade responsiva que o editor já tinha; o menu de navegação vira painel retrátil (Escape, clique fora do painel ou clicar num link fecham; foco tratado e o painel fica inerte enquanto fechado); o filtro de severidade, antes um `<fieldset>` de caixas acima da tabela, ocupa o espaço liberado no cabeçalho |
| 15.6 | Editar achado sem sair da listagem | `web/js/components/findings-list.js` | Botão Editar por linha monta `<peart-finding-editor>` no lugar da linha — o mesmo elemento que `finding.html` já monta sozinho, sem alteração nenhuma nele; fechar recarrega a lista inteira |
| 15.7 | Edição de conteúdo de categoria e test case numa metodologia derivada | `internal/store/framework.go`, `internal/httpapi/framework.go`, `web/js/components/framework-list.js` | `POST /frameworks/{id}/categories`, `POST /frameworks/{id}/test-cases` e `PATCH /test-cases/{id}` (todas `AdminOnly()`) só aceitam em framework ainda não adotado, o mesmo `ErrFrameworkAdopted` que `UpdateFramework` já impunha; desativar um test case usa a própria coluna `is_active`, nunca exclui |

Nasceu da mesma dinâmica das Fases 13 e 14: rodadas de teste real revelando lacunas de interface
sobre um backend que já tinha ido além. As tarefas 15.1 a 15.4 são independentes entre si; 15.5 a
15.7 dão sequência ao mesmo padrão que a Fase 14 já tinha estabelecido para a metodologia derivada
(tarefas 14.5 e 14.7): "customização é derivação" (`docs/framework-format.md` seção 4) só entregava
metade da promessa até a 15.7 — a cópia existia e era editável nos metadados, mas não no conteúdo
que a justifica em primeiro lugar.

A 15.3 nasceu de um caso real: apagar o banco padrão do Makefile e rodar `make migrate` de novo
reportava sucesso contra um banco que `make run` nunca tocava, porque `migrate` e `seed` liam um
`./data/peart.db` fixo, independente de `db_path` em `config.yaml`. `backup` e `backup-roundtrip`
tinham um problema mais sério ainda: nunca liam `evidence_root` nem `rendition_root` de lugar
nenhum além das próprias flags, então `make backup` produzia um artefato só com o banco — sem as
pastas de evidência e rendition que `docs/security.md` seção 8 diz que um backup contém.

A 15.4 juntou três correções descobertas na mesma rodada porque a terceira reescrevia os mesmos
arquivos que as duas primeiras tocavam: excluir cliente e excluir achado rascunho já tinham rota
pronta e testada, só faltava o botão; a mensagem de validação genérica era relatada como um problema
específico (exclusão do último administrador), mas a raiz era sistêmica — praticamente todo
componente lia `err.detail || err.title` e nunca olhava `errors[]`, o array que de fato carrega o
motivo.

Três itens ficaram deliberadamente adiados da 15.7 para depois, fechados nos commits seguintes já
sob o rótulo desta mesma fase:

| # | Tarefa | Saída | Critério de aceite |
|---|---|---|---|
| 15.8 | Criação de achado sem sair da listagem | `web/js/components/finding-create.js` | Criar embute editor, publicação e anotador de evidência no lugar do formulário, os mesmos três componentes que `finding.html` já monta sozinho; "Concluído" dispara `peart-finding-created` e recarrega a lista |
| 15.9 | Reativar test case desativado | `internal/store/framework.go`, `internal/httpapi/framework.go`, `web/js/components/framework-list.js` | `GET /frameworks/{id}/test-cases?include_inactive=true` (novo parâmetro, padrão `false`); checkbox "Mostrar test cases desativados" e botão Reativar chamando `PATCH /test-cases/{id}` com `is_active: true` |
| 15.10 | Editar e excluir categoria de metodologia derivada | `internal/store/framework.go`, `internal/httpapi/framework.go`, `web/js/components/framework-list.js` | `PATCH /categories/{id}` renomeia, mantendo o código fixo; `DELETE /categories/{id}` recusa com `ErrCategoryHasTestCases` enquanto houver test case, ativo ou não, dentro dela |

A 15.8 fechou a última inconsistência de navegação: a 15.6 já tinha tirado a edição de
`finding.html`, mas criar um achado ainda redirecionava para lá para preencher conteúdo, publicar e
colar evidência. A 15.9 existe porque a 15.7 deu um jeito de desativar um test case mas nenhum de
voltar atrás — `ListTestCases` só retorna `is_active = 1`, então o test case simplesmente
desaparecia da interface para sempre, alcançável de novo só chamando a API direto. A 15.10 é a
metade que a 15.7 deixou de fora por escopo: criar categoria funcionava, renomear e excluir não;
`DeleteCategory` recusa em vez de deixar o `ON DELETE CASCADE` de `test_case.category_id` apagar em
silêncio todo test case da categoria, o mesmo raciocínio de "recusar em vez de cascatear" que
`ErrClientHasEngagements` e `ErrAssetHasFindings` já aplicam em outros lugares deste código.

---

## Fase 16: legibilidade da tela de achados, evidência como editor, prazo de remediação

| # | Tarefa | Saída | Critério de aceite |
|---|---|---|---|
| 16.1 | Excluir print de um achado | `web/js/components/evidence-annotator.js` | Botão Excluir por item chama `DELETE /evidence/{id}` (existente desde a tarefa 8.10, sem nenhum botão chamando); item some da tela e do banco |
| 16.2 | Avatar no perfil próprio | `internal/httpapi/user_avatar.go`, `web/js/api.js`, `web/js/components/profile.js` | `PUT`/`DELETE /auth/avatar`, novas, self-service — o mesmo formato de `PATCH /auth/password` e `PATCH /auth/locale` — deixam qualquer conta, não só admin, definir o próprio avatar; a rota `AdminOnly()` existente (tarefa 11.6) recusava até o próprio dono |
| 16.3 | Legibilidade do cabeçalho: badge de severidade e filtros Class/State | `web/shell.css`, `web/components.css`, `web/js/components/findings-list.js`, `web/tokens.css` | Fundo do badge cobre o texto inteiro (era um `line-height: 0` do botão do cabeçalho vazando para dentro do badge); Class e State ficam ao lado dos chips de severidade, não numa barra separada abaixo da tabela |
| 16.4 | Densidade da tabela e lista condensada | `web/components.css`, `web/js/components/findings-list.js` | Linha da tabela com metade do preenchimento vertical de um campo de formulário; lista mostra os 5 achados mais recentes por padrão, com botão para ver a lista completa paginada e voltar |
| 16.5 | Editor: três campos sempre visíveis, demais expansíveis | `web/js/components/finding-editor.js`, `web/components.css` | Executive summary, Technical description e Recommendation sempre abertos; os outros sete campos de conteúdo começam recolhidos como um botão de uma linha, sem ocupar espaço de textarea até serem expandidos, sem perder o valor ao recolher de novo |
| 16.6 | Evidência sempre visível, colagem abre direto para anotação, lado a lado | `web/js/components/evidence-annotator.js`, `web/js/components/findings-list.js` | Abrir um achado (inclusive a pré-visualização "Expandir" da listagem, que antes não mostrava evidência nenhuma) mostra a evidência sem clique extra, com opção de esconder; colar uma captura já abre no canvas de anotação, sem precisar clicar em "Anotar"; itens ficam lado a lado por padrão, com opção de empilhar um embaixo do outro |
| 16.7 | Prazo de remediação em dias, convertido em data na liberação do relatório | `migrations/0009_remediation_due_days.sql`, `internal/domain/types.go`, `internal/store/finding.go`, `internal/store/report.go`, `internal/report/loader.go`, `internal/report/model.go`, `internal/portal/read.go` | `remediation_due_days` sugerido por severidade (`domain.Severity.DefaultRemediationDueDays`) e sempre editável; `remediation_due_on` só é escrito por `ReleaseGeneratedReport`, na primeira liberação que inclui o achado, nunca revertido por retirada nem por reteste; relatório e portal leem o valor ao vivo, não do snapshot congelado |

Nasceu de uma rodada de feedback real sobre a tela de achados, a mesma dinâmica das Fases 13-15. Os
itens 16.1 a 16.6 vieram numa única mensagem; o 16.7 surgiu na sequência, como um pedido de redesenho
depois de uma pergunta de esclarecimento sobre se o campo `remediation_due_on` ainda fazia sentido do
jeito que estava.

A 16.3 encontrou dois defeitos visuais junto do que foi pedido, não só o relatado: o `line-height: 0`
do botão do cabeçalho (pensado para manter o alvo de clique compacto) cascateava para dentro do badge
de severidade por herança de CSS, colapsando a caixa de cor sem afetar o tamanho do texto — a letra
"vazava" para fora de uma faixa de cor quase invisível. Corrigido dando ao badge seu próprio
`line-height`, sem tocar no botão. A segunda, descoberta só ao tirar uma captura de tela para
conferir a correção: `--color-severity-low` era byte a byte idêntica a `--color-brand`, então o chip
"Low" ficava literalmente invisível contra o fundo azul do cabeçalho — um bug pré-existente que só
ficou visível quando a severidade se mudou para dentro do cabeçalho colorido.

A 16.7 é a mais arriscada das sete, e a única com migration nova. O desenho final -- confirmado por
duas perguntas diretas -- fixa o âncora de entrega como "a primeira liberação que incluiu o achado" e
o prazo como fixo depois de calculado, só o `verification_status` reagindo a um reteste, o mesmo
padrão de "um serviço dono, mesma transação" que `retest.go` já estabelece para aquela coluna
(`docs/data-model.md` seção 5). A investigação para implementá-la encontrou um bug real e anterior a
esta tarefa: tanto o gerador de relatório (`internal/report/loader.go`) quanto o portal
(`internal/portal/read.go`) liam `remediation_due_on` do snapshot congelado na publicação, não da
linha viva do achado -- o mesmo lugar de onde `verification_status` e `disposition` já tinham sido
tirados pela ADR 0006, mas que este campo nunca acompanhou. Sem a correção, um achado publicado antes
de qualquer liberação congelaria `remediation_due_on = nil` para sempre no snapshot, e a data que
esta tarefa calcula nunca apareceria em relatório nenhum nem no portal -- só na tabela `finding` em
si. `report.ResolvedFinding` e a consulta do portal agora leem o valor ao vivo, e cada correção tem
teste de regressão dedicado provando que a variante antiga (ler do snapshot) teria falhado.

---

## Marcos

| Marco | Alcançado quando | Fases |
|---|---|---|
| M1: regras em código | Domínio e persistência com teste verde, sem HTTP | 0 a 2 |
| M2: primeira fatia vertical | Criar, publicar e ler um achado pela API | 3 a 5 |
| M3: cliente enxerga | Portal exibindo achado publicado com rendition | 6, 8 (8.11 a 8.14) |
| M4: relatório sai | PDF, XLSX e kit gerados a partir de perfil | 7 |
| M5: utilizável | Engajamento real de ponta a ponta pela interface | 8 a 11 |

---

## Riscos e o que os antecipa

| Risco | Quando aparece | Tarefa que antecipa |
|---|---|---|
| Markdown descarta HTML bruto em silêncio | Primeiro relatório entregue com evidência faltando | 0.2 |
| Tema em CSS custa muito mais do que o previsto | Fase 7, com cronograma comprometido | 0.4 |
| FTS5 ausente no driver puro Go | Fase de busca, exigindo replanejamento | 0.5 |
| Estado derivado divergindo do banco | Meses depois, em relatório errado | 2.8 e 2.11 |
| Falha de autorização entre clientes | Após publicação, com dado de terceiro exposto | 5.1 e 6.4 |
| Tarja removível na evidência entregue | Quando um cliente abrir o PDF | 3.6 |
| API incompleta para terceiros | Quando alguém tentar usar | 5.11 |

---

## Regras de trabalho

Uma tarefa por vez, um commit por tarefa, `make check` verde antes de seguir.

Tarefa cujo critério de aceite não passou não é dada por concluída. Registrar o que faltou é mais
barato do que descobrir depois.

Quando o agente propuser algo melhor que o plano, avalie e ajuste este documento. O plano serve à
implementação, não o contrário. Quando a proposta contrariar um ADR, ela vem com o ADR novo.
