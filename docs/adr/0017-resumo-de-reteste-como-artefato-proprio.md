# ADR 0017: Resumo de reteste como artefato próprio

Status: Aceito; a decisão 1 foi substituída pela [ADR 0018](0018-tipo-de-documento-separado-do-formato.md)
Data: 2026-09-18

## Contexto

Um cliente pediu, no relatório de reteste, uma tabela de resumo antes da matriz detalhada, e declarou
que pretende cortar o PDF naquele ponto para mostrar a terceiros que o teste aconteceu e como
terminou, sem expor os achados.

A tabela foi entregue: o resumo cruza severidade efetiva com estado de verificação, uma linha por
combinação ocorrida, imediatamente antes da matriz. O corte é outra questão.

Truncar o documento entregue tem três consequências. Quebra a assinatura, então o pedaço que circula é
inverificável. Quem escolhe onde cortar é o destinatário, e a composição de páginas muda com o tamanho
do conteúdo, de modo que nem "páginas 1 a N" é fronteira estável entre dois relatórios. E o artefato
que circula leva a marca do emissor numa forma que ele não produziu.

A medição do pior caso confirma a instabilidade: a tabela cheia tem 20 linhas de dados, e num
relatório com muitas combinações ela empurra a matriz para a página seguinte. A fronteira de corte é
menos previsível justamente nos relatórios mais cheios.

## Decisão

O resumo de reteste passa a ser gerável como documento próprio, e essa geração é **um formato de
relatório**, não uma classe nova de artefato.

Quatro pontos, todos normativos.

**1. Formato, não tabela nova.** O modelo já trata cada geração como uma linha de `report`, com ciclo
próprio, caminho, tamanho e hash, e já distingue por formato o que pode chegar ao cliente do que nunca
chega. O resumo é o mesmo engajamento, o mesmo perfil e as mesmas revisões congeladas, num documento
diferente. Como formato, herda fila de geração, estado, hash, liberação reversível, auditoria dos dois
eventos e entrega pelo portal.

**2. Liberação independente.** O resumo é liberado sem exigir que o relatório completo esteja
liberado, porque mostrar o resumo sem entregar o relatório inteiro é a razão de ele existir. Ele
carrega os mesmos identificadores do completo (cliente, engajamento, código, data, perfil, idioma), o
hash próprio, e uma referência ao hash do relatório completo quando houver um liberado. Quando não
houver, diz que não há: quem recebe precisa poder saber se existe documento completo por trás.

**3. A retirada propaga; a liberação não.** Liberar é escolha em cada artefato. Retirar o relatório
completo retira o resumo junto, porque artefato derivado não sobrevive àquilo que resume. O caso que
decide é o relatório retirado por causa de um achado errado: um resumo afirmando quantos foram
corrigidos, ainda circulando, é exatamente o dano que a retirada tenta conter. Reverter custa um
gesto, e os dois eventos continuam na auditoria.

**4. Escopo e limitações são obrigatórios no resumo, fora do controle do perfil.** Os perfis existem
para o consultor escolher o que mostrar a cada cliente, e essa liberdade vale em quase tudo. Aqui não.
Uma contagem de achados corrigidos, lida fora do contexto do relatório completo, é afirmação mais
forte do que qualquer teste sustenta; o que a limita é o escopo, ou seja, o que foi testado, o que não
foi, em que janela e sob quais restrições. Num documento desenhado para circular sozinho, remover o
escopo transforma resultado técnico em declaração de segurança.

## Alternativas descartadas

**Confiar no corte do PDF pelo cliente.** Descartada pelos três motivos do contexto, e porque a
medição mostrou que a fronteira de corte é menos estável exatamente nos relatórios que mais se quer
mostrar.

**Tabela própria para o artefato de resumo.** Duplicaria ciclo de vida, hash, liberação, auditoria e
entrega, que já existem por formato, sem nada em troca.

**Liberação conjunta obrigatória com o relatório completo.** Anularia o caso de uso que originou a
decisão.

**Escopo configurável por perfil no resumo.** Protegeria o cliente de uma leitura incômoda às custas
de expor o autor, no único documento que circula sem o seu contexto.

## Consequências

O resumo circula sem supervisão, e por isso o que ele afirma pesa mais do que num anexo. Qualquer
seção que venha a entrar nele deve passar pela mesma pergunta: isso continua verdadeiro lido fora de
contexto?

Relatórios já entregues não ganham resumo retroativamente. As revisões publicadas são imutáveis pela
ADR 0006, e gerar o resumo de uma revisão antiga produz documento novo, com hash próprio, coerente com
o que aquela revisão dizia.

A geração de resumos multiplica linhas de `report` por engajamento. O volume é pequeno e o modelo já
suporta várias gerações por engajamento; a única mudança de schema prevista é o valor novo no `CHECK`
de formato.
