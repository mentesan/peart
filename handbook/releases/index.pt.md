# Releases

## Como um release é construído

Um release é cortado de uma tag de versão (`vMAIOR.MENOR.PATCH`). O commit marcado já passou pelo CI, então
o fluxo de release não repete a suíte de testes; ele constrói os binários Go puro cross-compilados para
`linux/amd64` e `linux/arm64`, produz um SBOM CycloneDX cobrindo os módulos Go e o front-end vendorizado,
faz checksum de cada artefato, e assina o manifesto de checksums, o SBOM e a imagem de container sem chave
com o cosign. A imagem é assinada pelo digest do conteúdo, não por uma tag que se move.

Tudo que você precisa para verificar um download está em
[Verificar a instalação](../installation/verifying.md).

Um passo do release não é automatizado, de propósito: **este site de documentação é republicado à
mão, a partir da tag do release.** Automatizar guardaria uma credencial de publicação ao alcance de
código de terceiro a cada release, risco maior que um site atrasado. A defasagem, então, é detectada
e não prevenida. Toda página deste site carrega no rodapé o ponto da história de que foi construída,
e os mesmos valores são servidos de forma legível por máquina em `/version.json`; uma
verificação agendada no repositório lê esse arquivo todo dia e reprova quando ele não nomeia o
último release. Se o rodapé abaixo mostrar algo diferente do release que você instalou, este site
está à frente ou atrás da sua cópia, e o repositório já sabe.

## Versionamento

O PEART segue versionamento semântico: o número maior muda numa mudança incompatível, o menor num recurso
retrocompatível, o patch numa correção. Uma versão de pré-release carrega um sufixo (por exemplo
`v1.2.0-rc1`), é publicada como pré-lançamento no GitHub e nunca vira a tag `latest` que uma instalação
nova puxa.

## Versões suportadas

Mantenha a instalação na última versão lançada. É esta a instrução operacional que esta página lhe
deve, e é tudo que esta página diz sobre o assunto.

Quais versões uma correção de segurança alcança, e como a vulnerabilidade de uma dependência é
tratada, são política, e a política tem uma casa só: a
[política de segurança](https://github.com/mentesan/peart/security/policy) do repositório. Ela não é
reafirmada aqui, para que não possa passar a dizer duas coisas. Para reportar uma vulnerabilidade, veja
[Reportar uma vulnerabilidade](../security/disclosure.md).

## Changelog

O [changelog](changelog.md) registra o que mudou entre versões.
