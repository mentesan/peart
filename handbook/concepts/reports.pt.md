# Relatórios, congelamento, liberação

Um relatório é um artefato gerado, produzido por marco de um engajamento (uma primeira entrega,
relatórios de reteste intermediários, um relatório final). Entender um relatório é entender dois eixos
independentes e um momento irreversível.

## Geração é um eixo

Um relatório gerado tem um status de produção: `pending` enquanto o job roda, `ready` quando o arquivo
existe em disco (com caminho, tamanho e hash registrados), ou `failed` com um motivo. Um relatório
`ready` é um PDF de verdade (ou o formato escolhido) que o PEART produziu, com um hash de conteúdo que
ele pode mostrar como impressão digital de integridade.

## Liberação é o outro eixo

Liberação é separada da geração. Um relatório `ready` é interno até ser **liberado**, quando então passa
a ser visível ao cliente pelo portal. A liberação é o momento em que o relatório cruza a fronteira do seu
trabalho para as mãos do cliente, e o portal só serve relatórios liberados, escopados ao cliente a que
pertencem.

## O que a liberação congela

A liberação congela o relatório num registro fixo. As revisões publicadas de achado que ele contém, e os
mapeamentos de conformidade de cada achado, são capturados como estavam na liberação, com sua
procedência, então um relatório entregue continua afirmando o que afirmou mesmo que os achados vivos
sigam evoluindo depois. O prazo de remediação é fixado na liberação da mesma forma. Retirar uma liberação
e liberar de novo recongela a partir do estado atual.

## Relatórios e o portal

O cliente alcança os relatórios liberados pelo portal, sobre um canal autenticado, escopado e TLS. Um
perfil de relatório governa o que a visão do cliente mostra. Todo marco liberado é baixável ali, então os
entregáveis vivem num lugar controlado em vez de anexos de email.
