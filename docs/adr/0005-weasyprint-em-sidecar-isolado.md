# ADR 0005: WeasyPrint em sidecar isolado

Status: Aceito
Data: 2026-07-31

## Contexto

O rascunho da PRD já indicava WeasyPrint, com a justificativa de ser "dependência leve, Python
puro". Essa justificativa é factualmente incorreta: o WeasyPrint exige runtime Python **mais**
bibliotecas nativas que não vêm por pip, entre elas Pango e HarfBuzz. Uma decisão de arquitetura
apoiada em premissa falsa costuma ser revisitada no pior momento possível, então a escolha foi
reavaliada do zero.

O sistema é escrito em Go e distribuído para instalação por terceiros (ADR 0002), o que favorecia
fortemente o Typst, que é binário único sem runtime. A decisão de publicar como open source (ADR
0001) inverteu o peso: um tema em CSS pode ser contribuído, revisado e depurado por qualquer
desenvolvedor web, enquanto um tema em markup Typst tem um universo de contribuidores muito menor,
e a evolução dos templates depende de contribuição externa.

Há ainda um fato de segurança específico. A **CVE-2025-68616** descreve um bypass da proteção contra
SSRF no `default_url_fetcher` do WeasyPrint via redirecionamento HTTP: o fetcher customizado
validava apenas a URL inicial, e o redirecionamento seguinte não era revalidado, alcançando recursos
internos e o serviço de metadados de nuvem. A correção está na versão 68.0.

## Decisão

WeasyPrint, com versão mínima **68.0** verificada na inicialização, executado como **sidecar Python
com API mínima**, sem saída de rede.

A CLI do WeasyPrint não é usada, porque não oferece ponto de injeção para o `url_fetcher`
customizado e portanto impede uma das camadas de defesa.

Três camadas de proteção, detalhadas em `docs/security.md`, seção 6: o HTML gerado não pode conter
referência externa; o fetcher rejeita tudo fora da allowlist local; e o processo de renderização não
tem rota para a internet, o que os artefatos de deploy garantem por rede `internal: true` no Compose
e por `PrivateNetwork` mais `IPAddressDeny` na unit do systemd.

## Alternativas descartadas

**Typst.** Binário único, sem busca de recursos de rede, menor consumo. Perdeu pela barreira de
contribuição ao template e por continuar pré-1.0 com quebras planejadas entre versões menores.
Continua sendo a alternativa a reavaliar caso o custo operacional do Python se mostre alto na
prática.

**Chromium headless.** Melhor fidelidade de layout, mas colocar um motor de navegador completo para
renderizar conteúdo parcialmente controlado por atacante caminha na direção oposta à do produto.

**Bibliotecas de PDF em Go puro.** Exigiriam construir a diagramação à mão, o que para um relatório
com tabelas, badges, imagens e quebras de página é esforço desproporcional.

## Consequências

Docker Compose passa a ser o caminho de instalação primário, porque o sidecar com isolamento de rede
não é razoável de montar à mão.

As dependências Python são fixadas por versão e hash, e a verificação de versão mínima acontece em
tempo de execução. Correção de segurança upstream que não chega à instalação é correção que não
existe.

CSS fornecido pelo usuário não é aceito em nenhuma hipótese, o que sustenta o ADR 0011.

O projeto passa a acompanhar avisos de segurança de um ecossistema que não é o seu. Isso é custo
recorrente e precisa estar no processo, não na boa vontade.

## Adendo de 2026-12-09 (task THE-RENDERER-FLOOR-MOVES-TO-70-AND-ONE-ADVISORY-STAYS-DECLARED)

Acrescentado como adendo datado, e não dentro do texto acima, porque ADR aceito não se revisa. E a
decisão desta ADR não é revista aqui: o assunto dela é o sidecar isolado, e o 68.0 era parâmetro
dentro da Decisão, motivado no Contexto pela CVE-2025-68616. O que muda é o número.

**A versão mínima do WeasyPrint passa a ser 70.0.** Duas razões, as duas encontradas pelo portão de
vulnerabilidade do sidecar quando ele passou a existir, e as duas com correção publicada em 70.0:

- **PYSEC-2026-3940** (GHSA-jf6q-chmf-3h3v, CVE-2026-55073). Dois canais do `write_pdf()` ignoram o
  `url_fetcher` do documento e constroem um `URLFetcher()` padrão novo, de modo que um fetcher
  restritivo definido no `HTML()` é contornado em silêncio: `xmp_metadata=[url]`, cuja URL é buscada
  e cujos bytes vão literalmente para dentro do PDF, e `stylesheets=[url_or_path]`. Isto atinge a
  camada 2 das três que esta ADR declara, e é a segunda vez que ela falha sem avisar.
- **PYSEC-2026-4311** (GHSA-r543-q48m-4c9j, CVE-2026-106443). O WeasyPrint entrega os bytes de
  imagem obtidos ao despachante genérico de formatos do Pillow sem restringir o formato de entrada;
  com Ghostscript no hospedeiro, o `EpsImagePlugin` do Pillow o invoca para rasterizar EPS ou
  PostScript controlado pelo atacante. Achado num pentest financiado pela NLnet, conduzido por
  Stefan Vink, da Radically Open Security, e o único de severidade alta daquele trabalho.

Nenhum dos dois era emergência nesta instalação, e vale dizer por quê, porque é a mesma razão que
decide o terceiro aviso abaixo: a única chamada em `render/app.py` é
`weasyprint.HTML(filename=..., base_url=..., url_fetcher=...)` seguida de `write_pdf(target=buf)`,
sem `stylesheets` e sem `xmp_metadata`, e a imagem do sidecar não instala Ghostscript. O salto é
mesmo assim a resposta certa, pela consequência que esta ADR já registrava: correção upstream que
não chega à instalação é correção que não existe, e um alcance que hoje não existe é propriedade do
código de hoje, não do próximo commit.

**O terceiro aviso fecha junto, e não por correção.** A **PYSEC-2026-3412** (GHSA-jhhc-3hcp-qhm5,
CVE-2026-49452) é injeção de CSS pelas dicas de apresentação do HTML: com elas ligadas, o atributo
`background` de um elemento é interpolado sem escape dentro de `background-image:url({...})` e o
resultado vai para o `tinycss2.parse_blocks_contents()`, o que permite injetar declarações CSS
arbitrárias. O parâmetro que habilita esse caminho, `presentational_hints`, tem padrão `False` e
nenhuma chamada o passa, e é por isso que ele nunca foi emergência aqui.

Ele estava previsto para ficar declarado em `.pip-audit-exceptions`, por não ter versão de correção
publicada, e a medição desfez a previsão. O registro do aviso declara `introduced: 0` e
`last_affected: 68.1`, com a lista enumerada de versões terminando em 68.1 e evento `fixed` nenhum:
o `fix_versions` vazio que o `pip-audit` reporta é consequência de não existir esse evento, e não de
o 70.0 estar afetado. Contra o conjunto pinado em 70.0 o `pip-audit` não reporta aviso nenhum, de
modo que declarar este identificador seria declarar o que o scanner não acusa mais, que é a terceira
direção de recusa do `vuln-python-exception-check`, aquela que faz a lista só encolher. O arquivo de
exceções fica como estava, e o que sustenta o fechamento é o piso, não uma linha.

**O que não muda.** `Requires-Python: >=3.10` do 70.0 continua compatível com o `python:3.12-slim`
preso por digest, e o piso do Pillow continua decisão deste repositório, porque o 70.0 declara
`Requires-Dist: Pillow >=9.1.0` sem teto. As três camadas e a recusa de subir abaixo do piso ficam
como estão; o que subiu é o número que as duas implementações comparam.
