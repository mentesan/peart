# Inventário da escrita que chega atrasada

Levantado em 23/10/2026 pela task THE-ANSWER-IS-DROPPED-WHEN-NOBODY-ASKED-ANY-MORE, etapa 1. Este
documento é material de trabalho para a etapa 2, não norma: o que entra em conserto, e em que ordem,
é decisão do mantenedor.

## O defeito

Um método assíncrono pede algo, espera, e escreve o resultado em estado reativo sem perguntar se
aquela pergunta ainda está de pé. Escrita de estado depois de um `await` é afirmação sobre o presente
feita com informação do passado, e ela é segura só quando a pergunta não pode ter mudado no meio.
Isso não é propriedade do `await`: é propriedade de quem pode disparar o mesmo pedido, ou invalidá-lo,
antes dele resolver.

Primeiro caso consertado: `web/js/components/findings-list.js`, `_loadNextPage`, onde clicar num
filtro com a lista carregando deixava a tela com o filtro aplicado e as linhas de antes dele, sem
nada mais buscando (task THE-FILTER-SURVIVES-THE-LOAD-IN-FLIGHT).

## A regra de classificação

Um sítio **entra** no inventário quando as três valem:

1. o pedido pode ser disparado de novo, ou invalidado por outro pedido do mesmo componente, antes do
   `await` resolver;
2. a escrita é de estado que renderiza, ou de estado que decide uma escrita posterior;
3. existe sequência de interação plausível que produz a escrita atrasada.

Fica **fora** o sítio cuja interface fica desabilitada durante o pedido, e o que escreve só o que o
próprio pedido trouxe sem sobrepor resposta mais nova.

### Refinamento da condição 3, e ele é do agente

A condição 3 foi aplicada com um corte explícito: **entra quando a escrita atrasada pode mostrar a
resposta de uma pergunta diferente**, isto é, quando a chave de atualidade mudou entre o pedido e a
resposta. Fica fora a corrida em que a chave é a mesma e só houve repetição do mesmo pedido, porque
ali a resposta atrasada é a mesma pergunta alguns segundos mais velha, e não outra pergunta.

O corte decorre do princípio que governa a tarefa ("a pergunta continua a mesma") e é o que separa
uma lista curta e acionável de uma varredura de 90 sítios. Ele é discutível e está escrito aqui para
poder ser discutido: afrouxá-lo traz de volta, entre outros, os cinco painéis de
`engagement-dashboard.js` e o `_reloadCoverageAndRollup` do cockpit.

## Não existe conserto genérico

Cada sítio tem a sua noção de "a pergunta continua a mesma", e usar a chave errada é pior que não ter
guarda: guarda com chave errada descarta resposta correta, e o sintoma é tela que fica vazia ou velha
para sempre. Por isso a chave de atualidade é item do inventário e não decisão de implementação.

O exemplo medido: o `_generation` que conserta a lista é incrementado a cada mudança de filtro, e o
`_loadHeaderRollup` da mesma tela existe para **sobreviver** a mudança de filtro, porque o contador do
cabeçalho conta o engajamento e não o filtro corrente. Reusar o `_generation` nele descartaria
resposta correta e quebraria o invariante que o `TestFindingsHeaderRollupIgnoresTheFilters` protege.

## O que a árvore já faz certo

Cinco sítios já carregam a guarda, e são o modelo de forma:

| arquivo | método | chave |
|---|---|---|
| `findings-list.js` | `_loadNextPage` | `_generation`, por mudança de filtro |
| `cockpit.js` | `_loadTechniqueDetail` | `_detailSeq`, por seleção de técnica |
| `cockpit.js` | `_loadFindingsForTechnique` | `_detailSeq`, a mesma |
| `finding-editor.js` | `_loadComplianceControls` | `_complianceKey`, finding mais links |
| `finding-editor.js` | `_loadMappingEntries` | `_mappingEntriesKey`, a mesma forma |

As duas formas em uso são contador de geração e chave composta em string. Ambas capturam antes do
`await` e comparam depois, no `try` e no `catch`.

Esta tabela é de 23/10/2026 e conta só o que já existia naquele dia. As etapas 2a, 2b e 2c
acrescentaram guarda aos sítios 1, 3, 7, 8, 4, 9, 11 e 13, pela mesma forma; a conta corrente de
quem está guardado sai das linhas dos sítios, não daqui.

## O inventário

Ordenado por consequência, não por arquivo. "Alcançável" quer dizer que um usuário produz a sequência
clicando, sem ferramenta de desenvolvedor.

### Escrita atrasada com consequência de integridade

Estes três não apenas mostram o errado: eles deixam o usuário agir sobre o errado, e a ação grava.

| # | arquivo | método | estado escrito | chave de atualidade | sequência | alcançável |
|---|---|---|---|---|---|---|
| 1 | `finding-editor.js:549` | `_load` | `_finding`, `_curatedMappings`, `_status` | `findingId` | Trocar de achado no drawer enquanto o `getFinding` do primeiro está em voo, e a resposta antiga chega depois. | sim |
| 2 | `engagement-panel.js:254` | `_toggleFrameworks` | `_expandedFrameworkIds` | `engagementId` (o campo `_expandedEngagementId` já existe) | Expandir os frameworks do engajamento A e expandir os de B antes de A chegar. | **não: ver a correção abaixo** |
| 3 | `import-findings.js:115` | `_selectSource` | `_findings`, `_selectedIds`, `_findingsStatus` | `sourceEngagementId` | Trocar o engajamento de origem no `select` duas vezes antes da primeira lista chegar. | sim |

O porquê da integridade em cada um. No 1, `_save` usa `this.findingId` e o formulário é semeado de
`_finding` por `_formFromFinding`: com `_finding` velho sob um `findingId` novo, salvar escreve o
conteúdo do achado A dentro do achado B. No 2, `_toggleFrameworkChecked` e `_saveFrameworks` operam
sobre `_expandedFrameworkIds`, então o conjunto adotado de A seria gravado em B. No 3, `_selectedIds`
nasce marcando tudo que chegou, e é o que o botão de importar consome.

#### Correção de 23/10/2026: o sítio 2 não é alcançável

Escrito na etapa 2a, ao tentar escrever o teste dele. O defeito existe no código como descrito, mas
`peart-engagement-panel` está aposentado e montado em página nenhuma: `web/js/pages/index.js:19` diz
"still in the tree, no longer mounted anywhere", e nenhum `.html` o referencia. A UI de adoção de
frameworks migrou para `engagement.html`.

O substituto vivo, `engagement-detail.js:291` `_loadEngagementFrameworks`, é chamado uma vez do
`connectedCallback` e chaveado pelo engajamento da própria página, então continua fora do inventário
pelo refinamento da condição 3, corretamente.

Consequência: a guarda chegou a ser escrita e foi revertida, porque guarda em código morto não tem
teste que a prove. O que a situação pede é decidir sobre o elemento aposentado, não guardá-lo.

### Escrita atrasada que decide uma leitura posterior

| # | arquivo | método | estado escrito | chave de atualidade | sequência | alcançável |
|---|---|---|---|---|---|---|
| 4 | `reports-list.js:325` | `_loadReleaseReview` | `_releaseReview`, `_releaseReviewStatus` | `reportId` | Abrir a revisão de liberação do relatório A, fechar, abrir a de B antes de A chegar. | sim |
| 5 | `finding-techniques.js:148` | `_loadLinks` | `_links`, mais o evento `peart-finding-techniques-changed` | `findingId` mais `seedTechniqueId` | Trocar de achado enquanto `listFindingTechniques` do primeiro está em voo. | sim |

No 4 o diálogo mostra a revisão de conformidade de outro relatório e o `_confirmRelease` é decidido
olhando para ela. No 5 o `_announce` propaga os links velhos para o `finding-editor`, que os usa como
chave do `_loadComplianceControls`: a guarda de lá é correta, mas a entrada dela está errada.

### Escrita atrasada visível ao usuário

| # | arquivo | método | estado escrito | chave de atualidade | sequência | alcançável |
|---|---|---|---|---|---|---|
| 6 | `client-list.js:135` | `_load` | `_items`, `_status` | `_query` | Digitar no campo de busca: `_onSearchInput` dispara um pedido por tecla, sem debounce, e a resposta de um prefixo mais curto pode chegar por último. | sim |
| 7 | `client-list.js:529` | `_loadPortalAccounts` | `_portalAccounts`, `_portalError` | o id do cliente, hoje em `_editingId` | Abrir o drawer do cliente A, fechar, abrir o de B antes de A chegar. | sim |
| 8 | `evidence-annotator.js:255` | `_load` | `_items`, `_status`, `_errorMessage` | `findingId` (o campo `_loadedFindingId` já existe, gravado antes do `await` e nunca comparado) | Trocar de achado com a lista de evidências do primeiro em voo. | sim |
| 9 | `findings-list.js:287` | `_loadHeaderRollup` | `_headerCounts`, `_headerRollupReady` | engajamento mais `assetId` | Entrar com `?asset=X` e limpar o chip do ativo enquanto a contagem escopada está em voo. | sim |
| 10 | `findings-list.js:552` | `_loadAssetName` | `_assetName` | `assetId`, invalidado por `_forgetAssetFilter` | A mesma: limpar o chip faz o nome do ativo reaparecer depois. | sim |
| 11 | `portfolio-dashboard.js:150` | `_load` | `_dashboard`, `_status` | `_scope` | Trocar o escopo no `select` antes do primeiro painel chegar. | sim |
| 12 | `methodology-list.js:114` | `_openDetail` | `_detail`, `_detailStatus` | o id da metodologia | Abrir o detalhe de A, fechar, abrir o de B antes de A chegar. | sim |
| 13 | `framework-list.js:408` | `_loadTestCases` | `_testCasesByFramework`, `_categoriesByFramework` | `frameworkId` mais o estado de "mostrar inativos" | Alternar "mostrar inativos" duas vezes no mesmo framework. | sim |
| 14 | `finding-techniques.js:173` | `_loadSeedLabel` | `_seedLabel`, `_seedCode` | `seedTechniqueId` | Criar achado a partir de uma técnica do cockpit e trocar a técnica semeada antes do rótulo chegar. | sim, pelo fluxo do cockpit |

O 13 escreve em `Map` indexado por `frameworkId`, então não contamina outro framework; a corrida
possível é do mesmo framework com filtro diferente.

## Prova de montagem dos onze restantes

Levantada em 26/10/2026 pela etapa 2b. A coluna "alcançável" das tabelas acima responde se o usuário
produz a sequência clicando; ela só vale se o componente estiver montado numa página viva, e foi essa
pergunta que faltou no sítio 2. A prova aqui é por leitura do caminho de montagem, de dentro para
fora: quem instancia a tag, quem instancia esse pai, até chegar num `.html` ou no módulo de página que
o cria.

Os dois jeitos fáceis erram, cada um com um caso desta própria tabela:

- **contar a tag em `.html` dá zero para componente aninhado**, que é vivo. `peart-evidence-annotator`
  e `peart-finding-techniques` não aparecem em `.html` nenhum, e os dois estão em três páginas cada.
- **procurar a tag nos módulos confunde menção com instanciação.** `<peart-evidence-annotator` casa em
  `finding-editor.js`, onde as cinco ocorrências são comentário e `querySelector`, e nenhuma é
  instanciação. O annotator é irmão do editor em ordem de documento, não filho dele, e a diferença
  decide se ele sobrevive à troca de achado.
- **e um terceiro, que só aparece quando os dois primeiros são corrigidos: elemento criado por JS.**
  `peart-portfolio-dashboard` não é instanciado em template nenhum. Ele nasce em
  `web/js/pages/index.js:66`, por `document.createElement`, e uma travessia que só lê templates o dá
  como montado em lugar nenhum.

| # | componente | páginas que o montam | caminho de montagem | como o usuário chega |
|---|---|---|---|---|
| 4 | `reports-list.js` | `reports.html` | tag no próprio HTML | link "Relatórios" de `engagement.html` (`engagement-detail.js:1160`) e dos cartões do Painel (`portfolio-dashboard.js:544`) |
| 5 | `finding-techniques.js` (`_loadLinks`) | `cockpit.html`, `finding.html`, `findings.html` | `peart-finding-editor` (`finding-editor.js:949`) e `peart-finding-create` (`finding-create.js:1838`), que vivem sob `peart-finding-drawer` (`finding-drawer.js:211`, `:222`) ou direto sob `peart-findings-list` | abrir ou criar um achado em qualquer das três |
| 6 | `client-list.js` (`_load`) | `clients.html` | tag no próprio HTML | item "Clientes" da navegação (`nav-menu.js:152`) |
| 7 | `client-list.js` (`_loadPortalAccounts`) | `clients.html` | o mesmo, na gaveta de edição | o mesmo, mais "Editar" numa linha |
| 8 | `evidence-annotator.js` | `cockpit.html`, `finding.html`, `findings.html` | `peart-finding-drawer` (`finding-drawer.js:227`) e `peart-findings-list` (`findings-list.js:1320`), irmão do editor e não filho | abrir um achado em qualquer das três |
| 9 | `findings-list.js` (`_loadHeaderRollup`) | `findings.html` | tag no próprio HTML | item "Achados" da navegação (`nav-menu.js:161`, a linha do `href`) |
| 10 | `findings-list.js` (`_loadAssetName`) | `findings.html` | o mesmo | o mesmo, com `?asset=` vindo de um link de ativo |
| 11 | `portfolio-dashboard.js` | `/` (`index.html`) | criado por `pages/index.js:66`, depois de `bootstrapStatus` dizer que já existe administrador | item "Painel" da navegação (`nav-menu.js:151`), que é a página inicial |
| 12 | `methodology-list.js` | `methodologies.html` | tag no próprio HTML | item "Metodologias" da navegação (`nav-menu.js:166`) |
| 13 | `framework-list.js` | `frameworks.html` | tag no próprio HTML | item "Frameworks" da navegação (`nav-menu.js:165`) |
| 14 | `finding-techniques.js` (`_loadSeedLabel`) | as três do sítio 5 | o mesmo caminho do sítio 5 | criar achado a partir de uma técnica do cockpit, que é o caso em que há semente e não há achado |

Os sítios 9 e 10 eram a calibração pedida, e passam: `findings.html` instancia
`peart-findings-list` na própria marcação. **Nenhum dos onze sai por não estar montado.**

### Correção de 26/10/2026: a sequência do sítio 5 não é produzível

O sítio 5 passa na prova de montagem e mesmo assim sai da fila de conserto, por outra razão, medida ao
escrever o teste dele.

A sequência que o inventário descreve é "trocar de achado enquanto `listFindingTechniques` do primeiro
está em voo". Nela o elemento não sobrevive: o `render()` do `finding-editor` devolve templates
alternativos por `_status` (`finding-editor.js:1495`), a troca de achado passa por
`_status = "loading"`, e o Lit descarta a árvore inteira, levando junto o `peart-finding-techniques`
que o `_renderTechniquesSection` instancia. Medido guardando o nó antes da troca e lendo depois de a
resposta atrasada ser liberada: `{"stashed":true,"connected":false,"same":false}`.

A consequência é que a premissa do sítio, de que a lista atrasada atravessa para o estado do editor,
não vale ali. O ouvinte é um `@peart-finding-techniques-changed` no próprio elemento
(`finding-editor.js:951`), ou seja, parte do template descartado: o `announce` de um nó destacado não
alcança o `document` nem o editor. Guarda que nenhum teste pode reprovar não entra, pela mesma regra
que tirou o sítio 2.

O que fica em aberto, e é residual: dentro do formulário de criação, `_draftFindingId` volta a vazio
em três pontos (`finding-create.js:639`, `:967`, `:983`, que são o reset após submissão bem-sucedida,
o descarte do rascunho vazio e o cancelamento). Qualquer um deles com um `_loadLinks` em voo muda a
chave de `id` para vazio sem destruir o elemento, e a resposta atrasada reescreve `_links` e anuncia.
Isto não foi medido, a janela exige que a leitura siga em voo até a submissão, e a classe não é a de
agir sobre o registro de outro: o rascunho em questão acabou de ser transformado ou apagado. Fica para
a 2c decidir, e **a mensagem do commit `bdd3af8` afirmou mais do que isto**, dizendo que o
`_draftFindingId` muda de vazio para um id uma vez só; os três pontos acima mostram que não.

## O que ficou de fora, e por quê

- **Os cinco painéis de `engagement-dashboard.js`** (`_loadClient`, `_loadFindings`, `_loadReports`,
  `_loadMembers`, `_loadCoverage`), **`cockpit.js` `_reloadCoverageAndRollup` e
  `_loadFindingSeverities`**, **`reports-list.js` `_loadReports`**, **`engagement-detail.js` `_load` e
  `_loadAssets`**, **`user-list.js` `_load` e `_loadAttribution`**, **`library-list.js`,
  `methodology-list.js`, `installation-settings.js`, `framework-list.js` e `client-list.js` nos
  respectivos `_load` de página**: a chave é o engajamento ou a instalação, que não muda enquanto a
  página vive. A corrida possível é repetição do mesmo pedido, e cai no refinamento da condição 3
  acima.
- **Todo `_submit*`, `_save*` e `_delete*`**: ação única com a interface desabilitada durante o
  pedido, e o que escrevem é o que a própria resposta trouxe. São 39 dos 90 candidatos.
- **`reports-list.js` `_poll`**: substitui um elemento já presente no array corrente em vez de
  sobrepor a lista inteira, então não desfaz uma leitura mais nova.
- **`finding-editor.js` `_loadReference`**: escreve em `Map` indexado pela técnica e tem deduplicação
  na entrada. O problema que existe ali é outro, o `_references` não ser limpo na troca de achado, e
  não é escrita atrasada.
- **`finding-techniques.js` `_loadLinkPairs`**: a chave é o engajamento e a deduplicação acontece
  antes do `await`. Os hosts são páginas por engajamento, então a propriedade não muda sem navegação.

## Números

| medida | valor |
|---|---|
| métodos com `await` seguido de escrita em `this._` | 172, em 32 arquivos |
| desses, já com guarda | 5 |
| desses, sem guarda e re-disparáveis por algo que não é só `connectedCallback` | 90 |
| no inventário, pela regra | 14 |
| alcançáveis sem ferramenta de desenvolvedor | 14 |

O número de 239 candidatos citado no ticket é teto de varredura com outra expressão; a contagem por
método, que é a unidade que se lê, dá 172.

## Honestidade sobre o método

Os 14 do inventário e os cinco já guardados foram lidos no código, um a um. Dos 90 da lista curta, li
cerca de 25 corpos. Os demais foram classificados pela forma de quem os chama mais o refinamento da
condição 3, sem leitura integral do corpo. Isso é suficiente para a decisão de escopo da etapa 2 e
não é suficiente para afirmar que não há um décimo quinto: se a etapa 2 for autorizada para a classe
de integridade, vale reler os painéis que ficaram de fora com a chave em mãos.

## Classificação dos oito restantes, e o corte que ela estoura

Levantada em 27/10/2026 pela etapa 2c, que fecha a varredura. Os oito (4, 6, 9, 10, 11, 12, 13, 14)
passaram na prova de montagem acima e são todos de exibição: nenhum deles grava o errado, e a 2b
mediu que a rota de remoção de conta de portal escopa, o que tirou o sítio 7 dessa dúvida.

O critério de corte é do mantenedor e foi aplicado como escrito. Um sítio **entra** quando a exibição
errada é **persistente**, isto é, quando nenhuma interação que o usuário naturalmente faria em
seguida redispara a carga que a corrigiria; entra com prioridade quando a informação errada é
**indistinguível de correta**, porque aí o usuário age sobre ela achando que está certa. Um sítio
**sai** quando a próxima interação natural refaz a leitura, e sair exige nomear a interação e a linha
que a redispara.

| # | método | veredito | por quê |
|---|---|---|---|
| 4 | `reports-list._loadReleaseReview` | **entra** | Persistente: dentro do diálogo nada relê. Indistinguível: a revisão de conformidade é uma lista de achados do mesmo engajamento, e o DPO libera olhando para ela. |
| 6 | `client-list._load` | **entra** | Persistente exatamente no caso que o produz, a última tecla: enquanto se digita, cada tecla reconsulta (`client-list.js:148`), e a resposta que sobra é a que chega depois de parar. |
| 9 | `findings-list._loadHeaderRollup` | **entra** | Persistente: só uma edição de gravidade relê (`findings-list.js:673`), e a mudança de filtro é proibida de mover este número de propósito. Indistinguível: é um número. |
| 10 | `findings-list._loadAssetName` | **sai** | A escrita atrasada não tem leitor depois de invalidada. |
| 11 | `portfolio-dashboard._load` | **entra** | Persistente: o único recarregamento é o fechamento do diálogo de criação com desfecho (`portfolio-dashboard.js:196`). O escopo errado na direção "mine no lugar de all" esconde engajamento. |
| 12 | `methodology-list._openDetail` | **sai** | Toda abertura é leitura nova, e a gaveta se rotula. |
| 13 | `framework-list._loadTestCases` | **entra** | Persistente: fora outro toque na caixa, só mutação relê (`framework-list.js:470`, `:502`, `:515`). A direção que esconde é indistinguível de "não há caso de teste inativo aqui". |
| 14 | `finding-techniques._loadSeedLabel` | **sai** | A sequência não é produzível: a semente não muda em elemento vivo. |

Cinco entraram, e o orçamento do ticket é quatro. **Nenhuma guarda foi escrita**, conforme a
instrução: o corte volta a ser decisão do mantenedor. A ordem abaixo é recomendação, não decisão, e
está por consequência vezes indistinguibilidade vezes facilidade de produzir a sequência.

1. **9**, o cabeçalho dos achados. Dois passos (chegar com `?asset=` e limpar o chip), o número é o
   que a tela é lida contra, e não há como perceber.
2. **4**, a revisão de liberação. O ato vem logo depois da leitura errada, e o relatório liberado é o
   certo, o que torna a tela a única coisa que mentiu.
3. **11**, o Painel. Dois passos, e um deles é a carga inicial, que é o pedido mais lento da página.
4. **13**, os casos de teste inativos. Dois passos (expandir e marcar a caixa), e o comentário do
   próprio `_toggleShowInactive` diz que esconder um caso inativo o deixa permanente.
5. **6**, a busca de clientes. É o que eu deixaria de fora se o corte for quatro: a consequência é a
   mais fraca das cinco, e o defeito de raiz ali é a ausência de debounce, que o ticket põe fora de
   escopo e tem decisão própria.

### Os três que saem, com a linha que os corrige

**Sítio 10, `_loadAssetName`.** Sai por uma razão mais forte que a do critério: depois de invalidada,
a escrita não tem leitor nenhum. `_assetName` é lido num lugar só, `findings-list.js:930`, dentro do
`_renderAssetChip` (`:926`), que devolve `nothing` quando `assetId` é vazio (`:927`). E `assetId` tem três
escritas na árvore inteira (`:126` no construtor, `:191` a partir da URL no `connectedCallback`,
`:569` no `_forgetAssetFilter`), nenhuma delas capaz de voltar a preenchê-lo depois que o chip é
limpo. A resposta atrasada escreve um nome que a página não mostra mais e não volta a mostrar.

**Sítio 12, `_openDetail`.** Sai pelo critério, nos dois termos que ele pede. A interação é fechar e
clicar "Detalhes" na linha de novo (`methodology-list.js:211`), e a linha que redispara é o próprio
`_openDetail` (`:114`), que limpa `_detail` e refaz a leitura toda vez, nunca cacheando entre linhas,
como o comentário dele já dizia antes desta varredura. Some-se que a gaveta se rotula: o cabeçalho é
`this._detail?.title` (`:228`) e o badge de origem (`:229`) vem do mesmo objeto, de modo que a
metodologia errada aparece com o nome dela, e não com o nome da que foi clicada. Nenhuma ação da
gaveta consome `_detail`: os dois botões fecham (`:246`, `:259`).

**Sítio 14, `_loadSeedLabel`.** Sai por não ser produzível, como os sítios 2 e 5, e a razão é mais
dura do que a leitura inicial sugeria. O único lugar da árvore que passa `seed-technique-id` é
`finding-create.js:1840`, alimentado pelo `technique-id` que `finding-drawer.js:213` repassa, que vem
do `cockpit.js:1261`. Há quatro escritas de `_selectedTechniqueId` no cockpit (`:205` construtor,
`:296` deep link, `:315` `popstate`, `:579` clique), e as três que podem mudar a seleção com a gaveta
aberta chamam `_loadTechniqueDetail` (`:590`), que começa zerando `_creatingFinding` (`:599`). Com
ela falsa, o ternário de `:1255` descarta a gaveta inteira, e o `peart-finding-techniques` morre
junto. O caminho do `popstate` é o que merece registro:
o botão Voltar do navegador atravessa o `showModal()`, então ele era o candidato a mudar a semente
num elemento vivo, e não muda, porque passa pelo mesmo `_loadTechniqueDetail`.

### O corte do mantenedor, de 27/10/2026: 4, 9, 11 e 13

Os quatro entraram e estão guardados, cada um com a chave do próprio sítio, lida antes do `await` e
comparada depois dele, no `try` e no `catch`, com um teste de rede retida em
`internal/webtest/late_answer_display_test.go`. A ordem acima deixou de ser recomendação e passou a
ser histórico; o que vale é a linha de cada um na tabela.

**O sítio 6 não foi aceito: foi roteado.** A distinção não é formal. Aceito significa conviver com o
defeito, e é o caso dos sítios 10 e 12; roteado significa que ele continua aberto, em outro lugar.
A razão do roteamento é que **ali a guarda é a forma errada de conserto**: ela manteria um pedido
por tecla e se limitaria a descartar os perdedores, enquanto o debounce que esta mesma tabela já
aponta como defeito de raiz elimina a corrida como efeito colateral, por não deixar mais de uma
leitura em voo. Pagar um teste de rede retida para sempre por um defeito que o conserto próprio dele
faz desaparecer é o que o roteamento evita. O debounce é mudança de comportamento visível e tem
decisão própria, então vira ticket seu.

Some-se, porque é o que separa o 6 dos outros quatro: em campo de busca a correção não precisa de
caminho de código. Quem não encontra o que procura digita de novo, e buscar de novo é o reflexo mais
confiável que existe numa caixa de busca. Nos outros quatro nada convida a repetir.

### Quando a leitura basta, e quando ela não basta

Regra tirada dos sítios 5 e 14, que saíram pela mesma conclusão por caminhos de confiança
diferentes, e escrita aqui porque a próxima varredura vai precisar dela antes de gastar uma medição.

**Leitura basta quando a pergunta é de fluxo de controle visível na fonte. Não basta quando é de
comportamento de runtime do framework.**

No sítio 14 a pergunta é se um ternário descarta a gaveta depois de `_creatingFinding` ser zerado, e
tanto a atribuição quanto o ternário estão no arquivo, com os quatro escritores do seletor
enumeráveis por busca. Isso se lê. No sítio 5 a pergunta era se um ouvinte ligado ao próprio
elemento sobrevive a um re-render do Lit que troca templates alternativos por `_status`. Isso não se
lê: depende de como a biblioteca reconcilia, e foi medido guardando o nó antes da troca
(`{"stashed":true,"connected":false,"same":false}`).

O erro que a regra evita é o de 23/10, quando o sítio 5 foi classificado como alcançável por leitura
e só a medição, já dentro da etapa 2b, mostrou que não era.
