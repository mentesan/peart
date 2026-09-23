# ADR 0019: Licença AGPL-3.0-only com DCO, e catálogos em CC-BY-SA-4.0

Status: Aceito
Data: 2026-09-23

Substitui a [ADR 0001](0001-licenca-apache-2.md) por inteiro.

## Contexto

A 0001 decidiu Apache-2.0 em 31/07/2026, antes do primeiro commit público. O repositório foi
publicado depois disso já sob AGPL-3.0-only: `LICENSE` é a AGPL, o `NOTICE` traz o aviso da AGPL, os
arquivos de código levam `SPDX-License-Identifier: AGPL-3.0-only` e o README descreve as duas camadas
de licenciamento. A decisão mudou na prática em agosto e não foi registrada, então este ADR registra o
que está distribuído, e não uma mudança a fazer.

Um ADR aceito que contradiz o `LICENSE` do repositório é o pior tipo de documento desatualizado: ele
não confunde o leitor, desinforma sobre obrigação jurídica de quem instala e de quem contribui.

**O argumento da 0001 contra a AGPL não se sustenta como foi escrito.** Ela afirmou que "qualquer
consultoria que modificasse o PEART passaria a ter obrigação de disponibilizar suas modificações", e
tratou isso como atrito para o usuário-alvo. A obrigação da seção 13 da AGPL alcança quem **modifica**
o programa **e** o oferece a usuários pela rede, e alcança esses usuários. Uma consultoria que instala
a versão publicada e expõe o portal aos clientes dela não tem nenhuma obrigação nova, porque não
modificou nada. Uma consultoria que modifica e expõe deve o código correspondente aos usuários daquela
instância, que são os clientes dela. O atrito existe, é mais estreito do que a 0001 descreveu, e é
exatamente o caso que a licença deve alcançar.

## Decisão

**1. O código-fonte é AGPL-3.0-only.** Copyleft de rede: distribuir, ou oferecer pela rede uma versão
**modificada**, obriga a oferecer o código correspondente sob a mesma licença. Uso comercial, serviço
sobre a versão não modificada, consultoria paga e reimplementação independente continuam livres.

**2. O conteúdo de `catalogs/` é CC-BY-SA-4.0**, com atribuição por fonte em `LICENSE-CATALOGS`. Parte
é derivada do OWASP WSTG 4.2 e do OWASP ASVS 5.0, ambos CC-BY-SA-4.0, e referencia identificadores CWE
da MITRE. Código e conteúdo têm licenças diferentes porque são obras diferentes, com comunidades e
obrigações de atribuição diferentes.

Os crosswalks de `catalogs/crosswalks/` são a exceção declarada: obra original do projeto, licenciada
**CC-BY-4.0**, sem compartilhamento pela mesma licença. Eles mapeiam identificadores públicos (NIST) e
citam identificadores CWE como fato referenciado, e a licença mais permissiva existe para que outra
ferramenta possa citá-los sem herdar obrigação.

**3. A procedência de contribuição continua por DCO com sign-off**, verificado no CI, como a 0001
decidiu. Nada aqui muda esse ponto.

**4. Uma licença comercial do núcleo, sem as obrigações da AGPL, pode ser oferecida à parte.** Isso é
possível enquanto a titularidade permitir relicenciar, o que o DCO sozinho não garante: contribuição
externa aceita sob AGPL não é relicenciável sem a concordância de quem a escreveu. A porta fica aberta,
com esse limite dito por escrito.

**5. "PEART" e o logo são marcas dos PEART Authors.** Nenhuma das licenças acima concede direito de
marca.

## Alternativas descartadas

**Manter Apache-2.0, como a 0001 decidiu.** Descartada pela consequência que a própria 0001 aceitou:
um terceiro pode fechar um fork e oferecê-lo como serviço sem devolver nada. Num produto cujo modo de
uso normal é justamente expor uma interface pela rede, é a AGPL que faz a diferença entre contribuir e
capturar.

**AGPL para tudo, catálogos incluídos.** Descartada porque os catálogos derivam de obras CC-BY-SA-4.0:
a licença deles não é uma escolha nossa na parte derivada, e ter duas licenças para conteúdo seria pior
que ter uma.

**CLA em vez de DCO.** Já descartada na 0001, e a razão continua: acordo assinado dá mais liberdade de
relicenciar e afasta o contribuidor ocasional, que é a maior parte da contribuição em projeto pequeno.
A consequência dessa escolha está na decisão 4.

## Consequências

Quem modifica e oferece pela rede deve o código correspondente aos usuários daquela instância. Quem
instala sem modificar não deve nada. Essa distinção precisa estar no README em linguagem de quem
instala, e não só na licença.

Arquivo `.go` novo nasce com `SPDX-License-Identifier: AGPL-3.0-only`; YAML novo em `catalogs/` nasce
declarando CC-BY-SA-4.0. Uma verificação automática desses dois cabeçalhos é candidata a alvo do
`make check`, e não existe hoje.

A relicenciamento comercial da decisão 4 fica limitado pela titularidade: enquanto o projeto for de um
autor só, é viável; a primeira contribuição externa aceita sem acordo próprio o restringe àquela parte
do código.

A 0001 passa a substituída. O texto dela não é editado além do status, como manda o `README` deste
diretório.
