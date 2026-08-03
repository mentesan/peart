# ADR 0002: Distribuição open source auto-hospedada

Status: Aceito
Data: 2026-07-31

## Contexto

Duas topologias eram possíveis: o PEART como serviço operado centralmente, com clientes assinando
acesso, ou como software que cada consultoria instala e opera na própria infraestrutura.

A escolha determina quase tudo o que vem depois. Serviço operado centralmente permite absorver
dependências pesadas no pipeline de build e iterar sem coordenação com usuários. Software instalado
por terceiros transforma cada dependência de runtime em um chamado de suporte em ambiente que o
projeto não controla, e torna os padrões de instalação uma questão de segurança e não de
conveniência.

## Decisão

O PEART é instalado e operado pela própria consultoria. Não há oferta gerenciada oficial na v1.

Docker Compose é o caminho de instalação primário e documentado. Unit do systemd é alternativa
suportada, com os dois artefatos versionados no repositório e não descritos apenas em documentação.

## Alternativas descartadas

**Serviço gerenciado.** Concentraria em um único operador os dados de vulnerabilidade aberta de
múltiplas consultorias e dos clientes delas, o que é uma responsabilidade desproporcional ao
tamanho do projeto e um alvo de valor difícil de justificar.

**Somente binário sem orquestração.** Seria mais elegante, mas a escolha de motor de PDF (ADR 0005)
introduz um sidecar, e um sidecar sem arquivo de orquestração pronto vira instalação manual
propensa a erro, especialmente na parte de isolamento de rede.

## Consequências

Cada dependência de runtime tem custo de suporte real. Nenhuma entra sem justificativa explícita.

Padrão inseguro na instalação é uma falha de produto, não de operação: sem credencial padrão,
criação obrigatória de administrador no primeiro acesso, recusa de subir em HTTP sem flag explícita.

Os artefatos de deploy carregam controles de segurança que não podem ser deixados a critério do
operador, com destaque para a rede sem saída do renderizador (ADR 0005).

Atualização é ação do operador. Isso exige política clara de versionamento, migrations idempotentes
e notas de upgrade, porque não existe deploy central para corrigir uma instalação defasada.
