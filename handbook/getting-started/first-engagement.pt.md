# Cliente, engajamento, ativo

**Criar o cliente, criar o engajamento e adicionar os ativos são todas ações de administrador.** Se não
for o seu caso, peça que os três estejam no lugar antes de o trabalho começar: uma conta sem o papel para
no primeiro passo deste caminho, não no terceiro.

## Crie o cliente

Comece em Clientes e adicione a empresa que você testa: um nome de exibição (como aparece na interface) e
uma razão social. Já que está aqui, adicione os contatos, e marque como autorizadores os que assinaram a
janela de teste, já que autorizadores aparecem na capa do relatório. Você pode voltar aos contatos depois;
eles são geridos no cliente.

## Crie o engajamento

Crie um engajamento para esse cliente. Ele recebe um código (`ANO-SEQ`) atribuído pelo servidor, e você dá
um título e uma janela de teste. Escolha o locale do relatório aqui também, casando com o cliente que vai
lê-lo.

A janela é hora de parede, como `2026-07-31T09:00`, e o **fuso** ao lado dela é o que aquelas horas
significam. Escolha a zona IANA em que o teste de fato rodou (`America/Sao_Paulo`, `UTC`), porque essa
zona é o rótulo impresso junto da janela no relatório entregue. Nada é convertido: mudar o fuso depois
re-rotula as mesmas horas, em vez de movê-las.

**Marque primeiro os membros, depois escolha o lead entre eles.** O lead tem que ser um dos membros,
então o radio de lead fica desabilitado na linha até você marcar aquela pessoa como membro, e o servidor
recusa uma gravação que os pareasse de outro jeito. O acesso ao engajamento é escopado aos membros, então
uma conta que não é membro simplesmente não o vê.

## Adicione ativos

Adicione os ativos no escopo, cada um com seu tipo (web, REST API, e por aí). Ativos são contra o que a
metodologia é trabalhada e sobre o que cobertura e achados são registrados. Com pelo menos um ativo no
lugar, o engajamento está pronto para ser trabalhado.

Um achado pertence a um ativo, então engajamento sem nenhum é engajamento em que nenhum achado pode ser
registrado ainda. Ponha os ativos antes de o teste começar.

## Vincule a metodologia

Vincule a metodologia do engajamento, uma por engajamento. É isso que enche o cockpit com as etapas e
técnicas a percorrer, em ordem de execução. Framework é outro ato e outra coisa: você adota quantos o
escopo pedir, e eles são checklists contra os quais medir cobertura, não o plano. A seguir:
[o cockpit](cockpit.md).
