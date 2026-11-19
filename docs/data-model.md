# PEART — Modelo de dados

**O SQL é a verdade.** As colunas, tipos, chaves e restrições estão em `migrations/`, e este
documento deliberadamente não os repete: descrição de coluna em prosa envelhece e passa a mentir,
e documentação que mente é pior do que documentação ausente porque produz código errado com
confiança.

O que está aqui é o que o SQL não consegue expressar: as máquinas de estado, as derivações, os
invariantes que a aplicação precisa garantir, e a semântica de exclusão.

Leia junto com `docs/security.md`, que é normativo, e com a PRD, que explica o porquê de produto.

---

## 1. Convenções

Identificadores são ULID em `TEXT`. A ordenação lexicográfica do ULID é temporal, o que dá
paginação estável por chave sem coluna extra.

Instante registrado pela máquina é `TEXT` em RFC 3339 UTC (`2026-07-31T14:05:00Z`): `created_at`,
`updated_at`, `published_at`, `declared_at`, `imported_at` e os demais carimbos que o sistema põe.
Nenhum deles é armazenado em fuso local, e a conversão para o fuso do Engajamento acontece na
apresentação e na renderização do relatório. Datas sem hora são `TEXT` em `YYYY-MM-DD`.

Janela declarada por uma pessoa é outra coisa, e `test_window_start` e `test_window_end` são o caso:
hora de parede, `TEXT` em `YYYY-MM-DDTHH:MM`, que é o que um `datetime-local` produz, com o fuso do
Engajamento ao lado dando o sentido. Não é instante e não é convertida em lugar nenhum. A razão de
não ser: o fuso é justamente o campo que se corrige, e com instante gravado corrigi-lo moveria as
horas impressas, enquanto com hora de parede ele apenas re-rotula as mesmas horas, que é o que o
operador quer dizer quando diz que o teste rodou das 9 às 18 e o rótulo estava errado.

Todas as tabelas são `STRICT`. Booleanos são `INTEGER` restrito a 0 ou 1. Enumerações são impostas
por `CHECK`, e não por convenção de aplicação, de modo que nenhum cliente da base, incluindo um
script administrativo ou a CLI, consiga gravar valor fora do domínio.

Texto opcional usa `NOT NULL DEFAULT ''` em vez de `NULL`, para eliminar a ambiguidade entre "vazio"
e "não informado" em campos de conteúdo. `NULL` fica reservado para o que é genuinamente ausente,
como uma data que ainda não ocorreu ou uma referência opcional.

---

## 2. Pragmas obrigatórios

Aplicados **por conexão**, não pela migration:

```
PRAGMA journal_mode = WAL;
PRAGMA foreign_keys = ON;
PRAGMA busy_timeout  = 5000;
PRAGMA synchronous   = NORMAL;
```

`foreign_keys` é desligado por padrão no SQLite e vale por conexão. Uma conexão que esqueça esse
pragma silenciosamente ignora todas as chaves estrangeiras do schema, incluindo as cascatas de
expurgo. Isso deve estar no construtor do pool, com teste que verifique o valor efetivo, e não em
uma chamada solta.

A conexão do processo do portal acrescenta `mode=ro` na DSN. Permissão somente leitura no nível do
sistema de arquivos não é usada, porque o WAL exige escrita nos arquivos auxiliares.

---

## 3. Núcleo do modelo

```mermaid
erDiagram
    CLIENT ||--o{ ENGAGEMENT : contrata
    CLIENT ||--o{ USER_ACCOUNT : "contas de portal"
    ENGAGEMENT ||--o{ ASSET : contem
    ENGAGEMENT }o--o{ FRAMEWORK : adota
    FRAMEWORK ||--o{ TEST_CASE_CATEGORY : agrupa
    TEST_CASE_CATEGORY ||--o{ TEST_CASE : contem
    ASSET ||--o{ COVERAGE : cobre
    TEST_CASE ||--o{ COVERAGE : referenciado
    ASSET ||--o{ FINDING : hospeda
    FINDING ||--o{ FINDING_REVISION : publica
    FINDING ||--o{ RETEST : verifica
    FINDING ||--o{ EVIDENCE : comprova
    RETEST ||--o{ EVIDENCE : comprova
    EVIDENCE ||--o| EVIDENCE_ANNOTATION : anota
    EVIDENCE ||--o| EVIDENCE_RENDITION : achata
    FINDING }o--o{ ATTACK_CHAIN : compoe
    FINDING }o--o{ TECHNIQUE : "cobre (finding_technique)"
    LIBRARY_ITEM ||--o{ FINDING : "origem copiada"
    REPORT_PROFILE ||--o{ GENERATED_REPORT : gera
    FINDING_REVISION ||--o{ GENERATED_REPORT : "manifesto de entrega"
```

Duas leituras importantes desse diagrama. A primeira é que `FINDING` guarda a cópia de trabalho e
`FINDING_REVISION` guarda o que foi publicado; são conteúdos distintos, não duplicação. A segunda é
que `EVIDENCE` e `EVIDENCE_RENDITION` também são coisas diferentes: a primeira é o original interno,
a segunda é o derivado achatado que o portal enxerga.

---

## 4. Máquinas de estado

### 4.1 Publicação do achado

```mermaid
stateDiagram-v2
    [*] --> rascunho: criacao
    rascunho --> publicado: publicar (valida e cria revisao 1)
    publicado --> edicao_pendente: qualquer alteracao no conteudo
    edicao_pendente --> publicado: publicar (cria revisao N+1)
    edicao_pendente --> publicado: descartar alteracoes
```

O estado não é uma coluna própria. Ele é lido de duas colunas de `finding`:

| `published_revision_id` | `has_pending_changes` | Estado |
|---|---|---|
| `NULL` | qualquer | rascunho |
| preenchido | 0 | publicado |
| preenchido | 1 | publicado com edição em andamento |

"Alteração no conteúdo" é qualquer escrita feita no próprio achado que mude uma entrada do snapshot
que a publicação congela, não só os campos de texto: a severidade ajustada e a classificação contam.
Como a classificação publicada é a união do curado com o herdado das técnicas vinculadas, menos as
exclusões, curar mapeamento, excluir mapeamento herdado, vincular e desvincular técnica também
marcam o achado. O import do catálogo não marca, embora regrave os mapeamentos herdados de todo
achado que vincula a técnica atualizada: é uma escrita no catálogo, alcança achados de vários
engajamentos de uma vez e regrava conjuntos idênticos, e acendê-los todos é decisão à parte.

Escrita de evidência também marca, e por uma razão diferente das anteriores: anexar, remover, trocar
legenda ou posição, e anotar não tocam o snapshot, mas tocam o entregável. As renditions que o portal
serve são regeneradas em toda publicação bem-sucedida, de modo que um achado publicado cuja evidência
mudou tem imagem divergente da que o cliente tem, sem nada no snapshot dizer isso. As quatro escritas
de `internal/store/evidence.go` marcam; `GenerateRenditions` não marca em hipótese nenhuma, porque
roda logo depois da publicação que acabou de limpar a coluna e deixaria todo achado pendente no
instante seguinte ao de ser publicado. Evidência de reteste não marca nada, porque não há achado cujo
estado de publicação pudesse estar velho.

A marcação mora num ponto só (`markPendingChanges`, em `internal/store/publish.go`), não compara
conteúdo (gravar o mesmo conjunto marca igual), e não é retroativa: achado cuja classificação mudou
antes dessa regra existir segue sem marca até a próxima escrita.

O portal sempre lê `finding_revision` apontada por `published_revision_id`. Ele nunca lê as colunas
de conteúdo de `finding`. Esse é o mecanismo que faz a edição não vazar para o cliente, e não uma
regra de template.

Publicar é uma transação que valida o rascunho, calcula o hash canônico do snapshot, compara com o
hash da revisão corrente, e, se houver diferença, insere a revisão nova, aponta
`published_revision_id` para ela, zera `has_pending_changes` e regenera as renditions das evidências
cujo `shapes_hash` divergir. A comparação de hash é o que impede duas publicações seguidas sem
alteração criarem duas revisões.

### 4.2 Verificação, derivada do reteste

```mermaid
stateDiagram-v2
    [*] --> open: sem reteste
    open --> fixed: reteste efetivo
    open --> partially_fixed: reteste parcialmente efetivo
    open --> open: reteste nao efetivo
    partially_fixed --> fixed: reteste efetivo
    partially_fixed --> reopened: reteste nao efetivo
    fixed --> reopened: reteste nao efetivo
    fixed --> fixed: reteste efetivo
    reopened --> fixed: reteste efetivo
```

A regra completa, aplicada sobre a lista de retestes ordenada por `performed_on` e depois por
`created_at`:

| Situação | `verification_status` |
|---|---|
| Nenhum reteste | `open` |
| Último `effective` | `fixed` |
| Último `partially_effective` | `partially_fixed` |
| Último `ineffective`, sem `effective` anterior | `open` |
| Último `ineffective`, com `effective` anterior | `reopened` |

### 4.3 Relatório gerado

```mermaid
stateDiagram-v2
    [*] --> pending: geracao aceita
    pending --> ready: renderizacao concluida
    pending --> failed: erro na renderizacao
    ready --> liberado: liberar
    liberado --> ready: retirar
    failed --> [*]
```

Dois eixos, como no achado. `status` descreve a produção do artefato e `released_at` descreve a
entrega. Um relatório pode existir, estar pronto e não ser entregue: essa é justamente a razão de a
coluna existir.

| Colunas | Significado |
|---|---|
| `status = 'pending'` | Job aceito, arquivo ainda não existe. Caminho, tamanho e hash são nulos |
| `status = 'ready'` | Arquivo em disco. Caminho, tamanho e hash preenchidos, imposto por `CHECK` |
| `status = 'failed'` | Falhou, com `error` obrigatoriamente preenchido |
| `released_at IS NULL` | Não existe para o cliente |
| `released_at` preenchido | Visível no portal. Só permitido quando `status = 'ready'`, imposto por `CHECK` |

**Tipo e formato são colunas diferentes** (migração 0031, ADR 0018). `format` é a codificação
(`pdf`, `markdown`, `xlsx`, e o `kit`, exceção registrada); `document_kind` é o tipo, `full` ou
`retest_summary`, com `CHECK` cruzado que restringe o resumo a `pdf`. `summary_of_report_id` aponta
para o relatório completo que o resumo congela na geração, e um `CHECK` garante que só resumo o
preenche. Retirar um `full` retira, na mesma transação, todo `retest_summary` liberado do mesmo
engajamento, e cada retirada em cascata é um evento de auditoria que nomeia a que a causou.

Liberar é reversível, e retirar não é encobrir: os dois eventos ficam na auditoria. O que já foi
baixado está fora do nosso controle de qualquer forma, o que `docs/security.md` seção 13 declara.

A primeira liberação que inclui um achado tem mais um efeito colateral, na mesma transação:
`finding.remediation_due_on` é fixado. Ver seção 5.

### 4.4 Disposição, declarada

`none`, `risk_accepted`, `false_positive`, `out_of_scope`. Independente da verificação e editável
diretamente, com justificativa, autor e data obrigatórios para qualquer valor diferente de `none`, o
que é imposto por `CHECK`.

Os dois eixos coexistem em qualquer combinação. Um achado `risk_accepted` que depois seja corrigido
por acaso vira `fixed` + `risk_accepted`, e isso é informação útil, não contradição.

---

### 4.5 Declaração do cliente

`fixed`, `mitigated`, `withdrawn`, em `client_fix_declaration` (migração 0032, ADR 0021). É o
terceiro eixo, e o único escrito por quem não é da consultoria.

Ele não compartilha valor nenhum com os outros dois de propósito. A verificação (4.2) é o que a
consultoria **conferiu**, derivada do reteste mais recente; a disposição (4.4) é o que a consultoria
**declarou** sobre o achado permanecer de pé; esta é o que o **cliente** afirma ter feito. Escrever a
afirmação do cliente em qualquer um dos outros dois faria o produto mentir no único artefato que ele
existe para produzir: um relatório que diz "verificado" sem ninguém ter verificado não vale nada, e
nenhuma interface acrescentada depois conserta isso.

A tabela é **somente acréscimo**, e isso é desenho e não conveniência. Corrigir uma declaração é
declarar de novo, e retirar uma também é declarar: a linha que disse `fixed` continua lá, de modo que
ninguém retira o que disse depois de um reteste ter ido contra. É o mesmo raciocínio que torna
`finding_revision` imutável, aplicado ao outro lado da conversa. Por isso `withdrawn` existe como
valor: é a ausência de alegação, dita como alegação, para a história continuar legível.

O estado corrente de um achado é a linha mais nova dele, resolvida por `(finding_id, declared_at
DESC, id DESC)`, com o id desempatando duas declarações no mesmo segundo para que a ordem não troque
entre leituras.

Nada disto alcança `finding_revision.snapshot` nem o caminho de renderização. O relatório continua
sendo a afirmação da consultoria, e o que ele diz sobre remediação vem de reteste.

---

## 5. Derivações

Quatro valores são derivados. Nenhum deles é editável por interface, API ou CLI.

**`finding.verification_status`** é derivado da lista de retestes. Está armazenado, e não calculado
em consulta, porque é critério de ordenação e de filtro na matriz mestra e no portal, e calcular por
subconsulta sobre 5.000 achados inviabiliza a meta de latência da PRD.

O preço de armazenar é que ele pode divergir. A mitigação tem três partes: a recomputação acontece
na **mesma transação** de qualquer inserção, alteração ou exclusão de reteste; nenhuma outra função
do código escreve nessa coluna; e o comando de verificação de integridade recalcula tudo e reporta
divergência. Um gatilho SQLite foi considerado e descartado por dividir a lógica entre Go e SQL,
tornando invisível no código a regra mais importante da entidade.

**`finding.display_id`** é `<engagement.code>-<seq>`, atribuído na criação a partir de
`engagement.finding_seq`, que é monotônico e nunca decrementa, nem mesmo quando um achado é
excluído. A sequência é preenchida com zero à esquerda até dois dígitos por legibilidade
(`2026-014-07`) e simplesmente cresce além disso quando necessário (`2026-014-107`). **Não existe
teto de 99 achados por engajamento**, e não há `CHECK` sugerindo um. Não é coluna gerada porque depende de outra tabela. É imutável para sempre: é
a referência que o cliente usa em e-mail e em reunião, e renumerar quebra a comunicação.

O mesmo raciocínio vale um nível acima, para `engagement.code`. A PRD seção 4.3 fixa o formato
`<ANO>-<SEQ>` com o exemplo `2026-014`, mas não fixava a largura da sequência por escrito. A
tarefa 1.3 decidiu: preenchida com zero à esquerda até três dígitos, seguindo o exemplo
(`2026-014`), crescendo além disso sem truncar quando um ano tiver mais de 999 engajamentos
(`2026-1000`). Mesma garantia do `display_id`: `%03d` só adiciona zero à esquerda, nunca descarta
dígito, então não há colisão nem ambiguidade ao cruzar a fronteira. `internal/domain.EngagementCode`
só formata; quem decide o próximo número da sequência é `internal/store` (tarefa 2.4), lendo o
contador do ano corrente, que é consulta ao banco e por isso não pertence ao pacote de domínio.

**A lista de campos alterados** entre publicações é o diff entre os snapshots das duas últimas
revisões, calculado sob demanda. Não existe coluna nem tabela para ela. O rascunho original da PRD
previa um resumo digitado pelo pentester, eliminado porque degrada para "ajustes" em poucas semanas
de uso sob prazo.

**`finding.remediation_due_on`** é derivado de `finding.remediation_due_days` (o único campo
editável dos dois) e da liberação do relatório. Antes de qualquer liberação que inclua o achado, vale
`NULL`: não faz sentido contar prazo a partir de uma entrega que não aconteceu. Na primeira liberação
que inclui uma revisão publicada do achado — junção de `generated_report` com `generated_report_revision`
e `finding_revision` —, `internal/store.ReleaseGeneratedReport` fixa o valor em
`released_at + remediation_due_days`, na mesma transação da própria liberação. Depois disso o valor
nunca muda: nem um reteste, nem uma liberação posterior do mesmo achado, nem a retirada
(`WithdrawGeneratedReport`) do relatório que o fixou — retirar não desfaz a entrega, o cliente pode já
ter baixado o arquivo. Só `verification_status` reage a um reteste; o prazo em si é fixo. O relatório
e o portal leem esse valor ao vivo da linha do achado, nunca do snapshot congelado — a mesma escolha
já feita para `verification_status` e `disposition` (`domain.FindingSnapshot`, seção 4.2 da PRD), pela
mesma razão: um achado publicado antes de qualquer liberação congelaria `NULL` para sempre no
snapshot, e o valor calculado depois nunca apareceria em relatório nenhum.

`remediation_due_days` em si tem um valor sugerido por severidade
(`domain.Severity.DefaultRemediationDueDays`, aplicado só na criação quando o pentester não informa
um valor) e é sempre editável depois, a qualquer momento — inclusive depois da liberação, para
acordos posteriores com o cliente, embora isso não recalcule `remediation_due_on` já fixado.

---

## 6. Invariantes de aplicação

O que o schema não consegue impor e a aplicação precisa garantir, cada item com teste próprio.

1. Toda função de acesso a dado de engajamento recebe escopo explícito. Não existe `ListFindings()`;
   existe `ListFindings(ctx, engagementID)`.
2. O processo do portal só lê `finding_revision`, nunca as colunas de conteúdo de `finding`, e nunca
   seleciona coluna `internal_only`.
3. `finding_revision` é imutável. Nenhum caminho de código executa `UPDATE` ou `DELETE` sobre ela; a
   única remoção possível é a cascata do expurgo.
4. `audit_event` é apenas de inserção, e seu campo `detail` carrega identificadores e contadores,
   nunca valores de campo de conteúdo.
5. `verification_status` é escrito exclusivamente pelo serviço de reteste.
6. `seq` e `display_id` são atribuídos na criação e jamais alterados.
7. Item de biblioteca é **copiado** para o achado, nunca referenciado. `library_item_id` e
   `library_item_version` existem para estatística e para oferecer atualização opcional; alterar o
   item não altera nenhum achado.
8. Linha de `coverage` com `origin = 'manual'` nunca é sobrescrita por ação em massa.
9. `evidence_rendition` é sempre gerada com achatamento destrutivo das tarjas. O gatilho depende do
   dono da evidência: evidência de achado gera rendition **na publicação** do achado; evidência de
   reteste gera rendition **no momento em que o reteste é registrado**, e por isso
   `evidence_rendition.revision_id` é nulo nesse caso. Ver seção 8.
10. A trava de edição (`finding_lock`) é sempre verificada contra `expires_at`; trava vencida é
    considerada inexistente e liberada com registro em auditoria.
11. Toda gravação em `coverage`, `finding`, `retest` e `evidence` valida que a entidade pertence ao
    engajamento do escopo corrente. Chave estrangeira garante existência, não pertinência.
12. `remediation_due_on` é escrito exclusivamente por `ReleaseGeneratedReport`, na primeira liberação
    que inclui o achado, e nunca é revertido por `WithdrawGeneratedReport`.
13. `notification` é apenas de inserção, e carrega apenas identificador e classificação (tipo,
    severidade, ids), nunca conteúdo — mesmo espírito de `audit_event.detail` (item 4). A linha
    entra na mesma transação de `Publish` (achado) ou `ReleaseGeneratedReport` (relatório), nunca
    depois: publicação e notificação acontecem juntas ou nenhuma das duas.

---

## 7. Exclusão e expurgo

Comportamento verificado contra o schema:

| Operação | Resultado |
|---|---|
| Excluir Cliente com engajamento vivo | Recusado (`RESTRICT`) |
| Excluir revisão publicada isoladamente | Recusado (`RESTRICT` a partir de `finding`) |
| Excluir Achado | Cascata para revisões, retestes, evidências, mapeamentos, passos de cadeia e exceções de perfil |
| Excluir Ativo sem achado | Excluído imediatamente |
| Excluir Ativo só com achados em rascunho | Recusado sem `confirm=true`; com confirmação, cascata para o ativo e cada achado em rascunho |
| Excluir Ativo com algum achado publicado | Recusado, sempre — `confirm` não sobrepõe |
| Excluir Engajamento | Cascata para toda a árvore de conteúdo |
| Excluir usuário | Recusado (`RESTRICT`). Contas são desativadas, nunca excluídas, para preservar autoria |

A referência circular entre `finding.published_revision_id` e `finding_revision.finding_id` está
correta: ao excluir o achado, a cascata remove as revisões e o `RESTRICT` não bloqueia, porque a
linha que referencia está saindo na mesma operação. Isso foi verificado; não é suposição.

`asset.id -> finding.asset_id` é `ON DELETE CASCADE` no schema, não `RESTRICT`: nada em nível de
banco impede excluir um ativo com achados. A garantia real é aplicada em `Store.DeleteAsset`
(`internal/store/engagement.go`), fora do schema, pela mesma razão do CLAUDE.md invariante 1 —
achado publicado é a evidência entregue ao cliente, e a cascata sozinha a apagaria em silêncio.

**Expurgo** é mais do que a cascata. Remove a árvore do engajamento, apaga os arquivos de evidência,
renditions e relatórios em disco, e **destrói a chave do engajamento** limpando `data_key_enc` e
gravando `data_key_destroyed_at`. A destruição da chave é o que torna ilegível o material presente
em backups antigos que a consultoria já não controla, coisa que nenhum `DELETE` alcança.

O registro de auditoria do expurgo sobrevive porque `audit_event.engagement_id`,
`engagement_code` e `client_id` são colunas simples, deliberadamente **sem** chave estrangeira. Se
tivessem, a cascata apagaria a prova da própria operação.

---

## 8. Notas por área

**Cobertura.** Não há tabela de padrão por categoria. A ação em massa escreve linhas com
`origin = 'bulk'` e pula as `manual`, o que satisfaz o critério de aceite da PRD com uma tabela a
menos. O `CHECK` exige justificativa para `not_tested` e `not_applicable` quando a linha não é o
padrão inicial, o que impede o anexo de cobertura sair com lacunas silenciosas.

**Perfis.** `report_profile_field_override` é esparsa por natureza: existe linha apenas onde um
achado diverge do padrão do perfil. A resolução é padrão do perfil, sobrescrito pela exceção. Não é
um motor de regras e não deve virar um.

**Relatórios gerados.** Gerar e liberar são coisas diferentes. `released_at` nulo significa que o
artefato não existe para o cliente, e o portal lê por um índice parcial que só enxerga linhas
liberadas. Sem essa separação, todo PDF de teste apareceria no portal ao terminar de renderizar.

`profile_name` é denormalizado de propósito, para que apagar um perfil não apague o registro do que
produziu um artefato entregue. `generated_report_revision` é o manifesto de
entrega e usa `RESTRICT`: uma revisão que participou de uma entrega não pode desaparecer enquanto o
registro dessa entrega existir.

**Artefato assinado externamente (`generated_report_signature`, migração 0024).** PEART não assina
nem verifica assinatura legal; esta tabela só registra o que voltou de um provedor externo (ICP-Brasil,
eIDAS...) para um `generated_report` já liberado — bytes opacos, nunca reparseados ou recodificados
(recodificar quebraria a própria assinatura), mais o metadado que o operador informou. No máximo uma
linha por relatório (índice `UNIQUE` em `generated_report_id`): assinar de novo o mesmo marco é um
marco novo, não uma segunda assinatura sobre o já importado. `sha256` aqui é um hash diferente do
`generated_report.sha256`: a assinatura externa muda os bytes por definição, e os dois nunca devem ser
comparados entre si, só citados cada um com seu próprio rótulo. `enc_scheme` é travado em `'none'` por
`CHECK`, mais restrito que o `IN ('age', 'none')` de `generated_report`: esta tabela só existe para o
portal servir (ADR 0007), então não há linha `'age'` legítima aqui.

**Técnicas que um achado cobre (`finding_technique`, migração 0021).** O vínculo entre achado e
técnica era único e imutável (`origin_technique_id`). Virou lista mutável e ordenada: uma linha por
`(finding, technique, methodology_step)`, com `position`, onde a posição 0 é o vínculo primário, e
índices únicos que impedem tanto o par repetido quanto duas linhas na mesma posição.
`origin_technique_id` continua existindo como proveniência de nascimento, separada da lista.
Vincular e desvincular nunca alteram o conteúdo do achado.

**Exclusão de mapeamento herdado (`finding_mapping_exclusion`, migração 0029).** Uma técnica
declara o que ela investiga; o achado que nasceu dela pode não responder por tudo aquilo. A exclusão
registra, no achado, que aquele código não se aplica ali, por `(taxonomy, code)` normalizado. Ela não
remove nada da técnica: o catálogo continua sendo a fonte, e a decisão do pentester continua sendo
dado do achado.

**Forma canônica do CWE curado (migração 0030).** Um CWE digitado à mão era gravado como veio, então
`602` convivia com o `CWE-602` que a técnica contribui, e a união tratava os dois como pares
distintos: dois chips na tela, duas entradas no relatório, para uma classificação. As escritas novas
gravam `CWE-<dígitos>`, e a migração converteu as linhas que eram só dígitos. `finding_revision` não
foi tocada de propósito: revisão publicada congelou a classificação como estava, e reescrever
snapshot é o que a ADR 0006 proíbe.

**Declaração de correção do cliente (`client_fix_declaration`, migração 0032).** Primeira tabela do
schema escrita por um usuário de portal, e por isso a primeira cujo conteúdo é texto hostil por
origem, tratado pelo mesmo modelo de escape no ponto de uso que o resto do produto aplica. A autoria
é coluna simples com rótulo ao lado (`declared_by`, `declared_by_label`), nunca chave estrangeira,
na mesma forma que `audit_event` já usa: uma chave com `RESTRICT` tornaria impossível remover a conta
de portal que declarou, reconstruindo o impasse que o ciclo de vida da conta tinha acabado de fechar,
numa funcionalidade cujo pressuposto é que a relação com o cliente termina um dia. Com o id e o
rótulo na linha, apagar a conta deixa a declaração legível e atribuível. A máquina de estados está
em 4.5.

**Notificação (`notification`, migração 0028).** Primeira das três peças da notificação mínima do
1.0 (sem e-mail): esta tabela é só a fonte, escrita na publicação do achado e na liberação do
relatório; o centro de leitura do portal e o webhook de saída, que a consomem, ainda não existem.
Ao contrário de `audit_event`, cujo `engagement_id`/`client_id` são colunas simples de propósito
(sobreviver ao expurgo, seção 7), aqui as duas colunas têm chave estrangeira real com `CASCADE`: uma
linha de notificação é uma fila viva amarrada a um engajamento existente, não um registro histórico
permanente, então desaparecer junto com o engajamento é o comportamento certo. `severity` guarda a
severidade **efetiva** do achado (`severity_adjusted` quando definida, senão `severity`) no
instante da publicação — a que o cliente de fato vê — e é `NULL` para `report_ready`, que não tem
severidade própria. Quais severidades geram notificação é configurável
(`config.Notification.severities`, padrão `[critical, high]`); o gatilho lê a lista já resolvida, e
lista vazia é um default explícito, não erro de boot.

**Logotipo do cliente (`client.logo_mime`, migração 0006).** O logotipo passa pelo mesmo pipeline
de ingestão da evidência (tarefa 3.4): tipo por magic bytes, reencode obrigatório, metadado
removido. `logo_mime` guarda o tipo detectado naquele momento, porque não há outro lugar para
recuperá-lo depois sem re-inspecionar o arquivo a cada download. Diferente de evidência, o
logotipo não é cifrado com a chave da engagement: cliente não é escopo de engagement, um cliente
tem várias engagements, cada uma com sua própria chave, e o logotipo em si não é material sigiloso
de pentest — é o mesmo tipo de dado que aparece na capa pública do relatório.

**Avatar de usuário (`user_account.avatar_mime`, migração 0008).** `avatar_path` já estava
reservado desde a migração 0001, mas nenhuma rota jamais leu ou escreveu essa coluna até a tarefa
11.6, que reusa o mesmo padrão do logotipo do cliente ponto a ponto: mesmo pipeline de ingestão,
mesma ausência de cifragem (não é material de engagement), e o mesmo motivo para uma coluna de
mime separada — `avatar_mime` guarda o tipo detectado no upload, porque não há outro lugar para
recuperá-lo sem re-inspecionar o arquivo a cada download.

**Evidência.** O `CHECK` de XOR garante que toda evidência pertence a exatamente um achado ou a
exatamente um reteste. `storage_path` é nome aleatório sem qualquer componente derivado do usuário;
`original_filename` é metadado exibido e escapado, nunca usado para compor caminho.

**Evidência de reteste e visibilidade.** Um reteste não tem ciclo de rascunho e publicação: ele é um
evento, aconteceu ou não. Por isso o registro do reteste já o torna visível ao cliente, junto com a
rendition da evidência dele, gerada naquele momento.

A alternativa considerada era só exibir o reteste depois de uma republicação do achado, e foi
descartada por produzir estado incoerente: o estado de verificação é derivado e muda no instante do
registro, então o cliente veria "corrigido" sem enxergar o reteste que causou a mudança. Registrar,
recalcular e exibir acontecem juntos.

O preço aceito é que não existe passo de revisão entre registrar um reteste e o cliente vê-lo. Em
troca, nada fica inconsistente entre as duas superfícies.

**Usuários.** Os dois `CHECK` de `user_account` impõem no banco que conta interna tem papel e não
tem cliente, que conta de cliente tem cliente e não tem papel, e que conta interna ativa tem TOTP
habilitado. Regra de segurança que vive no schema não depende de ninguém lembrar dela.

Conta interna criada por administrador (tarefa 4.6) nasce com `password_hash` de um valor aleatório
que ninguém conhece, nunca escolhido pela pessoa nem pelo administrador: `password_hash` é `NOT
NULL`, então esse placeholder é o que torna "conta convidada, sem senha ainda" uma linha real. A
senha de verdade e a inscrição de TOTP chegam juntas, na conclusão do vínculo de
`account_enrollment_token`, na mesma escrita que ativa a conta.

**Acesso retirado (`user_account.deactivated_at`, migração 0033).** `is_active` responde "consegue
abrir sessão agora", e três escritas a zeram: a criação da conta convidada, o reset de segundo fator
(dispositivo perdido) e a desativação. Só a terceira significa que alguém retirou o acesso, e
nenhuma leitura conseguia distingui-las, o que fazia o elenco do engajamento chamar de desativada
toda pessoa recém-contratada. `deactivated_at` é esse fato e nada mais: escrito pela
`DeactivateAccount` no mesmo `UPDATE` que zera `is_active`, nunca pela `ResetSecondFactor`, e limpo
pelas três escritas que ativam a conta. Nulo significa que nenhum administrador retirou o acesso.
Toda leitura que decide se uma pessoa ainda pode receber trabalho usa esta coluna; `is_active`
continua respondendo só sobre sessão. A decisão, os três produtores medidos e a razão pela qual
derivar de `account_enrollment_token` ou de `totp_enabled` não funciona estão na ADR 0025.

Reativar é inscrever de novo: não existe verbo de reativação, a rota `PATCH /users/{userId}` recusa
`is_active: true` em texto, e limpar `deactivated_at` na conclusão da inscrição é o que impede a
coluna de sobreviver ao acesso que descreve.

**Conta de portal usa a mesma coluna (migração 0034).** A `DeactivateAccount` continua sendo
`kind = 'internal'`, mas a `SetPortalAccountActive` passou a gravar `deactivated_at` no mesmo
`UPDATE` que zera `is_active`, com o mesmo instante do `updated_at` daquela escrita, e a limpá-la na
restauração. A razão é a mesma do lado interno: `is_active = 0` numa conta de cliente quer dizer
"convidada e ainda não inscrita" ou "um administrador retirou o acesso", e nada gravado distinguia
as duas. A diferença de política entre as superfícies permanece, e é só sobre o caminho de volta: o
acesso interno volta por inscrição, o do cliente volta por botão, porque engajamento com ponta
solta é ordinário e não excepcional.

O preenchimento retroativo das contas revogadas antes da 0034 lê o evento de auditoria
`account.portal_deactivated`, o mais recente de cada conta. Isso não contradiz a recusa de derivação
registrada na 0033: token vivo e `totp_enabled` são estado, e estado não diz o que aconteceu,
enquanto o evento é o registro do ato. A trilha tem retenção, então revogação mais antiga que a
janela não deixou o que ler e a conta permanece nula, que é o mesmo valor que a 0033 define como
"não registrado"; na tela ela lê como convite não resgatado até que alguém a revogue de novo.

**Plano de execução: técnicas e metodologias (migrações 0017, 0018, 0019, 0026 e 0027).**
`technique` guarda a espinha congelada de um procedimento de teste — `external_id`, título,
`applies_to`, `keywords` (siglas e sinônimos que não aparecem no id nem no título, ex. "XSS", "IDOR"
— task TECHNIQUE-KEYWORDS, alimenta o filtro do cockpit), mapeamentos (`technique_mapping`, para
WSTG/ASVS/APISEC/CWE — migração 0027 abriu o CHECK de `framework` para o quarto valor quando task
API-SECURITY-GAPS cross-referenciou o OWASP API Security Top 10) e referências
(`technique_reference`) —, idêntica entre idiomas. `technique_locale` guarda os sete campos que
variam por idioma (`objective`, `requirements`, `procedure`, `secure_behavior`, `evidence`,
`safety`, `remediation`), uma linha por `(technique_id, locale)`. É a mesma divisão
espinha/tradução que `internal/techniques` já impõe sobre os arquivos de catálogo
(`integrity_test.go`), só que persistida. `methodology` e `methodology_step` seguem a mesma
separação por completude — a metodologia é um provável objeto composto por passos, e cada passo
referencia as técnicas que executa via `methodology_step_technique`, em ordem própria
(`position`), independente dos mapeamentos WSTG/ASVS/APISEC/CWE de cada técnica. `engagement_methodology` é uma linha por engajamento (chave primária é o
próprio `engagement_id`, o mesmo padrão de dono único que `finding_lock` já usa para `finding_id`):
um engajamento adota no máximo uma metodologia, ao contrário de framework, onde vários checklists
convivem lado a lado. `execution_coverage` é o irmão de `coverage` para o plano de execução, uma
linha por `(engagement, asset, methodology_step, technique)`, mesmo vocabulário de `status`.

`origin` (`system` ou `user`) existe em `technique`, `methodology` e `methodology_step`: distingue o
que a instalação recebeu do catálogo embutido do que ela própria escreveu. `edited`
(migração 0019, espelhando o que 0017 já dava a `technique`) existe nas mesmas duas tabelas de
metodologia, e marca uma linha de origem `system` que a instalação alterou depois de importada.
Juntos, os dois campos governam a mesma regra de reimportação nos dois importadores:
`internal/store.ImportBundledTechniques` insere o que está ausente, atualiza em cima do que ainda é
`system` e não `edited`, e pula por completo — espinha, mapeamentos, referências e todo idioma —
qualquer técnica `user` ou `edited`. `internal/store.ImportBundledMethodologies` segue a mesma regra
por `(slug, version)`: ausente cria a metodologia com seus passos e vínculos; presente, `system` e
não `edited`, substitui passos e vínculos a partir do seed, preservando o `id`, o `slug`, a
`version` e o `title` da metodologia; `user` ou `edited`, pula por completo, sem sequer resolver as
técnicas que o seed referenciaria — uma personalização não é revalidada contra um seed que não vai
sobrescrevê-la de qualquer forma. Só `methodology.edited` entra nessa decisão; `edited` em
`methodology_step` existe para uma superfície de edição futura marcar um passo customizado
individualmente, mas nenhum código escreve nele ainda.

O catálogo semente de metodologia (`catalogs/methodologies/*.yaml`, schema `peart.methodology/v1`,
`internal/methodologies`) referencia técnicas só pelo `external_id` — nunca embute conteúdo de
técnica. Por isso `ImportBundledMethodologies` precisa rodar depois de `ImportBundledTechniques`: um
`external_id` que não resolve para nenhuma `technique` falha com `ErrUnknownTechniqueRef`, nomeando
o identificador que faltou, em vez de gravar um vínculo para nada.
`internal/store.ImportBundledExecutionPlane` importa técnicas e depois metodologias nessa ordem, num
só ponto de entrada — nenhuma rota ou comando o chama ainda, o mesmo gancho pronto e endpoint
adiado que `ImportBundledTechniques` já tinha por conta própria.

`finding.origin_technique_id`, `origin_step_id` e `technique_snapshot` registram, quando um achado
nasce de uma técnica do plano de execução, qual técnica e qual passo o originaram, mais um retrato
em JSON do conteúdo da técnica naquele instante — o mesmo raciocínio de `finding_revision.snapshot`,
porque a técnica pode ser editada ou reimportada depois. `origin_test_case_id`, já existente, não
muda: um achado pode ter nascido de um item de checklist ou de uma técnica, nunca dos dois.

**Vínculo de inscrição (`account_enrollment_token`, migração 0005).** Link de uso único e vida
curta para inscrição de conta nova e para reset de segundo fator perdido. Nenhuma tabela existente
servia: `session` é pós-autenticação, `recovery_code` é recuperação de TOTP de uma conta já ativa, e
`api_token` é para integração de terceiros. Segue o mesmo formato dessas três — hash guardado, nunca
o token em claro, expiração explícita, `used_at` marcado no resgate — em vez de um token assinado
sem estado, que seria a única credencial deste schema que um administrador não conseguiria revogar
individualmente antes do vencimento natural. Uma linha por token emitido, não um slot por usuário:
resetar segundo fator emite um token novo sem apagar o antigo, que só perde relevância porque a
conta já não está mais no estado pendente para o qual foi emitido.

**Seleção de frameworks de compliance (`engagement_compliance_framework`, migração 0025).** Guarda
só as escolhas opt-in por engajamento (hoje, LGPD e/ou GDPR) — NIST 800-53 nunca é uma linha aqui,
é implícito e sempre faz parte do conjunto habilitado (`store.GetEnabledComplianceFrameworks`).
Tabela vazia para um engajamento significa "só NIST", o comportamento de todo engajamento que já
existia antes desta migração, sem backfill nenhum. A alternativa considerada — linha explícita de
NIST, semeada em `CreateEngagement` e no clone — foi descartada porque obrigaria a distinguir
"conjunto vazio de propósito" de "nunca configurado" e a tocar dois caminhos sensíveis só para
manter essa distinção; com NIST implícito o conjunto habilitado é sempre `{NIST} ∪ linhas`, sem
ambiguidade. NIST desligável (engajamento só-privacidade) é um querer futuro real, não implementado
agora — quando chegar, reabre este modelo trocando o implícito por um conjunto totalmente explícito.
`framework` é `TEXT` puro, sem `FK` nem `CHECK` do conjunto, a mesma escolha de
`compliance_control_override.framework` (migração 0022): o conjunto válido é constante de código
(`internal/httpapi/compliance.go`'s own `optInComplianceFrameworks`), nunca a forma da tabela.

---

## 9. Busca full-text

A busca sobre achados e biblioteca usa FTS5, confirmado disponível na tarefa 0.5 do plano de
implementação: `modernc.org/sqlite` (v1.56.0 no momento do spike, SQLite 3.53.3 embarcado) cria
tabela virtual `USING fts5(...)`, aceita inserção e responde consulta `MATCH` corretamente,
compilando limpo com `CGO_ENABLED=0` para `linux/amd64` e `linux/arm64`, sem violar o ADR 0004. Não
havia documento anterior nomeando um driver específico; este é o registro canônico da escolha, a
confirmar no `go.mod` quando `internal/store/db.go` for escrito (tarefa 2.1).

O tokenizer padrão do FTS5, `unicode61`, já dobra diacrítico por padrão nesta build: uma consulta
por `injecao` encontra conteúdo armazenado como `Injeção`, sem configuração adicional. Isso importa
porque o pentester que digita o termo de busca não vai necessariamente acertar o acento.

Com a extensão confirmada disponível, o caminho de degradação para `LIKE` com índice auxiliar,
cogitado quando a disponibilidade ainda era incerta, não entra na v1. Fica descartado, não
esquecido: se uma troca futura de driver reintroduzir a lacuna, é o primeiro plano B a reavaliar.

O índice cobre título e campos client_facing. Campos `internal_only` **não** entram no índice
consultável pelo portal, e a maneira mais simples de garantir isso é manter dois índices separados
em vez de filtrar na consulta.

---

## 10. O que ainda não está no schema

**Versionamento de framework por engajamento.** Quando o catálogo semente evoluir, engajamentos
antigos precisam continuar coerentes com a versão que adotaram. `framework.version` hoje é
descritivo. A resolução provável é uma coluna de versão em `engagement_framework` mais um modelo de
revisão do catálogo, e é migração, não ajuste.

**Comentários e interação do cliente.** Fora da v1 por decisão de escopo.

**Rotação de chave.** Fora da v1, declarado no README. Quando entrar, exige uma tabela de gerações
de chave e reencriptação em lote.

**Consumidores da notificação.** A tabela existe desde a migração 0028 (ver a nota na seção 8), e é
escrita na mesma transação do evento que anuncia. O que não existe é quem a consome: nem entrega por
e-mail, nem fila de reentrega. O escalonamento automático de reteste continua adiado por depender
disso.
