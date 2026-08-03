# ADR 0009: TOTP obrigatório para contas internas

Status: Aceito
Data: 2026-07-31

## Contexto

Com o portal exposto à internet (ADR 0007) e a aplicação interna potencialmente também, dependendo
de como cada consultoria opera, a credencial de um pentester dá acesso ao passo a passo de
exploração de vulnerabilidades abertas em sistemas de terceiros.

Um produto que se propõe a documentar as falhas dos outros e não oferece segundo fator para as
próprias contas privilegiadas é indefensável na primeira revisão pública de segurança, que em
projeto open source acontece cedo.

## Decisão

TOTP conforme RFC 6238 é **obrigatório** para contas internas, com a exigência imposta também no
schema: uma conta interna ativa sem TOTP habilitado é recusada pelo banco.

Para contas de portal o segundo fator é opcional e habilitável pelo próprio usuário.

Segredos TOTP são cifrados em repouso com a chave mestra. Códigos de recuperação são guardados
apenas como hash e invalidados no uso. A verificação é limitada em taxa por conta.

## Alternativas descartadas

**Estrutura pronta com ativação na v2.** Reduziria o escopo, mas o custo de implementar TOTP em Go é
baixo, e "preparado mas desligado" costuma permanecer desligado.

**Somente senha.** Menor escopo possível, e a crítica pública seria imediata e correta.

**Obrigatório também para contas de cliente.** Descartado: o cliente é usuário ocasional, e forçar
segundo fator em quem entra três vezes por engajamento produz suporte de recuperação de conta
desproporcional ao risco, dado que o portal é somente leitura e não expõe conteúdo interno.

## Consequências

A criação de conta interna passa a ter uma etapa de inscrição de TOTP antes de a conta ficar ativa,
o que precisa estar previsto no fluxo de primeiro administrador.

Perda de dispositivo exige códigos de recuperação ou intervenção de administrador, e esse fluxo tem
que existir desde a v1, senão a obrigatoriedade vira armadilha.

A regra vive no schema e não apenas no código, então nenhum script administrativo, CLI ou migração
consegue criar uma conta interna ativa sem segundo fator.
