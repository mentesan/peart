# ADR 0014: Front-end em Lit, sem build e sem aplicação de página única

Status: Aceito
Data: 2026-08-03

Substitui a decisão anterior de "front-end no navegador sem framework", que estava registrada apenas
na PRD e no plano de implementação, sem ADR próprio.

## Contexto

A PRD estabelece que a interface interna consome exclusivamente a API pública, o que elimina
renderização no servidor com acesso direto ao domínio. Restava decidir o que roda no navegador.

Os critérios, na ordem de prioridade definida para o produto: eficiência, desempenho, segurança e
atualidade. Familiaridade de desenvolvedor foi explicitamente colocada por último, o que muda o
resultado em relação ao que a maioria dos projetos escolheria.

Duas restrições eliminam candidatos antes de qualquer questão de gosto.

A primeira é a CSP sem `unsafe-eval`, que é requisito de `docs/security.md` seção 11. Qualquer
opção que compile template no navegador está fora, porque compilação em tempo de execução usa
`new Function`. Isso derruba a build completa do Vue, o Alpine e a ideia de importar um framework
por ESM sem etapa de compilação prévia.

A segunda é a ausência de Node no caminho de release. O projeto hoje não tem Node em lugar nenhum,
publica binários assinados com SBOM, e acrescentar algumas centenas de pacotes de build a um produto
de segurança é um aumento de superfície difícil de justificar. Comprometimento em tempo de build
injeta código em toda instalação e é difícil de detectar; falha em runtime de framework é divulgada,
corrigida e distribuída em versão nova. A primeira é pior.

Uma terceira consideração é de produto, não de tecnologia: instalações auto-hospedadas ficam anos
sem atualizar (ADR 0002). Apostar em padrão de navegador em vez de ciclo de vida de framework tem
valor real aqui.

## Decisão

**Lit**, em light DOM, com o arquivo versionado no repositório e sem etapa de build.

**Sem aplicação de página única.** O servidor Go entrega uma página HTML estática por rota, embutida
com `go:embed` e **sem nenhum dado dentro**. Cada página carrega apenas os componentes de que
precisa e busca os dados na API. O navegador volta a ser o roteador.

Componentes desligam o shadow DOM sobrescrevendo `createRenderRoot`, o que mantém as variáveis CSS
globais funcionando e evita a fricção de formulário dentro de shadow root.

Testes de navegador em Go, com **chromedp** dirigindo Chrome headless contra o servidor real. O
Chromium aqui é dependência de desenvolvimento, situação diferente daquela em que ele foi descartado
como renderizador de PDF no ADR 0005.

Tipagem por anotações JSDoc, com `tsc --checkJs` opcional no CI **apenas como verificador**, jamais
gerando artefato. A propriedade que importa é Node fora do caminho de release, e um verificador que
não produz saída não está nesse caminho.

## Alternativas descartadas

**Svelte 5 sem SvelteKit.** Foi a primeira recomendação e continua tecnicamente forte: menor
artefato final e reatividade granular por sinais resolvida em tempo de compilação. Perdeu por exigir
Vite, o que traz Node para o caminho de release. Vale registrar contra o marketing que o Svelte 5
não tem runtime zero: os runes trazem um runtime pequeno de reatividade, diferente do que se dizia
nas versões 3 e 4.

**SvelteKit.** Descartado mesmo que Svelte fosse escolhido. É um meta-framework cujo valor está em
renderização no servidor, rotas de servidor e form actions, e nosso servidor é Go e serve JSON.
Carregar suas convenções apenas pelo roteador é custo sem contrapartida.

**Preact com htm.** Sem build e minúsculo, mas usa árvore virtual: a matriz de cobertura, com
centenas a mais de mil linhas e ação em massa, é exatamente onde difusão perde para atualização
granular.

**Solid com template literal.** Melhor modelo de atualização entre as opções sem build, e descartado
por ser caminho pouco trilhado. Em componente que participa de um produto de segurança, poucos olhos
sobre o código é defeito e não detalhe.

**Vue 3 com build.** Maduro, mas runtime na ordem de três vezes o dos concorrentes, build obrigatória
de qualquer forma por causa da CSP, e nenhuma vantagem nas telas que existem aqui.

**htmx, Turbo e Datastar.** Devolvem fragmentos de HTML, o que criaria uma segunda superfície de
servidor e quebraria a garantia de que a interface consome exclusivamente a API.

**Go compilado para WASM.** Tentação natural de um projeto Go, e mau negócio: artefato de megabytes
mesmo com TinyGo, interoperação desconfortável com o DOM e acessibilidade sofrível, tudo isso para
uma interface que é essencialmente formulário e tabela.

**Sem framework algum.** Recomendação anterior, revista. "Sem framework" costuma virar "com o meu
framework, pior e sem documentação", e as três telas com muito estado deste sistema (matriz de
cobertura, editor de achado com trava, canvas de anotação) produziriam justamente a pilha de código
imperativo que ninguém quer manter.

## Consequências

Não haverá TypeScript no front-end, que nasce em JavaScript com anotações JSDoc. É uma perda real,
mitigada pelo tamanho modesto do código e pelo contrato OpenAPI do outro lado.

Não existe roteador no cliente, e portanto não existe bug de roteador. O botão voltar funciona sem
que ninguém escreva nada, e o primeiro carregamento de cada página é menor.

Cada rota nova é um arquivo de shell a mais para embutir. É trabalho mecânico e visível, ao contrário
de uma tabela de rotas que cresce em silêncio.

Sem empacotador, servem-se vários módulos ES pequenos. Sobre HTTP/2 e na mesma origem, é irrelevante.

O runtime do Lit passa a ser dependência permanente no navegador, na ordem de cinco quilobytes,
versionada no repositório e presente no SBOM. Nunca vem de CDN: a instalação pode estar sem saída
para a internet.

Testes de navegador exigem Chromium no ambiente de CI, como dependência de desenvolvimento.

O portal recebe o próprio conjunto de páginas e componentes. Nada é compartilhado além dos tokens
CSS, conforme o ADR 0007: reaproveitar um componente que conhece campo interno é como o conteúdo
interno chega à internet.
