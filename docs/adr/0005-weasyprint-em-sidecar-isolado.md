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
