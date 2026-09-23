# PEART — Formato de catálogo de Framework

Um Framework é o catálogo de metodologia que o pentester usa para registrar cobertura de teste.
Este documento define o arquivo, as regras de importação e como catálogos derivados de fontes
oficiais entram no projeto.

O schema correspondente está em `migrations/`. Os invariantes de dado estão em
`docs/data-model.md`. As regras de conteúdo hostil valem aqui como em qualquer outro lugar e estão
em `docs/security.md`.

---

## 1. Princípio: converter e importar são atividades diferentes

Transformar uma fonte oficial em catálogo do PEART é trabalho de contribuidor, feito offline, cujo
resultado é um arquivo versionado no repositório e revisado em PR.

Importar um catálogo para dentro de uma instalação é ler um arquivo local. Nada mais.

Manter as duas separadas elimina de uma vez a funcionalidade que todo mundo pede e que é uma
armadilha: "importar direto da URL oficial". Buscar na rede uma URL fornecida pelo usuário é SSRF a
partir do servidor, com aparência de conveniência, no mesmo processo que já guarda as
vulnerabilidades abertas dos clientes. Também elimina a fragilidade de parsing de fontes de terceiros
de dentro do produto: quando o WSTG mudar o formato do checklist, quebra um script no repositório e
não uma instalação em produção.

**O PEART nunca busca catálogo na rede.** O campo `source.url` é exibido, jamais requisitado.

---

## 2. O arquivo

Um arquivo YAML por catálogo. Extensão `.yaml`. Codificação UTF-8.

```yaml
schema: peart.framework/v1
family: wstg
version: "4.2"
locale: en
name: OWASP Web Security Testing Guide
description: >
  Metodologia de teste de segurança para aplicações e serviços web.
source:
  url: https://owasp.org/www-project-web-security-testing-guide/
  license: CC-BY-SA-4.0
  attribution: >
    Derived from the OWASP Web Security Testing Guide, licensed under CC BY-SA 4.0.
  retrieved: 2026-07-20
  converter: tools/wstg-import
suggested_asset_kinds: [web_app, api]
categories:
  - code: INFO
    name: Information gathering
    tests:
      - code: WSTG-INFO-01
        title: Conduct search engine discovery reconnaissance for information leakage
        description: |
          Campo opcional. Markdown restrito, mesmas regras de qualquer conteúdo do sistema.
      - code: WSTG-INFO-02
        title: Fingerprint web server
```

### Campos

| Campo | Obrigatório | Observação |
|---|---|---|
| `schema` | sim | Identificador de versão do formato. Hoje só `peart.framework/v1` |
| `family` | sim | Agrupa versões do mesmo catálogo. Minúsculas, hífen, sem espaço |
| `version` | sim | Versão da fonte, como string. `"4.2"`, não `4.2` |
| `locale` | sim | Idioma do conteúdo do catálogo, BCP 47 |
| `name` | sim | Nome exibido |
| `description` | não | Um parágrafo |
| `source.url` | não | Exibido, nunca requisitado pelo servidor |
| `source.license` | não | Identificador SPDX quando houver |
| `source.attribution` | condicional | Obrigatório quando `source.license` exige atribuição |
| `source.retrieved` | não | Data da conversão |
| `source.converter` | não | Qual script gerou o arquivo, para proveniência |
| `suggested_asset_kinds` | não | Sugestão de aplicabilidade. **Não** restringe vínculo |
| `categories[].code` | sim | Único dentro do catálogo |
| `categories[].name` | sim | |
| `categories[].tests[].code` | sim | Único dentro do catálogo. É o contrato, ver seção 3 |
| `categories[].tests[].title` | sim | |
| `categories[].tests[].description` | não | |

### Decisões de formato e por quê

**YAML e não JSON.** O arquivo é escrito e revisado por humanos em PR. Bloco de texto multilinha em
JSON é hostil de escrever e pior de revisar.

**Testes aninhados na categoria.** Elimina uma referência cruzada e permite que a ordem seja a
ordem do documento, em vez de um campo `position` que alguém precisa manter à mão e que sai errado
na primeira reordenação.

**Arquivo único e não diretório por categoria.** Um catálogo abrangente tem de cem a trezentas
entradas, o que cabe confortavelmente em um arquivo e mantém busca e revisão triviais.

**Sem severidade, sem recomendação, sem referências.** O trabalho do catálogo é enumerar o que
testar. Severidade é propriedade do achado, não do caso de teste; misturar os dois foi o erro que a
PRD já corrigiu em outro lugar.

**`locale` é parte da identidade.** O sistema não traduz conteúdo autorado, apenas a interface.
Uma consultoria que entrega relatório em português usa um catálogo em português, que é outro
arquivo, com mesma `family` e mesma `version`. Isso é consequência direta da decisão de i18n da PRD
e é melhor explícito do que descoberto tarde.

---

## 3. Códigos são contrato

`tests[].code` é identificador estável. Ele aparece no anexo de cobertura, é referenciado por
achados, e sobrevive a versões do catálogo.

Quando a fonte oficial publica identificador estável, usa-se o dela sem alteração:
`WSTG-ATHN-01`, `V2.1.1`. Quando a fonte não tem, quem escreve o catálogo atribui, e a partir daí
o código nunca muda.

Renumerar códigos é proibido. Se um caso de teste some em uma versão nova, o código dele não é
reaproveitado por outro.

---

## 4. Versionamento e mutabilidade

**Reimportar o catálogo semente corrige em vez de recusar.** O catálogo que a instalação embarca (o
"seed", trazido por `cmd/peart seed -catalog` ou por `POST /frameworks/bundled`) reconcilia por
identidade (`family`+`version`+`locale`) a cada reimport: `framework.id` e o `id` de toda categoria
e teste de caso sobreviventes nunca mudam; `name`, `description` e proveniência são atualizados a
partir do arquivo; um teste de caso que o arquivo não carrega mais e que já tem cobertura lançada
(`coverage.test_case_id` ou `finding.origin_test_case_id`) vira `is_active = 0` em vez de ser
apagado — a linha e a cobertura sobrevivem, só some da checklist ativa —; um teste de caso removido
sem nenhuma referência é apagado de fato. Isso vale mesmo depois de um engajamento ter adotado o
catálogo: a garantia que importa é que nenhum teste de caso já coberto perde seu id nem é apagado,
não que a linha do catálogo fique congelada byte a byte. É o que torna possível corrigir a
proveniência do WSTG (por exemplo, um mapeamento que apontava para um código que não existe na
versão estável do guia) numa bancada que já importou, e já adotou, a versão anterior.

Upload direto de arquivo por administrador (`POST /frameworks/import`) é uma operação diferente e
continua recusando com conflito de identidade sempre que `family`+`version`+`locale` já existir,
adotado ou não: um administrador subindo um arquivo cuja identidade colide com algo que já existe
não está corrigindo o catálogo embarcado, está tentando criar uma identidade já em uso. A
reconciliação acima só se aplica quando a linha existente já é, ela mesma, uma semente
(`framework.is_seed`); se a identidade já pertence a um upload de administrador, o reimport do seed
também recusa, para nunca sobrescrever silenciosamente um catálogo que alguém subiu manualmente.

**Versão nova é um framework novo.** Importar a versão 5.0 do WSTG não altera a 4.2: cria uma linha
nova, com a mesma `family`. Engajamentos antigos continuam apontando para a versão que adotaram, sem
migração de dado, e a interface agrupa as versões pela família para oferecer a mais recente em
engajamentos novos.

Isso resolve a lacuna que a PRD deixou em aberto com a solução mais barata que funciona: nenhuma
tabela de revisão de catálogo, nenhuma migração de cobertura, nenhuma regra especial. O custo é
alguma duplicação de linhas entre versões, o que é irrelevante em disco.

Migrar cobertura de uma versão para outra dentro do mesmo engajamento está fora da v1.

**Customização é derivação.** Uma consultoria que queira acrescentar checagens próprias ao WSTG não
edita o WSTG: deriva uma cópia com `family` própria, e o registro guarda de onde veio. É a mesma
regra da biblioteca de achados, pela mesma razão: nada muda retroativamente em relatório já
entregue.

---

## 5. Importação

Por upload autenticado de administrador, ou por CLI. Nunca a partir de URL.

Ordem de validação, cada passo antes do seguinte:

1. **Tamanho do arquivo** verificado antes de decodificar.
2. **Decodificação estrita**, rejeitando campo desconhecido. Isso pega erro de digitação do
   contribuidor com custo zero, além de fechar a porta para campo inesperado.
3. **Limites estruturais**: número máximo de categorias, de testes por catálogo e de bytes por
   campo de texto. Recusa de âncoras e aliases de YAML, que são o vetor clássico de expansão
   exponencial.
4. **`schema` reconhecido.** Valor desconhecido é recusado com a versão suportada, e não ignorado.
5. **Unicidade** de `code` de categoria e de teste dentro do catálogo.
6. **Atribuição obrigatória** quando `source.license` for uma licença que a exige.
7. **Conflito de identidade**: `family` mais `version` mais `locale` já existente é recusado no
   upload direto de administrador, incondicionalmente. No reimport do catálogo semente, a mesma
   identidade reconcilia em vez de recusar — ver seção 4 —, adotado ou não, desde que a linha
   existente já seja, ela mesma, uma semente; se não for, também recusa.
8. **Conteúdo**: `title` e `description` são Markdown restrito, sujeitos às mesmas regras de
   qualquer conteúdo do sistema.

Sobre o último ponto, vale ser explícito porque é fácil esquecer: o texto do catálogo **vai para o
anexo de cobertura entregue ao cliente**. É um contexto de saída como qualquer outro, não um dado
interno de configuração, e passa pelo mesmo escape por contexto descrito em `docs/security.md`,
seção 4.2.

Exportar um framework produz de volta um arquivo equivalente ao importado, o que torna o ciclo
verificável em teste.

---

## 6. Conversores de fonte oficial

Vivem em `tools/`, rodam na máquina do contribuidor, e produzem arquivos versionados em
`catalogs/`. Não são compilados no produto e não têm acesso a nenhuma instalação.

O que as fontes oferecem hoje, verificado em julho de 2026:

| Fonte | Formato disponível | Esforço de conversão |
|---|---|---|
| OWASP ASVS | CSV e JSON oficiais publicados no release | Baixo, a fonte já é estruturada |
| OWASP WSTG | `checklists/checklist.md` e um XLSX no repositório | Médio, parsing de Markdown |
| OWASP MASTG | Identificadores reorganizados recentemente | A confirmar antes de investir |
| PTES, OSSTMM | Sem forma legível por máquina | Catálogo escrito à mão uma vez |

Conversores previstos para a v1: **ASVS** e **WSTG**.

Um conversor é bem sucedido quando roda de novo sobre a mesma versão da fonte e produz um arquivo
byte a byte idêntico. Conversão não determinística transforma toda atualização em um diff ilegível.

---

## 7. Licenciamento

Ponto que muda uma decisão de produto e costuma ser descoberto tarde.

O WSTG é publicado sob CC BY-SA 4.0. Um catálogo derivado dele carrega essa licença, com exigência
de atribuição e de compartilhamento pela mesma licença. É por isso que `catalogs/` tem licença
própria, CC-BY-SA-4.0, separada da AGPL-3.0-only do código, com a atribuição por fonte em
`LICENSE-CATALOGS` (ADR 0019). Os crosswalks de compliance são a exceção declarada ali: obra original
do projeto, sob CC-BY-4.0.

O catálogo semente que acompanha a instalação é **original, escrito para o projeto**:
`catalogs/peart-web-baseline-1.0-en.yaml`, que declara `license: CC-BY-SA-4.0` como todo conteúdo de
`catalogs/`. Ele não deriva de obra de terceiro, e serve de exemplo canônico do formato.

Catálogos derivados de fontes externas ficam em `catalogs/`, cada um declarando `source.license` e
`source.attribution`, com um `LICENSE` próprio no diretório quando a licença de origem exigir. São
opcionais e importados por quem quiser.

---

## 8. Estrutura no repositório

```
catalogs/
  peart-web-baseline-1.0-en.yaml         semente, original, CC BY-SA 4.0
  owasp-wstg-4.2-en.yaml                 derivado, CC BY-SA 4.0, com atribuição
  owasp-asvs-5.0.0-en.yaml               derivado
  owasp-api-security-top-10-2023-en.yaml derivado
  techniques/                            técnicas do plano de execução, por idioma
  methodologies/                         metodologias, que ordenam técnicas em passos
  crosswalks/                            CWE para NIST 800-53 e para o nexo LGPD/GDPR
  LICENSE-CATALOGS                       licenças e atribuições dos derivados
  embed.go                               go:embed de tudo acima
tools/
  wstg-import/                           conversor, roda offline
  asvs-import/
```

Este documento descreve o formato dos catálogos de **framework**, que é o primeiro arquivo da lista.
Técnicas e metodologias são o plano de execução, com formato próprio e schema próprio (ver
`docs/data-model.md`, a nota do plano de execução); os crosswalks são dado de compliance, curado e
versionado à parte.

---

## 9. O que fica de fora

Mapeamento entre catálogos, do tipo "este teste do WSTG corresponde a este requisito do ASVS". É
útil e é uma funcionalidade inteira, com curadoria própria e manutenção contínua.

Isso continua fora deste formato, e não se confunde com dois vizinhos que existem hoje: a técnica do
plano de execução declara os códigos que ela investiga (`technique_mapping`, para WSTG, ASVS, APISEC
e CWE), e os crosswalks de compliance ligam CWE a controle de framework. Os dois vivem em catálogos
próprios, não no arquivo de framework descrito aqui.

Migração de cobertura entre versões de um mesmo catálogo dentro de um engajamento.

Catálogo com hierarquia de mais de dois níveis. Categoria e teste bastam, e a fonte que precisar de
mais profundidade se acomoda achatando o nível intermediário no nome da categoria.
