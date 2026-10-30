# Metodologias e técnicas

## Técnica

Uma técnica é uma coisa que você testa, com um objetivo, um procedimento, a evidência que espera, uma
descrição de comportamento seguro, e orientação de remediação. Técnicas são **globais à instalação**:
vivem num catálogo compartilhado entre engajamentos, não copiadas em cada um. Cada técnica carrega
**mapeamentos** para padrões externos (OWASP WSTG, OWASP ASVS, MITRE CWE), e são esses mapeamentos que
permitem a um achado herdar códigos CWE e, pelo crosswalk de conformidade, os frameworks de controle
relacionados. Uma técnica sem mapeamento não contribui nada para compliance, o que é um sinal que vale
enxergar.

## Metodologia

Uma metodologia é um conjunto ordenado de **etapas**, e cada etapa vincula um conjunto de técnicas em
ordem de posição. É o plano do que testar e em que sequência. Um engajamento vincula **no máximo uma**
metodologia, e o cockpit renderiza as etapas e técnicas dela nessa ordem de execução. Vincular outra
substitui a anterior: o engajamento tem um plano por vez, como um pentest tem um.

## Metodologia não é framework

As duas palavras se confundem com facilidade, e o produto as mantém separadas. Framework é uma taxonomia
de casos de teste, publicada por outra gente (OWASP WSTG, OWASP ASVS) ou derivada de uma delas para esta
instalação. Um engajamento adota os frameworks que o escopo pedir, vários ao mesmo tempo, e o que adotar
um compra é a matriz de cobertura: o que o checklist espera, contra o que de fato foi coberto aqui.
Metodologia é o plano ordenado que este engajamento executa, vinculado no cockpit, e dele existe um só.

A técnica é o que une os dois sem torná-los a mesma coisa. Uma técnica carrega os próprios mapeamentos
para os padrões externos, então uma metodologia cujas etapas executam técnicas mapeadas para o WSTG é um
plano alinhado ao WSTG; o plano continua não sendo o checklist, e vincular outro plano não muda quais
padrões um achado cita.

## Cobertura

Cobertura é o registro do que você de fato testou. Para cada técnica contra cada ativo, a cobertura
carrega um status: `not_tested`, `tested_no_finding`, `tested_with_finding`, ou `not_applicable`. Marcar
algo como `not_tested` ou `not_applicable` fora do padrão exige um motivo, então uma lacuna de cobertura
é sempre explicada, não silenciosa. A cobertura é o que o cockpit conduz e contra o que o progresso do
engajamento é medido.

## Por que a técnica é o eixo

Porque as técnicas carregam os mapeamentos, e cobertura e achados são registrados contra elas, a técnica
é o eixo entre execução e relatório. Trabalhar uma técnica produz cobertura; um achado vincula técnicas;
os vínculos carregam os mapeamentos; os mapeamentos conduzem os controles de conformidade no relatório.
Acerte os vínculos de técnica e o resto se deriva sozinho.
