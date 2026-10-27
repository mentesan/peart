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
