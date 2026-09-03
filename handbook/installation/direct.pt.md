# Instalação direta

O PEART é distribuído como dois binários Go estáticos, `peart` (a superfície interna que o pentester
usa) e `peart-portal` (a superfície somente leitura que o cliente usa), mais um sidecar de renderização
em Python que transforma o HTML do relatório em PDF. Esta página instala os binários direto num host
Linux. O caminho por container fica em página própria; a instalação direta é a escolha certa para um
host endurecido ou auditado, onde ter menos partes móveis já é uma propriedade de segurança.

Não existe credencial padrão. No primeiro acesso o PEART exige que você crie o administrador,
incluindo a inscrição do segundo fator.

## Método 1, binários assinados de release (recomendado)

Cada release marcado publica binários cross-compilados para `linux/amd64` e `linux/arm64`, um
manifesto `checksums.txt`, um `sbom.json` em CycloneDX e assinaturas Sigstore para os dois. Baixe os
binários da sua arquitetura junto com `checksums.txt`, `checksums.txt.sig` e `checksums.txt.pem` na
[página de releases](https://github.com/mentesan/peart/releases).

Verifique a assinatura do manifesto antes de confiar nele. O release é assinado sem chave (keyless)
com o cosign, então não há chave pública a buscar; a identidade é o próprio fluxo de release:

```
cosign verify-blob \
  --certificate-identity-regexp 'https://github.com/mentesan/peart/.*' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --signature checksums.txt.sig --certificate checksums.txt.pem \
  checksums.txt
```

Depois confira os binários contra o manifesto verificado e instale:

```
sha256sum --check --ignore-missing checksums.txt
sudo install -m 0755 peart-linux-amd64        /usr/local/bin/peart
sudo install -m 0755 peart-portal-linux-amd64 /usr/local/bin/peart-portal
peart version
```

A página [Verificar a instalação](verifying.md) mostra como verificar a assinatura do SBOM e a imagem
de container da mesma forma.

## Método 2, `go install`

Com um toolchain Go na versão que o `go.mod` do projeto declara, instale os dois comandos a partir do
fonte sem clonar:

```
go install github.com/mentesan/peart/cmd/peart@vX.Y.Z
go install github.com/mentesan/peart/cmd/peart-portal@vX.Y.Z
```

Fixe a tag de versão exata em vez de `@latest`, para você saber o que compilou. Esse caminho compila na
sua máquina e não carrega as assinaturas do release, então prefira o Método 1 quando quiser os
artefatos assinados e atestados.

## Método 3, a partir do fonte

Para quem contribui, ou para compilar dentro de um ambiente isolado a partir de um checkout auditado:

```
git clone https://github.com/mentesan/peart.git
cd peart
make build          # produz bin/peart e bin/peart-portal
```

A compilação é cross-compilação pura sem CGO (ADR 0004), então compilar para outra arquitetura Linux
exige apenas `GOOS`/`GOARCH`, não uma segunda máquina nem emulação.

## Próximos passos

1. [Primeira execução e configuração](configuration.md), o arquivo de config, os caminhos que o PEART
   lê e escreve, e a chave mestra de cifragem gerada no primeiro boot.
2. [Rodar como serviço (systemd)](service.md), as units de `deploy/systemd/`, incluindo o isolamento de
   rede obrigatório do sidecar de renderização.
3. [TLS e proxy reverso](tls.md).

O sidecar de renderização é obrigatório, e o isolamento de rede dele não é opcional. Não rode uma
instalação real a partir de `make run`; esse caminho local existe para desenvolvimento e omite o
isolamento que as units de systemd carregam.
