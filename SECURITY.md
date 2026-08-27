# Política de segurança

O PEART é uma ferramenta de segurança que hospeda dados de vulnerabilidade de terceiros. Levamos
relatos a sério e respondemos rápido.

## Como relatar

Use o canal privado de aviso de segurança do GitHub em **Security → Report a vulnerability** neste
repositório. Se preferir e-mail, escreva para `<mentesan@gmail.com>`.

**Não abra issue pública para vulnerabilidade.** Relatos não são discutidos publicamente antes de
haver correção disponível.

Inclua, na medida do possível: versão afetada, descrição do impacto, passos de reprodução, e o que
você considera a pior consequência realista. Prova de conceito ajuda, mas não é obrigatória.

## O que esperar

| Etapa                                  | Prazo alvo                       |
| -------------------------------------- | -------------------------------- |
| Confirmação de recebimento             | 3 dias úteis                     |
| Avaliação inicial e classificação      | 10 dias úteis                    |
| Correção ou plano de correção com data | 45 dias corridos                 |
| Divulgação pública coordenada          | Após a correção estar disponível |

Se não houver resposta dentro do prazo de confirmação, insista pelo outro canal antes de considerar
divulgação unilateral.

## Divulgação e crédito

Publicamos um aviso de segurança para toda vulnerabilidade corrigida que afete uma versão lançada,
com descrição, versões afetadas, versão corrigida e mitigação temporária quando existir.

Solicitamos CVE para vulnerabilidades que afetem versões lançadas e tenham impacto real de
segurança.

Quem relatou é creditado no aviso, salvo pedido em contrário.

## Escopo

Está no escopo qualquer falha em código deste repositório, nos artefatos de deploy publicados aqui,
ou na configuração padrão que o projeto entrega.

Está fora do escopo, e são limitações declaradas em `docs/security.md`, seção 13:

- o banco de dados ficar em texto claro, com cifragem de disco no host sendo recomendação do
  operador;
- o sistema não se defender do operador do host nem do administrador da instalação;
- ausência de proteção contra ataque volumétrico de negação de serviço, que é responsabilidade do
  proxy reverso e da infraestrutura;
- endurecimento de sistema operacional, TLS, firewall e segmentação de rede;
- comportamento de uma instalação que desabilitou controles padrão por configuração explícita.

Um relato apontando que uma dessas limitações existe será fechado com referência a este documento.
Um relato mostrando que uma delas é pior do que declaramos é bem-vindo e será tratado como falha de
documentação, no mínimo.

## Versões suportadas

Enquanto o projeto estiver antes da versão 1.0, apenas a última versão lançada recebe correção de
segurança.

## Dependências

O projeto acompanha avisos de segurança das próprias dependências, incluindo as do sidecar de
renderização. Vulnerabilidade em dependência que afete o PEART é tratada como vulnerabilidade do
PEART: publicamos aviso e lançamos versão com a dependência corrigida.

A versão mínima do WeasyPrint é verificada em tempo de execução, e não apenas declarada, porque
correção upstream que não chega à instalação é correção que não existe.
