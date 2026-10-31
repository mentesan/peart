# Clientes, engajamentos, ativos

## Cliente

Um cliente é uma empresa que você testa. Ele carrega um nome de exibição (como aparece na interface),
uma razão social, um sinalizador de ativo, um logo opcional, e um conjunto de **contatos**. Um contato
tem nome, papel, email e telefone, e pode ser marcado como **autorizador**: autorizadores são as pessoas
que assinaram a janela de teste e aparecem na capa do relatório. Um cliente não pode ser excluído
enquanto algum engajamento ainda o referenciar.

## Engajamento

Um engajamento é um pentest contra um cliente. O **código** dele é atribuído pelo servidor no formato
`ANO-SEQ` e nunca muda. Ele carrega um título, uma janela de teste com o fuso em que aquelas horas estão,
um lead opcional, IPs de origem que aparecem no relatório, os seus **membros** (as contas autorizadas a
trabalhá-lo), os **frameworks** adotados, e a única **metodologia** a que ele está vinculado.

O **lead é sempre um dos membros**. Isso é regra do engajamento, e não da tela: uma gravação que deixaria
o engajamento com um lead que não está entre os membros é recusada, e tirar a pessoa que é lead sem
nomear outra também é. A consequência prática é uma ordem de uso, e ela corre ao contrário de como se lê:
marque primeiro os membros, depois escolha o lead entre eles.

A **janela de teste não é um par de instantes.** Ela é hora de parede como uma pessoa declarou,
`2026-07-31T09:00`, sem offset nenhum, mais o **fuso** do próprio engajamento, um identificador de zona
IANA como `America/Sao_Paulo` ou `UTC`, que é o que dá sentido àquelas horas. O fuso é conferido contra a
base IANA de verdade, que o binário carrega consigo para que uma instalação sem zoneinfo do sistema ainda
valide, e essa conferência existe porque este rótulo é impresso ao lado da janela no relatório que o
cliente recebe: um rótulo que nada nunca comparou com uma zona real pode dizer uma coisa enquanto as
horas significam outra. Não existe fuso do cliente nem fuso do servidor em nada disso. Existe o fuso
escolhido no engajamento.

Guardar a janela como hora de parede, e não como instante, é deliberado, e o fuso é a razão: o fuso é
justamente o campo que se corrige, e corrigi-lo sobre instantes gravados moveria as horas impressas,
enquanto sobre hora de parede ele apenas re-rotula as mesmas horas. Os carimbos que o sistema põe nos
registros dele, por contraste, são instantes em UTC, e nada que uma pessoa declara é convertido em lugar
nenhum.

O **status** do engajamento é um ciclo de vida explícito: `planning`, `in_progress`, `reporting`,
`closed`. Boa parte da visão de portfólio (o Painel) lê esse status direto, em vez de adivinhá-lo. O
acesso a um engajamento é escopado: um membro vê os engajamentos de que participa, um administrador vê
todos, e toda query que toca dado de engajamento impõe esse escopo, em vez de confiar numa checagem que
uma tela poderia esquecer.

## Ativo

Um ativo é um sistema no escopo do engajamento, de um tipo (web, REST API, e por aí). Cobertura e
achados são registrados contra ativos, então um ativo com qualquer achado publicado não pode ser
excluído sem perder esse histórico, o que o PEART recusa. Os ativos são onde a metodologia encontra o
alvo real: você trabalha cada técnica contra cada ativo, e registra o resultado como cobertura.

**Criar, editar e remover ativo é ação de administrador**, e quem recusa a qualquer outra pessoa é o
servidor. A tela de um pentester não oferece o controle, o que poupa um clique dentro de uma recusa, mas
isso é cortesia da interface e nunca a proteção: quem decide é a rota, seja quem for que a chame e de
onde for que a chamem.
