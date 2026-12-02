# ADR 0026: A assinatura de release é publicada como bundle Sigstore

Status: Aceito
Data: 2026-12-02

## Contexto

Até a `v0.9.0-rc1` o release publicava, para cada artefato assinado, um par de arquivos: a assinatura
destacada (`checksums.txt.sig`) e o certificado de curta vida que a emitiu (`checksums.txt.pem`). O
procedimento de verificação documentado passava esse par pelas flags `--signature` e `--certificate`,
escrito por extenso em sete lugares da árvore.

As duas assinaturas da `v0.9.0-rc1` verificam, e verificam com aviso:

    Flag --signature has been deprecated, please use --bundle to provide a signature
    Flag --certificate has been deprecated, please use --bundle with --trusted-root to provide the
    public certificate

A medição que precede esta decisão tem quatro resultados, e o primeiro deles reposiciona os outros
três.

**Quem assina e quem verifica são versões maiores diferentes do cosign.** O `release.yml` instala o
cosign pela `sigstore/cosign-installer`, fixada por commit, e não passa entrada de versão em nenhum
dos dois jobs: roda, portanto, o padrão daquela action, que é o **cosign v2.5.2**. Quem verifica
instala o cosign de hoje, que é a série v3. O aviso acima não vem da versão que assina: o
`cmd/cosign/cli/options/verify.go` da v2.5.2 não marca nenhuma das duas flags como obsoleta, e a
v3.1.6 reproduz as duas linhas exatamente. Na v3 o par é obsoleto nas duas pontas, porque lá o
`sign-blob` também marca `--output-signature` e `--output-certificate` como obsoletos, com a mesma
mensagem apontando para o `--bundle`.

**Existem duas formas de bundle na versão que assina.** O `--bundle` sozinho escreve o bundle antigo
do cosign; o bundle Sigstore, que carrega todo o material de verificação, exige `--new-bundle-format`.
Na v2.5.2 essa flag tem padrão `false` (`cmd/cosign/cli/options/signblob.go:81`, com o TODO do próprio
projeto para invertê-lo); na v3 o padrão é `true` e a flag passa a ser obsoleta, descrita como "this
will be the only supported format in future versions".

**Verificar um bundle Sigstore exige raiz de confiança, e quem verifica não a fornece.** O
`cmd/cosign/cli/verify/verify_blob.go` da v2.5.2 carrega a raiz do caminho passado em
`--trusted-root` quando ele existe (linha 144) e, quando não existe, busca o `trusted_root.json` do
repositório TUF do Sigstore (linha 154). Com o bundle novo o material é obrigatório: a linha 165
recusa com "trusted root is required when using new bundle format" se ele estiver vazio. O
`--trusted-root` é, portanto, para quem não alcança o TUF, e não parte do procedimento normal. A
flag de formato também não precisa aparecer na verificação, porque a v2.5.2 detecta o formato pelo
próprio arquivo (`checkNewBundle`, linha 111).

**A versão mínima que lê o que passamos a publicar é a 2.4.2.** A detecção automática aparece na
2.4.2 e não existe na 2.4.1. A 2.4.0 é a primeira versão cujo `verify-blob` lê o formato novo, mas só
se quem verifica acrescentar `--new-bundle-format`, que não é o comando documentado. A 2.3.0 não lê.

A troca acontece antes da 1.0 e não depois porque o comando de verificação é contrato público. Quem
baixar a 1.0 vai colar aquele comando num script, e o script para de funcionar no dia em que o cosign
remover as flags que já estão obsoletas na série que as pessoas instalam. Antes da 1.0 não existe base
instalada para proteger e a troca custa um commit; depois dela custa quebrar automação de terceiro.

## Decisão

O release publica, para cada artefato assinado, **um bundle Sigstore**: `checksums.txt.bundle` e
`sbom.json.bundle`. O par `.sig` mais `.pem` deixa de ser publicado, sem período de transição.

A produção usa `cosign sign-blob --yes --new-bundle-format --bundle <arquivo>.bundle <arquivo>`. A
flag de formato é obrigatória enquanto a action instalar a v2.5.2, e torna-se redundante, sem deixar
de funcionar, quando o padrão dela passar para a série v3.

O procedimento documentado é um comando só, sem flag obsoleta e sem flag de formato, idêntico nos sete
lugares a menos do idioma:

    cosign verify-blob \
      --certificate-identity-regexp 'https://github.com/mentesan/peart/.*' \
      --certificate-oidc-issuer https://token.actions.githubusercontent.com \
      --bundle checksums.txt.bundle \
      checksums.txt

A versão mínima, 2.4.2, é dita nas páginas de verificação do handbook, nas duas línguas, porque quem
instala o PEART precisa saber o que precisa ter. Ela aparece só lá: número repetido em sete lugares é
número que deriva, e as outras páginas apontam para aquela em vez de copiá-lo.

A verificação da imagem não muda. Ela usa `cosign verify` contra o digest, com as flags de identidade
e de emissor, e nenhuma delas é obsoleta em nenhuma das duas séries.

O que é assinado também não muda: o manifesto de checksums e o SBOM, como antes.

## Alternativas descartadas

**Publicar as duas formas por um período.** Mantém viva na documentação exatamente a forma que esta
decisão existe para aposentar, e entrega ao leitor dois procedimentos sem nada que diga qual é o
certo. Base instalada que justificaria a transição não existe, porque não houve 1.0.

**Publicar o bundle antigo do cosign**, isto é, `--bundle` sem `--new-bundle-format`. Custaria uma
flag menos hoje e escolheria o formato que está saindo: é o caminho que a v3 chama de legado e
substitui, e é o que a mensagem de obsolescência da própria flag de formato anuncia. A versão mínima
seria mais baixa, mas a baixa custa o formato errado.

**Fixar a versão do cosign na action**, passando `cosign-release` para uma v3, de modo que o
`--bundle` sozinho já produza o formato novo. É decisão sobre a versão maior da ferramenta que assina,
não sobre o formato do artefato, e nada nesta árvore mede hoje o que aquela troca move. Fica como
decisão própria, e esta ADR não a toma.

## Consequências

Quem verificar com cosign anterior à 2.4.2 recusa o bundle. É o custo que a decisão empurra para quem
verifica, e é por isso que o número está na documentação e nesta ADR em vez de ficar num relatório.

Quem verificar um release anterior continua precisando do comando antigo. A `v0.9.0-rc1` já publicada
carrega o par `.sig` e `.pem`, e a documentação descreve o procedimento do release corrente, não os
dois.

A verificação passa a exigir a raiz de confiança de forma dura. No caminho antigo, uma busca do TUF que
falhasse apenas avisava e seguia com os alvos individuais embutidos; com o bundle novo, material de
confiança vazio é erro. Para quem verifica atrás de rede que bloqueia o espelho TUF do Sigstore, isso
troca um aviso por uma recusa, e a saída é o `--trusted-root` com um arquivo obtido por fora. O
procedimento normal já dependia de rede para consultar o log de transparência, então a mudança é de
grau e não de natureza.

O comando em sete lugares continua sem mecanismo que o mantenha igual. A população é pequena e a
derivação é pior aqui do que em outros lugares da árvore, porque o leitor é externo e não tem como
saber qual dos sete está certo. Medir essa população e decidir se ela merece guarda está registrado no
relatório da tarefa que escreveu esta ADR.

Nada disto prova que o release publicado contém o bundle e que ele verifica. A primeira tag depois
deste commit é o que prova, e o procedimento documentado tem de ser rodado contra o artefato real antes
da 1.0 sair.
