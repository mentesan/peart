# ADR 0012: Markdown restrito como formato de conteúdo

Status: Aceito
Data: 2026-07-31

## Contexto

Os campos de conteúdo do PEART recebem, por definição, texto hostil: o pentester documenta payloads
de XSS, SQLi, SSTI e deserialização porque é isso que precisa registrar. O mesmo texto tem que
aparecer íntegro em cinco contextos de saída diferentes, sem jamais ser executado em nenhum deles.

O formato de armazenamento precisava ser decidido uma única vez, porque afeta editor, API,
renderização de PDF, exportação em planilha e kit de montagem manual.

## Decisão

Subconjunto restrito de CommonMark, definido por allowlist e não por denylist, especificado em
`docs/security.md`, seção 4.3.

O texto é armazenado **bruto**, byte a byte como digitado. Não há escape na entrada. O escape
acontece na saída, específico para cada contexto.

HTML bruto **não é interpretado e não é removido**: o parser de HTML bruto é desabilitado, de modo
que a marcação seja tokenizada como texto comum e escapada na renderização.

Imagem só por referência interna a uma evidência do próprio achado. Link restrito aos esquemas
`http`, `https` e `mailto`.

## Alternativas descartadas

**Armazenar HTML.** Transformaria cada campo em uma superfície de sanitização permanente e tornaria
impossível saber se o que está no banco é conteúdo ou marcação.

**Escapar na entrada.** É o erro clássico: produz duplo escape, corrompe a evidência que o cliente
precisa ler e cria um estado em que ninguém mais sabe se o dado armazenado está escapado.

**CommonMark completo.** Inclui HTML bruto, que é justamente o que não pode ser interpretado.

**Texto puro sem formatação.** Inviabiliza bloco de código, que é o elemento mais usado em descrição
técnica de achado.

## Consequências

O corolário operacional é forte e precisa de teste: **silenciar um payload é tão errado quanto
executá-lo**, porque destrói a evidência. Se `<script>alert(1)</script>` foi digitado, esse texto
aparece visível na tela e no PDF.

Isso tem uma armadilha concreta. A configuração padrão de várias bibliotecas de Markdown em Go,
quando o modo inseguro não está ativado, **omite** o HTML bruto em vez de escapá-lo. Sem teste
explícito, a evidência desaparece do relatório em silêncio. O teste é requisito de merge.

Um conjunto de payloads de referência versionado no repositório passa por todos os contextos de
saída em teste de tabela, verificando duas propriedades: o payload aparece íntegro e não é
interpretado. Esse arquivo é um artefato de segurança do projeto, e acrescentar um vetor a ele ao
descobrir uma classe nova faz parte da correção.

Cada contexto de saída novo obriga a estender a tabela da seção 4.2 do `docs/security.md` e a suíte
de payloads. A planilha é o caso menos óbvio: célula iniciada por `=`, `+`, `-` ou `@` vira fórmula
ao abrir, e precisa de neutralização.
