# ADR 0022: Vocabulário de mapeamento do achado

Status: Aceito
Data: 2026-10-06

## Contexto

O código de um mapeamento de achado é texto livre do ponto de vista da validação: o servidor exige
apenas que não seja vazio. Duas perguntas sobre esse vocabulário voltaram de uso real e precisavam de
decisão registrada, porque as duas já têm resposta no código e a razão de cada uma vivia só em
comentário.

A primeira é a forma do código de `cwe`. A derivação de compliance casa por `CWE-<número>` exatamente,
porque todas as entradas de `catalogs/crosswalks/cwe-nist-800-53-rev5-1.0.yaml` usam essa forma e
`findingCWEs` (`internal/store/compliance.go`) passa o código gravado direto para a derivação. Um
código escrito de outro jeito não deriva nada.

A segunda apareceu quando um achado real trouxe `other ASVS-16.2.5` digitado à mão: se o ASVS deveria
virar taxonomia de mapeamento própria.

## Decisão

**1. A forma canônica normaliza na escrita e não recusa.** `canonicalCuratedCode` e `curatedCodeForms`
(`internal/store/finding_mapping_union.go`) convertem, para `cwe` e `capec`, qualquer das grafias
comuns digitadas à mão (dígitos nus, ou o prefixo em qualquer caixa seguido de hífen ou espaço) para a
forma publicada. Um código que a forma não reconhece é guardado como digitado, **sem erro**.

Duas razões, independentes uma da outra.

A primeira já estava no comentário da função: recusar exigiria uma lista de identificadores válidos,
que é dado que envelhece. O pentester pode ter razão para o que digitou, e o sistema não tem como
saber.

A segunda é deste ADR, e é sobre a forma da rota, não sobre o dado: mapeamento é gravado por um PUT
que substitui o conjunto inteiro. Recusar por forma prenderia quem tem um código antigo fora de forma:
ele não conseguiria editar nenhum mapeamento daquele achado sem antes consertar um código que não está
mexendo. A recusa custaria mais a quem já tem o problema do que a quem está criando um.

Normalizar é na escrita, nunca na leitura, porque o par gravado é a chave pela qual a união deduplica e
pela qual uma exclusão é registrada: uma forma arrumada só na exibição deixaria as duas discordando.

**2. O ASVS não vira taxonomia de mapeamento.** O PEART já o modela como catálogo de framework, com
família, versão e locale próprios, via `tools/asvs-import`. Uma referência ASVS pertence à metodologia
ligada ao achado, onde carrega versão. Digitada como `other ASVS-16.2.5` ela não carrega versão
nenhuma, e a numeração do ASVS mudou entre a 4.0.3 e a 5.0: o mesmo código aponta para controles
diferentes dependendo da versão, e o documento entregue ao cliente não diz qual. Continuar aceitando
`other ASVS-16.2.5` é consequência de `other` não ter forma, não endosso: o par fica gravado como foi
digitado e nada o interpreta.

## Alternativas consideradas

**Recusar na escrita o código `cwe` fora da forma.** Descartada pelas duas razões da decisão 1. Chegou
a ser implementada e descartada antes de entrar: o teste
`TestSetFindingMappingsStoresCuratedCWEInCanonicalForm` afirma o contrário desde a task
`CURATED-CODE-CANONICAL-FORM`, e reverter aquela decisão custaria mais do que o problema que ela
resolve.

**Normalizar também na leitura, ou normalizar o que a forma não reconhece.** Descartada porque a
chave de deduplicação e de exclusão é o par gravado, e porque normalizar o não reconhecido exigiria
adivinhar a intenção: `CWE-532 ou 117` não tem adivinhação certa.

**ASVS como taxonomia própria.** Descartada por 2: nasceria sem versão, e o ASVS renumerou entre 4.0.3
e 5.0. O lugar que carrega versão já existe.

## Consequências

Um código `cwe` fora da forma continua sendo aceito e continua não derivando controle nenhum. Isso é
silencioso por construção, e é o que a task THE-EMPTY-COMPLIANCE-SAYS-WHY resolve do outro lado: o
chip daquele código passa a ser marcado na tela do pentester, porque é ali que ele olha quando acredita
ter classificado. O sinal é de exibição, decidido no cliente a partir da união que o card já desenha,
e não muda a escrita nem o contrato da API.

A derivação vazia tem duas causas diferentes que a tela passa a distinguir: nenhuma CWE deste achado
consta do crosswalk embarcado, que é limite conhecido dele, ou o código está fora da forma e por isso
não é procurado. Nenhuma das duas é erro de classificação, e o texto na tela diz isso.

O portal e o relatório entregue ao cliente não ganham nenhum dos dois sinais: eles são para quem
classifica, não para quem lê o laudo.
