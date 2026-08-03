# ADR 0013: Estado de verificação derivado e armazenado

Status: Aceito
Data: 2026-07-31

## Contexto

O estado de verificação de um achado (aberto, parcialmente corrigido, corrigido, reaberto) é
consequência do reteste mais recente. Um campo editado à mão diverge da realidade em pouco tempo,
que é o problema que o rascunho da PRD já tinha identificado corretamente.

Sendo derivado, restava decidir onde ele vive: calculado em consulta, armazenado e recalculado pela
aplicação, ou mantido por gatilho no banco.

A PRD estabelece meta de listagem de achados abaixo de 300 ms com 5.000 achados na base, e o estado
é critério de filtro e de ordenação na matriz mestra e no portal.

## Decisão

Coluna armazenada em `finding`, recalculada pela aplicação **na mesma transação** de qualquer
inserção, alteração ou exclusão de reteste.

A regra completa está em `docs/data-model.md`, seção 4.2. O ponto que a distingue de uma tradução
direta do resultado do reteste é o estado reaberto, que depende de haver um reteste efetivo anterior
na história, e não apenas do último resultado.

Nenhuma interface, API ou CLI escreve nessa coluna. O domínio é imposto por `CHECK` no schema.

Disposição declarada (aceito pelo risco, falso positivo, fora de escopo) é um eixo **separado** e
editável, com justificativa obrigatória. Os dois coexistem em qualquer combinação.

## Alternativas descartadas

**Calcular em consulta, por subconsulta ou view.** Mais honesto, sem risco de divergência, e
descartado por desempenho: exigiria uma subconsulta correlacionada sobre a tabela de retestes em
toda listagem ordenada, o que inviabiliza a meta de latência.

**Gatilho SQLite mantendo a coluna.** Garantiria a consistência no nível do banco, inclusive contra
escrita por script administrativo. Descartado por dividir a lógica entre Go e SQL: a regra mais
importante da entidade ficaria invisível para quem lê o código, e o comportamento do sistema
dependeria de algo que não aparece em nenhum teste unitário do pacote de domínio.

**Manter "aceito pelo risco" como valor de estado**, como o rascunho previa. Aceitação de risco é
decisão de gestão, não resultado de verificação técnica, e a mistura deixava "falso positivo", que
acontece em engajamento real, sem lugar no modelo.

## Consequências

A coluna pode divergir. A mitigação tem três partes: recomputação transacional, escrita restrita a
um único serviço, e recálculo completo com relatório de divergência no comando de verificação de
integridade.

Excluir o reteste mais recente precisa recalcular a partir do anterior, o que é fácil de esquecer e
tem teste dedicado.

Um achado aceito pelo risco que depois seja corrigido por acaso fica corrigido e aceito ao mesmo
tempo, o que é informação útil e não contradição.
