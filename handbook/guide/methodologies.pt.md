# Metodologias e catálogos

## Catálogos são globais

Técnicas, metodologias e frameworks vivem num catálogo global à instalação, não por engajamento. Você
importa um catálogo uma vez e todo engajamento pode adotar dele. É por isso que editar o mapeamento de
uma técnica no catálogo flui para todo achado que a vincula: há uma fonte, não uma cópia por engajamento.

## Importar um catálogo

Um catálogo é importado de um arquivo no formato que a ferramenta sob `tools/` produz (os catálogos de
técnica e de metodologia, e a procedência de framework que declaram). A importação registra a procedência
e a licença do próprio catálogo, então um relatório pode citar de qual versão de cada padrão externo os
códigos vêm. Como as técnicas carregam mapeamentos para WSTG, ASVS e CWE, um catálogo bem-formado é o que
torna a derivação de conformidade possível adiante.

## Vincular uma metodologia, adotar frameworks

São dois atos, em duas telas, sobre dois tipos de coisa diferentes no catálogo.

Um engajamento vincula uma metodologia, no cockpit. É isso que popula o navegador de metodologia do
cockpit com as etapas e técnicas dela, em ordem de execução, para o pentester ter um plano a seguir.
Vincular outra substitui a anterior; há um plano por vez.

Um engajamento adota frameworks, e pode carregar mais de um quando o escopo pede (por exemplo um
baseline web mais um conjunto específico de API). Framework é um checklist de casos de teste, e o que
ele compra é a matriz de cobertura, não uma ordem de trabalho.
[Metodologias e técnicas](../concepts/methodologies.md) é onde a diferença está posta.

## Manter o catálogo honesto

O catálogo é dado, versionado, com procedência declarada. Quando você propõe uma técnica ou metodologia
nova, ela passa pela mesma disciplina de qualquer conteúdo de catálogo: ver
[Propor uma técnica ou metodologia](../contributing/catalogs.md). O ponto é que o que conduz um relatório
é um catálogo citável e versionado, não texto ad-hoc digitado num engajamento.
