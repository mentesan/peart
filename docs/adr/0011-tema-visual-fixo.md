# ADR 0011: Tema visual único e fixo

Status: Aceito
Data: 2026-07-31

## Contexto

Ficou em aberto se o tema visual do relatório seria único ou customizável por Perfil de Relatório,
com o caso de uso citado sendo a consultoria que exige a própria identidade visual e o cenário
white-label para clientes que revendem o serviço.

A questão deixou de ser apenas de escopo quando duas outras decisões foram tomadas. O motor de PDF
processa HTML derivado de conteúdo hostil (ADR 0005), e a instalação roda em ambiente de terceiros
que o projeto não audita (ADR 0002).

## Decisão

Tema único e fixo, versionado no repositório, com apenas três pontos parametrizáveis: logotipo,
cores de marca e texto de rodapé. Cada um é validado antes do uso, o logotipo como imagem pelo mesmo
pipeline de ingestão das evidências e as cores como valor de cor bem formado.

CSS, template ou markup fornecido pelo usuário não é aceito em nenhuma hipótese.

## Alternativas descartadas

**CSS customizável por Perfil.** Significa aceitar código de terceiros no pipeline de renderização.
Em um motor baseado em HTML, CSS não é decoração inerte: permite carregar recursos externos,
posicionar conteúdo fora da área visível e construir seletores que exfiltram dado por requisição de
rede. Reabriria exatamente a superfície de ataque que o ADR 0005 fecha com três camadas.

**Temas empacotados e revisados pelo projeto.** É a evolução correta para white-label, mas exige um
processo de revisão e de distribuição que não existe na v1. Fica registrada como a forma certa de
fazer isso quando a demanda aparecer.

## Consequências

White-label completo não é possível na v1. A parametrização cobre o caso comum, que é a consultoria
querer o próprio logotipo e as próprias cores.

O tema fica no repositório e evolui por PR, o que aproveita a decisão de licença permissiva e a
familiaridade da comunidade com CSS, um dos argumentos que sustentaram o ADR 0005.

Uma consultoria que precise de layout radicalmente diferente hoje tem duas saídas: manter um fork do
tema, o que a licença permite, ou usar o kit de conteúdo para montagem manual.
