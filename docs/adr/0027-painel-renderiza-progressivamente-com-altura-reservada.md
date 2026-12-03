# ADR 0027: O painel do engajamento renderiza progressivamente, com altura reservada em lugar de barreira

Status: Aceito
Data: 2026-12-02

## Contexto

O painel do engajamento dispara uma leitura para o engajamento e cinco para os painéis. Ele pinta os
cartões quando a leitura do engajamento responde, e cada leitura de painel que chega depois reflui o
que está acima dela.

A medição, 26 execuções de 26 no seed de demonstração, atribuiu a dois elementos o deslocamento de 41
pixels do link de importação do cartão de achados: o cartão de escopo troca um estado vazio de 90px por
uma linha de ativo de 31px quando a leitura de ativos responde, e a sub-linha de um KPI passa de uma
para duas linhas quando a sua leitura responde, o que leva a fileira de 105,2 para 123,2 pixels. O
líquido é o link subindo de `top` 497 para `top` 456, e nenhum dos dois elementos perde 41 pixels: 41 é
o resíduo de 59 para cima e 18 para baixo.

Três execuções de teste de navegador no runner reprovaram com um clique caindo no cabeçalho do cartão em
lugar do link. A reprodução determinística daquele defeito mostrou que a janela que perde o clique é
dentro do `chromedp`, entre o `dom.GetContentQuads` e o `MouseClickXY` do `MouseClickNode`, que lê as
coordenadas frescas: nenhuma espera do lado do teste fecha essa janela, só o painel parar de se mexer a
fecha.

## Decisão

A renderização progressiva fica. A estabilidade de layout vem de reservar, no estado de carga, a altura
que o conteúdo resolvido do caso comum vai ocupar, e não de uma barreira que segure o grid inteiro até
as cinco leituras de painel responderem.

São duas reservas, cada uma na altura medida do que ela substitui. O corpo de carga do cartão de escopo
ocupa uma linha de `.peart-card-row`, que são 31 pixels: nenhum padding acima, porque ele é sempre o
primeiro filho do corpo do cartão, o `var(--space-2)` de baixo que a linha tem, e uma linha de
`var(--font-size-sm)` mais as duas bordas de 1px do chip de tipo que todo título de linha de ativo
carrega. A reserva é desse cartão e não da classe compartilhada, porque o que se reserva é a altura
resolvida daquele cartão: a resposta dos outros quatro não é uma linha. E a `.peart-kpi-sub` passa a ter
altura de duas linhas, recortada, de modo que a fileira deixa de depender do comprimento do texto que a
leitura trouxe.

## Alternativas descartadas

**Barreira: só anunciar o painel pronto quando as cinco leituras responderem.** Descartada porque o
cliente de API do front-end não tem prazo. Não há `AbortController`, `AbortSignal` nem timeout em lugar
nenhum de `web/js/api.js`: uma leitura que nunca responda prenderia a página inteira no estado de carga,
onde hoje ela deixa um cartão vazio e os outros quatro úteis. Trocar um salto cosmético por uma página
que pode não abrir é mau negócio, e tornar a barreira segura exige primeiro um prazo por requisição no
cliente, que é decisão com escopo próprio.

**Reservar a altura do estado vazio, 90px, no cartão de escopo.** Descartada por penalizar o caso comum,
que tem ativo, para favorecer o caso raro, que não tem.

**Reservar a mesma altura para os cinco cartões, pela classe compartilhada.** Descartada porque a
resposta de cada cartão tem a sua própria altura: o cartão de achados desenha telhas de severidade, o de
relatórios desenha até três linhas, o de equipe uma por membro. Uma reserva única estaria errada para
quatro deles e a medição não os nomeou como causa.

## Consequências

O movimento continua possível sempre que o conteúdo resolvido de um cartão for mais alto do que o seu
marcador de carga: um engajamento com três ativos move o que está abaixo do cartão de escopo, e um
engajamento sem ativo nenhum move os 59 pixels do estado vazio quando ele chega, no instante em que
quem lê mais quer clicar em adicionar o primeiro ativo. As duas são aceitas.

Truncar a sub-linha do KPI esconde nome de ativo quando há muitos. É perda de informação num indicador,
compensada por o cartão de escopo logo abaixo listar todos, e sinalizada pela elipse do recorte.

A reserva é uma afirmação sobre uma altura medida, não um mecanismo que se defenda sozinho. Ela vale
enquanto o conteúdo do cartão de escopo for uma linha com chip de tipo; mudar aquela linha move o número
sem que nada reclame. O que existe contra isso é a medição registrada no relatório desta tarefa, não uma
guarda.

Testes de navegador que clicam nessa página esperam as leituras de montagem responderem em lugar de
confiar na heurística de estabilidade do clique, que amostra a posição com 100 milissegundos de
intervalo e por isso não cobre a janela de uma ida e volta de rede num runner carregado. Essas esperas
ficam: elas protegem o portão contra a volta do defeito por outra causa, e a reserva não as substitui.

A decisão se reabre se o cliente de API ganhar prazo por requisição: com leitura limitada no tempo, a
barreira passa a ser barata e entrega a estabilidade que a altura reservada apenas aproxima.
