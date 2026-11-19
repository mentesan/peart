# Atrás de uma borda que autentica

A implantação que este manual pressupõe para o portal é um túnel com borda de identidade: um provedor
termina o TLS, autentica a pessoa contra a própria lista de identidades autorizadas e só então alcança
o portal na porta de loopback do host. A superfície interna não é publicada desse jeito, e é alcançada
pela rede restrita da própria consultoria.

[TLS e proxy reverso](tls.md) cobre a mecânica: por que um túnel é frente legítima para o portal e
não para a superfície interna, e as duas chaves que dizem ao PEART qual endereço é o do cliente. Esta
página é sobre o que o modelo muda depois de estar de pé, que são quatro coisas, nenhuma delas
visível no diff de um arquivo de configuração.

Uma frase antes de tudo, porque sem ela o resto se lê errado. Uma borda que autentica não torna
redundante o segundo fator do próprio PEART. A borda decide quem alcança a aplicação; a aplicação
decide quem entra nela. Quem alcança sem entrar ainda não é ninguém. As duas decisões também
respondem a pessoas diferentes: a lista da borda é administrada por quem opera o túnel, as contas do
portal por quem conduz o engajamento, e nem sempre é a mesma pessoa no mesmo dia.

## Duas listas de acesso, e retirar é nas duas

Uma borda de identidade mantém a própria lista de quem pode passar. O PEART mantém a própria lista de
quem tem conta. Desativar a conta de portal não tira o endereço da borda, e tirar da borda não
desativa a conta. Cada metade responde uma pergunta diferente, e nenhuma responde a da outra.

Retirar acesso no fim de um engajamento é, portanto, dois atos e não um. A ordem importa menos que a
certeza de que o segundo não ficou para depois.

O caso ruim é silencioso, e é por isso que vale escrito. Revogue a conta e a pessoa desaparece da
lista de acesso ao portal daquele cliente, então a tela que um auditor olha diz que o acesso acabou. O
endereço continua na lista da borda, onde nada no PEART consegue ver nem relatar. Ninguém está sendo
deixado entrar na aplicação, porque a conta está revogada, mas a metade que foi feita é a metade
visível, e a que não foi é a que alguém terá de desfazer à mão no dia em que aquele endereço for
convidado de novo.

[Usuários, papéis, permissões](../guide/users.md) cobre a metade do PEART: onde uma conta de cliente é
administrada, e a diferença entre revogá-la e removê-la.

## O convite tem ordem

O link de inscrição é redimido no portal, que fica atrás da borda. Uma pessoa que não está na lista da
borda recebe um link válido, segue por ele e cai na tela de autenticação da borda. Ela vai relatar que
o link está quebrado, e vai estar certa sobre tudo menos a causa.

Primeiro a borda, depois o convite. Esta é a única ordem do modelo que produz uma conversa de suporte
em vez de uma mensagem de erro, então é a que vale saber antes do primeiro cliente convidado, e não
depois.

## A porta que a borda não cobre

Um túnel alcança o serviço por dentro, então o portal não precisa escutar em lugar nenhum que um
estranho alcance. O `config.example.yaml` traz `listen_addr: ":8081"`, que amarra todas as interfaces,
e esse é o padrão certo para um host atrás de um proxy local. Atrás de um túnel ele é uma segunda
porta: se o host for alcançável por uma rede privada, por uma VPC de nuvem ou pela LAN do escritório,
existe um caminho até o portal que nunca passa pela borda, e a autenticação da borda deixa de ser uma
porta e passa a ser uma porta e meia. Neste modelo, amarre o portal ao endereço de loopback e deixe o
túnel ser a única entrada.

O alcance da política da própria borda é a mesma pergunta feita do outro lado. Política definida para
um hostname inteiro cobre tudo o que é servido sob ele, inclusive o que for acrescentado depois.
Política definida caminho por caminho cobre o que ela nomeia, e o que ela não nomeia fica alcançável
sem autenticação nenhuma. Isso não é hipótese sobre o portal: ele publica seis rotas que não exigem
sessão própria, porque quem ainda não consegue entrar precisa poder tentar.

- `GET /healthz`
- `POST /auth/login`
- `POST /auth/totp`
- `POST /auth/enroll`
- `POST /auth/enroll/confirm`
- `DELETE /auth/session`

Cada uma delas tem limite de taxa no PEART e nenhuma vaza conteúdo de engajamento, então política por
caminho que as deixe de fora não é divulgação imediata. Continua sendo a borda não cobrindo a
superfície na frente da qual ela foi posta, e a política por hostname inteiro não custa nada a mais.

## Proxy confiável não é opcional neste modelo

Atrás de um túnel a requisição alcança o serviço a partir do loopback, então o par TCP é o mesmo para
todo cliente do mundo. Sem `trusted_proxies` e `trusted_proxy_header` configurados, o endereço que o
PEART conhece é aquele loopback, para todos.

Isso não é só uma trilha de auditoria mais magra. A autenticação do portal consulta a trava por conta
e a trava por origem antes de verificar a senha, e o atraso progressivo começa em um segundo e dobra a
cada falha consecutiva, com teto de quinze minutos. Com uma origem só, compartilhada por todos os
clientes, um cliente errando a senha repetidamente tranca os outros. Não é ataque e não se parece com
um: é configuração que nunca foi ligada, e o sintoma chega à consultoria como "o portal está fora para
nós", vindo de um cliente que não fez nada.

Então, neste modelo, as duas chaves são requisito e não refinamento. [TLS e proxy reverso](tls.md) tem
o que elas fazem, a forma exata e o aviso sobre o que entra na lista. Esse aviso é parte da instrução
e não nota de pé: qualquer coisa em `trusted_proxies` pode nomear o endereço de cliente que quiser,
então listar um par que você não controla entrega esse poder a quem o controla.

O limite por conta do segundo fator não degrada do mesmo jeito, porque a chave dele é o endereço da
conta e não o da rede. Isso é razão para configurar as chaves, não para achar que metade do limite
sobrevive sem elas: a autenticação é o passo que um cliente alcança primeiro.
