# ADR 0021: O portal escreve fato declarado pelo cliente, nunca conteúdo do relatório

Status: Aceito
Data: 2026-09-29

Complementa a [ADR 0007](0007-separacao-das-superficies-http.md), sem substituí-la.

## Contexto

A 0007 separou as superfícies HTTP e estabeleceu que o portal é a superfície de leitura do cliente.
Na prática o portal sempre escreveu alguma coisa: a sessão, a trilha de auditoria, a própria
credencial na ativação e o segundo fator opcional. O contrato dele, em `api/openapi-portal.yaml`,
declara isso na própria abertura, e a guarda `portal-guard` recusa escrita fora de `/auth`.

O que nunca existiu foi escrita de **conteúdo**: nada que o cliente escrevesse ficava guardado sobre um
achado. O ciclo de correção roda por e-mail, e o resumo de reteste, que é artefato do produto, não tem
procedência de por que um achado foi reverificado.

A pergunta que este ADR responde não é "o portal pode escrever", que sempre foi sim para um conjunto
fechado. É "o portal pode escrever fato declarado pelo cliente sobre um achado", que é diferente e
mexe na fronteira que dá valor ao relatório.

## Decisão

**1. O portal escreve fato declarado pelo cliente, e só isso.** Declaração de correção, pedido de
reteste e comentário são fatos sobre o que o cliente diz e faz. Eles são registrados com autor, data e
escopo, e nunca alteram nada que o relatório afirme.

**2. Três eixos, que não se misturam.** `verification_status` é derivado de reteste e escrito só pelo
serviço de reteste. `disposition` é declaração da consultoria sobre o achado se sustentar.
A declaração do cliente é o terceiro, com vocabulário próprio. Nenhum dos três é escrito pelo caminho
do outro, e nenhum é lido como se fosse outro.

**3. O relatório não muda por declaração de cliente.** O que o relatório diz sobre correção vem de
reteste. A declaração é insumo para decidir o que reverificar, e não uma afirmação da consultoria.
Consequência direta: nada deste eixo entra em `finding_revision.snapshot`.

**4. O autor de fato do cliente é coluna simples com rótulo, nunca chave estrangeira.** A mesma forma
que `audit_event` usa. Uma referência `RESTRICT` a `user_account` impediria remover a conta de portal
que declarou, e a remoção de conta de portal existe justamente para o cliente poder ser excluído no
fim da relação.

**5. Fato do cliente é só de acréscimo.** Corrigir uma declaração é declarar de novo; o histórico fica.

**6. A escrita passa por interface estreita, e a conexão de leitura continua somente leitura.** O
padrão é o do `PortalSessionStore`: uma segunda conexão, alcançada por uma interface com conjunto
fixo de métodos, e não o `*store.Store` inteiro.

## Alternativas descartadas

**Deixar o cliente escrever em `verification_status`.** Descartada porque transformaria a afirmação
central do produto numa declaração de quem tem interesse no resultado. Um relatório que diga
"verificado" sem alguém ter verificado não vale nada, e não há interface que conserte isso depois.

**Deixar o cliente escrever em `disposition`.** Descartada por ser o eixo da consultoria: aceitar
risco, marcar falso positivo e declarar fora de escopo são decisões que a consultoria assina no
relatório.

**Manter tudo fora do produto, por e-mail.** É o estado de hoje, e funciona para um pentester com um
cliente. Descartada porque o artefato de reteste fica sem procedência e porque o e-mail não sobrevive
a duas pessoas do lado do cliente.

**Fazer o cliente declarar no sistema comercial**, que cobrirá o ciclo em volta. Descartada porque
quem declara é uma pessoa do cliente e ela está no portal: declarar em outro lugar exigiria um segundo
portal, duplicando a superfície mais exposta do produto.

## Consequências

O contrato do portal passa a ter escrita de conteúdo, o que muda a leitura da 0007 sem contradizê-la:
comprometer o portal continua não dando acesso à chave, à evidência original, a campo interno nem a
escrita no conteúdo do relatório, e passa a dar escrita de fato declarado por aquele cliente sobre os
achados daquele cliente.

Texto escrito pelo cliente passa a entrar no caminho de exibição da superfície interna. O modelo de
conteúdo hostil do produto já trata todo texto como hostil, inclusive o do pentester, então o
mecanismo existe; o que é novo é a origem.

A allowlist de campos do portal e a guarda de escopo de escrita passam a ter entradas para este
caminho, e cada entrada nova continua sendo decisão revisada por pessoa, como o cabeçalho daquela
lista já exige.
