# Convenções de teste de browser

Este documento é sobre o processo de triagem de um teste de browser ou de um teste que só parece
um, e sobre os desfechos já registrados — não sobre como escrever um teste novo (isso é
`CLAUDE.md`, seção "Protocolo de tarefa", e o padrão de cada arquivo `*_test.go` existente).

## Onde vivem os testes de browser hoje

Um teste de browser (chromedp) mora em qualquer pacote, não só `internal/webtest`/
`internal/portaltest`: `internal/httpapi` tem cinco (task CI-HTTPAPI-BROWSER-GAP, abaixo). Os dois
jobs de browser da CI (`.github/workflows/ci.yml`) dividem entre si uma lista fixa:
`browser-webtest` leva `internal/webtest` inteiro, e `browser-portal` leva `internal/portaltest`
inteiro mais os cinco testes nomeados de `internal/httpapi` via `-run`. É uma lista corrigida à mão
e não descoberta automaticamente, o mesmo formato de risco que a lista de
nav hardcoded e a denylist original do portal-guard já mostraram nesta base: a lista diverge da
realidade assim que alguém adiciona um teste de browser a um pacote que a lista não previa, e o
sintoma é sempre o mesmo, um teste que nunca roda em CI nenhum passando por "verde" por omissão.
Um sexto teste de browser em `internal/httpapi` precisa entrar nesse `-run` à mão; um teste de
browser em um pacote novo (nem httpapi, webtest ou portaltest) não é coberto até alguém adicionar o
pacote à lista. A correção durável para essa classe de problema é uma build tag
(`//go:build browser`) em todo arquivo de teste de browser, com o job rodando `go test -tags
browser ./...` — cobre onde quer que o teste esteja, hoje e no futuro, sem lista para divergir.
Ainda não feita (é uma refatoração de como todo browser test é gated, maior que este fix pontual);
tratada como candidata a task futura, não bundlada aqui.

## Por que este documento existe

Os dois jobs de browser da CI rerodam o que cada um cobre: `browser-webtest` repete
`internal/webtest`, `browser-portal` repete `internal/portaltest` mais os cinco testes de
`internal/httpapi`. Quantas vezes cada um repete está declarado no `ci.yml` e em lugar nenhum além
dele, fora a tentativa extra que a recusa do portão de navegador ganha, descrita adiante. Uma falha transitória se autocura, uma falha real reprova em toda tentativa. Isso protege o
build de um flake genuíno, mas tem um efeito
colateral: dois vermelhos podem sobreviver por semanas sem ninguém nomeá-los, porque conviver com
"a suíte de browser as vezes falha, roda de novo" nunca obriga a dizer qual teste, em qual pacote,
por qual motivo. "Flake pré-existente" não examinado é exatamente a classe de falso verde que a
disciplina de integridade de gate deste repositório existe para eliminar (`CLAUDE.md`, seção
"Verificação por mutação").

## Árvore de decisão

Isolar primeiro, sempre — nunca julgar pela suíte inteira rodando junto:

```
pkill -f peart-browser-profile-; go test -race -run '^TestX$' -count=20 ./pacote/...
```

O padrão é o diretório de perfil que esta suíte cria (`internal/browserprofile`, um `MkdirTemp` com
prefixo `peart-browser-profile-`), e não `-i chrome`, que era o que esta linha dizia. `-i chrome` casa
com qualquer Chromium da máquina: numa triagem de 2026-10-14 ele casava 42 a 46 processos enquanto a
suíte tinha 4 a 9, e 36 dos demais eram o browser embutido do Burp Suite, de pé havia 22 horas durante
um pentest. Seguir a receita ao pé da letra teria matado a sessão do operador no meio do trabalho, para
limpar processos que não eram da suíte. Numa máquina de pentest, o browser que não é seu quase nunca é
descartável.

Uma ressalva do marcador, para não confiar nele além do que ele vale: `browserprofile.New` devolve `""`
se não conseguir criar o diretório, e aí o chromedp usa o padrão dele (`chromedp-runner`), que este
`pkill` não alcança. É o caso raro, e a resposta certa é acrescentar o segundo padrão quando ele
aparecer, nunca alargar para `chrome`.

1. **Falha determinística em isolamento** (falha todas as N vezes, sempre pelo mesmo motivo) —
   não é flake, é teste quebrado. Geralmente uma asserção que não acompanhou uma mudança real de
   contrato (o teste ficou defasado). Destino: consertar o teste.
2. **Falha só sob contenção real de CPU, limpa em isolamento** — timeout falso, não defeito de
   lógica. Reproduza a contenção de propósito (não espere ela aparecer por acaso) antes de aceitar
   essa categoria: uma dezena de laços `yes > /dev/null &` em background eleva a load average o
   bastante para reproduzir de forma confiável o que um runner CI-free-tier saturado faz. Destino:
   higiene de recurso no próprio teste (timeout mais realista, eliminar o artefato que está sendo
   esperado), nunca mudar uma constante de produção para acomodar o ambiente de teste.
3. **Falha intermitente mesmo isolado e limpo** — não-determinismo real. Se `-race` acusar corrida
   em código de produção (não no teste), o bug é de produção, é o mais grave dos três, e é ele que
   se corrige, não o teste.

Nenhuma das três categorias termina em "conviver silenciosamente". Um teste consertado, ou uma
quarentena explícita (`t.Skip` com o motivo escrito, a categoria, e o que destravaria) — nunca as
duas coisas por omissão.

## Quando a triagem não pode começar

Há um quarto estado, e ele não é uma quarta categoria: é a triagem impedida. A árvore classifica pelo
que a rodada vermelha tinha de distinto, e isso exige saber o que ela tinha. Rodada cuja carga,
contenção de disco e processos concorrentes ninguém mediu não cai em categoria alguma.

O erro a evitar é promover o indeterminado à categoria 3. Reproduzir uma contenção depois e não ver a
falha é evidência contra a categoria 2 apenas se a contenção reproduzida for a que havia na rodada
vermelha; quando ela não foi medida, o que resta é ocorrência sem classificação, que é informação
pior e não diagnóstico mais grave.

Para que a próxima ocorrência seja classificável em vez de reabrir a mesma dúvida, a captura na
partida de toda rodada de portão inclui: load average, o processo de maior CPU e o de maior I/O
naquele instante (no macOS vale olhar o `fileproviderd`, que é sincronização de arquivo e mexe
justamente no que um teste de navegador lê do disco), e, no vermelho, a saída inteira do teste em vez
do nome. Precedente datado, sem quarentena e sem convivência silenciosa: a ocorrência fica registrada
com o que se sabe e, nomeadamente, com o que não foi medido.

Duas coisas a olhar antes de chamar uma ocorrência de não caracterizada, porque as duas já custaram
uma classificação errada aqui. A linha do `FAIL` não é a caracterização: o que diz o que aconteceu são
as linhas acima dela, a asserção que reprovou e o que o servidor registrou no mesmo segundo. E a
duração do teste contra o teto separa duas coisas que não se parecem: falha em cima do teto (61,5s
contra 60s, com 2,3s de tempo normal) é espera que nunca resolveu e morreu no prazo, enquanto falha
bem abaixo dele é estado lido e errado. Contenção produz dispersão de durações; teto produz penhasco.

## Espere pelo sinal que você vai afirmar (task MAPPINGS-CARD-WRITE-LANDS-AT-ONCE, 2026-09-17)

Todo teste de browser espera por alguma coisa antes de ler o que afirma. Essa espera tem de ser
sobre o mesmo estado da asserção. Esperar por um sinal vizinho — outro elemento, outra metade da
mesma tela, a resposta de uma requisição anterior — deixa a leitura cair no estado de antes da
mudança sempre que a requisição que a produz perde a corrida. Na máquina livre isso não aparece;
sob `-race -p 1` aparece. O teste passa por intermitente quando é uma asserção olhando para o
lugar errado.

Dois casos medidos no mesmo dia, os dois no cartão de mapeamentos:

- `TestFindingMappingExcludeAndRestoreOverBrowser` esperava o rodapé de excluídos aparecer, que
  vinha da resposta do `PUT`, e lia os chips, que vinham do `GET` seguinte.
- `TestFindingMappingsDropWhenATechniqueIsUnlinked` esperava a contagem de chips de técnica cair
  para um, que é estado de outro componente, e lia os chips de mapeamento, que mudam uma
  requisição depois.

Os dois passavam isolados e reprovavam no portão. A correção foi a mesma nos dois: esperar a
própria lista de chips atingir o conjunto esperado (`waitChipCodes`, em
`finding_mapping_projection_test.go`), com leitura limitada que reprova dizendo o que estava na
tela, em vez de expirar sem nomear nada.

Três perguntas antes de escrever uma espera:

1. Qual estado a asserção lê?
2. Qual requisição produz esse estado?
3. O que estou esperando chega com essa requisição, ou com outra?

Se a resposta da terceira for "com outra", a espera está errada mesmo que o teste esteja verde hoje.

### O mesmo erro do lado do clique (task BROWSER-WAITS-MATCH-ASSERTIONS, 2026-09-18)

Esperar pelo estado certo não basta se o gesto não acontece. `ClickWhenStill` esperava o elemento
manter posição e tamanho por duas amostras e clicava, sem olhar se ele estava habilitado. Um botão
desabilitado é visível e está parado, então a espera era satisfeita de imediato, o navegador engolia o
clique sem erro, e a reprovação aparecia trinta segundos depois no `Poll` seguinte, nomeando um prazo
em vez do gesto que não houve. É a mesma patologia do elemento que se move, por outra porta.

O auxiliar passa a recusar as duas formas, `disabled` e `aria-disabled="true"`, e a esquecer a posição
memorizada enquanto o controle estiver assim, de modo que um controle que habilita ainda precisa ficar
parado por duas amostras antes de receber o clique. Continua sendo estreitamento e nunca asserção
enfraquecida: o que nunca habilita reprova no prazo do contexto, como antes.

O buraco era inalcançável até 17/09, quando duas tarefas passaram a desabilitar afordâncias durante
transições. Toda vez que uma tela ganhar um controle que se desabilita, este é o auxiliar que já
cuida do caso.

### Falha que não diz onde parou (task BROWSER-WAITS-MATCH-ASSERTIONS, 2026-09-18)

Uma sequência longa dentro de um `chromedp.Run` sob um `t.Fatalf` reporta que a corrida inteira
expirou, e nada mais. Quem lê aprende que algo demorou, não qual gesto não aconteceu, e a rodada do
portão que custou vinte minutos entrega um nome de teste sem causa.

`RunSteps` (`steps.go`) roda passos nomeados e reprova dizendo qual parou. Custa uma ida ao navegador
por passo e compra uma falha que aponta. Use em toda sequência com mais de uns poucos gestos: foi o
passo nomeado, e não a leitura de código, que revelou a causa do reset das abas de composição.

### Esperar por uma navegação nunca é `chromedp.Poll` (task HEADER-TITLE-WAITS-FOR-THE-RELOAD, 2026-09-19)

`chromedp.Poll` roda dentro de um contexto de execução do navegador e é destruído junto com ele. Se
o que se espera é justamente uma navegação, o `Poll` morre no instante em que a coisa esperada
acontece, e a falha chega como `Inspected target navigated or closed (-32000)`. Medido: vinte
reprovações em vinte tentativas, na primeira versão do conserto desta task.

Espera por navegação se faz do lado Go, uma pergunta por ida ao navegador, tratando contexto trocado
no meio da pergunta como motivo para perguntar de novo e não como falha. Dois auxiliares já fazem
isso e são o idioma a copiar: `WaitForLocationContaining`, quando a URL muda, e `WaitForDocumentLang`,
quando ela não muda.

### O nó que existe dos dois lados da transição não é espera (mesma task)

Dois testes esperavam `#profile-locale` reaparecer depois que a troca de idioma dispara
`location.reload()`. Aquele select está também no documento que está sendo substituído, já com o
valor que o teste acabou de escolher, então a espera era satisfeita pela página ainda na tela. Com um
marcador no documento antigo, em quatro de seis execuções a espera antiga retornou no meio do
recarregamento: marcador já apagado, `documentElement.lang` ainda no idioma velho, e o próprio select
momentaneamente ausente logo depois de o `WaitVisible` tê-lo encontrado. A navegação emitida nessa
janela é cancelada pelo recarregamento, e é daí que veio o `net::ERR_ABORTED` que reprovou a rodada do
portão de 18/09.

A pergunta que separa uma espera boa de uma inútil é a mesma da seção acima, com uma palavra trocada:
**o que estou esperando já era verdade antes?** Se era, a espera não distingue nada. Aqui o
discriminador é `documentElement.lang`, que só o documento recarregado sabe dizer, e que
`TestHTMLLangFollowsSessionLocaleNotTheStaticShell` prova por conta própria.

### A espera é pelo efeito do gesto, não pelo valor que a asserção lê (task READS-WAIT-FOR-THE-EFFECT, 2026-09-21)

Com o `click-guard`, todo clique acontece. O que sobra é o outro lado: a leitura feita no instante
seguinte ao gesto, ou depois de uma espera sobre um vizinho, lê o estado de antes. Dois casos medidos
no cockpit:

- `aria-current` lido logo depois do clique na linha da técnica. O clique escreve o estado de forma
  síncrona, mas quem pinta o atributo é o render seguinte do Lit. Lido dos dois lados do
  `updateComplete`, numa avaliação só, o atributo vale `"false"` antes e `"true"` depois.
  Essa medição prova que a janela existe **em página**, não que a leitura do lado Go a alcança: veja
  a subseção seguinte.
- A linha do cabeçalho esperava o segmento da metodologia e lia o idioma, que chega por outra
  requisição (`GET /engagements/{id}`). Com essa requisição segurada, a espera antiga está satisfeita e
  o idioma não está na tela.

A espera certa é pelo **efeito** do gesto (o render ter acontecido, a requisição que produz o estado
ter chegado), e não pelo próprio valor que a asserção vai comparar. Esperar pelo valor afirmado faz a
asserção deixar de reprovar: quando o valor errado chega, o teste expira numa espera em vez de dizer
o que leu.

Isto é convenção e não guarda. O `click-guard` funciona porque a regra dele é total (nenhum
`chromedp.Click` direto, sem exceção, verificável por texto). "Nenhuma leitura logo depois de um gesto
sem espera" não é: um `chromedp.Evaluate` que aguarda por dentro satisfaz a regra, e só lendo se sabe.
Uma guarda que exige julgamento vira lista de exceções, e esta suíte não tem lista de exceções.

### Janela em página não é janela alcançável (task READS-AFTER-GESTURES-CLASSIFIED, 2026-09-22)

Existem duas sondas, e elas respondem perguntas diferentes. A sonda **em página** (`el.click()` e a
leitura no mesmo tique, dentro de um `chromedp.Evaluate`) mostra que existe um instante em que o
estado ainda é o de antes. A sonda **com o gesto real** (`ClickWhenStill`, `SendKeys`, `KeyEvent`,
seguido de uma leitura do lado Go) mostra se o teste consegue cair nesse instante. Só a segunda decide
se a leitura precisa de espera.

O motivo é o protocolo. A resposta do CDP a um gesto só volta depois que o evento foi tratado e a pilha
de JS esvaziou, e esvaziar a pilha drena as microtarefas, entre elas o render do Lit agendado pelo
gesto. Quando o Go recebe a resposta, esse render já aconteceu. A task mediu quatro sítios que a sonda
em página classificava como "lê o estado de antes" e que, remedidos com o gesto real, não liam.

A regra que sai disso: **uma leitura depois de um gesto só pode ver o estado de antes quando o efeito
depende de trabalho que roda depois de uma tarefa nova** (requisição de rede, timer,
`requestAnimationFrame`, navegação, ou um `await` sobre qualquer um deles). Render do Lit disparado
direto pelo manipulador do gesto não abre janela alcançável. A prova de que um sítio precisa de espera
continua sendo a do contrato das tasks de leitura: a requisição segurada na rede, ou a leitura com o
gesto real vendo o estado de antes. A sonda em página sozinha não serve de prova.

Esperas escritas antes desta descoberta com base na sonda em página ficam: são inofensivas, e
continuam certas se o efeito um dia passar a depender de uma requisição. O que não pode ficar é o
comentário dizendo que a janela é alcançável.

### O clique que não chega, e a espera que não diz o que viu (tasks CLICK-LANDS-ON-ITS-TARGET e WAITS-GIVE-UP-SAYING-WHAT-THEY-SAW, 2026-09-22)

Duas guardas fecham, por texto, as duas frouxidões que sobraram nesta suíte. Guarda vale aqui porque
as duas regras são totais: nenhum `chromedp.Click` cru, nenhum `WithPollingTimeout`. O que exige
julgamento continua convenção, como as seções acima.

**`ClickWhenStill` confere a chegada.** Esperar o elemento parar de se mexer não garante que o clique
pousou nele. Medido: um botão Cancelar parado e habilitado, atrás de um `<dialog>` modal que a colagem
tinha aberto, recebeu o clique no canvas da gaveta, e o teste passou verde por muito tempo sobre um
gesto que nunca aconteceu. Agora um ouvinte em fase de captura, armado no alvo antes do evento, diz se
o alvo recebeu o clique; quando não recebeu, a falha nomeia quem recebeu no lugar. Chegada pelo
`<label>` de um checkbox conta como chegada, e por isso a verificação é por evento recebido, e não por
teste de acerto no ponto clicado. A primeira rodada com essa verificação revelou quatro testes verdes
sem gesto, todos pela mesma causa.

Nomear quem recebeu não diz por que o alvo não recebeu, e as duas causas pedem conserto em lugares
diferentes: algo cobre o alvo, ou o alvo saiu do ponto depois de a espera olhar para ele. O receptor
sozinho não as separa, e receptor que muda entre execuções do mesmo teste é assinatura da segunda,
lida como a primeira manda procurar sobreposição que não existe. Foi o caso do
`TestImportFindingsForRetestOverBrowser`, que errou o mesmo clique em 30/11 e 01/12 com receptores
diferentes. A recusa agora lê a caixa do alvo no momento da falha ao lado da que a espera de
imobilidade viu por último (ela continua em `window.__peartStillPos`), nomeia as duas, e diz qual das
duas causas é. Reporta e não decide: as duas são a mesma falha, com o mesmo status, porque clique que
não chegou não chegou de um jeito nem do outro.

**Espera nova usa `WaitFor(what, expr)`.** `expr` devolve `{done, seen}`, a pergunta é feita do lado
Go a cada 100 ms, o limite é o do pacote (`waitHelperLimit`), e ao desistir a mensagem diz o que se
esperava e o último `seen`. É o padrão que `waitUntilStill`, `WaitForDocumentLang` e
`WaitForLocationContaining` já seguiam sem nome comum, e ele existe porque uma espera que só sabe
dizer "a função nunca ficou verdadeira" manda o próximo leitor instrumentar a página à mão. Dê a ela o
estado que separa as formas de falhar: o passo de criação de rascunho devolve nove campos, e foi esse
despejo que achou um defeito de produto para o qual ninguém tinha hipótese.

**O que continua fora.** `waitForRows` e `waitChipCodes` devolvem a última leitura à asserção em vez de
reprovarem sozinhos, porque a asserção diz melhor o que queria e o que viu. Os laços limitados escritos
em página e os `Poll` sem prazo continuam existindo, e são convertidos quando um teste dá sinal, nunca
por varredura: trocar dezenas de esperas de uma vez altera o tempo de tudo ao mesmo tempo e destrói a
base de comparação se algo piorar.

**Efeito medido.** Dez rodadas seguidas da suíte de browser sobre `b5d8a68`, com a máquina livre: zero
reprovações e zero travas. As duas medições anteriores, com cinco rodadas cada, tinham 4 vermelhas em
5. Zero em dez não prova taxa zero (o limite superior a 95% fica perto de 26%), mas a ordem de grandeza
mudou, e mudou numa suíte mais exigente do que a que produziu os números antigos.

### Mudar a forma de uma requisição exige procurar quem a intercepta (task LOCK-RELEASED-ON-LEAVE, 2026-09-21)

A liberação da trava ganhou `?only_mine=true`. Dois testes que seguram essa requisição na rede
(`finding_lock_switch_test.go`) casavam por um `URLPattern` terminado em `.../lock`; com a query nova
o padrão deixou de casar, a requisição nunca foi pausada, e os dois reprovaram com `the page never made
the reads this test holds: 0 held, want 1`. Nenhum `check-fast` pegaria isso, porque a suíte de
navegador fica fora dele; foi a rodada completa.

Antes do commit que muda caminho, parâmetro ou método de uma requisição do front-end, procure na suíte
os padrões sobre aquela URL (`grep -rn "URLPattern" internal/webtest | grep <trecho do caminho>`) e
rode isolados os testes que os usam. Custa um minuto; esperar a rodada completa achar custa vinte.

### Tag de elemento customizado prova documento parseado, nunca módulo rodado (task THE-SECOND-RESUME-VISIT-WAITS-TOO, 2026-11-30)

`chromedp.WaitVisible("peart-alguma-coisa")` casa no instante em que o parser do navegador constrói
aquele nó. Numa página cuja marcação estática já traz a tag (invariante 16, página estática por rota,
sem dado dentro), isso acontece antes de qualquer módulo rodar: 8ms, medido no relatório de ação do
`browserrun.Run` na ocorrência de 29/10 citada abaixo.

O que decide se essa espera serve é o que o passo seguinte precisa:

- Só da navegação em si, ler `chromedp.Location` ou o estado de visitado de um link. Aí a tag basta, e
  é o idioma da maioria dos sítios desta suíte que a usam.
- De algo que os módulos da página escrevem, buscam ou renderizam. Aí a tag não basta, e a espera é
  pelo efeito, como manda a seção acima.

No segundo caso a tag continua útil na frente da espera pelo efeito, por outra razão: a avaliação do
efeito roda no documento que estiver corrente, e um módulo como o `web/js/nav-state.js` responde em
toda página desta superfície, então sozinha ela poderia estar lendo a página que está sendo deixada. A
tag é o que fixa a leitura no documento de destino (seção "Antes de avaliar, pergunte em qual documento
isto vai rodar", adiante).

O defeito nessa forma custou três reprovações do portão ao mesmo teste,
`TestPainelResumeCardShrinksBesideActionsColumnOverBrowser`, em 05/10, 14/10 e 29/10, e nenhuma foi
diagnosticada na hora, porque a reprovação nomeia a tarja de retomada que não apareceu e não a visita
que não foi anotada. A de 29/10 é a que mede a janela, por já rodar sob `browserrun.Run`: `action 5 of
7 (*chromedp.Selector) failed after 59.04s; completed before it: (...) 3 *chromedp.Selector 8ms, 4
chromedp.ActionFunc 167ms`. A ação 3 é a espera pela tag, satisfeita em 8ms sobre marcação estática; a
ação 5 é a tarja, que nunca chegou porque a visita nunca foi gravada.

Quais tags estão em marcação estática é fato datado, e por isso entra o comando junto do resultado.
Primeiro as esperas cujo seletor é só uma tag de elemento customizado:

```
grep -rnoE 'chromedp\.Wait(Visible|Ready)\((`|")peart-[a-z-]+(`|")' internal/webtest internal/portaltest internal/httpapi
```

Depois cada tag contra a marcação das páginas, as duas árvores na mesma passada:

```
for tag in $(grep -rhoE 'chromedp\.Wait(Visible|Ready)\((`|")peart-[a-z-]+(`|")' internal/webtest internal/portaltest internal/httpapi \
  | grep -oE 'peart-[a-z-]+' | sort -u); do \
  printf '%-32s%s\n' "$tag" "$(grep -l "<$tag" web/*.html web/portal/*.html 2>/dev/null | tr '\n' ' ')"; done
```

O padrão do segundo comando é o mesmo do primeiro, com a aspa de fechamento inclusive, e isso não é
zelo: tirá-la passa a casar seletor composto, e a lista sai com dezessete tags em vez de dez, cinco
delas estáticas e nenhuma em risco. Seletor que alcança dentro do elemento, do tipo
`peart-client-list table tr`, só fica verdadeiro depois que o módulo renderizou, então ele já é espera
por efeito de módulo e nunca a forma que esta seção descreve. A primeira versão deste comando perdeu a
aspa e foi pega rodando o que estava escrito, que é a única forma de pegar.

Em 30/11/2026, sobre esta árvore: **24 esperas, dez tags distintas, cinco em marcação estática.** Na
superfície interna, `peart-findings-list` (`web/findings.html`) e `peart-engagement-dashboard`
(`web/engagement.html`); no portal, `peart-engagement-list` (`web/portal/index.html`),
`peart-engagement-detail` (`web/portal/engagement.html`) e `peart-finding-detail`
(`web/portal/finding.html`). As outras cinco tags são renderizadas por um módulo pai, então esperar
por elas já é esperar por efeito de módulo.

**O par é suíte com árvore de páginas, nunca tag com tag.** `internal/webtest` e `internal/httpapi`
contra `web/*.html`, `internal/portaltest` contra `web/portal/*.html`. As duas superfícies têm um
elemento de nome `peart-engagement-detail`, e ele é estático só no portal: no lado interno quem o
renderiza é um módulo pai. Casar pelo nome da tag faz o `engagement_image_test.go:96` parecer um sítio
de risco, e ele não é. O inverso custou mais: a medição que abriu esta task rodou a primeira busca
sobre as três suítes e a segunda só sobre `web/*.html`, e com isso os cinco sítios do portal entraram
no censo classificados como "renderizado por módulo pai", que é o veredito oposto ao verdadeiro.

Dos dez sítios que hoje esperam por uma das cinco tags estáticas na superfície dela, um é o ajudante
compartilhado `visitEngagementUntilRemembered` (`engagement_panel_resume_test.go`), que espera pelo
efeito e serve as duas visitas daquele arquivo. Os outros nove ficam como estão, em três classes:

- Quatro são seguidos de `chromedp.Location`, e ali a tag é o sinal de navegação, que é tudo de que a
  asserção sobre a URL precisa: `finding_test.go:847`, `portaltest/browser_test.go:122` e as duas de
  `portaltest/notifications_test.go`.
- Três são redundantes e inócuos, porque um `WaitForLocationContaining` logo acima já provou a
  navegação: `engagement_lead_test.go:90`, `nav_test.go:135` e `link_consistency_test.go:151`. Este
  último afirma cor de link visitado, que é estado do navegador e não de módulo.
- Duas são as esperas de redirecionamento dos ajudantes de login do portal (`portaltest/session.go`),
  e os chamadores delas alcançam o resto por ajudante que faz polling por conta própria, do tipo
  `ClickWhenStill`, que fecha a janela sozinho.

Trocar a tag por `WaitForLocationContaining` nos quatro da primeira classe é ganho de precisão e não
correção, e por isso não foi feito aqui.

Não há guarda para isto, e a medição acima é o motivo. Dos sítios sobre tag estática, a grande maioria
está correta justamente na forma que uma guarda sobre o texto reprovaria, e a propriedade que de fato
discrimina, o passo seguinte precisa dos módulos da página, não é decidível por varredura. Regra
escrita mais o comando de censo custam nada e respondem a pergunta em segundos; guarda que obriga a
mexer em nove sítios certos para pegar um errado perde a autoridade na primeira exceção.

### Quando a resposta não muda o estado afirmado, a requisição é o sinal certo (task THE-LAST-FOUR-CARD-READS-WAIT, 2026-11-30)

Tudo acima empurra a espera para longe da requisição e para cima do estado, porque o render vem
depois da resposta e esperar a resposta deixa a leitura cair um quadro antes do que ela afirma. Há um
caso em que isso se inverte, e ele é o que a terceira pergunta desta seção resolve pelo outro lado.

O caso é a asserção sobre a **ausência** de algo. O cartão de mapeamentos de um achado sem técnica
tem de mostrar a frase de vazio, e o cartão também está vazio enquanto a classificação daquele achado
não voltou, porque a troca de achado limpa as entradas. As duas situações desenham o mesmo nó.
Nenhuma espera sobre o DOM distingue "vazio porque este achado não tem" de "vazio porque a troca
limpou e a resposta não voltou", e espera que a segunda situação satisfaz não é espera nenhuma: está
satisfeita antes de o gesto produzir efeito.

O único sinal que decide é a requisição daquele achado ter terminado, porque é a resposta que
transforma "ainda não sei" em "este achado não tem". A forma está no
`TestFindingMappingsCardIsEmptyForAFindingWithNoTechnique`:
`requests.waitGetsFinished("/findings/"+id+"/mappings", 1)` seguido de `nextPaint()`. Os dois quadros
continuam ali porque a resposta agenda um render, e ler antes dele seria ler o DOM de antes da
resposta, que só por coincidência tem a mesma aparência.

A terceira pergunta, reformulada: quando o estado afirmado **muda** com a requisição, esperar por ela
está errado, porque o render vem depois dela, e a espera é pelo estado (nesta família,
`waitMappingChipsDrawn`); quando o estado afirmado **não muda** com a requisição, esperar por ela é a
única coisa certa, porque o DOM não carrega borda nenhuma para esperar.

Isto vale para a ausência e nada mais. Não é licença para voltar a temporizar por requisição as
leituras que têm borda própria: foi essa forma, com estes mesmos dois quadros, que reprovou o portão
em 27/11 na leitura dos chips, e o que separa os dois casos é só se a resposta muda o que a asserção
lê. O teste prático é perguntar se existe um estado de tela que só a resposta pode produzir. Se
existe, espere por ele; a requisição fica para quando não existe.

## Em componente Lit, estado e tela são momentos diferentes

Atribuir uma propriedade reativa não atualiza o DOM na mesma hora: o Lit agenda a atualização, e ela
acontece depois. Então ler o estado do componente e concluir alguma coisa sobre o que já dá para
clicar é ler o relógio errado.

Isso custou duas triagens nesta árvore. Numa delas, a suspeita era corrida entre a busca de clientes e
a abertura da caixa de criação; a instrumentação leu `_clientId` no componente, achou definido em vinte
de vinte, e a corrida foi declarada inexistente. `_clients` e `_clientId` são atribuídos no mesmo
tick, e o que estava atrasado era o DOM. O conserto certo foi revertido por causa dessa leitura, e a
intermitência continuou.

Regra: toda pergunta da forma "isto já pode ser clicado, submetido, focado" se responde **no DOM**, e
não no estado do componente. O que o estado responde é outra pergunta, "o dado já chegou", e as duas
só coincidem depois que a atualização agendada rodou.

## Antes de avaliar, pergunte em qual documento isto vai rodar

Uma avaliação roda dentro de um documento, e o documento pode deixar de existir no meio dela.
Quando isso acontece, o que volta não é uma asserção falsa: é o contexto de execução sumindo, e a
falha aparece longe da causa.

A pergunta que previne é estreita e vale antes de qualquer `Evaluate`, `WaitFor` ou leitura de
DOM: **em qual documento isto vai rodar?** Ela só tem resposta conhecida quando a página navegada
é terminal para aquele estado de sessão. A raiz do portal com sessão é terminal; sem sessão ela
não é uma página, é uma página a caminho de `/login.html`, e qualquer pergunta feita ali está
sendo feita a dois documentos diferentes, dependendo do relógio.

Medido em 30/09/2026, `TestEvidenceRenditionRequiresSession`: navegando para a raiz sem sessão, 14
de 30 avaliações rodaram num documento que já tinha sido substituído, e o teste reprovava cerca de
duas vezes em seis rodadas isoladas; navegando para `/login.html`, que é terminal para o visitante
anônimo, 30 de 30 rodaram no documento certo.

**Esperar o redirecionamento terminar também consertaria, e é a saída errada.** O teste passaria a
esperar por um comportamento que não é o assunto dele, e quem lesse depois entenderia que o
redirecionamento importava ali. Navegar para uma página que não se move é mais barato e diz a
verdade. A exceção é o teste cujo assunto **é** o redirecionamento: esse espera por ele
explicitamente, antes de perguntar qualquer coisa.

É a mesma família da seção acima sobre estado e DOM. Lá o que estava atrasado era a tela em
relação ao estado; aqui o que muda é o documento inteiro. Nos dois casos o erro é perguntar cedo
demais a quem ainda não é a resposta.

Um portão verde não diz nada sobre esta classe de defeito: o portão anterior a esta medição ficou
verde oito vezes seguidas com o defeito presente. O que sustenta um conserto aqui é a tabela dos
dois braços, nunca a linha final do `check`.

## Desfechos registrados (task TRIAGE-BROWSER-FLAKES, 2026-09-08)

Dois vermelhos observados numa baseline limpa durante o trabalho da task NOTIFICATIONS-2, nenhum
causado por ela. Nenhum dos dois era, na verdade, um teste de `internal/webtest`/
`internal/portaltest`: ambos viviam fora da suíte que o job `browser` isolava, o que por si só já é
parte do porquê sobreviveram sem nome; o comentário daquele job falava de "runner faminto perde o
deadline de 20s", mas nenhum dos dois mede esse deadline específico.

O job `browser` nomeado nesta seção é o arranjo de setembro de 2026. A task
THE-RETRY-FITS-IN-THE-JOB-THAT-HOLDS-IT o dividiu em `browser-webtest` e `browser-portal`, cada um
com o seu número de tentativas declarado no `ci.yml`; o que se lê abaixo continua valendo como
história daquele dia.

### `TestRunServeAnswersHealthzThenShutsDownCleanly` (`cmd/peart-portal`)

**Categoria 2** — falso timeout sob contenção, não teste quebrado.

Isolado (`-count=30`, Chrome nem entra nessa: este teste não usa browser, é HTTP puro), 30/30
passou, nunca falhou. Sob contenção real reproduzida de propósito (22 laços `yes` em background,
load average acima de 14), falhou 4 de 10 execuções com `serve: shutdown: context deadline
exceeded` — o `http.Client` de teste mantinha a conexão viva (keep-alive) entre requisições, e
`server.Shutdown` (que aguarda essa conexão ficar ociosa antes de fechar) ocasionalmente não
conseguia terminar dentro dos 5s de `shutdownTimeout` sob CPU saturada.

Esta é a mesma causa, byte a byte, que o commit `9799a5e` ("cmd/peart: disable keep-alive in
TestRunServeAnswersHealthzThenShutsDownCleanly") já tinha diagnosticado e corrigido — só que na
cópia gêmea deste teste, `cmd/peart/serve_test.go` (a superfície interna). A cópia do portal,
`cmd/peart-portal/serve_test.go`, nunca recebeu o mesmo ajuste. Fix: `DisableKeepAlives: true` no
`http.Transport` do cliente de teste, timeout elevado de 1s para 10s — exatamente o que o commit
original já fez, agora espelhado na cópia que ficou de fora.

Verificado: sob a mesma contenção reproduzida (load average bem mais alta na segunda rodada, acima
de 200), 20/20 execuções passaram depois do fix, contra 4/10 falhas antes dele.

### `TestAPIClientHandlesCSRFPaginationAndProblemJSON` (`internal/httpapi`)

**Categoria 1** — teste quebrado, não flake, apesar de usar um browser real (chromedp) e por isso
"parecer" um flake de browser à primeira vista.

Isolado (`-count=15`, Chrome limpo entre execuções), 15/15 falhou, sempre da mesma forma, sempre no
timeout total de 20s — o sinal claro de que não é timing, é lógica. Instrumentando a página com
captura de console/rede (`chromedp.ListenTarget`), a causa apareceu direto: toda chamada de rede
completava (paginação, criação, e a atualização que deveria falhar com 422), mas em seguida uma
excepção não-capturada ("Uncaught (in promise)") impedia `window.__result` de ser atribuído, o que
o teste então esperava por 20s até desistir.

Causa raiz: o fixture JS deste teste chamava `listClients()` diretamente (bypassando
`collectAllPages`) e lia `page1.value.map(...)`, assumindo que cada página do gerador ainda era um
array simples. O commit `3468737` ("web/js: surface hasMore from paginate instead of guessing it
optimistically") mudou `paginate()` para produzir `{items, hasMore}` por página — e atualizou
`collectAllPages` e as ~18 chamadas que passam por ele, mas este fixture não passa por
`collectAllPages`, e ficou de fora da contagem daquele commit. `page1.value.map` lançava
`TypeError` desde aquele commit, todas as vezes, porque `page1.value` virou um objeto
`{items, hasMore}`, não mais um array.

Fix: o fixture agora lê `page1.value.items`/`page2.value.items`, e o teste passou a afirmar também
`hasMore` (`true` na primeira página, `false` na segunda) — o próprio sinal que aquele commit
introduziu, e que este teste não verificava antes.

Verificado: 20/20 execuções isoladas limpas depois do fix (antes: 15/15 falhas, sempre nos ~20s do
timeout total). Sob a mesma contenção reproduzida do outro teste (load average entre 14 e 41),
15/15 execuções continuaram passando, em cerca de 1s cada — nenhuma sensibilidade a contenção uma
vez corrigida a causa real.

### `TestEvidenceHeadingTogglesTheSectionOnEachHost` (`internal/webtest`, 2026-10-02)

**Categoria 1**, teste cuja espera não corresponde à asserção. Classificação corrigida em 2026-10-05:
a primeira leitura chamou a ocorrência de não caracterizada, e ela estava caracterizada no próprio
log, doze linhas acima do `FAIL`.

Não foi timeout. Reprovou em 2,59s no subteste `finding_drawer`, com asserção própria:
`evidence_heading_disclosure_test.go:157: after clicking the heading aria-expanded=true with 0 items
listed, want true with the one attached`. O subteste `findings_screen_pane` passou no mesmo momento.

O mecanismo está na sequência do teste: espera por `headingExpandedWithin("true")` com `awaitPromise`
e logo depois lê `evidenceSectionExpr` sem espera nenhuma. A espera é pelo atributo `aria-expanded`;
a asserção é sobre a contagem de itens. Dois sinais diferentes, e quando o item renderiza um
microtask depois do atributo virar, a leitura chega antes e vê zero. É a primeira seção deste
documento, e por isso aparece uma vez em 89 rodadas: o tempo quase sempre cai do outro lado, o que
também explica por que trinta rodadas dirigidas não reproduziram.

Os dois `ERROR internal error ... context canceled` no mesmo segundo são consistentes com a
requisição ainda em voo, mas não acusam nada por si: `context canceled` de requisição cancelada pela
página aparece em 96 logs de portão, é ruído ambiente.

Destino: consertar a espera para ser pelo sinal que a asserção lê. Não é quarentena e não é
não-determinismo de produção.

### A família de teto (seção única)

**A família é definida pelo mecanismo, não pela duração: uma espera que não termina enquanto o resto
da rodada corre no tempo normal.** O teste reprova por prazo estourado, o tempo nominal dele é de
poucos segundos, e os demais testes de browser da mesma rodada não ficaram mais lentos. Isso diz que
uma espera não resolveu, não que o ambiente estava devagar.

A definição era por duração, entre 60 e 70 segundos, e isso parou de servir em 16/10/2026, por obra
da nossa própria instrumentação. **São duas assinaturas de duração hoje, e as duas são a mesma
família:**

- **cerca de 60 a 70 segundos**, onde a espera é crua e quem corta é o `BrowserTestTimeout` de 60s;
- **cerca de `waitHelperLimit` mais o tempo nominal**, uns 25 a 30 segundos, onde a espera passou por
  `WaitFor` ou por `PressKeyUntil`, que desistem em 20s e muito antes do teto.

Definir por duração fazia a segunda assinatura entrar como caso novo, ou não entrar. Definir por
mecanismo é o que faz o próximo nome entrar pela porta certa mesmo com duração diferente.

Esta seção substitui as entradas por nome que existiam aqui (`TestNewAssetFormDoesNotHideFindingForm`
e `TestPainelResumeCardShrinksBesideActionsColumn`). Cada uma concluía "sem categoria fechada",
exigia manutenção a cada ocorrência nova e ficou desatualizada duas vezes. Toda medição datada delas
está preservada abaixo; o que saiu foi a estrutura por nome.

#### O censo é um retrato datado, e se refaz com um comando

Em 15/10/2026, sobre 151 logs de portão: **22 ocorrências, 15 nomes distintos, em 13 logs**. Não
mantenha esta contagem à mão, refaça:

```
grep -hE '^[[:space:]]*--- FAIL: ' "$CHECK_LOG_DIR"/*.log | sed -E 's/.*--- FAIL: ([^ ]+) \(([0-9.]+)s\)/\2 \1/' | awk '$1 >= 60 && $1 <= 70 {print $2}' | grep -v / | sort | uniq -c | sort -rn
```

O `grep -v /` descarta subteste, que este censo conta junto com o pai. Sem ele a mesma varredura
devolve 24 ocorrências e 17 nomes, porque dois subtestes de
`TestFindingsCardImportEntryPointGatedByRoleOverBrowser` aparecem em separado.

**O comando alcança uma das duas assinaturas, a de 60 a 70 segundos, e é por isso que ele filtra essa
faixa.** A segunda assinatura, a de uns 25 a 30 segundos, não é separável por duração: aquela faixa é
povoada por teste que simplesmente demora, e alargar o filtro até lá devolveria ruído em vez de
família. Para alcançá-la, procure pela mensagem do helper em vez do tempo, que é o que distingue a
espera que desistiu de um teste lento:

```
grep -hE 'gave up after|the effect never came within' "$CHECK_LOG_DIR"/*.log
```

Quem for refazer o censo inteiro soma as duas buscas. A primeira dá contagem por nome, a segunda dá a
ocorrência com o estado que ela viu, que é mais do que uma contagem.

No retrato de 15/10 um nome aparece quatro vezes
(`TestNewAssetFormDoesNotHideFindingFormOverBrowser`), quatro aparecem duas vezes
(`TestPainelResumeCardShrinksBesideActionsColumnOverBrowser`,
`TestFindingsCardImportEntryPointGatedByRoleOverBrowser`,
`TestFindingPublishUnchangedSecondTimeReportsNoNewRevision`,
`TestEvidenceThumbnailShowsInlineOverBrowser`) e dez aparecem uma só.
`TestNewAssetNameFieldOpensAssetFormOverBrowser` é um desses dez, com uma ocorrência em 06/10/2026 a
62,01s, e nunca teve entrada própria aqui: ele é o nome que faltava, não um nome novo, porque o censo
já o contava e só a prosa o ignorava.

#### O que já foi medido e descartado

**Três hipóteses mortas por taxa de base** (15/10/2026, sobre 150 logs). Testadas contra a população
inteira; não as reabra sem dado novo.

*A rodada estava lenta: não.* Nos 9 logs com falha de teto e pelo menos 50 testes de browser, os
demais testes de browser da mesma rodada rodaram no tempo normal: mediana das medianas 2,63s contra
2,54s nos 120 logs sem falha de teto, e p95 de 4,22s contra 4,13s. O teste de browser mais lento que
já passou em qualquer um dos 150 logs levou 14,61s: não existe população entre 15s e 60s, que é o que
um teto mais alto resgataria.

*É o `chromedp.Poll` com intervalo de quadro: não.* Cinco dos 15 nomes da família contêm um
`chromedp.Poll` no corpo (33,3%), contra 152 de 474 testes de browser no total (32,1%). Sem
enriquecimento nenhum.

*São os testes mais lentos, que estão mais perto do teto: não.* Entre testes de browser, a família
ocupa do percentil 6 ao 99 de duração nominal, com mediana 2,74s contra 2,54s do universo, e 427
testes de browser mais lentos que o mais rápido da família nunca estouraram o teto, quatro deles
entre 12s e 14,6s.

*O browser estava vivo.* `NewWatcher` roda antes das ações do teste e executa um `log.Enable()` mais
`runtime.Enable()`, ida e volta real que falharia o teste nomeando o que o browser disse. Nenhuma das
ocorrências falhou ali.

**A causalidade por commit, descartada por medição** (`TestNewAssetFormDoesNotHideFindingForm`). Duas
ocorrências, `1cb4c74` em 30/09 às 61,56s e `4b96dfa` em 05/10 às 61,50s, as duas na mesma linha
(`finding_create_test.go:183`) com `chromedp.Run: context deadline exceeded` contra o teto de 60s, e
tempo normal de 2,3s; a segunda rodada de portão no mesmo commit passou em 2,32s. A segunda ocorrência
caiu num commit que acrescentou um controle ao cabeçalho do painel que esse teste exercita, com o
botão renderizando no viewport padrão da suíte (1280px, acima do breakpoint), então o layout não
descartava a suspeita. O que descartou foi a primeira ocorrência, cinco dias antes daquela mudança, na
mesma linha com o mesmo erro e a mesma duração, mais 24 rodadas dirigidas sob carga deliberada, 12 com
e 12 sem a mudança, sem uma única reprodução em nenhum dos dois braços.

**A contenção reproduz, para um nome e não para o outro** (14/10/2026). Para
`TestNewAssetFormDoesNotHideFindingForm`, vinte rodadas dirigidas com carga deliberada de doze laços
`yes` reproduziram **5 de 20**, todas por volta de 62s na mesma linha com o mesmo erro, contra **0 de
20** sem carga, com load average de 11,9 no início do braço com carga. Isso corrigiu a afirmação
anterior de que a contenção tinha sido reproduzida sem nenhuma falha, que vale para as 24 rodadas de
setembro e outubro e não vale em geral. Para
`TestPainelResumeCardShrinksBesideActionsColumnOverBrowser`, no mesmo dia, vinte rodadas sob carga de
46 a 81 de load average não reproduziram nada, **0 de 20**: carga sete vezes maior que a de 11,9 sob a
qual o primeiro reproduziu. Isso separa os dois nomes em vez de uni-los, com a ressalva de que as duas
medições não tiveram carga equalizada, então a comparação entre nomes é mais fraca que cada um contra
si mesmo.

**O que cercou o segundo nome** (`TestPainelResumeCardShrinksBesideActionsColumn`, 05/10). Uma
ocorrência em cima de `769030a`, às 61,56s em `engagement_panel_resume_test.go:163`; a segunda rodada
do portão no mesmo commit passou em 2,27s. 115 logs de portão no histórico de então, com 95 PASS deste
teste e um único FAIL, o daquela rodada; dez rodadas isoladas verdes, 10,3s somados; vinte rodadas sob
carga deliberada de oito laços `yes` verdes, 26,8s somados, com a média de um minuto chegando a 26,68;
e nenhuma sobreposição com o commit, que toca a rota de conteúdo de evidência e uma linha de
`storeErrorProblem`, enquanto o arquivo do teste não menciona evidência.

**A forma da população** (06/10/2026, sobre 126 logs, quando o censo dava 19 ocorrências e 14 nomes).
As 19 estavam em 10 logs de 126, e três desses logs concentravam 12 delas, com cinco, quatro e três
cada. Dentro de um mesmo log as ocorrências ficam espalhadas pela rodada inteira, não vizinhas: no log
de cinco, entre as linhas 1879 e 4692. Os três logs concentradores são de 18 e 19 de setembro, e dois
deles são rodadas nomeadas de experimento (`baseline-webtest`, `after-webtest`), com condição própria;
fora desses três sobravam sete ocorrências isoladas, uma por log, espalhadas por semanas. Daí três
consequências que seguem valendo: a unidade de investigação é a rodada e não o teste, porque com
tantos nomes em arquivos diferentes perseguir setup compartilhado é caçar coincidência; as ocorrências
espalhadas dentro da rodada afastam a explicação de janela ruim de poucos segundos; e as duas
populações, as rodadas de experimento de setembro e as ocorrências isoladas recentes, podem não ser o
mesmo fenômeno.

#### O gesto, a primeira propriedade que enriquece de verdade

Medido em 15/10/2026 e reconferido em 16/10. Exatamente **2 testes de browser despacham um
`KeyboardEvent("keydown")` com `key: "Enter"` e sem modificador** por `chromedp.Evaluate`, e os
**dois** estão na família: `TestNewAssetFormDoesNotHideFindingFormOverBrowser` e
`TestNewAssetNameFieldOpensAssetFormOverBrowser`. O universo são 485 testes de browser (421 em
`internal/webtest` e 64 em `internal/portaltest`, por `grep -rhcE '^func Test'`).

A definição precisa importa, porque uma varredura só por `KeyboardEvent` devolve mais. Outros **três**
testes despacham `keydown` com `key: "Enter"` **e um modificador** (`ctrlKey` ou `metaKey`), pelo
helper `dispatchModifierEnter` de `internal/webtest/finding_keyboard_save_test.go`:
`TestFindingEditorCtrlEnterSavesOverBrowser`, `TestFindingEditorCmdEnterSavesOverBrowser` e
`TestCreateFindingCtrlEnterFromTextareaOverBrowser`. **Nenhum dos três está na família.** O
enriquecimento é do Enter sem modificador, que abre um painel, e não do Enter com modificador, que
dispara um save; quem refizer a contagem sem essa distinção acha cinco e conclui que este parágrafo
está errado.

A ressalva de tamanho: isso responde por **5 das 22 ocorrências** (quatro do primeiro nome, uma do
segundo) e por 2 dos 15 nomes. Não explica a família inteira, explica o nome mais repetido, e é a
subpopulação mais bem caracterizada que existe aqui.

#### A ação em voo, medida em 15/10/2026

Com `browserrun.Run` instalado (task THE-ACTION-IN-FLIGHT-NAMES-ITSELF-AT-THE-DEADLINE), vinte rodadas
dirigidas de `TestNewAssetFormDoesNotHideFindingFormOverBrowser` sob carga deliberada (load average
19,56) reproduziram **6 de 20**, todas entre 63s e 67s, e todas nomeando a mesma coisa:

```
action 8 of 14 (*chromedp.Selector) failed after 58.81s; completed before it (1 earlier omitted):
2 chromedp.ActionFunc 191ms, 3 chromedp.ActionFunc 99ms, 4 *chromedp.Selector 45ms,
5 chromedp.ActionFunc 2ms, 6 chromedp.ActionFunc 1ms, 7 chromedp.ActionFunc 2ms:
context deadline exceeded
```

Sempre a ação 8, sempre entre 58,81s e 58,97s em voo, com as sete anteriores somando cerca de 300ms.
**Não é lentidão distribuída, é uma espera parada.** A ação 8 era o
`chromedp.WaitVisible(".peart-finding-inline-asset #asset-name")`, logo depois do `Evaluate` que
despacha o Enter sintético.

#### O estado, medido em 16/10/2026, e a hipótese que sobrou

Vinte rodadas dirigidas do mesmo nome sob carga deliberada, que subiu de 26,68 aos dois minutos para
166,42 ao fim das corridas (não foi carga estável, e por isso a taxa não se compara à do braço
anterior). **4 de 20**, todas em cerca de 27s, que é a segunda assinatura de duração acima, e as
quatro com o `seen` byte a byte idêntico:

```
{"panelPresent":false,"fieldPresent":false,"fieldVisible":false,"typedFieldPresent":true,
 "typedValue":"files.example.com","componentPresent":true,"showAssetForm":false,
 "assetName":"files.example.com"}
```

Isso fecha duas das três hipóteses. A hipótese 3 morre porque `typedValue` e `assetName` trazem os
dois o nome digitado: o gesto não foi despachado contra estado vazio. A hipótese 2 morre porque
`panelPresent` ficou falso pelos 20 segundos inteiros: não é o painel chegando e o campo demorando. A
hipótese 1 fica, e pelo caminho positivo: o componente montado, o `_assetName` preenchido, a guarda do
handler teria passado, e `_showAssetForm` nunca escrito. **O `keydown` sintético não produziu efeito.**
O `Watcher` não tinha nada a dizer nas quatro, o que exclui exceção e violação de CSP.

Desde a task THE-KEYBOARD-GESTURE-VERIFIES-ITS-OWN-EFFECT o gesto desses dois testes passa por
`PressKeyUntil`, que espera o efeito e redespacha enquanto espera. Ele não decide entre os dois
mecanismos que sobraram, e sim faz a próxima ocorrência decidir: o erro dele diz quantos despachos
houve e quantos chegaram ao elemento. Despacho que chega e não produz efeito acusa o produto; despacho
que não chega acusa o arnês mirando um elemento que não é o vivo. Repetição que resolva fica visível
num `t.Logf`, porque a crença de que só a sequência sintética perde a corrida é argumento e não
medição.

#### O despejo que separa as três hipóteses que sobraram

Saber qual espera parou deixou três explicações empatadas, e elas pedem estados diferentes da página:
o Enter não produziu efeito nenhum; o efeito saiu e o campo esperado veio depois; ou o campo nunca
recebeu o nome, e o gesto foi despachado contra um estado que o handler recusa (ele lê
`this._assetName`, escrito pelo handler de `input`, e não o valor do campo).

Desde a task THE-GESTURE-SAYS-WHAT-IT-LEFT-BEHIND, a espera dos dois testes é um `WaitFor` cujo `seen`
carrega, de uma vez: presença do painel, presença e visibilidade do campo que a asserção lê, presença
e `.value` de `#finding-new-asset-name`, presença do componente, e `_showAssetForm` e `_assetName`
lidos dele. Campo ausente nunca vira string vazia: cada valor anulável tem o próprio booleano de
presença ao lado, porque `_assetName` vazio é um estado real e interessante, e confundi-lo com
componente ausente apagaria justamente a diferença que se quer medir. Os dois testes também passaram a
despejar `watcher.Violations()` junto do erro, que antes era descartado no `t.Fatalf`.

Os dois estados que as mutações dirigidas produziram, e que mostram o instrumento separando:

```
handler do Enter neutralizado:  {"panelPresent":false,"fieldPresent":false,...,"showAssetForm":false,"assetName":"files.example.com"}
painel sem o campo #asset-name: {"panelPresent":true,"fieldPresent":false,...,"showAssetForm":true,"assetName":"files.example.com"}
```

## O buraco que deixou o teste quebrado invisível (task CI-HTTPAPI-BROWSER-GAP, 2026-09-08)

Consertar `TestAPIClientHandlesCSRFPaginationAndProblemJSON` (acima) resolveu o sintoma, não a
causa de ele ter ficado 15/15 quebrado sem nunca reprovar a CI. A causa: `internal/httpapi` tem
cinco testes de browser próprios (`apiclient_test.go`, `componentspage_test.go`,
`webui_test.go` — `TestAPIClientHandlesCSRFPaginationAndProblemJSON`,
`TestComponentsPageHasNoCSPViolations`, `TestComponentsPageSeverityAndListStates`,
`TestWebUIShellHasNoCSPViolations`, `TestBaseElementRendersLightDOM`), todos gated por
`testing.Short()` do mesmo jeito que webtest/portaltest. Mas o job `go` roda `make test-short`
(pula os cinco pela flag) e o job `browser` só rodava `internal/webtest`/`internal/portaltest`
(nunca alcançava httpapi). Nenhum job nenhum executava esses cinco testes — só um `make test`
completo local, cinto-e-suspensório ocasional, os alcançava. É exatamente esse buraco que deixou o
teste de paginação quebrado passar por verde durante todo o tempo em que esteve quebrado.

Fix: o job `browser` ganhou uma segunda invocação de `go test`, própria, rodando depois da
primeira (nunca em paralelo — dois Chrome disputando os poucos núcleos do runner seria pior que o
que a serialização com `-p 1` já evita para webtest/portaltest), com `-run` nomeando os cinco
testes explicitamente em vez de `./internal/httpapi/...` inteiro — esse pacote também tem uma
suíte grande de unidade e integração, já coberta pelo `go` job via test-short, e rodá-la de novo
aqui seria puro custo duplicado (medido: ~78s a mais por rodada, a maior parte redundante) sem
nenhum teste de browser a mais coberto por isso. A lógica de nomear a falha (seção acima) continua
valendo para os dois `go test` da etapa: um `rc` combinado garante que uma falha em qualquer um dos
dois reprova a tentativa.

Prova de que o buraco fechou: `TestBaseElementRendersLightDOM` teve sua asserção deliberadamente
invertida (`if !result.HasShadowRoot` em vez de `if result.HasShadowRoot`), e o comando exato do
job `browser` (com o `internal/webtest`/`internal/portaltest` real trocado por uma invocação real
de `go test` sem nenhum teste correspondente, só para não depender da suíte grande e ruidosa desta
máquina compartilhada) rodado localmente através das três tentativas do retry: as três falharam,
nomeando `TestBaseElementRendersLightDOM` em cada uma, e o script terminou com código de saída 1 --
exatamente o que reprovaria o job. Revertida a mutação, a mesma invocação passou limpa. O comando
real de `internal/httpapi` sozinho (os cinco testes, sem a substituição) também foi confirmado
executando e passando 5/5.

CI real não confirmava isso quando esta seção foi escrita: a conta estava bloqueada por billing
(GitHub Actions recusando todo job com "recent account payments have failed or your spending limit
needs to be increased"), nada a ver com este código. A prova acima foi a evidência disponível até
ali. A CI voltou a rodar, e o arranjo mudou junto: a task THE-RETRY-FITS-IN-THE-JOB-THAT-HOLDS-IT
dividiu o job `browser` em dois, e os cinco testes de `internal/httpapi` rodam hoje no
`browser-portal`, ao lado de `internal/portaltest`. Teste de browser que quebrar nesse pacote
reprova aquele job em vez de sobreviver invisível como este.

## O retry da CI agora nomeia o que falhou

`scripts/browser-suite.sh`, chamado pelos dois jobs de browser do
`.github/workflows/ci.yml`: cada tentativa captura a saída do `go test` (sem precisar de `-v`, porque
`--- FAIL: TestName` já aparece por padrão) e, se a tentativa falhar, emite as linhas de falha como
uma anotação `::warning::` multi-linha, além de continuarem no log bruto do job. Um build quebrado
ou um panic sem `--- FAIL:` nenhum ainda gera um aviso, só com um texto diferente dizendo que não
foi uma asserção de teste. O laço é literalmente o mesmo nos dois jobs desde
THE-GATE-REFUSAL-EARNS-A-SECOND-ATTEMPT, que o tirou de duas cópias inline no YAML; o que difere
está nos argumentos, e o número de tentativas continua declarado no `ci.yml`, por job.

A recusa do portão de navegador é o único caso julgado à parte, e ela não é asserção de teste
nenhuma: quando nenhum navegador sobe, todo teste do pacote reprova com a mesma frase do
`internal/browsergate`, foram 458 delas em 01/12/2026, e listar esses nomes é verdade na letra e
inútil na prática. O aviso nomeia a recusa, não lista teste, e ganha uma tentativa extra além da
declarada, uma só. A segunda recusa relata a si mesma em vez de comprar uma terceira tentativa, e
não afirma mais que duas seguidas não são transiente: em 02/12/2026 o `browser-portal` recusou nas
tentativas 1 e 2 e voltou verde na 3 (`ok internal/portaltest 139.156s`), de modo que a afirmação
reprovou na primeira execução capaz de testá-la, e a frase que prometia que outra tentativa não
responderia nada foi respondida pela tentativa seguinte. O aviso ficou com o que observa, que é a
segunda recusa em sequência não ser a forma usual desta falha, e perdeu o que previa. Quem afere
isso é o `internal/browserretry`, que alimenta o script com log pronto e conta as tentativas, sem
runner e sem navegador.

A sondagem do portão também diz quanto levou, e desde THE-PROBE-SAYS-HOW-LONG-IT-TOOK ela diz nos
dois desfechos. Na recusa a duração vem junto da causa, no `browsergate.Verdict`, que é o que separa
um navegador que não subiu de um que não terminou de subir. No sucesso é uma linha por binário de
teste, escrita de dentro do `sync.Once` de cada sondagem:

```
peart-browser-probe: launcher=webtest took=2.119s limit=1m0s
```

O prefixo é estável e greppável porque uma leitura sozinha não decide nada: o que a decisão sobre o
`ProbeTimeout` precisa é da série, e série se monta sobre muitos logs de job com `grep` e `awk`. O
`launcher` existe porque as duas sondagens não sobem o mesmo navegador, o `internal/webtest` com o
tamanho de janela e o perfil da suíte e o `internal/httpapi` com os padrões do alocador: sem o
campo, um `grep` sobre logs de job devolve duração sem chave e as duas não se distinguem nem em
princípio. Uma rodada de `internal/portaltest` imprime `launcher=webtest`, e está certo, porque
aquela suíte não tem sondagem própria e chama o `webtest.RequireChrome`.

Se as duas diferem de forma sistemática não se sabe, e o campo está lá para a pergunta poder ser
feita, não porque a resposta esteja na mão. Sete leituras numa máquina em 02/12/2026 vão de 465ms a
2,119s no `webtest` e de 932ms a 2,268s no `httpapi`, com sobreposição completa e com a ordem
invertendo entre rodada isolada e rodada de portão inteiro. Pela evidência de hoje, quem manda é o
estado da máquina e não o lançador, o que é argumento a favor do campo e não contra: um saco de
durações não teria conseguido dizer nem isso. O `limit` viaja junto da leitura em vez de
ser consultado na hora de ler o log, senão um ponto antigo deixa de dizer sob qual teto foi medido
no dia em que o teto mudar.
