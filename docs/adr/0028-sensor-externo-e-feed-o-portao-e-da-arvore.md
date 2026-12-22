# ADR 0028: sensor externo é feed, o portão é da árvore

Status: Aceito
Data: 2026-12-22

## Contexto

Três sensores externos reportam sobre este repositório. O Dependabot acusa versão vulnerável presente
no manifesto, pelo alerta de segurança do repositório, que lê o `go.mod` independentemente do
`.github/dependabot.yml`; aquele arquivo governa a outra metade do mesmo produto, a dos pull requests
de atualização de versão, onde o ecossistema `gomod` está deliberadamente ausente pela razão escrita
lá. O CodeQL, em configuração padrão do GitHub, faz análise estática fora dos workflows desta árvore.
O Snyk, por integração com o repositório, varre sete projetos entre código, dependências Go,
dependências Python e Dockerfiles.

Nenhum dos três é o portão. O portão é o `make check`, e dentro dele o `check-vuln`, cujo veredito o
ADR 0024 já definiu: a pergunta é alcançabilidade, não presença.

Duas triagens completas, com o código lido linha a linha, mediram o que os sensores externos
produzem. Em 11/12/2026 o CodeQL tinha 13 alertas abertos e nenhum procedia. Em 22/12/2026 o Snyk
reportou 3 altos, 2 médios e 179 baixos, e nenhum procedia. Nos dois casos a causa dos achados altos
foi a mesma classe: o scanner não modela o sanitizador que o código usa (lista de permissão por
igualdade exata), não distingue `embed.FS` de disco, e não distingue flag de linha de comando de
entrada de rede.

O achado de dependência do Snyk ilustra a diferença entre as duas perguntas melhor que qualquer
argumento: ele acusa `filippo.io/edwards25519` por um caminho que passa por `filippo.io/age`, e o
módulo não está no `go.sum`, ou seja, a poda de grafo do Go já o deixou de fora da compilação.

## Decisão

Sensor externo é feed. O que governa a fila de trabalho é o que o portão desta árvore responde.

1. Achado de sensor externo vira trabalho depois de confirmado contra o código, com a mesma evidência
   que qualquer homologação exige: arquivo, linha, e o mecanismo que precisaria falhar.
2. Nenhum sensor externo é verificação obrigatória e nenhum bloqueia mesclagem.
3. Dispensa carrega razão escrita, e a razão aponta para onde o código já explica, em vez de repetir
   a explicação longe de quem a possui.
4. Onde o mecanismo de exceção do fornecedor puder morar na árvore, ele mora na árvore. Hoje isso
   vale só para o Snyk Open Source, pelo arquivo `.snyk`. Dispensa do CodeQL e dispensa do Snyk Code
   moram na interface do fornecedor, e essa assimetria fica registrada aqui para ninguém procurar um
   arquivo que não pode existir.

## Alternativas descartadas

**Tornar os sensores externos verificações obrigatórias.** Descartada. O conjunto de regras deles muda
sem commit nesta árvore, então um portão preso a eles ficaria vermelho por razão que nenhum diff
explica. Duas triagens com rendimento zero e 196 achados mostram qual seria o custo.

**Desligar os sensores.** Descartada, mas por margem menor do que o rendimento sugere. Eles enxergam
presença num grafo que a compilação poda, e o dia em que um deles estiver certo, estará certo sobre
algo que o portão não pergunta. O custo é a triagem, que é real e se paga por sensor. Se o rendimento
continuar zero enquanto o ruído cresce, desligar passa a ser a decisão certa, e este ADR é onde ela
se registra.

**Guarda sobre o `.snyk`.** Descartada por ora, com gatilho escrito: com uma entrada, o cabeçalho do
arquivo é o precedente e basta. A segunda entrada é o gatilho para a guarda que afira razão e prazo.

## Consequências

**O custo de triagem é recorrente e é o preço do feed.** Cada sensor novo custa uma leitura completa
do código que ele acusa. Isso é trabalho de segurança legítimo, e é também a razão para não acumular
sensores que respondem a mesma pergunta.

**Nenhum dos três cobre o front-end vendorizado.** O Snyk não o varre porque não existe manifesto para
ele ler, e os outros dois pela mesma razão. O feed de avisos daquela superfície continua sendo
trabalho em aberto desta árvore, e nenhum fornecedor o entrega.

**Uma lista de alertas abertos num painel de fornecedor deixa de ser leitura ambígua.** Quem a
encontrar tem onde ler por que ela não é uma fila, e o que seria preciso para um item dela virar uma.
