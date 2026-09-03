# Verificar a instalação

## Os binários

```
peart version
peart-portal version
```

## Assinaturas de release

Todo release assina seu manifesto de checksums e seu SBOM sem chave (keyless) com o cosign, publicado no
log de transparência público do Sigstore. Não há chave pública a buscar; a identidade é o fluxo de
release. Verifique o manifesto:

```
cosign verify-blob \
  --certificate-identity-regexp 'https://github.com/mentesan/peart/.*' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --signature checksums.txt.sig --certificate checksums.txt.pem \
  checksums.txt
```

Depois confira os binários contra o manifesto verificado:

```
sha256sum --check --ignore-missing checksums.txt
```

O SBOM é assinado da mesma forma; verifique o `sbom.json` com seu `sbom.json.sig` e `sbom.json.pem`.

## A imagem de container

A imagem é assinada pelo digest do conteúdo, não por uma tag que se move:

```
cosign verify \
  --certificate-identity-regexp 'https://github.com/mentesan/peart/.*' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  ghcr.io/mentesan/peart@<digest>
```

## O bill of materials do software

O SBOM do release é um documento CycloneDX listando cada módulo Go e cada pacote de front-end
vendorizado. Leia-o para ver exatamente de que um dado release é construído; a [Segurança do ciclo de
desenvolvimento](../security/sdlc.md) explica como ele é produzido.

## A instalação está funcionando quando

A superfície interna responde na porta dela atrás do proxy, o primeiro acesso pede para criar o
administrador e inscrever o TOTP, e um relatório gerado renderiza pelo sidecar. Se a geração de relatório
falhar, confira que o sidecar de renderização está de pé e que o token dele bate dos dois lados.
