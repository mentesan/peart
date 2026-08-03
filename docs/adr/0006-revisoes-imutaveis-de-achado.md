# ADR 0006: Revisões imutáveis de achado

Status: Aceito
Data: 2026-07-31

## Contexto

Um requisito de produto define que editar um achado já visível ao cliente não pode alterar o que ele
enxerga: a versão original permanece, com indicação de revisão em andamento, e após a confirmação a
interface cita brevemente quais campos mudaram.

O rascunho da PRD previa uma entidade de "histórico de alterações" com data, usuário e um **resumo
textual escrito pelo pentester**. Isso não sustenta o requisito, porque não guarda o conteúdo
anterior, e não sustenta a auditoria, porque depende de disciplina humana sob prazo.

## Decisão

Cada publicação cria uma linha em `finding_revision` com o snapshot JSON imutável dos campos
client_facing, numerada, com autor, data e hash canônico do conteúdo. `finding` guarda o ponteiro
para a revisão publicada e um indicador de alterações pendentes.

O portal lê exclusivamente a revisão publicada. As colunas de conteúdo de `finding` são a cópia de
trabalho e nunca são lidas pela superfície do cliente.

A lista de campos alterados é **calculada** a partir do diff entre snapshots. O campo textual de
resumo de alteração deixa de existir.

## Alternativas descartadas

**Resumo textual de alteração.** Degrada para "ajustes" em poucas semanas de uso real e não permite
reconstituir o que foi entregue.

**Diff completo linha a linha versionado.** Guardaria menos bytes, mas exige reconstruir o estado
aplicando uma cadeia de diffs, o que é lento na leitura, frágil e desnecessário: o conteúdo é texto,
e o volume por engajamento é irrelevante em disco.

**Colunas duplicadas de rascunho e publicado na mesma tabela.** Resolveria a v1 e impediria histórico
de mais de uma versão, que é justamente o que dá valor.

## Consequências

Três capacidades saem praticamente de graça: reconstituição do que foi entregue em qualquer data,
diff entre versões do relatório, e relatório de reteste como um perfil que filtra achados com
reteste e mostra o estado anterior e o atual.

Publicar exige validação: um rascunho incompleto é recusado e a revisão anterior permanece intacta.
Duas publicações sem alteração de conteúdo não criam duas revisões, o que o hash canônico garante.

`finding_revision` é imutável: nenhum caminho de código executa atualização ou exclusão sobre ela, e
a única remoção possível é a cascata do expurgo.

O manifesto de entrega registra exatamente quais revisões entraram em cada artefato gerado, o que
responde com precisão se um PDF apresentado em disputa é o que foi entregue.
