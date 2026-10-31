# ADR 0025: A desativação não mexe na participação; as leituras dizem quem está desativado

Status: Aceito
Data: 2026-10-28

## Contexto

Desativar uma conta é ação de segurança, frequentemente urgente. Participação em engajamento existe
em duas tabelas, `engagement_member` e `engagement.lead_user_id`, as duas protegidas contra exclusão
por `ON DELETE RESTRICT` (`migrations/0001_init.sql`), que é a decisão de desativar em vez de apagar.

Uma tabela servia duas perguntas: quem trabalhou aqui, e quem pode receber trabalho agora. A
desativação é o evento que separa as duas, e é por isso que o defeito aparece só nela. Quem abria um
engajamento via o elenco e o responsável como se estivessem disponíveis, e o seletor de membros
oferecia conta desativada para atribuição nova.

### Os três produtores de `is_active = 0`, medidos

A primeira tentativa de conserto rotulou sobre `is_active`, e estava errada. Essa coluna responde
"consegue abrir sessão agora", que é pergunta diferente de "alguém retirou o acesso", e ela é zerada
em três situações:

| Escrita | Arquivo | O que a conta é |
|---|---|---|
| `CreateInternalAccount` | `internal/store/account.go` | convidada, ainda não fez inscrição |
| `ResetSecondFactor` | `internal/store/account.go` | perdeu o dispositivo, vai se inscrever de novo |
| `DeactivateAccount` | `internal/store/account.go` | o administrador retirou o acesso |

Duas das três são caminho feliz. Rotular sobre `is_active` chamaria de desativada toda pessoa
recém-contratada, e condicionar a atribuição à mesma coluna impediria montar equipe antes do primeiro
login, que é como ela é montada: o `requireInternalMember` (`internal/store/engagement.go`) já tinha
decidido isso de propósito, com a razão escrita no código.

Derivação foi tentada e não resolve. "Tem token de inscrição vivo" erra nas duas direções, porque a
`DeactivateAccount` não invalida token pendente e a `ResetSecondFactor` zera o segundo fator antes de
existir token novo. `totp_enabled` também não serve: a `ResetSecondFactor` zera essa coluna junto,
deixando a conta de dispositivo perdido idêntica à conta nunca inscrita. O fato que faltava não
estava em lugar nenhum, e por isso virou coluna.

## Decisão

A desativação continua não tocando participação: não remove membro, não anula responsável, não passa
a recusar. `DeactivateAccount` ganha uma escrita a mais, `user_account.deactivated_at` (migração
0033), no mesmo `UPDATE` que zera `is_active`.

As leituras passam a dizer quem foi desativado, e o predicado é sempre `deactivated_at IS NOT NULL`,
nunca `is_active`. `EngagementMember` e a resposta de `GET /engagements/{id}/members` carregam
`deactivated_at`, na mesma linha que o rótulo qualifica. A lista de membros e o card de equipe
rotulam quem foi desativado; o seletor de membros oferece a conta desativada presente e desabilitada,
com rótulo, e a conta convidada presente, habilitada e sem rótulo.

A `ResetSecondFactor` não escreve a coluna, e essa ausência é a distinção inteira: ninguém retirou o
acesso dessa pessoa, ela perdeu um telefone e vai se inscrever de novo.

## Alternativas descartadas

- **Cascata**, remover o membro e anular o responsável ao desativar. Recusada não por história,
  porque o elenco já é mutável e a história de quem fez o quê vive no `created_by` do achado com
  `RESTRICT` e na trilha de auditoria, mas porque faz o engajamento mudar de estado sem ninguém tocar
  nele, e apaga a diferença entre "saiu da equipe" e "foi tirado deste engajamento", que é a
  informação de que o operador precisa para decidir.
- **Recusar a desativação enquanto a conta for responsável por engajamento aberto.** Recusada porque
  remover acesso é ação de segurança e bloqueá-la por pendência de atribuição não protege nada, além
  de criar incentivo para contornar. O `refuseIfLastActiveAdmin` existe porque sem ele a instalação
  fica sem ninguém capaz de entrar; esse perigo não tem paralelo aqui.
- **Não fazer nada.** Recusada porque o custo cai no pior momento, quando alguém assume o engajamento
  e atribui trabalho a quem não consegue entrar.
- **Usar `is_active` como predicado, sem coluna nova.** Recusada por conflação, e a recusa tem
  medição e não opinião. `is_active = 0` cobre os três casos da tabela acima, então o rótulo sairia
  falso em dois deles. E condicionar o seletor à mesma coluna foi plantado e medido: reprovou o
  `TestEngagementLeadAssignmentOverBrowser` (`{"found":true,"disabled":true}`, a pessoa está na lista
  e não pode ser marcada) e o `TestAdminAssignsMembersAndLeadInOneRequest` (o clique recusado pelo
  checkbox desabilitado), dois testes que atribuem contas recém-criadas, que é exatamente o caso que
  o `disabled` sobre `is_active` apagaria.
- **Cruzar a lista de membros com `GET /users` no navegador**, evitando mudar o contrato. Recusada
  porque a correção passaria a depender de outra requisição ter pousado, que é a família de defeito
  do `docs/stale-write-inventory.md`: a lista mostraria o rótulo errado, ou nenhum, de forma
  dependente de corrida. O fato vem na mesma resposta que a linha que ele qualifica.

## Consequências

Um engajamento pode ficar com responsável desativado até alguém reatribuir. É visível na tela e não
bloqueia nada.

Achado de conta desativada continua contando na estatística de atribuição, porque a estatística é
sobre relatório liberado e mexer nisso reescreveria história. A tela marca a conta como desativada,
pelo mesmo princípio das outras leituras.

**Reativação é inscrição nova, e passa a existir de fato.** Não há verbo de reativar: a rota `PATCH
/users/{userId}` recusa `is_active: true` em texto, e `is_active = 1` só é escrito pela conclusão de
inscrição. As três escritas que a fazem (`CompleteEnrollment`, `CompletePortalEnrollment`,
`ActivateAdminWithTOTP`) limpam `deactivated_at`, de modo que a coluna nunca sobrevive ao acesso que
descreve. Na prática o administrador emite um token novo e a pessoa se inscreve de novo; antes desta
decisão esse caminho devolvia o acesso e nada registrava que ele tinha sido retirado.

A conta convidada e ainda não inscrita é candidata a rótulo próprio, diferente e útil, e
deliberadamente não ganha um aqui: é outro fato e merece a sua própria decisão.

Linhas existentes recebem `NULL` na migração, o que é correto para a instalação como ela está: uma
conta desativada antes desta migração continua inativa, e o instante simplesmente não foi registrado,
então ela lê como "não consegue entrar, motivo não registrado" em vez de carregar uma data inventada
aqui.

## Nota de 31/10/2026: a evidência de um dos argumentos mudou

O texto acima fica como foi escrito. Esta nota existe por um motivo estreito: um fato citado nele como
evidência deixou de ser verdade, e quem lê uma ADR depois costuma ser uma tarefa futura usando-a como
contexto.

O argumento afetado é o primeiro do parágrafo "Derivação foi tentada e não resolve", a recusa de
derivar o estado da conta de "tem token de inscrição vivo". A metade dele que nomeava a
`DeactivateAccount` descrevia o comportamento de 28/10 e não descreve mais o de hoje. A
`DeactivateAccount` passou a invalidar todo token de inscrição ainda não redimido, na mesma transação
que zera `is_active`, em THE-INVITE-DIES-WITH-THE-WITHDRAWAL; e emitir um link novo passou a aposentar
o anterior, nos dois verbos que emitem, em THE-NEW-LINK-RETIRES-THE-OLD-ONE.

A decisão não muda, e o segundo argumento do mesmo parágrafo a sustenta inteiro: a `ResetSecondFactor`
zera `totp_enabled` junto com o segredo, deixando a conta de dispositivo perdido idêntica à conta nunca
inscrita, de modo que nenhuma coluna preexistente separa as três situações. O predicado continua sendo
`deactivated_at IS NOT NULL`, e a `ResetSecondFactor` continua não escrevendo essa coluna, que é a
distinção descrita na seção Decisão.

Nota é o limite, e não precedente para anotar o resto. Ela cabe quando um fato citado como evidência
deixou de ser verdade, nunca quando a decisão envelheceu: decisão que envelheceu pede ADR nova que a
substitua, com o status desta virando substituída.
