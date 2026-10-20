# ADR 0024: Exceção datada no portão de vulnerabilidade

Status: Aceito
Data: 2026-10-20

## Contexto

Às 18:21 de 19/10/2026 o `govulncheck` dizia `No vulnerabilities found`. Às 18:58 do mesmo dia, mesmo
commit e árvore limpa, acusava `GO-2026-6688` e `GO-2026-6684` contra `github.com/xuri/excelize/v2
v2.11.0`. A base de dados mudou, a árvore não. O portão ficou vermelho sem que nada no repositório
tivesse sido tocado, e ficou vermelho sem saída imediata: `v2.11.0` é a última versão com tag, e as
correções que os dois avisos registram são pseudo-versões de master
(`v2.11.1-0.20260911060113-ea12859e43c6` e `v2.11.1-0.20260915055537-22f76f9acb94`).

A alcançabilidade foi medida na fonte, e é mais estreita do que "não lemos planilha":

- **`GO-2026-6684`** ("Excelize Decrypt: unrecoverable panics on malformed OLE/CFB encrypted
  workbooks", `CVE-2026-107214`, `GHSA-2j4c-ffch-9f23`) lista entre os símbolos afetados
  `File.WriteToBuffer`, que é exatamente o que o PEART chama em `internal/report/xlsx.go:68`. O
  `govulncheck` está certo em acusar. O que torna o defeito inalcançável é que o pânico vive no
  caminho de decifragem OLE/CFB, percorrido só com workbook protegido por senha, e nenhuma chamada
  desta árvore passa `excelize.Options`.
- **`GO-2026-6688`** ("Mutually-referencing array formulas recurse unboundedly", `CVE-2026-107216`,
  `GHSA-wp2g-vpjj-g53r`) não declara símbolos afetados, então o `govulncheck` rastreia o pacote
  inteiro e produz catorze caminhos, entre eles `strings.TrimSpace` e `sort.Slice`, que são artefato
  de devirtualização. O que torna o defeito inalcançável é que fórmula de matriz é a entrada que
  recursa, e nenhuma entra: `SetCellFormula` e `SetCellValue` não são chamados em lugar nenhum.

Nos dois casos a inalcançabilidade é **por valor**, não por grafo de chamadas, e é por isso que o
`govulncheck` não consegue enxergá-la: ele responde "este símbolo é alcançável", que é verdade, e não
"este valor chega aqui", que é a pergunta que decide.

## Decisão

O alvo `vuln` passa a aceitar exceções declaradas em `.govulncheck-exceptions`, versionado, uma por
linha, com identificador, data de expiração e razão. O veredito deixa de ser o código de saída do
`govulncheck` e passa a ser o do `vuln-exception-check`, que lê a saída `-format json`, separa o que
é alcançado por símbolo do que é só importado ou requerido, e reprova em três direções:

1. achado alcançado que ninguém declarou, que é o comportamento que o alvo já tinha;
2. exceção cuja data passou, nomeando identificador e data;
3. exceção para identificador que o `govulncheck` não acusa mais, para que a lista só encolha.

A terceira direção é a simetria que a `.line-length-allow` não tem e que a `emdash-guard` tem. Sem
ela a lista sobrevive ao motivo que a criou, e exceção que ninguém revisa é supressão permanente com
outro nome.

As duas exceções entram com expiração em **2026-11-30**, curta de propósito.

## Alternativas descartadas

**Fixar a pseudo-versão de master.** Descartada porque levaria árvore não revisada para dentro de uma
dependência que toca criptografia, para consertar um caminho que o PEART não alcança. O remédio é
maior que o achado, e num produto de segurança a procedência da dependência é parte da superfície.

**Esperar a `v2.11.1` com o portão vermelho.** Descartada, e é a pior das três. Portão vermelho que
todos sabem ignorar deixa de ser portão: foi o que aconteceu com a baseline do `emdash-guard` em
05/10, medindo nada em silêncio enquanto continuava verde. Uma exceção que expira é a única das três
que continua obrigando alguém a olhar numa data marcada.

## Consequências

**Achado novo passa a ter duas respostas possíveis, e as duas são visíveis no diff**: consertar, ou
declarar com prazo e razão. Isso é melhor que a terceira resposta que existia de fato, que é conviver
com o portão vermelho e aprender a ignorá-lo.

**O mecanismo autorizado é o mesmo que permite calar um achado real.** O prazo é a contenção, e a
revisão da linha é revisão de segurança como qualquer outra: o diff de `.govulncheck-exceptions` é o
artefato.

**A razão é a parte que envelhece mal, e ela é escrita para envelhecer alto.** Uma razão como "o PEART
não lê planilha" continuaria lendo como verdadeira no dia em que alguém acrescentasse um leitor, e o
risco voltaria sem nada para recusá-lo. Por isso as duas linhas nomeiam o símbolo alcançado e o valor
que nunca chega. Isso é convenção escrita e não mecanismo: a frase é prosa, e nenhuma checagem afere
que ela continua verdadeira. Fechar essa metade pede uma guarda própria, que afira na árvore que
nenhuma senha e nenhum leitor de workbook de terceiro existem fora de teste, e ela não entra aqui.

**A retirada é por medição, nunca por suposição.** Quando a `v2.11.1` sair, a exceção sai depois de
rodar o `govulncheck` contra a versão nova e ver o achado desaparecer, não porque a tag existe. A
razão é aferível na própria base: a correção registrada para os dois avisos é um commit de master
(`2.11.1-0.20260915055537-22f76f9acb94` e `2.11.1-0.20260911060113-ea12859e43c6`), e uma tag futura
só resolve se contiver aquele commit. Quem decide é a base de dados, não o número da versão, e a
única forma de perguntar a ela é rodar.
