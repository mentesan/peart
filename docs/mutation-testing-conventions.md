# Convenções de verificação por mutação

Este documento é sobre o procedimento: como plantar o defeito, como desfazer, e como interpretar o
resultado. A regra em si está no `CLAUDE.md`, seção "Verificação por mutação".

Os casos citados vêm de tarefas reais deste repositório, com o commit entre parênteses quando o caso
deixou rastro no histórico. É o que separa regra de opinião.

## Desfazer a mutação nunca usa git

Antes de plantar, `cp arquivo arquivo.bak`; para restaurar, `mv arquivo.bak arquivo`. Nenhum
`git checkout`, `git restore`, `git stash` ou `git reset` enquanto houver trabalho não commitado.

Mutação acontece por definição em árvore suja, que é exatamente a situação em que os comandos de
descarte do git destroem o que ainda não foi salvo. Isso não é hipótese: em 15/09/2026, dois
acidentes na mesma sessão, um descartando alterações ainda não commitadas de um componente do
front-end (`web/js/components/finding-editor.js`) e outro uma correção já escrita no portal
(`cmd/peart-portal/serve.go`). Por serem trabalho não commitado, nenhum dos dois deixou rastro no
histórico. A cópia de arquivo é boba de propósito: não depende do estado do índice nem de lembrar
qual alteração era de quem.

A lista de comandos de descarte não é a lista de comandos que começam com `git checkout`. Qualquer
coisa que escreva por cima do arquivo com uma versão guardada em outro lugar conta, e a forma que
pegou alguém em 30/09/2026 foi `git show <ref>:<arquivo> > <arquivo>`, usada para montar o braço sem
conserto de uma medição. Ela destrói exatamente o mesmo trabalho que um `git restore` destruiria, e
não se parece com um comando de descarte, que é o que a torna pior.

E a cópia de segurança não é feita, é conferida. `cp arquivo arquivo.bak` pode falhar em silêncio
(disco cheio, caminho errado, permissão), e quem descobre isso é quem vai restaurar, tarde demais.
Antes de plantar a mutação, `cmp -s arquivo arquivo.bak` e só então mutar: um comando a mais que
transforma "eu fiz backup" de lembrança em medição, que é a mesma troca que este documento inteiro
defende.

## O que roda nem sempre é o fonte: o artefato compilado do Python

Mutação em arquivo Python exige `rm -rf __pycache__` duas vezes: antes de plantar e depois de
restaurar. Sem isso o protocolo acima fica correto e inútil, porque ele confere o fonte e o
interpretador não executa o fonte.

O CPython valida o `.pyc` comparando o tamanho e o instante de modificação do fonte contra o
cabeçalho do bytecode. Uma mutação de um caractere preserva o tamanho (`"2"` por `"4"` é o caso real),
e o `mv` do restauro devolve um arquivo cujo instante cai no mesmo segundo do mutado. Os dois campos
batem, o cache da versão mutada é considerado válido, e a rodada seguinte executa o código mutado com
o fonte certo no disco.

Aconteceu em 02/10/2026, na tarefa THE-REPORT-ROUTE-SAYS-WHAT-BOUNDS-IT, mutando
`MAX_CONCURRENCY` em `render/app.py`. O `cmp -s` e o `git diff` ficaram os dois silenciosos, e
ficaram **corretamente**: o fonte estava restaurado. Nenhuma comparação de arquivo revelaria o
problema, porque o problema não estava em nenhum arquivo que elas olham. O que pegou foi a outra
regra deste documento, a de rodar o teste de novo depois de restaurar e exigir verde: a suíte voltou
`1 failed, 36 passed`, com o fonte íntegro.

Em Go isso não acontece, e vale saber por quê para não generalizar errado: o cache de build do Go é
chaveado por conteúdo, então um fonte restaurado é um conteúdo diferente e produz uma chave
diferente. A armadilha é de toda linguagem cujo cache é chaveado por metadado em vez de conteúdo, e
não só do Python.

Consequência para quem escreve ticket: a frase de protocolo que acompanha cada tarefa ganha a cauda
quando a mutação for em Python, porque uma regra que não chega a quem executa não é regra.

A mesma forma aparece uma camada acima, e lá o que executa não é nem o fonte nem o `.pyc`: é outro
artefato da mesma distribuição. Mutar um caractere de um hash de wheel em `render/requirements.txt` e
instalar com `--require-hashes` sai **0**, com tudo instalado. O arquivo lista, para cada
distribuição, o hash de cada wheel publicado **e** o do sdist, porque o `pip-compile` resolve uma
entrada por distribuição e não uma por artefato; com o wheel recusado, o pip não para, promove o sdist,
cujo hash na mesma lista continua íntegro, e compila do fonte. O que roda é um wheel construído na
hora, com outro hash, que ninguém pediu e que nada confere.

Medido em 09/12/2026, na tarefa THE-PRODUCTION-INSTALL-REFUSES-A-SOURCE-BUILD, com o hash do wheel do
Pillow mutado no último caractere. Sem a opção, `Downloading pillow-13.0.0.tar.gz`, `Building wheel
for pillow`, `Successfully installed`, status 0. Com `--only-binary :all:`, `Downloading
pillow-13.0.0-cp312-cp312-macosx_11_0_arm64.whl` e então a recusa, status 1, nomeando o hash recebido
contra os esperados.

Consequência para quem muta hash de dependência Python: **o procedimento exige `--only-binary :all:`
na invocação que julga a mutação**, senão o verde convida a leitura errada, a de que o controle por
hash não morde, quando o que houve é o que esta seção descreve, o artefato que rodou não ser o que foi
mutado. E, antes disso, exige escolher o hash do artefato que **esta** plataforma seleciona: o pip só
confere o que ele baixou, então mutar a linha do wheel de outra arquitetura não mede nada e sai verde
pelo mesmo motivo. Qual linha é essa sai de um `pip download` transcrito, nunca de dedução sobre o
nome do arquivo.

## Uma mutação por vez, conferida por hash antes da seguinte

Restaurar não é o fim do passo; conferir que restaurou é. Entre uma mutação e a próxima, o arquivo
tem de estar byte a byte igual à cópia tirada antes da primeira, e isso se prova comparando hash, não
lendo o diff de olho.

O motivo é medido. Em 17/09/2026, na tarefa EVIDENCE-HEADING-DISCLOSURE (`42192dc`), a restauração
foi pulada entre rodadas e seis mutações se empilharam no mesmo arquivo. A partir da segunda, cada
reprovação passou a ser sobre um estado que não era o que se queria julgar, e nenhuma delas provava o
que dizia provar. A recuperação custou desfazer cada edição por texto inverso e reconferir o diff
inteiro contra o commit, trabalho que a conferência automática teria tornado desnecessário.

O laço que sustenta isso é curto:

```sh
cp "$f" "$f.bak"
# se $f for Python, limpe o bytecode antes de plantar e depois de restaurar: o cache sobrevive
# ao restauro quando a mutação preserva o tamanho do arquivo. Ver a seção anterior.
# rm -rf "$(dirname "$f")/__pycache__"
# planta a mutação, roda o teste, anota o resultado
mv "$f.bak" "$f"
# rm -rf "$(dirname "$f")/__pycache__"
# e então, obrigatoriamente, antes da próxima:
git diff --quiet -- "$f" || echo "NAO RESTAUROU: $f"
```

A conferência contra o git aqui é leitura, não descarte, e por isso não conflita com a regra acima:
`git diff --quiet` não escreve nada. Quando houver trabalho não commitado no mesmo arquivo, a
comparação é contra a cópia, com `cmp -s "$f" "$f.bak"` antes do `mv`, ou com `sha256sum` dos dois.

Empilhar de propósito é outra coisa e tem nome próprio: quando duas checagens deveriam cobrir coisas
diferentes, prova-se isso mutando **cada uma sozinha**, e a mutação combinada só serve depois, para
mostrar que juntas não deixam buraco. O empilhamento acidental é o oposto disso, porque ninguém
escolheu a combinação.

## Mutação que não compila não é reprovação

Variável sem uso, import órfão, tipo que não fecha: o build quebrar prova que o compilador pega o
erro de edição, não que o teste pega o defeito. Refaça até ser código válido que faz a coisa errada.

Para o caso comum da variável que ficou órfã, a saída depende da linguagem, e a de uma não serve na
outra:

- **Go:** `_ = variavel`.
- **JavaScript:** `void variavel`. Todo arquivo de `web/js` é módulo ES e portanto código estrito,
  em que `_ = variavel` atribui a um identificador não declarado e lança `ReferenceError` na
  execução. Medido no Chrome da suíte de browser em 17/09/2026. A mutação não quebra o build: ela
  quebra a página por outro motivo, e a reprovação passa a não dizer nada sobre o defeito plantado.

## Como escolher os defeitos

Um defeito por afirmação que a tarefa fez. Não é cobertura de linha, é cobertura de promessa: para
cada critério de aceitação existe uma mutação de uma linha que o viola, e ela tem de ficar vermelha.
Na prática cai em três famílias: parâmetro que carrega a semântica (remover o filtro, a ordenação, o
escopo); ponto de montagem e ciclo de vida (devolver o componente ao lugar anterior, remover a
recarga de estado ou a guarda de idempotência); e estado de borda (renderizar o que deveria estar
ausente no caso vazio, ou o contrário).

Cinco a sete mutações costumam esgotar uma tarefa de interface. Muito mais que isso é sinal de que a
tarefa deveria ter sido dividida.

## Controle positivo se declara antes, nunca depois

Existe mutação legítima cujo resultado esperado é verde: a que prova que algo é irrelevante
("ordenar aqui é redundante, a função canônica já ordena"). Ela vale com uma condição: o resultado
esperado e a afirmação que ela sustenta ficam escritos antes de rodar. Dito depois do fato, "esse
era controle positivo" é indistinguível de justificar uma mutação que deveria ter reprovado e não
reprovou. Toda mutação sem declaração prévia é mutação de defeito: verde nela é asserção fraca até
prova em contrário.

## Mutação verde tem três explicações, nesta ordem

Antes das três, uma que não é explicação e sim ruído: **a mutação não rodou.** Um erro de compilação
com a saída filtrada parece "nenhum teste reprovou", porque nenhum teste chegou a rodar. Medido em
29/09/2026: duas mutações da mesma task não compilavam, e o filtro que encurtava a saída da execução
escondia o erro de build. A seção acima cobre o lado vermelho disto; este é o lado verde, que engana
mais, porque a conclusão que ele convida é "o teste não enxerga o defeito". Confira que a execução
aconteceu antes de ler a cor.

1. **Asserção fraca.** A mais comum. Uma asserção que afirmava só um piso passou porque, no nível
   medido, a mutação era a identidade; virou faixa em torno do valor e passou a reprovar (zoom do
   canvas de anotação, `855c8f8`).
2. **O teste não chega no ramo que diz testar.** Num caso de falha de criação, o passo que deveria
   provocar o erro acontecia depois de um `blur` que já havia criado o rascunho com sucesso: o que
   falhava era a atualização, não a criação (`5bee49d`,
   `TestCreateFindingKeepsTheFormWhenCreationFails`).
3. **O comentário afirma mais do que o código entrega.** Um `return` que parecia código morto
   comprava algo real: não emitir uma atualização para uma URL malformada, cuja falha mascararia o
   motivo verdadeiro (`5bee49d`). A correção foi dupla: medir o que ele de fato evita, e reescrever
   o comentário para afirmar só isso.

Corolário: quando uma mutação óbvia não reprova, a primeira hipótese não é teste fraco, é a sua
compreensão de quem produz o comportamento. Ao tentar mutar um limite de largura em CSS descobriu-se
que as declarações que o comentário creditava eram inertes, e que a regra de especificidade maior
que se supunha vencê-las também era: removidas uma a uma e todas juntas, nenhuma movia um pixel, e a
contenção vinha do próprio layout do cartão (`d83b0ad`). A mutação encontrou o comentário errado,
não o teste.

## A asserção satisfeita pelo estado errado

É a forma mais perigosa de asserção fraca, porque o teste parece dizer exatamente o que se quer.
Cinco casos medidos entre 16 e 17/09/2026:

- Esperar "zero miniaturas" é satisfeito também quando o cartão nem está renderizado, o que é
  verdadeiro por um instante em toda troca. A espera tem de exigir o container presente e vazio
  (`a5bd52a`).
- Contar elementos por classe dentro de um cartão contava também os de um rodapé recolhido, o que
  tornava "excluído" indistinguível de "ainda listado" (`13dddac`).
- Contar requisições por sufixo de caminho passou a casar com um `GET` novo, então renderizar a tela
  virava "uma escrita inválida foi submetida". O estreitamento para o verbo certo é o que a asserção
  sempre quis dizer (`8bbdac9`).
- Containment entre dois documentos é satisfeito por formatos diferentes: afirmar que dois
  renderizadores "contêm" a mesma linha passa mesmo quando um deles a envolve numa lista e perde o
  prefixo. A asserção certa extrai a linha de cada um e compara as duas (`79bb553`).
- **Controle negativo escondido por outro mecanismo.** Um teste de filtro por escopo já tinha o
  controle negativo certo (um registro de outro escopo que não pode aparecer), e mesmo assim a
  mutação passou: aquele registro tinha severidade que o filtro de severidade do caso já escondia.
  Escopo quebrado e escopo intacto ficavam idênticos (`7c4b81e`).

Daí a versão afiada da regra: **ter controle negativo não basta; ele tem de ser invisível apenas
pelo mecanismo sob teste.** Se qualquer outro filtro, ordenação ou recorte ativo no caso também o
esconderia, o controle está confundido e o teste não distingue nada.

Regra geral: pergunte de quantas maneiras a asserção pode ficar verde, e quantas delas são o estado
que você quer. Se mais de uma, ela ainda não é exclusiva. Em nenhum dos cinco casos acima foi a
revisão do teste que encontrou a fraqueza: em três foi uma mutação que passou quando devia reprovar
(miniaturas, containment e controle confundido), e nos outros dois foi a suíte reprovando uma
implementação correta (o rodapé recolhido e o `GET` novo).

## O teste escrito em volta do defeito passa a defendê-lo

Um teste escrito enquanto um defeito estava presente costuma gravar o defeito como expectativa, e a
partir daí é ele que impede a correção. A cor não avisa: o teste fica verde, e continua verde
enquanto o defeito existir.

Dois casos medidos em 29/09/2026, os dois na mesma rota do portal:

- Uma espera de navegador exigia exatamente 50 linhas na tabela de achados. 50 era o limite da rota,
  e o limite era o fim da lista porque a rota cortava e respondia que não havia mais nada. Quando a
  paginação passou a funcionar, a tabela mostrou as 56 publicadas e a espera reprovou a correção
  (`a82089c`).
- Uma asserção de unidade exigia `next_cursor` nulo, com o comentário explicando que paginar além do
  corte não existia. Era a declaração do defeito em forma de teste (`d4d448c`).

A pergunta que encontra os dois, e que é a primeira a fazer quando uma correção deixa um teste
vermelho: **este teste afirma o comportamento desejado, ou o comportamento que havia?** Vermelho
depois de uma correção tem duas explicações, e "a correção quebrou alguma coisa" é só uma delas.

Na escrita, o que previne é declarar a origem de toda constante que vem de um limite, de um corte
ou de um contorno, em vez de escrever só o número. "Quero 50 linhas" não se distingue de "cabem
50 linhas"; "quero as 56 publicadas" se distingue sozinho.

O reparo é reescrever o raciocínio, não trocar o número. Nos dois casos acima o comentário
argumentava algo que tinha deixado de ser verdade, e um teste com constante nova e raciocínio velho
volta a enganar quem ler.

## A mensagem importa tanto quanto a cor

Mutação que reprova por timeout genérico é meia prova: no dia em que o defeito for real, quem depura
lê "contexto expirou" e não sabe o que quebrou. Onde a reprovação vier por timeout, separe a espera
em asserções menores até que a falha nomeie o que divergiu.

**A asserção sobre a mensagem nomeia o que o defeito produz, nunca onde ele está.** O corolário é
sobre a asserção e não sobre a mutação, e vale para toda forma de verificação que case texto de
recusa: agulha com número de linha, deslocamento de byte ou índice afirma propriedade do fixture, e
não da coisa verificada. No dia em que uma edição acima daquele ponto mover a linha, a verificação
reprova nomeando defeito que não existe, que é a leitura mais cara que ela produz gasta numa mudança
que não mexeu no comportamento. A medição desta árvore: das 85 agulhas do `guards-selftest`, uma
nomeava posição, o caso da capa com `README.md:37`, e foi o único caso que já quebrou aqui, duas
vezes, as duas por commit só de markdown. Nomear o arquivo sem o número é diferente e fica: caminho é
estável sob edição acima dele, e às vezes é o próprio arquivo que a recusa está sendo julgada por
nomear.

**Várias agulhas se conjugam, nunca se alternam.** Quando a asserção precisa de mais de uma frase,
todas têm de aparecer. Sob disjunção, acrescentar uma agulha a uma asserção que já valia só poderia
enfraquecê-la, e ninguém que lê duas frases numa asserção espera isso. Precisar de uma de duas
formulações é sinal de que a agulha certa é a frase que as duas compartilham. E asserção sem agulha
nenhuma reprova, em vez de passar: laço sobre nada aceita qualquer recusa, o que prova que a coisa
sabe falhar, nunca que ela falha pelo motivo certo.

## Defeito de corrida exige repetição, não uma rodada

Uma rodada verde com a mutação plantada não prova nada quando o defeito é uma corrida: o teste pode
ter tido sorte. Repita o corpo do teste algumas vezes dentro do mesmo caso, e só aceite a mutação
como reprovada quando ela reprova de forma consistente. Foi assim que um `POST` duplicado, com duas
ocorrências em seis execuções, ficou coberto: o corpo do teste repete seis vezes, e com a correção
revertida o defeito reaparecia na execução 4 de uma rodada e na 0 da seguinte (`5bee49d`).

**A repetição é simétrica, e o lado verde é o que engana.** A regra acima trata do vermelho: uma
reprovação isolada não prova o mecanismo. O inverso também vale, e é mais perigoso, porque a
conclusão que ele convida é apagar código. Quando a mutação remove um comportamento que depende de
tempo, uma rodada verde não autoriza chamá-lo de especulativo. Medido na task da navegação da
lightbox do portal: a mutação que removia o conserto de foco passou numa execução, o código foi
removido como especulativo, e cinco execuções sem ele deram três vermelhas.

A saída boa não é repetir mais. É parar de afirmar o comportamento, que é instável, e afirmar o
**estado de que ele depende**, que não é. Ali, em vez de tentar provar que a tecla seguinte ainda
funciona, o teste passou a ler se o foco está sobre um elemento desabilitado, e a mutação saiu de duas
reprovações em cinco para cinco em cinco.

## Duas mecânicas que cumprem a mesma regra tornam a mutação de uma delas inalcançável

Quando duas construções diferentes garantem o mesmo comportamento, mutar uma não reprova nada: a
outra ainda segura o resultado, e a mutação verde é lida como asserção fraca quando é redundância.
Foi o caso de `RequireLiveSession`, uma sonda que provava que o navegador estava vivo antes do
primeiro gesto, ao lado de `NewWatcher`, que já forçava a alocação e já nomeava um navegador que não
sobe. Mutar a sonda não mudava nada porque o `NewWatcher` chegava antes. A sonda saiu
(`12118d1`), e o relato que ela carregava foi para onde a garantia de fato mora.

Diagnóstico: mutação verde numa checagem que parece obviamente necessária é sinal de procurar quem
mais cumpre aquela regra, antes de concluir qualquer coisa sobre o teste. A saída é escolher uma das
duas mecânicas e remover a outra, não somar uma terceira.

## Mutação que reprova cedo não julga nada do que vem depois

Toda mutação reprova num ponto, e o que está depois daquele ponto não foi julgado por ela. Quando um
teste encadeia gestos e esperas, uma mutação só serve de prova para o trecho por onde ela de fato
passou; o resto continua sem prova nenhuma, com a cor verde do resto da suíte por cima.

A forma contável, que se aplica lendo o teste: um teste com N esperas em sequência precisa de N
mutações, uma por espera. Mesma conta para asserções encadeadas atrás de uma espera que pode travar
antes delas.

O caso (`103081e`): um teste clicava na marca do cabeçalho, esperava a lista aparecer e então lia a
localização do navegador. A mutação que lhe deu confiança removia o link, e reprovava no
`ClickWhenStill`, três linhas antes da espera. Aquela rodada nunca executou a espera nem a asserção,
e a espera era um `WaitVisible` cru que, sob outro defeito (o `href` apontando para outro lugar),
gastava o prazo inteiro para dizer só que um contexto expirou. Medido lado a lado depois, sob a
mesma mutação de `href`: a forma antiga reprovou em 62s sem dizer o quê, a nomeada em 23s carregando
o endereço, o título e o corpo. O relatório da entrega declarava que não havia espera crua nos
testes, descrevendo a intenção de quem escreveu em vez do que a rodada mediu.

Receita mecânica, quando valer a pena: rode cada mutação sob cobertura (`-coverprofile`, com
`-coverpkg` sobre o próprio pacote de teste) e compare o conjunto de linhas executadas com o da
rodada verde. Linha do teste que a rodada verde executa e a da mutação não é exatamente o ponto
cego.

Isso é procedimento e não guarda: o que se confere é uma relação entre duas execuções, não um estado
do código-fonte, e não existe alvo do `make check` capaz de enunciar essa regra sobre a árvore.

## Taxa de intermitência medida em máquina ociosa não é a taxa do portão

Contar quantas vezes um defeito de corrida aparece em N rodadas isoladas mede aquela máquina naquele
momento, e não o que a rodada do portão encontra. O mesmo teste deu 2 reprovações em 5 num dia e 0 em
20 no seguinte, com o defeito comprovadamente ainda presente: a mutação do mesmo dia o reproduziu em
1 de 20 (`8618f18`). Vinte rodadas verdes numa máquina livre não são prova de cura, e zero
reprovações numa linha de base não são prova de ausência.

Corolário prático: quando houver como provar o mecanismo de forma determinística (um marcador lido no
instante em que a espera antiga retorna, um estado que só o documento novo pode ter), essa prova vale
mais que qualquer contagem de repetições, e é ela que deve decidir se o conserto é cego ou não.

## Implementar a alternativa rejeitada também é mutação

Quando uma abordagem foi rejeitada com um motivo declarado, implementá-la e medi-la custa pouco e às
vezes derruba o motivo por um melhor. Num caso de cache que acumulava entre telas, a alternativa
rejeitada (esvaziar o cache a cada troca, recusada por desperdiçar cache legítimo e por deixar o
desvínculo desatualizado) foi implementada e falhou também no próprio sintoma que vinha corrigir
(`6c66d3a`). A falha foi medida; a explicação dada no commit, cargas em voo reenchendo o cache
depois da limpeza, é a causa provável e não foi instrumentada. Rejeição por medição vale mais que
rejeição por argumento, e a medição só sustenta o que de fato mediu.

## O que relatar

Uma linha por mutação: o que foi plantado e o resultado, com o trecho da mensagem de falha. Quando a
saída da suíte for truncada, redirecione para arquivo e relate dali; vermelho transitório cujo
detalhe se perdeu no truncamento é sinal desperdiçado.

**Toda saída colada foi produzida rodando.** Nunca redija uma mensagem de falha porque conhece o
formato dela. Quem homologa lê o relatório contra o código e não tem como distinguir uma linha
escrita de uma linha medida, então uma única inventada contamina a confiança em todas as outras.
Se você sabe o formato e não executou, escreva "não executei" e diga o que falta para executar.
Vale para saída de teste, de `make`, de `git` e de qualquer comando: o relatório é evidência, e
evidência redigida não é evidência.

## Quando não vale

Correção de texto, ajuste de token de cor, renomeação sem mudança de comportamento, edição de
documentação. Se a tarefa não declara comportamento novo, não há promessa para mutar.
