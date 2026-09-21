# ADR 0018: Tipo de documento separado do formato, e as regras do resumo de reteste

Status: Aceito
Data: 2026-09-21

Substitui a decisão 1 da [ADR 0017](0017-resumo-de-reteste-como-artefato-proprio.md) e torna precisas as
decisões 2 e 3 dela. As decisões 2, 3 e 4 da 0017 continuam valendo no que esta não altera.

## Contexto

A ADR 0017 decidiu que o resumo de reteste seria um valor novo de `ReportFormat`. Ao preparar a
implementação, a leitura do código mostrou três coisas que a decisão não considerou.

**O formato é protegido por um `CHECK` que o SQLite não altera sem reconstruir a tabela.**
`generated_report.format` tem `CHECK (format IN ('pdf', 'markdown', 'xlsx', 'kit'))`, e acrescentar
um valor exige o procedimento de reconstrução em doze passos. A tabela tem três dependentes por chave
estrangeira (`generated_report_revision`, `generated_report_compliance_control`,
`generated_report_signature`) e colunas acrescentadas por quatro migrações posteriores à criação.
Uma reconstrução que esqueça qualquer uma delas perde dado de relatório já entregue a cliente.

**O formato já mistura duas coisas.** `pdf`, `markdown` e `xlsx` são codificações; `kit` é um tipo de
documento com codificação fixa. Um resumo como valor de formato repetiria a mistura, e um resumo em
outra codificação exigiria outro valor por combinação.

**A 0017 afirmou uma auditoria que não existe.** Ela diz que o resumo herdaria "a auditoria dos dois
eventos" de liberação e retirada, e que "os dois eventos continuam na auditoria". Nenhum dos dois é
registrado hoje: o único evento de relatório é `generated_report.ready`. A liberação deixa rastro na
própria linha (`released_at`, `released_by`); a retirada apaga esses dois campos e não deixa rastro
nenhum. A afirmação foi escrita de memória, sem conferência no código.

## Decisão

**1. O tipo de documento é uma coluna própria.** `generated_report.document_kind`, com os valores
`full` e `retest_summary`, padrão `full`. `format` passa a significar só codificação. Um `CHECK`
cruzado restringe o resumo a `pdf`, que é a forma que circula e a que pode ser assinada. A mudança é um
`ALTER TABLE ... ADD COLUMN`, sem reconstrução. O `kit` não é migrado: ele nunca chega ao cliente, e
movê-lo para `document_kind` custaria a reconstrução que esta decisão existe para evitar. Fica
registrado como a única exceção ao significado de `format`.

**2. A referência ao relatório completo é congelada na geração.** Ao gerar um resumo, escolhe-se o
documento `full`, pronto e liberado, do mesmo engajamento e do mesmo idioma, com a liberação mais
recente, em qualquer formato liberável. A escolha é gravada em `generated_report.summary_of_report_id`
e impressa no resumo: identificador, formato, data de geração e o hash do documento gerado. A
referência gravada e a impressa são a mesma, decidida uma vez. Sem documento que satisfaça a regra, a
coluna fica nula e o resumo diz, por escrito, que não havia relatório completo liberado quando ele foi
gerado. Se o relatório completo for assinado depois, o arquivo assinado tem hash próprio; o resumo
cita o hash do documento gerado e diz isso.

**3. Retirar qualquer relatório completo retira todos os resumos liberados do mesmo engajamento.** Na
mesma transação. A regra é mais larga que "retirar o resumo que referencia aquele relatório", de
propósito: os números do resumo vêm das revisões congeladas do engajamento, não de um relatório em
particular, e um resumo sem referência (gerado antes de qualquer liberação) sobreviveria à retirada
que expõe seus números como errados. O custo do excesso é um gesto de liberar de novo; o custo da
falta é um documento com afirmação falsa circulando.

**4. Liberação e retirada de qualquer relatório passam a ser eventos de auditoria**, e cada retirada
em cascata é um evento próprio, que nomeia o relatório cuja retirada a causou.

## Alternativas descartadas

**Valor novo de `format`, como a 0017 decidiu.** Descartada pelo risco da reconstrução sobre dado já
entregue, sem ganho que a coluna não entregue.

**Cascata só para o resumo que referencia o relatório retirado.** Descartada pelo caso do resumo sem
referência, descrito na decisão 3.

**Resolver a referência na hora de exibir, em vez de congelar.** Descartada: o resumo é um PDF que
circula fora do sistema, e o que ele imprime não muda depois de gerado. Uma referência viva no banco
divergiria do documento impresso.

## Consequências

Um tipo novo de documento no futuro é um valor em `document_kind`, e a codificação dele é uma
restrição no `CHECK` cruzado.

A falta de auditoria de liberação e retirada existia antes do resumo e vale para todo relatório. Ela é
corrigida junto com a cascata, porque a cascata é o primeiro lugar em que uma retirada acontece sem
alguém ter clicado nela.

A 0017 é marcada como parcialmente substituída. O texto dela não é editado além do status, como manda
o `README` deste diretório.
