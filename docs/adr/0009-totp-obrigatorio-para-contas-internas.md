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

**Cifragem do segredo é assimétrica, por necessidade arquitetural, não por escolha (task C-02,
2026-08-22).** Segredos TOTP de conta INTERNA são cifrados em repouso com a identidade mestra da
instalação: a superfície interna (`internal/httpapi`) já detém essa identidade para servir evidência
e gerar relatório, então cifrar e decifrar o segredo ali custa nada de arquitetura nova. Segredos
TOTP de conta de PORTAL (cliente) permanecem em claro: o portal nunca detém, por desenho, a
identidade mestra (ADR 0007 — comprometer o `peart-portal` não pode dar acesso a chave de cifragem
nenhuma), e cifrar para uma identidade que o próprio verificador não possui tornaria o segundo fator
do portal irrecuperável, não mais seguro. A mitigação para o segredo de portal em claro é a mesma já
aceita para o banco inteiro (seção 7.1, 13): texto claro em repouso, LUKS no host cobre esse
cenário, e a conta de cliente é, por definição, de menor valor que uma conta interna — leitura, sem
acesso a `internal_only`, sem passo a passo de exploração. A cifragem em si acontece na camada de
cada superfície (`internal/auth.ConfirmAdminEnrollment`/`ConfirmAccountEnrollment` para a interna),
nunca em `internal/store`, que é compartilhado entre as duas e precisa continuar agnóstico a bytes
que só uma delas pode decifrar. Ver `docs/security-verification.md` para os testes que impõem isso.

Códigos de recuperação são guardados apenas como hash e invalidados no uso. A verificação é limitada
em taxa por conta.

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

**Consequência operacional da task C-02:** uma conta interna inscrita antes desta tarefa tem
`totp_secret_enc` em claro. O caminho de verificação passou a decifrar antes de checar o código, e
um segredo em claro não é um ciphertext `age` válido — o login TOTP dessa conta passa a falhar. Não
há migração que cifre o segredo existente (exigiria a identidade mestra em tempo de migração, frágil
e fora de escopo). A conta precisa de `ResetSecondFactor` (o fluxo de dispositivo perdido, já
existente) ou reinscrição. Em ambiente de desenvolvimento, o caminho mais simples é apagar o banco
local e refazer o bootstrap do zero (`peart serve` sobe sem administrador, o primeiro acesso cria um
novo já pela via cifrada); `make seed` não toca em conta interna nem em TOTP, então não é afetado por
esta lacuna.
