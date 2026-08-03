# ADR 0007: Separação das superfícies HTTP

Status: Aceito
Data: 2026-07-31

## Contexto

O cliente do pentest acessa um portal para acompanhar os achados publicados. Isso significa que uma
instalação contendo a lista consolidada de vulnerabilidades **abertas** dos clientes de uma
consultoria, com passo a passo de exploração e evidências que carregam credenciais, fica exposta à
internet, operada por equipes de maturidade operacional variável (ADR 0002).

É, provavelmente, o alvo mais atraente de toda a cadeia. A defesa não pode ser apenas uma camada de
autorização mais cuidadosa dentro do mesmo servidor, porque um único erro de roteamento ou de
verificação passa a ser alcançável de qualquer lugar do mundo.

## Decisão

Duas superfícies HTTP com processos, portas, roteadores, sessões e cookies distintos. Nenhuma rota é
registrada nas duas, e o processo do portal não importa o pacote de handlers da aplicação interna.

O portal abre o banco com `mode=ro` na DSN, imposto pelo driver. Não recebe a chave mestra de
cifragem. Não tem acesso de leitura ao diretório de evidências originais: serve exclusivamente as
renditions client_facing geradas na publicação, já com redação achatada de forma destrutiva.

Os contratos são arquivos separados, `api/openapi.yaml` e `api/openapi-portal.yaml`, com esquemas
escritos do zero e não derivados por filtragem dos internos.

## Alternativas descartadas

**Autorização por papel dentro de um único servidor.** É o desenho comum e o mais frágil aqui: toda
rota interna passa a ser alcançável da internet, e a segurança depende de nenhuma verificação estar
errada em nenhum handler, para sempre.

**Portal chamando a aplicação interna por API em vez de ler o banco.** Isolaria o dado de forma mais
completa, com o portal sem nenhum acesso ao banco. Foi descartado para a v1 por acrescentar um salto
de rede, um contrato interno a manter e um ponto de falha, em troca de um ganho marginal sobre o
`mode=ro` somado à ausência de chave e de acesso às evidências originais. Continua sendo a evolução
natural se o modelo de ameaça mudar.

**Permissão somente leitura no sistema de arquivos.** Não funciona bem com WAL, que exige escrita
nos arquivos auxiliares. A restrição pela DSN é o caminho prático.

**Esquemas do portal derivados dos internos por filtragem.** Descartado: basta um campo esquecido e
conteúdo interno vai para a internet. Campo que não existe no contrato não vaza do contrato.

## Consequências

A fronteira de confiança principal do sistema deixa de ser entre autenticado e anônimo e passa a ser
entre a superfície do portal e a superfície interna. Isso reorienta todo o `docs/security.md`.

Comprometer o processo exposto à internet não dá acesso a evidência original, à chave de cifragem, a
campo `internal_only`, nem a escrita no banco.

A separação reduz a superfície de roteamento e de autorização, **não** a de acesso ao arquivo do
banco: no nível do sistema de arquivos, o processo do portal ainda alcança o arquivo. Isso está
declarado explicitamente e não deve ser apresentado como mais do que é.

Custo de manutenção: dois roteadores, dois conjuntos de middleware e uma disciplina permanente de
não compartilhar handlers. Barato agora, caríssimo se feito depois, porque exigiria desmontar o
roteamento e reauditar toda a autorização.
