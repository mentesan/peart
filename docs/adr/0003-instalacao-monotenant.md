# ADR 0003: Instalação monotenant

Status: Aceito
Data: 2026-07-31

## Contexto

O rascunho da PRD deixou em aberto se o catálogo de Frameworks seria global à instalação ou
customizável por equipe. Essa lacuna era a pergunta sobre modelo de tenancy disfarçada de detalhe
de catálogo: só é possível respondê-la sabendo se uma instalação atende uma organização ou várias.

Tenancy contamina toda query, todo índice e toda verificação de autorização. É o retrofit mais caro
que existe em um sistema com esta forma, e adiar a decisão significa tomá-la por omissão.

## Decisão

Uma instalação atende uma consultoria. Não existe entidade Organização. Frameworks, biblioteca de
achados, perfis de relatório e usuários internos são globais à instalação.

**Cliente não é tenant.** `client` representa a organização contratante do pentest e serve de escopo
para as contas do portal, não de fronteira de isolamento entre operadores do sistema.

## Alternativas descartadas

**Multi-organização desde a v1.** Necessária caso o projeto pretendesse virar SaaS multi-cliente, o
que o ADR 0002 já descartou. O custo seria uma coluna de escopo em toda tabela raiz, a mesma coluna
em todo índice e uma classe inteira de falha de autorização entre organizações que precisaria de
teste próprio, tudo para atender a um cenário que não existe.

**Adiar a decisão.** Descartada porque adiar equivale a escolher monotenant sem registrar o porquê,
e depois descobrir isso no meio da implementação.

## Consequências

O schema fica limpo e as queries carregam apenas o escopo de engajamento, que existiria de qualquer
forma.

A lacuna sobre escopo do catálogo de Framework está resolvida por consequência: são globais.

Se multi-tenant vier no futuro, entra como coluna de organização nas tabelas raiz mais uma migração
de dados e uma revisão completa da camada de autorização. É trabalho conhecido e delimitado, não um
salto no escuro, mas é caro e essa é a contrapartida aceita.

Uma consultoria que precise isolar equipes hoje faz isso com instalações separadas, o que é barato
dado o modelo de distribuição do ADR 0002.
