# Usuários, papéis, permissões

A gestão de usuários é só de administrador. Há dois tipos de conta, e a diferença é uma fronteira de
confiança, não uma preferência.

## Contas internas

Contas internas são os pentesters e leads que trabalham na superfície interna. Uma conta interna tem um
papel (administrador ou pentester), e o **TOTP é obrigatório**: a exigência vive no schema do banco,
então nenhuma rota, script ou migração consegue criar uma conta interna ativa sem segundo fator. Códigos
de recuperação são emitidos para o segundo fator, guardados só como hash e invalidados no uso; um
dispositivo perdido é recuperado por eles ou por um reset de administrador.

## Contas de cliente

Contas de cliente alcançam só o portal, onde leem o que foi publicado e liberado para o cliente delas e
escrevem uma única coisa, a declaração de correção daquele cliente. São baseadas em senha. A implantação
pretendida fica atrás de uma borda capaz de impor um segundo fator (o Cloudflare Access, por exemplo),
então uma conta de portal é, por desenho, uma credencial de menor valor: sem campos internos, sem passos
de exploração, e sem alcançar nada da superfície interna.

Elas são administradas no cliente a que pertencem, e não nesta tela. Uma conta de portal não existe sem
cliente, e revogar uma é coisa que se faz no fim de um engajamento, naquele cliente; então é no drawer de
edição do próprio cliente que se convida uma, se vê as que existem, se revoga o acesso, se restaura e se
envia um link de ativação novo. Esta tela é de contas internas do começo ao fim.

O que a lista do cliente mostra é o que revogação e conferência exigem: o endereço, o nome, se o acesso
está ativo, se a pessoa inscreveu um segundo fator e quando ela entrou pela última vez. Conta revogada
continua na lista, marcada como revogada, porque "o acesso deste cliente foi revogado?" é pergunta que uma
auditoria precisa conseguir responder, e conta que sumiu responde igual a conta que nunca existiu.

**A revogação vale na hora, e não no próximo acesso da pessoa.** O portal confere a conta a cada
requisição, e a revogação fecha as sessões que já estavam abertas; então um navegador autenticado há um
minuto cai no clique seguinte. Dá para revogar ao fim de uma reunião e fechar o notebook.

Reenviar o link de ativação também fecha as sessões abertas daquela conta, e o link antigo para de
funcionar. É deliberado: alguém reenvia um link justamente quando não tem mais certeza de quem está com o
antigo.

## Convidar uma conta

Não existe credencial padrão. Você convida uma conta, e o PEART emite um link de inscrição de uso único
que a pessoa resgata para definir a senha e, para uma conta interna, inscrever o TOTP. O link é montado a
partir da URL pública configurada da superfície certa (a interna para uma conta interna, o portal para um
cliente), então aponta para onde a pessoa de fato alcança o sistema. Se essa URL pública não estiver
configurada, o PEART recusa fabricar um link e te entrega o token cru com uma instrução, em vez de
imprimir um host que não resolveria.

## O que a lista de contas mostra

Uma conta está num de **três** estados, não dois: ativa, aguardando inscrição ou desativada. A tela lê
duas colunas para decidir qual, e a ordem é o contrato: desativada é a data da retirada de acesso, nunca
o indicador de "consegue entrar". Esse indicador responde só se a conta consegue abrir sessão agora, e
três escritas diferentes o zeram: convidar uma conta, resetar um segundo fator perdido e retirar o
acesso. Duas das três são caminho feliz, então uma tela que rotulasse só por esse indicador chamaria de
desativada toda pessoa recém-contratada.

"Aguardando inscrição" cobre tanto quem nunca se inscreveu quanto quem acabou de ter o segundo fator
resetado por um administrador, e cobre as duas porque nada no dado as distingue: o reset limpa o segundo
fator e o segredo dele, o que deixa aquela conta idêntica a uma que nunca se inscreveu. É por isso que o
rótulo não é "convite pendente", que seria verdade da primeira e mentira da segunda.

Toda linha traz um botão que emite link de inscrição, e ele veste três nomes, porque o que o resgate do
link faz depende do estado de onde ele é resgatado. **Redefinir senha**, numa conta ativa, define uma
senha nova e não mexe no segundo fator nem nos códigos de recuperação. **Reenviar convite**, numa conta
aguardando inscrição, inscreve do zero: senha, segundo fator novo e lote novo de códigos de recuperação.
**Reativar**, numa conta desativada, é essa mesma inscrição, e é o único caminho de volta que existe. Nos
três, as sessões abertas da conta terminam no instante da emissão, e não quando alguém resgata o link; e
emitir um link aposenta o anterior, porque uma conta tem no máximo um link vivo, o mais recente.

Resetar o segundo fator é um botão separado, para quem perdeu o dispositivo em vez da senha, e ele emite
link do mesmo jeito; então também aposenta o link que estivesse pendente.

Cada linha mostra ainda o que a conta tem no nome dela: os achados que criou, abertos por classe e por
gravidade efetiva em vez de somados num escore. Só conta achado publicado cujo engajamento tem relatório
liberado, e achado declarado falso positivo ou fora de escopo não conta de jeito nenhum; então o número
descreve o que se sustentou, e não o que foi registrado. Ele é derivado a cada leitura, que é por que uma
gravidade reduzida no ano que vem reduz o número do ano passado, e por que retirar um relatório tira os
achados dele da contagem sem nenhuma contabilidade em lugar nenhum. Conta desativada conserva o registro
dela.

## Retirar acesso e excluir

Uma conta pode ter o acesso retirado ou ser excluída de vez. Retirar é a ação ordinária, e ela faz três
coisas ao mesmo tempo: toda sessão aberta termina, todo convite ou link de redefinição já enviado deixa
de funcionar, e a conta conserva a linha dela, então tudo o que ela escreveu continua nomeando-a.

Não existe verbo de reativação. A API recusa, em texto, pôr de volta em verdadeiro o indicador de
"consegue entrar", e o caminho de volta é o botão **Reativar**: um link de inscrição novo, emitido depois
da retirada, que a pessoa resgata para definir senha nova, inscrever segundo fator novo e receber lote
novo de códigos de recuperação. Link emitido antes da retirada não é caminho de volta, porque a retirada
o cancelou.

**Retirar acesso não é tirar alguém de um engajamento.** São duas ações diferentes, e a retirada não mexe
em participação nenhuma: a pessoa continua membro de todo engajamento em que estava, continua sendo
responsável se era, e o elenco daquele engajamento a mostra marcada como desativada em vez de a esconder.
Tirar alguém de um engajamento é uma mudança nos membros daquele engajamento, feita lá.

A interface pergunta antes de retirar, e a confirmação diz o que mais deixa de funcionar. Está ali porque
um clique errado custa um novo convite: o link na caixa de entrada de alguém para de funcionar, tenha
sido ou não o motivo do clique.

A proteção contra trancar a instalação para fora do seu último administrador vive no servidor, que recusa
a operação em vez de depender da interface para prevê-la. Excluir uma conta é recusado quando ela tem
histórico que precisa ser preservado (uma atribuição de lead, autoria de achado), então a interface
oferece a ação e o servidor decide.
