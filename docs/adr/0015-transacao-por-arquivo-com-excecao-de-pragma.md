# ADR 0015: Uma transação por arquivo de migration, com exceção nomeada para o pragma de chave estrangeira

Status: Aceito
Data: 2026-08-04

## Contexto

O plano de implementação pede, para o aplicador de migrations, "uma transação por arquivo": ou o
arquivo inteiro é aplicado, ou nada dele é. É a garantia certa na maioria dos casos, e o desenho
inicial de `internal/store/migrate.go` seguiu a instrução ao pé da letra.

`migrations/0004_report_generation_state.sql` precisa do procedimento de doze passos documentado
pelo próprio SQLite para `ALTER TABLE`: criar tabela nova, copiar os dados, apagar a antiga,
renomear a nova. É a única forma de adicionar as colunas `status` e `error` com `CHECK` condicional
sobre elas, porque SQLite não altera uma `CHECK` existente nem adiciona uma nova a uma coluna já
criada.

`PRAGMA foreign_keys` é documentado pelo próprio SQLite como não podendo ser alterado dentro de uma
transação em andamento: o valor efetivo no meio de um `BEGIN...COMMIT` é o que estava em vigor
quando a transação abriu, e qualquer `PRAGMA foreign_keys = OFF` executado depois disso é aceito
sem erro e ignorado silenciosamente. Uma migration que inclui o pragma inline, dentro do arquivo,
confiando que o executor a rode inteira em uma transação, portanto nunca desliga a checagem de
verdade. O `DROP TABLE generated_report` do meio do rebuild executa com a checagem ainda ligada, e
toda linha filha — os registros de `generated_report_revision` que apontam para relatórios já
gerados — é apagada em cascata junto com a tabela, sem erro, sem aviso.

Isso não é hipotético: a primeira implementação do executor, seguindo a instrução literal, foi
testada contra uma fixture com uma linha de `generated_report_revision` e a fez desaparecer.
A investigação e a correção estão preservadas em `internal/store/migrate_test.go`, no teste
`TestMigrateForeignKeyRebuildPreservesChildRow`, que reproduz o cenário permanentemente.

## Decisão

A regra "uma transação por arquivo" vale para todo arquivo, com uma exceção nomeada e restrita: um
arquivo cuja primeira instrução real — ignorando linhas em branco e comentários `--`, que
`0004_report_generation_state.sql` tem às dezenas no topo — é exatamente `PRAGMA foreign_keys =
OFF;`, e cuja última instrução real é exatamente `PRAGMA foreign_keys = ON;`, tem essas duas
instruções executadas fora da transação, na ordem que o procedimento do SQLite exige: pragma
desligado antes do `BEGIN`, todo o resto do arquivo — incluindo o insert de bookkeeping em
`schema_migration` — dentro de uma única transação, pragma religado depois do `COMMIT`, seguido de
`PRAGMA foreign_key_check` para detectar qualquer referência que o rebuild tenha deixado pendurada.

Qualquer outro arquivo, sem esse par de instruções na borda, roda inteiramente dentro de uma
transação, sem pragma. A exceção não é uma opção de configuração nem um parâmetro: é reconhecida
pelo conteúdo literal do arquivo, checado por `firstStatement`/`lastStatement` em
`internal/store/migrate.go`, o que faz do próprio texto da migration a declaração de que ela precisa
do procedimento.

## Alternativas descartadas

**Manter uma transação por arquivo sem exceção, movendo o pragma para fora do arquivo de
migration, decidido por número de arquivo.** Resolve o bug, mas espalha a lógica: o executor
precisaria de uma lista de quais arquivos são especiais, mantida em Go, desincronizável do
conteúdo real do SQL. O arquivo de migration deixaria de ser a fonte única da verdade sobre o que
ele faz.

**Envolver o binário inteiro do executor em uma única transação**, aceitando que
`PRAGMA foreign_keys` ligado é aceitável para as migrations que não mexem com chave estrangeira, e
que só a migration do rebuild peça a exceção. Rejeitada por reduzir, não eliminar, a garantia
"reexecutar não reaplica sem tudo ou nada por arquivo": uma falha no meio da segunda migration
deixaria a primeira sem registro em `schema_migration`, mas já aplicada ao schema, o oposto do que
a idempotência do executor promete.

**Reescrever `0004_report_generation_state.sql` para não precisar do pragma**, por exemplo
recriando as tabelas dependentes também. Rejeitada porque o problema é estrutural ao SQLite: o
procedimento de doze passos é a forma documentada e recomendada de alterar uma `CHECK` existente, e
qualquer schema que precise dele no futuro herdaria o mesmo problema. Resolver uma vez no executor,
de forma geral, é mais barato que resolver em cada migration futura que precisar do mesmo
procedimento.

## Consequências

Um autor de migration futura que precise do procedimento de doze passos ganha o comportamento
correto automaticamente, desde que abra com `PRAGMA foreign_keys = OFF;` e feche com
`PRAGMA foreign_keys = ON;` como primeira e última instrução real do arquivo — comentários e linhas
em branco ao redor não atrapalham, mas qualquer outra instrução antes ou depois do par quebra o
reconhecimento e faz o arquivo rodar sem a exceção, o que reproduziria o bug original. Vale registrar
essa condição em qualquer documento futuro que ensine a escrever uma migration.

A garantia "uma transação por arquivo" deixa de ser universal, mas seu propósito — nenhuma
migration aplicada pela metade — é preservado nos dois casos: no caso comum, pela transação única;
no caso do rebuild, pelo par de pragmas fora da transação mais o `foreign_key_check` que falha
ruidosamente se o rebuild corrompeu uma referência.
