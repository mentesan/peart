# Como uma alteração entra em `main`

O `CONTRIBUTING.md` do repositório é o processo autoritativo, e nele está a versão curta: quem tem
acesso de escrita empurra, todo o resto contribui por fork e pull request, o portão inteiro roda
nesse pull request, e revisão e merge são do mantenedor. Esta página é a parte que não cabe num
arquivo curto de propósito.

Ela descreve a regra e não o estado de conta nenhuma. Quantas pessoas têm acesso de escrita hoje, e
quais proteções de branch estão ligadas, são fatos sobre uma organização no GitHub e não sobre este
repositório, e uma página que os registrasse envelheceria sem ninguém perceber.

## Dois caminhos de entrada, um portão só

O `.github/workflows/ci.yml` dispara no push para `main` e no pull request, nos dois. É o mesmo
workflow e os mesmos jobs de qualquer lado: nada é conferido num caminho e pulado no outro.

Os dois gatilhos carregam `paths-ignore` para commit cujos arquivos alterados são todos documentação
ou texto de licença. Commit que toca qualquer arquivo `.go`, `.yaml`, `.sql`, `web/`, `api/` ou
`Makefile` continua rodando tudo, porque o `paths-ignore` só pula quando todo caminho alterado casa
com a lista.

Localmente, `make check` é o filtro antes de abrir o pull request e não substituto do CI. O
`CONTRIBUTING.md` nomeia os três jobs que ele não cobre e o que cada um faz.

## O que um pull request de fork recebe, e o que não recebe

Recebe o portão inteiro. Não existe execução reduzida para quem contribui de fora.

Não recebe segredo nenhum do repositório, e isso é propriedade de como os workflows estão escritos, e
não promessa. Os quatro workflows de `.github/workflows/` declaram `permissions: contents: read` no
topo, que é o padrão somente-leitura para tudo o que eles fazem. Só o workflow de release eleva isso,
por job e não para o arquivo inteiro, e cada permissão elevada vem com comentário dizendo para quê:
escrever a release e os artefatos dela, publicar a imagem de container, e o token OIDC de que a
assinatura sem chave precisa. Nenhum desses jobs faz parte do que um pull request roda.

Nenhum workflow deste repositório usa `pull_request_target`. Esse é o gatilho que rodaria o código de
um fork com o token e os segredos do repositório base, e a ausência dele é o que permite rodar um
pull request de fork sem ler o diff antes.

## Por que empurrar direto em `main` não é uma porta privada

A resposta honesta é que foi uma, por um tempo, e o repositório registra como ela foi fechada.

A checagem de assinatura rodava só em pull request. A árvore empurra direto para `main` e não abre
pull request, então aquele job nunca tinha rodado uma vez sequer, e cinco commits chegaram à
`origin/main` sem nenhuma linha `Signed-off-by`. O comentário do job no `ci.yml` diz exatamente isso,
e o job agora nomeia os dois eventos, push e pull request, de modo que o caminho que o mantenedor
toma é conferido pela mesma coisa que confere o de todo mundo.

Dois mecanismos mantêm assim, em vez de boa intenção. O `make check` não é lista de alvos que alguém
mantém à mão: é a concatenação de alvos de grupo, e uma guarda reprova quando um grupo de que o
portão depende não é invocado por workflow nenhum, então apagar um job da CI não encolhe o portão em
silêncio. E a checagem de assinatura existe uma segunda vez como alvo local, sobre os commits entre
`origin/main` e `HEAD`, que é a janela onde o conserto ainda custa um `git commit --amend -s`.

O que o mantenedor tem de fato é a decisão: o que entra, e quando. Isso é revisão, não atalho por
fora das checagens.

## Se checagem obrigatória for ligada

Esta seção é a que se edita no dia em que a proteção de branch com checagem obrigatória for ligada.
Até lá ela descreve uma consequência, não uma configuração.

O `paths-ignore` pula o workflow inteiro para commit só de documentação, que é o que faz um commit de
licença parar de acordar runners. Mas checagem obrigatória que nunca rodou não é checagem passada:
ela fica pendente para sempre num pull request só de documentação, e o merge é bloqueado por um job
que foi corretamente pulado. O comentário no fim do `ci.yml` registra isso, e o conserto que ele
nomeia é um job pequeno, sempre-rodante, que a proteção exige no lugar dos reais.

Esse job ainda não existe, deliberadamente: ele só faz sentido no dia em que a proteção for ligada, e
criá-lo antes seria um job cuja finalidade inteira é satisfazer uma regra que ninguém escreveu.
Ligar a proteção quer dizer criá-lo e editar esta seção, nessa ordem.
