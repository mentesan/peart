# PEART — Prompts de implementação

> Este documento é **histórico**, congelado em 12/08/2026. Ele guarda os prompts de implementação que
> construíram a v1, um por tarefa de `docs/implementation-plan.md`, também histórico. As convenções
> permanentes citadas aqui continuam vivas no `CLAUDE.md`; os prompts em si não descrevem o sistema de
> hoje.

Um prompt por tarefa de `docs/implementation-plan.md`. Copie o bloco citado, cole no Claude dentro
do VSCode, uma tarefa por sessão.

**Por que os prompts são curtos.** As exigências permanentes (Effective Go, erro explícito,
`context.Context`, teste obrigatório, escopo de um commit, liberdade para discordar) estão no
`CLAUDE.md`, seção "Protocolo de tarefa", que o agente lê a cada sessão. Repeti-las aqui sessenta
vezes produziria prompts longos que o modelo passa a folhear. Cada prompt abaixo carrega só o que é
específico da tarefa: o contrato, o critério de aceite e a armadilha conhecida.

**Contexto a abrir.** Cada tarefa lista os arquivos a manter abertos. Abrir a documentação inteira
em toda tarefa dilui a atenção do modelo e não melhora o resultado.

---

## Fase 0: fundação e descoberta de risco

### 0.1 Esqueleto compilável

Contexto: `CLAUDE.md`, `go.mod`, `Makefile`

> Tarefa 0.1 do plano de implementação. Deixe o repositório compilando e o `make check` verde, sem
> implementar funcionalidade.
>
> Resolva o `go.mod` com `go mod tidy`. O módulo é `github.com/mentesan/peart` e o piso é Go 1.26,
> ambos já aplicados. Crie os diretórios de pacote do layout descrito no `CLAUDE.md` com um arquivo
> de comentário de pacote em cada um. `cmd/peart` e `cmd/peart-portal` sobem com um subcomando
> `version` e nada mais.
>
> Ajuste o `Makefile` e o CI apenas onde eles referenciam algo que ainda não existe, mantendo os
> alvos e os jobs. Não remova job de CI para fazê-lo passar: se um job não pode rodar ainda, diga
> qual e por quê.

### 0.2 Validar `internal/content`

Contexto: `internal/content/`, `testdata/payloads/payloads.yaml`, `docs/adr/0012-*.md`

> Tarefa 0.2 do plano. O pacote `internal/content` foi escrito sem nunca ter sido compilado. Sua
> tarefa é fazê-lo passar, corrigindo o que estiver errado, sem afrouxar nenhuma asserção.
>
> Rode `go test ./internal/content/ -v` e trabalhe até os 36 vetores passarem.
>
> A hipótese mais provável de falha está em `markdown.go`: o transformador que converte HTML bruto
> em texto usa API do goldmark que pode ter mudado de versão, e a propriedade crítica é que
> `ast.String` seja escapado na renderização. O teste que importa é o `TestPayloadHTML`, que falha
> de duas formas distintas: payload interpretado, que é grave, e payload silenciado, que é
> igualmente grave porque destrói a evidência que o pentester documentou.
>
> Se a única forma de fazer passar for afrouxar um teste, não afrouxe: explique o conflito.

### 0.3 Fechar lacunas do `content`

Contexto: `internal/content/`, `docs/security.md` seção 4.2

> Tarefa 0.3 do plano. Complete a cobertura dos contextos de saída da tabela em `docs/security.md`
> seção 4.2 que ainda não têm função no pacote.
>
> Acrescente testes de fronteira que o corpus não cobre por natureza: string vazia, string só com
> caracteres removíveis, entrada exatamente no limite de tamanho e um byte acima, e conteúdo que já
> começa com apóstrofo no contexto de planilha.
>
> Não invente contexto novo. Se perceber que falta um contexto na tabela, proponha o acréscimo ao
> documento em vez de implementá-lo por conta.

### 0.4 Spike do tema em CSS ⇉

Contexto: `render/`, `compose.yaml`, `docs/adr/0005-*.md`

> Tarefa 0.4 do plano. Construa o primeiro tema de relatório em CSS e meça o esforço real.
>
> Escreva um HTML de fixture com três achados de severidades diferentes, uma matriz com shading, uma
> imagem de evidência mais larga que a coluna de texto, e um bloco de código longo o bastante para
> quebrar de página. Escreva o CSS do tema em `web/theme/` usando CSS Paged Media, e gere o PDF pelo
> sidecar do `compose.yaml`.
>
> O que interessa não é o PDF bonito, é a resposta a quatro perguntas, que você deve responder por
> escrito ao final: como o WeasyPrint quebra tabela entre páginas, o que acontece com a imagem
> larga, se cabeçalho e rodapé com número de página funcionam como esperado, e quanto tempo isso
> custou. Se algo não tiver solução razoável em CSS, diga agora.
>
> Nenhum CSS aceita entrada de usuário. O tema é fixo, com logotipo, cores e rodapé como únicos
> parâmetros.

### 0.5 Confirmar FTS5 ⇉

Contexto: `docs/data-model.md` seção 9, `go.mod`

> Tarefa 0.5 do plano. Responda se a build do driver SQLite puro Go escolhido inclui FTS5.
>
> Escreva um teste descartável que crie uma tabela virtual FTS5 e faça uma busca. Se funcionar,
> registre a confirmação em `docs/data-model.md`. Se não funcionar, escreva um ADR curto com o plano
> B, avaliando índice invertido próprio contra `LIKE` com índice auxiliar, e recomende um.
>
> Não adote um driver com CGO para resolver isso: compilação estática e cruzada é a razão do ADR
> 0004 e não está em negociação nesta tarefa.

---

## Fase 1: domínio, sem I/O

### 1.1 Tipos e enums

Contexto: `migrations/0001_init.sql`, `docs/prd.md` seção 4

> Tarefa 1.1 do plano. Crie `internal/domain/types.go` com os tipos enumerados do sistema:
> severidade, classe de achado, estado de verificação, disposição, estado de publicação, status de
> cobertura, tipo de ativo, tipo de teste, resultado de reteste e status de engajamento.
>
> Cada tipo é um `string` nomeado com constantes, uma função de conversão a partir de string que
> devolve erro para valor fora do domínio, e um `Valid()` bool. Os valores são exatamente os do
> `CHECK` correspondente na migration: divergência entre schema e código é bug silencioso.
>
> Severidade precisa de ordenação explícita para a matriz mestra, e a ordem é por gravidade, não
> alfabética.
>
> Nada aqui faz I/O e nada aqui importa outro pacote do projeto.

### 1.2 Máquina de verificação

Contexto: `docs/data-model.md` seção 4.2, `internal/domain/`

> Tarefa 1.2 do plano. Implemente em `internal/domain/verification.go` a derivação do estado de
> verificação de um achado a partir da lista de retestes, exatamente conforme a tabela de
> `docs/data-model.md` seção 4.2.
>
> Escreva o teste de tabela primeiro. Cobertura obrigatória: lista vazia, cada um dos três
> resultados isolado, e a transição para reaberto, que depende de existir um reteste efetivo
> anterior na história e não apenas do último resultado. Inclua um caso com dois retestes na mesma
> data, para fixar que o desempate é por instante de criação.
>
> Não exponha nenhuma função que escreva esse estado. Ele é derivado, e só o serviço de reteste o
> persiste, dentro da mesma transação da mutação.

### 1.3 Identificadores

Contexto: `docs/data-model.md` seção 5, `migrations/0001_init.sql`

> Tarefa 1.3 do plano. Implemente em `internal/domain/ids.go` a geração de identificadores.
>
> ULID para chave primária, com a garantia de ordenação lexicográfica temporal. Código de
> engajamento no formato ano e sequência, por exemplo `2026-014`. Identificador de exibição do
> achado no formato `<código do engajamento>-<sequência de dois dígitos>`, por exemplo `2026-014-07`.
>
> Teste que a ordenação lexicográfica de ULIDs gerados em sequência corresponde à ordem temporal, e
> que a sequência de achado passa de 99 sem quebrar o formato de forma ambígua. Decida e documente o
> comportamento acima de 99 em vez de deixá-lo implícito.
>
> Esses identificadores são imutáveis para sempre. Não escreva nada que os recalcule.

### 1.4 Snapshot canônico e hash

Contexto: `docs/adr/0006-*.md`, `migrations/0001_init.sql`

> Tarefa 1.4 do plano. Implemente em `internal/domain/revision.go` a serialização canônica dos
> campos client_facing de um achado e o hash SHA-256 desse snapshot.
>
> Canônico significa que a mesma entrada semântica produz sempre os mesmos bytes: chaves ordenadas,
> sem espaço supérfluo, sem depender da ordem de iteração de mapa. É esse hash que decide se uma
> publicação cria revisão nova, então instabilidade aqui vira revisão duplicada em produção.
>
> Teste que reordenar campos na estrutura de entrada não altera o hash, e que alterar um único
> caractere de conteúdo altera.
>
> Campo `internal_only` não entra no snapshot. Se entrar, ele vaza para o portal.

### 1.5 Diff de campos entre revisões

Contexto: `internal/domain/revision.go`, `docs/prd.md` seção 5.2

> Tarefa 1.5 do plano. Implemente a comparação entre dois snapshots, devolvendo a lista ordenada de
> nomes de campo que mudaram.
>
> É o que a interface exibe após uma publicação. Ninguém digita esse resumo: ele é calculado.
>
> Teste com campo alterado, campo esvaziado, campo preenchido pela primeira vez, e nenhuma
> alteração. Os nomes devolvidos são os do contrato da API, não os nomes das colunas nem os campos
> da struct Go, porque é a interface que os exibe.

### 1.6 Resolução de perfil

Contexto: `docs/prd.md` seção 10, `migrations/0001_init.sql`

> Tarefa 1.6 do plano. Implemente em `internal/domain/profile.go` a resolução de visibilidade de
> campo: dado um perfil de relatório e um achado, quais campos entram na saída.
>
> A regra é padrão do perfil, sobrescrito pela exceção por achado quando existir. A tabela de
> exceção é esparsa por natureza.
>
> Teste a precedência nas quatro combinações, e teste que um campo `internal_only` nunca é visível
> em perfil destinado ao cliente, mesmo que uma exceção tente habilitá-lo. Essa última é a regra que
> um dado malformado no banco poderia violar.
>
> Não construa motor de regras. Se sentir vontade de generalizar, essa vontade é o próprio erro.

### 1.7 Estado de publicação

Contexto: `docs/data-model.md` seção 4.1

> Tarefa 1.7 do plano. Implemente a derivação do estado de publicação de um achado a partir das duas
> colunas que o determinam: ponteiro de revisão publicada e indicador de alterações pendentes.
>
> Três estados: rascunho, publicado, publicado com edição em andamento. Não existe coluna de estado,
> e criar uma seria introduzir um dado que pode divergir.
>
> Teste as quatro combinações possíveis das duas colunas, inclusive a combinação sem sentido
> (pendente sem revisão publicada), decidindo e documentando como ela é tratada.

---

## Fase 2: persistência

### 2.1 Abertura e pragmas

Contexto: `docs/data-model.md` seção 2, `docs/adr/0004-*.md`

> Tarefa 2.1 do plano. Implemente `internal/store/db.go` com a abertura do banco.
>
> Os pragmas WAL, `foreign_keys`, `busy_timeout` e `synchronous` valem por conexão e vão no
> construtor do pool, não em chamada solta. Uma conexão sem `foreign_keys` ignora em silêncio todas
> as chaves estrangeiras do schema, incluindo as cascatas do expurgo.
>
> Escreva um teste que abra o pool, force várias conexões simultâneas e verifique com
> `PRAGMA foreign_keys` que o valor está efetivo em todas. Testar a configuração não basta: teste o
> efeito.
>
> Exponha também a abertura em modo somente leitura, com `mode=ro` na DSN, que o portal usará.

### 2.2 Runner de migrations

Contexto: `migrations/`, `internal/store/db.go`

> Tarefa 2.2 do plano. Implemente o aplicador de migrations em `internal/store/migrate.go`, com
> `go:embed` do diretório `migrations/`.
>
> Aplica em ordem lexicográfica, uma transação por arquivo, registrando a versão em
> `schema_migration`. Reexecutar não reaplica. Arquivo novo entre dois já aplicados é um erro e deve
> ser recusado com mensagem clara, não aplicado fora de ordem.
>
> Teste: aplicação em banco vazio, reaplicação idempotente, e detecção de arquivo faltante em
> relação ao que já foi registrado.

### 2.3 Base do store

Contexto: `CLAUDE.md`, `docs/data-model.md` seção 6

> Tarefa 2.3 do plano. Implemente a base de `internal/store`: tipo `Store`, execução em transação
> com rollback garantido em erro e em panic, e os helpers de consulta.
>
> Duas regras estruturais valem para todo o pacote e é aqui que elas ganham forma. Toda função de
> acesso a dado de engajamento recebe escopo explícito como parâmetro, e nenhuma query existe fora
> deste pacote.
>
> Escreva o helper de transação de modo que esquecer o rollback seja impossível, não apenas
> desaconselhado.

### 2.4 Cliente, engajamento e ativo

Contexto: `migrations/0001_init.sql`, `api/openapi.yaml`

> Tarefa 2.4 do plano. Implemente o CRUD de cliente, engajamento, ativo, contato e IP de origem.
>
> O código do engajamento é atribuído pelo servidor e é imutável: nenhum caminho de atualização
> pode alterá-lo. A sequência de achado do engajamento é monotônica e nunca decrementa, nem quando
> um achado é excluído.
>
> Teste que excluir um cliente com engajamento vivo é recusado, e que a exclusão de engajamento
> cascateia para a árvore de conteúdo.

### 2.5 Achado, criação e leitura

Contexto: `migrations/0001_init.sql`, `internal/domain/`

> Tarefa 2.5 do plano. Implemente criação, leitura e atualização da cópia de trabalho do achado.
>
> Na criação, `seq` vem do contador do engajamento e `display_id` é derivado dele, ambos dentro da
> mesma transação, ambos imutáveis a partir daí. Criar a partir de item de biblioteca **copia** os
> campos: guarde a origem e a versão apenas para estatística, e nunca referencie.
>
> Teste que alterar o item de biblioteca depois não altera o achado, e que dois achados criados
> concorrentemente no mesmo engajamento recebem sequências distintas.

### 2.6 Publicação transacional

Contexto: `docs/adr/0006-*.md`, `docs/ux-flows.md` seção 5, `internal/domain/revision.go`

> Tarefa 2.6 do plano. Implemente a publicação de um achado em `internal/store/publish.go`. É a
> operação mais delicada do sistema.
>
> Em uma transação: validar o rascunho, calcular o hash canônico, comparar com o da revisão
> publicada, e só então inserir a revisão nova, apontar o ponteiro e zerar o indicador de pendência.
>
> Critérios que precisam de teste próprio: publicar com campo obrigatório vazio é recusado e não
> cria revisão, deixando a anterior intacta; publicar duas vezes sem alteração cria apenas uma
> revisão; o número da revisão é sequencial sem buraco; e nenhuma operação atualiza ou exclui uma
> revisão existente.
>
> Escreva também o teste que prova a garantia de produto: enquanto a edição está pendente, a leitura
> pela revisão publicada devolve o conteúdo anterior, byte a byte.

### 2.7 Trava de edição

Contexto: `docs/ux-flows.md` seção 5.3, `migrations/0001_init.sql`

> Tarefa 2.7 do plano. Implemente aquisição, renovação e liberação da trava de edição de achado.
>
> Primeiro editor vence. Trava vencida por inatividade é considerada inexistente e assumida pelo
> próximo, com registro em auditoria. Administrador pode liberar à força, também auditado.
>
> Teste a corrida: duas aquisições simultâneas, apenas uma vence. Teste que uma trava vencida não
> bloqueia, porque sem isso um navegador fechado trava o achado para sempre.

### 2.8 Reteste e recomputação

Contexto: `internal/domain/verification.go`, `docs/adr/0013-*.md`

> Tarefa 2.8 do plano. Implemente o registro e a exclusão de ciclos de reteste.
>
> Toda mutação de reteste recalcula o estado de verificação do achado **na mesma transação**. Essa é
> a única função do sistema autorizada a escrever nessa coluna.
>
> O caso que se esquece, e que precisa de teste: excluir o reteste mais recente recalcula a partir
> dos anteriores, o que pode reverter de corrigido para aberto ou reaberto.
>
> Verifique também que nenhuma outra função do pacote escreve nessa coluna, e diga como você
> garantiu isso.

### 2.9 Cobertura e ação em massa

Contexto: `docs/prd.md` seção 7.2, `migrations/0001_init.sql`

> Tarefa 2.9 do plano. Implemente a cobertura de teste, incluindo a ação em massa por categoria.
>
> A ação em massa escreve linhas com origem `bulk` e **pula** as linhas com origem `manual`. A
> resposta informa quantas foram escritas e quantas foram preservadas, porque sem isso o usuário
> marca uma categoria inteira e não entende por que alguns itens não mudaram.
>
> Teste que um item ajustado individualmente sobrevive a uma ação em massa posterior na categoria, e
> que status exigindo motivo sem motivo é recusado antes de qualquer escrita.

### 2.10 Auditoria

Contexto: `docs/security.md` seção 9, `migrations/0001_init.sql`

> Tarefa 2.10 do plano. Implemente a trilha de auditoria.
>
> Apenas inserção. Nenhum caminho de código atualiza ou exclui, e o pacote não deve expor função que
> permita isso. O campo de detalhe carrega identificadores e contadores, nunca valor de campo de
> conteúdo: uma auditoria que copie o texto do achado vira uma segunda cópia não cifrada do ativo
> mais sensível do sistema.
>
> As colunas de engajamento e de cliente são intencionalmente sem chave estrangeira, para que o
> registro do expurgo sobreviva ao expurgo. Teste isso explicitamente.

### 2.11 Comando `fsck`

Contexto: `docs/adr/0013-*.md`, `docs/security.md` seção 8

> Tarefa 2.11 do plano. Implemente o subcomando de verificação de integridade.
>
> Ele reporta: evidência cujo arquivo sumiu, evidência cujo hash não confere, rendition obsoleta em
> relação à anotação, e divergência entre o estado de verificação armazenado e o recalculado a
> partir dos retestes.
>
> A última é a razão de o comando existir: o estado é derivado mas armazenado, e esta é a rede de
> segurança dessa escolha. Saída legível por humano, código de saída diferente de zero quando houver
> divergência, e nenhum conteúdo de campo impresso.

### 2.12 Backup e restore

Contexto: `docs/security.md` seção 8, `Makefile`

> Tarefa 2.12 do plano. Implemente backup e restore.
>
> O backup usa `VACUUM INTO` ou a API de backup do SQLite. Copiar o arquivo em uso é proibido e
> produz corrupção silenciosa sob WAL. O artefato leva banco, evidências, renditions e um manifesto
> com versão de schema, versão do PEART e hash de cada arquivo, tudo cifrado.
>
> O comando **recusa** incluir o arquivo de chave mestra. Se a chave viajar com os dados, a cifragem
> é teatro.
>
> Restore separado para banco e arquivos. Restaurar só o banco não pode quebrar nada: evidência
> ausente é uma condição prevista. Escreva o teste de ciclo completo que o CI executa.

---

## Fase 3: criptografia e evidências

### 3.1 Chave mestra e envelope

Contexto: `docs/security.md` seção 7, `docs/adr/0008-*.md`

> Tarefa 3.1 do plano. Implemente `internal/crypto`: geração da identidade mestra no primeiro boot,
> gravação em arquivo com modo 0600, e carregamento a partir de caminho de configuração.
>
> A chave nunca vai para o banco, nunca aparece em log, em erro, em resposta de API ou em despejo de
> configuração. Escreva o teste que percorre a saída do comando de configuração procurando o valor
> da chave.
>
> Implemente também o comando explícito de exportação, com aviso claro de que perder a chave
> significa perder todas as evidências.

### 3.2 Chave por engajamento

Contexto: `docs/adr/0008-*.md`, `migrations/0001_init.sql`

> Tarefa 3.2 do plano. Implemente a identidade por engajamento, com a chave privada cifrada pela
> mestra e guardada no banco.
>
> A propriedade que justifica essa separação, e que precisa de teste: destruir a chave do
> engajamento torna o material daquele engajamento ilegível, inclusive um arquivo cifrado antes da
> destruição. É o mecanismo de expurgo por retenção.

### 3.3 Cifragem de arquivo

Contexto: `docs/security.md` seção 7.2

> Tarefa 3.3 do plano. Implemente a cifragem e decifragem de arquivo em fluxo.
>
> Use uma construção de fluxo já revisada pela comunidade em vez de encadear AES-GCM à mão: o
> particionamento correto de arquivo grande com nonce por bloco é exatamente onde implementação
> caseira falha.
>
> Teste com arquivo maior que o buffer de leitura, e teste que um byte alterado no meio do arquivo
> cifrado faz a decifragem falhar em vez de devolver dado corrompido.

### 3.4 Ingestão de evidência

Contexto: `docs/security.md` seção 5, `docs/adr/0010-*.md`

> Tarefa 3.4 do plano. Implemente o pipeline de ingestão, na ordem exata da seção 5 do documento de
> segurança.
>
> Pontos que não podem ser invertidos nem omitidos: o limite de tamanho é aplicado antes de ler o
> corpo; o tipo vem de magic bytes e o `Content-Type` do cliente é ignorado para toda decisão; as
> dimensões são verificadas antes da decodificação completa, contra bomba de descompressão; imagem é
> **reencodada**, o que destrói payload embutido e metadados de uma vez; o nome em disco é aleatório
> e não carrega nada do nome original.
>
> Teste com uma imagem carregando dado após o marcador de fim, provando que o reencode o elimina.
> Teste que uma imagem declarando dimensões absurdas é recusada antes de consumir memória.

### 3.5 Anotação

Contexto: `docs/prd.md` seção 14, `api/openapi.yaml`

> Tarefa 3.5 do plano. Implemente a persistência das anotações sobre evidência: retângulo, seta,
> texto e tarja de redação, como dado estruturado sobre a imagem original.
>
> Guarde também o hash canônico do conjunto de formas, que é o que detecta rendition obsoleta na
> publicação. Valide as coordenadas contra as dimensões reais da imagem.

### 3.6 Rendition destrutiva

Contexto: `docs/prd.md` seção 14, `docs/ux-flows.md`

> Tarefa 3.6 do plano. Implemente a geração da versão client_facing da evidência, com as marcações
> achatadas de forma **destrutiva**.
>
> O gatilho depende do dono da evidência: evidência de achado gera rendition na publicação do
> achado; evidência de reteste gera no momento em que o reteste é registrado, e nesse caso a
> rendition não referencia revisão nenhuma. Ver `docs/data-model.md` seções 6 e 8.
>
> A região tarjada não pode existir no arquivo entregue. Sobreposição em camada entrega a credencial
> sob o retângulo preto, e esse é o incidente que encerra contrato.
>
> O teste precisa examinar os pixels: preencha uma região da imagem original com uma cor conhecida,
> aplique uma tarja sobre ela, e verifique na rendition que aquela cor não ocorre mais em nenhum
> pixel da região. Verificar que o arquivo existe não prova nada.
>
> Remova os metadados também da rendition.

### 3.7 Expurgo

Contexto: `docs/security.md` seção 10, `internal/crypto/`

> Tarefa 3.7 do plano. Implemente o expurgo de engajamento.
>
> Remove a árvore de conteúdo, apaga arquivos de evidência, renditions e relatórios em disco, e
> destrói a chave do engajamento. Exige confirmação por digitação do código do engajamento.
>
> Teste que após o expurgo nenhuma consulta devolve dado do engajamento, que os arquivos sumiram do
> disco, e que o registro de auditoria do próprio expurgo continua lá.

---

## Fase 4: autenticação

### 4.1 Senha

Contexto: `docs/security.md` seção 3.2

> Tarefa 4.1 do plano. Implemente hash e verificação de senha com Argon2id, parâmetros em
> configuração com padrões seguros documentados.
>
> Comparação em tempo constante. Formato de armazenamento que carregue os parâmetros, para permitir
> reidratação quando eles mudarem.
>
> Teste que dois hashes da mesma senha diferem, que a verificação aceita a senha certa e recusa a
> errada, e que um hash gerado com parâmetros antigos ainda valida.

### 4.2 Sessão

Contexto: `docs/security.md` seção 3.3, `docs/adr/0007-*.md`

> Tarefa 4.2 do plano. Implemente sessões.
>
> Token de 256 bits de `crypto/rand`, armazenado apenas como hash. Timeout de inatividade e absoluto.
> Rotação do identificador na autenticação, para eliminar fixação. Invalidação de todas as sessões
> do usuário em troca de senha, alteração de TOTP e desativação de conta.
>
> As duas superfícies usam nomes e caminhos de cookie distintos, de modo que um cookie do portal
> nunca seja enviado à aplicação interna. Teste isso.

### 4.3 TOTP

Contexto: `docs/adr/0009-*.md`, `migrations/0001_init.sql`

> Tarefa 4.3 do plano. Implemente TOTP conforme a RFC 6238, com passo de 30 segundos e tolerância de
> uma janela.
>
> Segredo cifrado em repouso com a chave mestra. Códigos de recuperação guardados só como hash e
> invalidados no uso. Verificação limitada em taxa por conta.
>
> Implemente o fluxo de perda de dispositivo desde já: sem ele, a obrigatoriedade vira armadilha.
> Teste que um código já usado é recusado e que um código da janela anterior é aceito uma única vez.

### 4.4 Limitação de taxa

Contexto: `docs/security.md` seção 3.2

> Tarefa 4.4 do plano. Implemente limitação de tentativas por conta e por origem, com atraso
> progressivo.
>
> A propriedade que precisa de teste é a que se esquece: a mensagem de erro e o tempo de resposta
> são idênticos para conta inexistente e para senha incorreta. Diferença mensurável entre os dois
> casos é enumeração de contas.

### 4.5 Primeiro boot

Contexto: `docs/ux-flows.md` seção 3

> Tarefa 4.5 do plano. Implemente a configuração inicial da instalação.
>
> Enquanto não houver administrador, toda rota redireciona para a criação dele, e nenhuma outra é
> servida. A inscrição do TOTP acontece na mesma sequência, e a conta só fica ativa depois disso.
> Exiba os códigos de recuperação uma única vez, com confirmação explícita.
>
> Teste que recarregar a página no meio do fluxo não deixa uma conta ativa sem segundo fator.
> Teste que não existe credencial padrão em nenhum caminho de código.

---

### 4.6 Contas e inscrição

Contexto: `docs/adr/0009-*.md`, `api/openapi.yaml` seção de usuários, `migrations/0001_init.sql`

> Tarefa 4.6 do plano. Implemente a criação e a gestão de contas, com CLI antes de rota HTTP.
>
> Uma conta interna nasce inativa e só fica utilizável depois que a pessoa completa a inscrição do
> TOTP, o que o `CHECK` do schema já impõe. O administrador nunca escolhe a senha de outra pessoa:
> a criação devolve um link de inscrição de uso único e vida curta, exibido uma vez.
>
> Implemente também o reset de segundo fator por administrador, que desativa a conta e emite novo
> link. Sem ele a obrigatoriedade do ADR 0009 vira armadilha: um telefone perdido tranca a pessoa
> para sempre.
>
> Não existe exclusão de conta. Desative por `is_active`, o que revoga todas as sessões, e mantenha
> a linha para preservar autoria em achados, revisões e auditoria.
>
> Subcomandos: criar conta, listar, desativar e resetar segundo fator. A CLI existe para destravar
> operação e recuperação sem depender da interface.

## Fase 5: superfície interna

### 5.1 Roteador com autorização declarada

Contexto: `docs/security.md` seção 3.4, `api/openapi.yaml`

> Tarefa 5.1 do plano. Esta tarefa vem antes de qualquer rota de negócio e define como todas serão
> registradas.
>
> Implemente o roteador sobre o `net/http.ServeMux` moderno, sem dependência de terceiro. O registro
> de uma rota **exige** a declaração explícita de quem pode alcançá-la, e uma rota sem declaração
> impede a inicialização do processo, verificado no boot e não em tempo de requisição.
>
> Escreva o teste que registra uma rota sem declaração e espera que a construção do roteador falhe.
> É esse teste que impede que a regra vire recomendação.

### 5.2 Erros em problem+json

Contexto: `api/openapi.yaml`, `docs/security.md` seção 4.2

> Tarefa 5.2 do plano. Implemente o formato único de erro, conforme a RFC 9457, com o esquema do
> contrato.
>
> Nenhum erro devolvido ao usuário revela caminho de arquivo, versão de dependência ou identificador
> interno. O detalhe completo vai para o log estruturado, com identificador de correlação que aparece
> na resposta.
>
> Teste com um erro de banco realista, verificando que a mensagem devolvida não contém o texto do
> erro original.

### 5.3 Middleware base

Contexto: `docs/security.md` seções 3.3 e 11

> Tarefa 5.3 do plano. Implemente a cadeia de middleware: cabeçalhos de segurança, CSRF, limitação
> de taxa, auditoria de acesso e recuperação de panic.
>
> A CSP não tem `unsafe-inline` nem `unsafe-eval`. Isso é restrição de arquitetura de front-end e
> não configuração, e será a regra mais violada por conveniência na fase 8.
>
> A auditoria registra identificadores, nunca valor de campo de conteúdo. O middleware de panic
> devolve erro genérico e registra o rastreamento no log, sem vazá-lo na resposta.

### 5.4 Paginação por cursor

Contexto: `api/openapi.yaml`

> Tarefa 5.4 do plano. Implemente a paginação por cursor opaco.
>
> O cursor é opaco para o cliente e não deve ser construível por ele. A ordenação por ULID dá
> estabilidade sem coluna extra.
>
> Teste a propriedade que importa: inserir um registro entre duas páginas não faz um item aparecer
> duas vezes nem sumir.

### 5.5 Rotas de engajamento e ativo

Contexto: `api/openapi.yaml`, `internal/store/`

> Tarefa 5.5 do plano. Implemente as rotas de cliente, engajamento e ativo conforme o contrato.
>
> Para cada rota, um teste de autorização que prova a negação por padrão: usuário sem vínculo com o
> engajamento recebe "não encontrado", não "proibido", para não confirmar existência.
>
> Compare sua implementação com `api/openapi.yaml`. Se precisar divergir do contrato, atualize o
> contrato na mesma tarefa e diga o motivo. Contrato e código divergentes é o começo de uma API que
> ninguém consegue usar.

### 5.6 Rotas de achado

Contexto: `api/openapi.yaml`, `internal/store/finding.go`

> Tarefa 5.6 do plano. Implemente listagem, criação, leitura e atualização de achado, com os filtros
> do contrato.
>
> Toda consulta carrega escopo de engajamento vindo da sessão, nunca de parâmetro do cliente sem
> validação de pertinência. A ordenação vem de allowlist, jamais de string interpolada em SQL.
>
> Teste o acesso direto por identificador a um achado de outro engajamento.

### 5.7 Publicação e revisões

Contexto: `internal/store/publish.go`, `api/openapi.yaml`

> Tarefa 5.7 do plano. Exponha publicação, listagem de revisões e diff.
>
> A resposta de publicação traz a revisão criada, a lista calculada de campos alterados, e
> `unchanged: true` quando nada mudou, caso em que nenhuma revisão foi criada.
>
> Teste o ciclo completo por HTTP: criar, publicar, editar, verificar que a leitura pública ainda
> devolve o conteúdo anterior, publicar de novo, conferir os campos alterados.

### 5.8 Reteste e disposição

Contexto: `api/openapi.yaml`, `internal/store/retest.go`

> Tarefa 5.8 do plano. Exponha os ciclos de reteste e a declaração de disposição.
>
> Não existe rota que escreva o estado de verificação. Escreva um teste que tente escrevê-lo por
> todos os caminhos plausíveis, incluindo um `PATCH` de achado com esse campo no corpo, e espere que
> nenhum funcione.
>
> Disposição diferente de nenhuma exige justificativa, recusada na validação quando ausente.

### 5.9 Cobertura

Contexto: `api/openapi.yaml`, `internal/store/coverage.go`

> Tarefa 5.9 do plano. Exponha a listagem de cobertura e a ação em massa por categoria.
>
> A resposta da ação em massa informa escritas e preservadas. Sem isso a interface não tem como
> explicar ao usuário por que alguns itens não mudaram.

### 5.10 Evidência

Contexto: `docs/security.md` seção 5, `api/openapi.yaml`

> Tarefa 5.10 do plano. Exponha upload, download, exclusão e anotação de evidência.
>
> O upload é multipart, com limite aplicado antes de ler o corpo. O download é sempre anexo, com
> `nosniff` e tipo MIME derivado da detecção no ingest, jamais do cliente.
>
> Teste o upload de um arquivo cuja extensão e `Content-Type` mentem sobre o conteúdo, e confirme
> que a decisão seguiu os magic bytes.

### 5.11 Conformidade de contrato

Contexto: `api/openapi.yaml`, `internal/httpapi/router.go`

> Tarefa 5.11 do plano. Implemente o subcomando que compara as rotas registradas com a
> especificação e falha quando divergirem.
>
> Divergência inclui rota registrada e ausente da spec, rota na spec e não registrada, e método
> diferente. Cubra as duas superfícies, cada uma contra o próprio contrato.
>
> **Edite também o `.github/workflows/ci.yml`.** O job `spec` hoje roda apenas o validador de
> OpenAPI e dois `grep`; ele precisa chamar o `spec-diff`. Sem isso, o critério de aceite da PRD
> seção 17, de que divergência falha o build, só valeria para quem rodasse `make check` na mão. A
> tarefa não está concluída enquanto o CI não pegar a divergência sozinho.
>
> É esse comando que sustenta o requisito de terceiros construírem interfaces: sem ele, a spec vira
> ficção documental em poucas semanas.

### 5.12 Usuários, membros e contatos

Contexto: `api/openapi.yaml`, `docs/security.md` seção 3.4, `docs/prd.md` seções 2 e 11

> Tarefa 5.12 do plano. Exponha a gestão de contas, o vínculo de pentester a engajamento e os dados
> de cliente que faltavam.
>
> Rotas de conta são de administrador, reaproveitando o serviço da tarefa 4.6. Não invente exclusão
> de conta: só desativação.
>
> O vínculo de pentester a engajamento não é cosmético. Ele é o que define visibilidade dentro da
> superfície interna: quem não é membro não vê o engajamento, e alcançá-lo direto por identificador
> devolve "não encontrado". Escreva esse teste.
>
> Contatos do cliente são dados estruturados porque os autorizadores aparecem na capa de todo
> relatório. O logotipo passa pelo mesmo pipeline de ingestão das evidências: uma imagem enviada por
> usuário não ganha isenção por ser decorativa.

### 5.13 Conferência de nulabilidade entre contrato e schema

Contexto: `api/openapi.yaml`, `migrations/`, `CLAUDE.md` seção de armadilhas

> Tarefa 5.13 do plano. Estenda o `spec-diff` para comparar nulabilidade entre os esquemas do
> OpenAPI e as colunas do SQL.
>
> Crie um arquivo declarativo de mapeamento, `api/schema-map.yaml`, ligando esquema e campo a tabela
> e coluna. Não tente inferir o mapeamento automaticamente: esquema de API não é espelho de tabela,
> e adivinhação produz falso positivo até alguém desligar a verificação.
>
> Para cada par mapeado, falhe quando o campo for opcional ou anulável no contrato e a coluna for
> `NOT NULL` sem valor padrão, e quando o inverso acontecer em campo marcado como obrigatório.
> Campos não mapeados são ignorados em silêncio, mas o comando reporta quantos ficaram de fora, para
> que a cobertura seja visível em vez de presumida.
>
> Isto fecha uma lacuna de cobertura, não um bug: os dois artefatos são validados de forma
> independente, cada um contra a própria fonte de verdade. Foi assim que o contrato prometeu um
> estado `pending` numa tabela cujas colunas de arquivo eram `NOT NULL`, sobrevivendo a três
> revisões humanas.
>
> Ligue ao `make check` e ao job `spec` do CI.

---

## Fase 6: portal do cliente

### 6.1 Processo e conexão somente leitura

Contexto: `docs/adr/0007-*.md`, `internal/store/db.go`

> Tarefa 6.1 do plano. Crie o binário do portal com sua própria inicialização.
>
> O banco é aberto com `mode=ro` na DSN. Escreva o teste que tenta uma escrita por essa conexão e
> espera falha imposta pelo driver. Permissão somente leitura no sistema de arquivos não é usada,
> porque o WAL exige escrita nos arquivos auxiliares, e um teste que confunda as duas coisas dá
> falsa segurança.
>
> O processo não recebe a chave mestra e não abre o diretório de evidências originais.

### 6.2 Sessão do portal

Contexto: `api/openapi-portal.yaml`, `internal/auth/session.go`

> Tarefa 6.2 do plano. Implemente a autenticação do portal, com segundo fator opcional.
>
> Cookie com nome e caminho distintos dos da superfície interna. O pacote do portal não importa o
> pacote de handlers interno: se precisar de algo de lá, ele desce para o domínio ou para o store.

### 6.3 Leitura de engajamento e achado

Contexto: `api/openapi-portal.yaml`, `docs/adr/0006-*.md`

> Tarefa 6.3 do plano. Implemente as rotas de leitura do portal.
>
> Só revisões publicadas. Campo `internal_only` **não é filtrado no template**: ele nunca é
> selecionado do banco. Escreva as consultas com a lista explícita de colunas, nunca com `SELECT *`,
> e diga como você garantiu que nenhuma coluna interna entra.
>
> O que fica visível é governado pelo perfil de relatório designado no engajamento.

### 6.4 Isolamento entre clientes

Contexto: `docs/security.md` seção 3.4

> Tarefa 6.4 do plano. Escreva a suíte de isolamento do portal. Esta tarefa é só teste.
>
> Monte dois clientes com engajamentos e achados, autentique como um deles, e tente alcançar tudo do
> outro por todas as rotas, inclusive por identificador direto. Espere "não encontrado" e registro
> de auditoria como negado.
>
> Inclua o caso do achado em rascunho, que não deve existir para o cliente nem sob o identificador
> correto.

### 6.5 Serviço de renditions

Contexto: `docs/adr/0007-*.md`, `internal/evidence/rendition.go`

> Tarefa 6.5 do plano. Sirva as renditions client_facing pelo portal.
>
> Apenas renditions. O arquivo original não é alcançável por nenhuma rota deste processo, que
> tampouco tem a chave para decifrá-lo.
>
> Teste que a rendition servida não contém o conteúdo sob a tarja, reaproveitando a verificação de
> pixels da tarefa 3.6.
>
> Inclua também o filtro de relatórios: apenas artefatos com `released_at` preenchido são listados
> ou baixáveis. Um relatório gerado e não liberado não existe nesta superfície.

---

## Fase 7: geração de relatório

### 7.1 Modelo de documento canônico

Contexto: `docs/prd.md` seções 10 a 12, `internal/domain/profile.go`

> Tarefa 7.1 do plano. Implemente o modelo de documento: a estrutura serializável que representa o
> relatório já resolvido pelo perfil, com seções ativas, achados filtrados, campos visíveis, ordem e
> agrupamento.
>
> É a fronteira que impede o motor de PDF de vazar para o resto do sistema. Todos os formatos de
> saída consomem este modelo, e a lógica de filtragem existe uma vez só.
>
> Com um único ativo, o agrupamento por ativo é suprimido. Teste isso, porque é a regra que produz
> hierarquia visual desnecessária quando esquecida.

### 7.2 Gerador de HTML

Contexto: `docs/security.md` seção 6.2, `internal/report/model.go`

> Tarefa 7.2 do plano. Gere o HTML do relatório a partir do modelo.
>
> Esta é a camada um da defesa do renderizador, a principal: o HTML emitido **não pode conter
> referência externa alguma**. Apenas caminhos de asset locais resolvidos a partir de uma allowlist.
>
> Escreva o teste que percorre a saída procurando qualquer atributo com esquema de rede ou `file:`,
> alimentado pelo corpus de payloads. Se essa camada estiver correta, não existe URL controlada pelo
> atacante para o fetcher buscar.

### 7.3 Cliente do sidecar

Contexto: `render/app.py`, `compose.yaml`

> Tarefa 7.3 do plano. Implemente o cliente do serviço de renderização.
>
> Cria o diretório de job com o HTML e os assets, chama o sidecar, recolhe o PDF e destrói o
> diretório, inclusive em caso de erro. Timeout aplicado do lado do cliente. Normalize os metadados
> do PDF aqui, em um único lugar testado, para não vazar caminho, usuário do sistema ou versão de
> ferramenta.
>
> Verifique na inicialização que a versão do sidecar atende ao mínimo do ADR 0005, e recuse operar se
> não atender.

### 7.4 Fila de geração

Contexto: `api/openapi.yaml`, `docs/ux-flows.md` seção 8

> Tarefa 7.4 do plano. Torne a geração assíncrona, com estado consultável.
>
> A rota devolve 202 e um recurso a consultar. PDF de cem achados com duzentas evidências não cabe
> em requisição síncrona sem estourar timeout de proxy reverso.
>
> A linha nasce com `status = 'pending'` e sem arquivo, caminho ou hash. Os `CHECK` da migration
> 0004 impõem o resto: `ready` exige caminho, tamanho e hash; `failed` exige motivo preenchido; e
> liberar só é possível a partir de `ready`. Não contorne nenhum deles preenchendo valor de
> fachada.
>
> Limite a concorrência, porque a geração é a operação mais cara do sistema e um alvo natural de
> exaustão de recursos. Falha é registrada com causa útil, sem vazar detalhe interno.

### 7.5 Manifesto de entrega

Contexto: `docs/prd.md` seção 12.1

> Tarefa 7.5 do plano. Registre, para cada artefato gerado, o perfil usado, as revisões incluídas, o
> formato, a data, o responsável e o SHA-256 do arquivo.
>
> Implemente também a liberação e a retirada. **Gerar não é entregar**: enquanto `released_at` for
> nulo, o artefato não existe para o cliente. Escreva o teste que gera um relatório, não libera, e
> confirma que ele não aparece nem é baixável pelo portal.
>
> É o que responde, seis meses depois, se um PDF apresentado em disputa é o que foi entregue. Guarde
> o nome do perfil de forma denormalizada, para que apagar o perfil não apague a história.

### 7.6 Exportação XLSX

Contexto: `internal/content/escape.go`, `docs/security.md` seção 4.2

> Tarefa 7.6 do plano. Implemente a exportação da matriz de achados em planilha.
>
> Toda célula é escrita com tipo texto explícito e passa pela neutralização de fórmula. Rode o
> corpus de payloads contra o arquivo gerado, abrindo-o de volta e verificando que nenhuma célula
> ficou como fórmula.
>
> Justifique no PR a dependência escolhida para escrever XLSX: é a única biblioteca pesada do
> projeto.

### 7.7 Markdown e kit de montagem

Contexto: `internal/content/escape.go`, `docs/prd.md` seção 12.3

> Tarefa 7.7 do plano. Implemente a exportação em Markdown e o kit de montagem manual.
>
> Todo bloco de código usa cerca dimensionada pelo conteúdo. O kit organiza por achado, e por ativo
> quando houver mais de um, sem impor estrutura de documento.

### 7.8 Determinismo

Contexto: `internal/report/`

> Tarefa 7.8 do plano. Escreva a suíte que prova que gerar duas vezes o mesmo perfil sobre as mesmas
> revisões produz conteúdo idêntico.
>
> Se houver diferença, encontre a fonte: ordem de iteração de mapa, timestamp embutido, ordenação
> instável. Não neutralize a comparação para fazer o teste passar; corrija a origem.

---

## Fase 8: interface web

Leia o ADR 0014 antes da primeira tarefa desta fase. Ele define Lit em light DOM, sem build, com uma
página estática por rota e sem roteador no cliente.

### 8.1 Shell de página e tokens

Contexto: `docs/adr/0014-frontend-lit-sem-build.md`, `docs/security.md` seção 11

> Tarefa 8.1 do plano. Crie a base da interface interna, servida por `go:embed`.
>
> A arquitetura é de múltiplas páginas: o servidor entrega uma página HTML estática por rota, **sem
> nenhum dado dentro**, e cada página busca o que precisa na API. Não existe roteador no cliente.
>
> Faça o shell mínimo com cabeçalho, navegação e área de conteúdo, mais os tokens visuais em
> variáveis CSS, que são a única coisa compartilhada com o portal.
>
> A CSP proíbe `unsafe-inline` e `unsafe-eval`. Nenhum manipulador de evento inline, nenhum
> `<script>` embutido, nenhum estilo gerado a partir de dado. Configure os cabeçalhos e escreva o
> teste que carrega a página e falha se houver violação de CSP no console.

### 8.2 Vendorizar Lit e base de componentes

Contexto: `docs/adr/0014-frontend-lit-sem-build.md`

> Tarefa 8.2 do plano. Traga o Lit para o repositório e crie a classe base dos componentes.
>
> O arquivo do Lit fica versionado em `web/vendor/`, com versão fixada e registrada. Nunca vem de
> CDN: a instalação pode estar sem saída para a internet. Acrescente-o ao SBOM como qualquer outra
> dependência.
>
> A classe base desliga o shadow DOM sobrescrevendo `createRenderRoot`, de modo que as variáveis CSS
> globais continuem valendo e formulário funcione sem fricção. Documente essa escolha no próprio
> arquivo, porque ela contraria o padrão do Lit e alguém vai querer "corrigir".
>
> Não escreva nenhum componente de negócio nesta tarefa.

### 8.3 Cliente de API

Contexto: `api/openapi.yaml`

> Tarefa 8.3 do plano. Escreva o cliente JavaScript da API.
>
> Tratamento de erro em problem+json em um só lugar. Envio do token CSRF em toda requisição que
> altera estado. Paginação por cursor encapsulada, de modo que nenhuma página manipule cursor.
>
> Use anotações JSDoc nos tipos de entrada e saída, derivadas do contrato. A interface consome
> exclusivamente esta API: se sentir falta de um endpoint, ele falta também para terceiros.
> Acrescente ao contrato e implemente, em vez de criar um atalho.

### 8.4 Página de componentes

Contexto: `docs/ux-flows.md` seções 1 e 2

> Tarefa 8.4 do plano. Construa a página de demonstração de componentes, uma só, que substitui um
> documento de design system.
>
> Inclua os estados de lista: carregando, vazia com ação de saída, e erro com opção de repetir.
> Severidade é indicada por cor **e** por rótulo textual, o que resolve daltonismo e impressão em
> preto e branco com a mesma decisão.
>
> Ela também serve de banco de provas: todo componente novo aparece aqui antes de entrar numa tela.

### 8.5 Teste de navegador em Go

Contexto: `docs/adr/0014-frontend-lit-sem-build.md`

> Tarefa 8.5 do plano. Monte a infraestrutura de teste de navegador, em Go, com chromedp.
>
> Sobe o servidor real com banco temporário e dados de demonstração, dirige Chrome headless e
> verifica comportamento. Sem Node em lugar nenhum.
>
> Escreva também o utilitário que coleta violações de CSP e erros do console e falha o teste quando
> houver qualquer um. É esse utilitário que impede a regra de CSP de virar recomendação.
>
> Documente como rodar localmente e marque os testes para que possam ser pulados quando não houver
> Chromium disponível.

### 8.6 a 8.10 Páginas

Contexto: `docs/ux-flows.md`, `api/openapi.yaml`, `web/js/base.js`

> Tarefa 8.N do plano. Implemente a página descrita no fluxo correspondente de `docs/ux-flows.md`.
>
> Uma página HTML estática nova, sem dado dentro, mais os componentes Lit que ela carrega. Siga os
> passos numerados do fluxo, incluindo os estados de erro e a seção "o que não acontece", que
> descreve o comportamento que a implementação tende a introduzir por conveniência e que quebraria
> uma garantia do produto.
>
> Detalhes que valem por página: colar da área de transferência é o caminho principal de upload de
> evidência, não arrastar arquivo; salvamento é por ação explícita, nunca automático; a tela de
> cobertura lida com centenas a mais de mil linhas e é a única onde desempenho de atualização
> importa, então use chaves estáveis e atualize apenas o que mudou.
>
> Acrescente o teste de navegador correspondente na mesma tarefa.

### 8.11 Roteador e middleware do portal

Contexto: `docs/adr/0007-separacao-das-superficies-http.md`, `internal/httpapi/router.go`,
`internal/httpapi/middleware.go`

> Tarefa 8.11 do plano. A fase 6 construiu a camada de serviço do portal (`AuthService`,
> `ReadService`), mas nenhuma delas está alcançável por HTTP: não existe roteador, nem middleware,
> nem verificação de autorização declarada para a superfície do portal. Esta tarefa fecha essa
> lacuna, antes de qualquer rota de negócio, do mesmo jeito que a 5.1 veio antes da primeira rota
> interna.
>
> Implemente `internal/portal/router.go` sobre `net/http.ServeMux`, com o mesmo requisito da 5.1:
> toda rota registrada declara explicitamente sua exigência de autenticação (as rotas de login e
> `/healthz` são as únicas exceções), e uma rota sem declaração impede a construção do roteador,
> verificado no boot. Escreva o teste que prova isso.
>
> Implemente `internal/portal/middleware.go` com cabeçalhos de segurança, CSRF, limitação de taxa,
> auditoria de acesso e recuperação de panic — equivalentes aos de `internal/httpapi/middleware.go`,
> mas como código próprio do pacote `portal`. **Não extraia um pacote compartilhado entre `portal` e
> `httpapi` para isso.** O ADR 0007 já pesou essa troca e aceitou o custo: "dois roteadores, dois
> conjuntos de middleware e uma disciplina permanente de não compartilhar handlers", porque uma
> dependência compartilhada nesse ponto é exatamente o tipo de acoplamento que a separação de
> superfícies existe para evitar. `internal/portal` continua sem importar `internal/httpapi`.
>
> O middleware de autenticação chama `AuthService.Authenticate` e injeta o `Actor` no contexto da
> requisição para as rotas seguintes consumirem. Esta tarefa não implementa handler de negócio
> nenhum: o roteador pode nascer sem nenhuma rota registrada além de `/healthz`, e o teste de boot é
> o critério de aceite.

### 8.12 Rotas HTTP do portal

Contexto: `api/openapi-portal.yaml`, `internal/portal/auth.go`, `internal/portal/read.go`,
`internal/portal/download.go`

> Tarefa 8.12 do plano. Ligue cada rota do contrato a um handler fino sobre o roteador da tarefa
> 8.11 e os serviços já existentes e testados (`AuthService`, `ReadService`). A lógica pesada já
> está pronta; esta tarefa decodifica requisição, chama o serviço, codifica resposta no formato do
> contrato e mapeia erro para `Problem`.
>
> Cubra as onze rotas de `api/openapi-portal.yaml`: `/healthz`, `/auth/login`, `/auth/totp`,
> `/auth/session` (GET e DELETE), `/engagements`, `/engagements/{id}`,
> `/engagements/{id}/findings`, `/findings/{id}`, `/evidence/{renditionId}`,
> `/engagements/{id}/reports`, `/reports/{id}/download`.
>
> Estenda o `spec-diff` da tarefa 5.11 para cobrir também `api/openapi-portal.yaml` contra o
> roteador do portal, se ainda não cobrir. Rota registrada e ausente da spec, rota na spec e não
> registrada, e método diferente, tudo isso já tem que falhar o `make check` para as duas
> superfícies, não só para a interna.
>
> Teste de autorização por rota: sem sessão, cada rota protegida devolve o mesmo erro que uma rota
> inexistente devolveria, nunca uma distinção que confirme que a rota existe.

### 8.13 Processo servindo HTTP

Contexto: `cmd/peart-portal/serve.go`, `cmd/peart/serve.go` (equivalente na superfície interna, se
existir)

> Tarefa 8.13 do plano. `runServe` hoje abre o banco e bloqueia em `ctx.Done()`; ele nunca chama
> `http.ListenAndServe`. Ligue o roteador e a cadeia de middleware das tarefas 8.11 e 8.12 a um
> `http.Server` de verdade, com desligamento gracioso no cancelamento do contexto.
>
> Teste de integração: subir o processo, fazer uma requisição HTTP real a `/healthz` e a uma rota
> protegida sem sessão, conferir os códigos de resposta, e confirmar que o cancelamento do contexto
> encerra o listener em vez de deixá-lo pendurado.

### 8.14 Páginas do portal

Contexto: `docs/ux-flows.md` seção 9, `api/openapi-portal.yaml`, `docs/adr/0007-*.md`,
`docs/adr/0014-frontend-lit-sem-build.md`

> Tarefa 8.14 do plano. Implemente a interface do portal do cliente, sobre as rotas das tarefas
> 8.11 a 8.13, seguindo os seis passos de `docs/ux-flows.md` seção 9: autenticação com segundo
> fator opcional, lista de engajamentos com contagem por severidade, engajamento com escopo, ativos
> e achados filtráveis por severidade, classe e estado de verificação, detalhe do achado com
> evidências e histórico de retestes, indicador neutro para achado em revisão, e aba de relatórios
> com hash de cada arquivo.
>
> `web/portal/` é uma árvore independente de `web/`: vendorização própria do Lit, elemento-base
> próprio, mapa de importação próprio e um cliente de API novo escrito contra
> `api/openapi-portal.yaml`, nunca reaproveitando `web/js/api.js`. O critério de aceite da tarefa —
> "nada compartilhado além dos tokens CSS" — é literal, não uma meta aproximada.
>
> Siga a seção "o que não acontece" da 9: o portal não mostra rascunho, campo interno, identidade de
> quem edita, lista de campos alterados, nem evidência original — só as renditions já com a redação
> aplicada. Nenhuma ação de escrita existe nesta interface.
>
> O erro de acessar engajamento de outro cliente é "não encontrado", nunca "proibido", em toda
> página que leia por identificador.
>
> Acrescente o teste de navegador correspondente na mesma tarefa. Como `internal/webtest.App`
> hoje sobe apenas o roteador da superfície interna, esta tarefa também precisa de um harness
> equivalente para o portal — decida se ele nasce dentro de `internal/webtest` ou como pacote
> próprio, e diga o motivo da escolha.

---

## Fase 9: catálogo, idioma e lançamento

### 9.1 Importador de catálogo

Contexto: `docs/framework-format.md`, `catalogs/peart-web-baseline-1.0-en.yaml`

> Tarefa 9.1 do plano. Implemente a importação de catálogo de framework.
>
> Ordem de validação exatamente como na seção 5 do documento: tamanho antes de decodificar,
> decodificação estrita recusando campo desconhecido, limites estruturais, recusa de âncoras e
> aliases de YAML, versão de schema reconhecida, unicidade de códigos, atribuição obrigatória quando
> a licença exige.
>
> O importador **nunca** busca na rede. O campo de URL da fonte é exibido, jamais requisitado.
>
> Título e descrição de caso de teste são conteúdo Markdown restrito: eles chegam ao anexo de
> cobertura entregue ao cliente. Teste a exportação de volta, que deve produzir arquivo equivalente.

### 9.2 Congelamento após adoção

Contexto: `docs/framework-format.md` seção 4, `migrations/0002_*.sql`

> Tarefa 9.2 do plano. Implemente a regra de mutabilidade do catálogo.
>
> Editável enquanto nenhum engajamento o adotou; imutável depois disso. O congelamento é derivado da
> existência de vínculo, sem coluna de estado. Versão nova é um framework novo, agrupado pela
> família. Customização é derivação por cópia, com registro de origem.
>
> Teste que editar um catálogo adotado é recusado e que derivar produz uma cópia independente.

### 9.3 e 9.4 Conversores ⇉

Contexto: `docs/framework-format.md` seção 6

> Tarefa 9.N do plano. Escreva o conversor da fonte oficial indicada para o formato de catálogo do
> PEART, em `tools/`.
>
> Roda offline, na máquina do contribuidor, e produz arquivo versionado em `catalogs/`. Não é
> compilado no produto e não acessa instalação nenhuma.
>
> O critério de sucesso é determinismo: rodar de novo sobre a mesma versão da fonte produz arquivo
> byte a byte idêntico, senão toda atualização vira um diff ilegível. Preserve os identificadores
> estáveis da fonte sem alteração.

### 9.5 e 9.6 Idiomas

Contexto: `docs/prd.md` seção 16

> Tarefa 9.N do plano. Implemente os catálogos de tradução.
>
> São dois catálogos independentes. O da interface tem inglês como padrão, com chave ausente caindo
> para o inglês e gerando registro, nunca exibindo a chave crua. O dos rótulos do relatório tem
> idioma definido no engajamento e sobrescrevível no perfil.
>
> Trocar o idioma da interface não altera o idioma de nenhum relatório gerado. Teste isso: são
> pessoas diferentes decidindo cada um.
>
> Nenhuma string de interface embutida em código. Adicione a verificação de chaves faltantes ao CI,
> como aviso e não como bloqueio.

### 9.7 Dados de demonstração

Contexto: `docs/prd.md` seção 18, `catalogs/`

> Tarefa 9.7 do plano. Implemente o comando que popula um engajamento fictício completo.
>
> Cliente, engajamento, dois ativos, o catálogo semente adotado, cobertura parcialmente preenchida,
> uma dúzia de achados de severidades variadas com evidências anotadas, alguns publicados, um com
> ciclos de reteste e um com edição pendente, mais uma cadeia de ataque.
>
> É o que viabiliza avaliação em dois minutos, captura de tela para o README e reprodução de bug em
> issue. Inclua propositalmente um achado com payload do corpus no título, para que qualquer
> regressão de renderização apareça na primeira tela que alguém abrir.

### 9.8 Configuração

Contexto: `docs/security.md` seção 11

> Tarefa 9.8 do plano. Implemente o carregamento de configuração e escreva o `config.example.yaml`.
>
> Padrões seguros: sem credencial padrão, recusa de subir em HTTP sem flag explícita de aceitação de
> risco, HSTS quando houver TLS.
>
> O comando que imprime a configuração corrente mascara todo valor sensível. Teste isso procurando
> na saída o valor de cada segredo configurado.

### 9.9 Autenticação da superfície interna

Contexto: `internal/httpapi/actor.go`, `internal/portal/handlers_auth.go`, `docs/security.md` seção 3

> Tarefa 9.9 do plano. Implemente login, TOTP e sessão da superfície interna por HTTP.
>
> O gap está documentado desde a tarefa 4.2: `internal/httpapi/actor.go` só define o carregador,
> nunca preenchido a partir de uma sessão real. O portal já tem o par completo
> (`internal/portal/handlers_auth.go`, `AuthService`); espelhe o mesmo desenho para a superfície
> interna, sem importar do pacote do portal.
>
> Middleware que popula `Actor` a partir do cookie de sessão, com o mesmo tratamento de sessão
> inválida ou expirada que o portal já tem. Teste negação por padrão quando não há sessão, e que a
> segunda conta criada pela CLI (tarefa 4.6) consegue logar de verdade.

### 9.10 Processos de produção

Contexto: `cmd/peart-portal/serve.go`, `internal/config/`, `deploy/systemd/`, `compose.yaml`

> Tarefa 9.10 do plano. Implemente `peart serve`, `peart migrate` e `peart backup`.
>
> `cmd/peart` não tem nenhum dos três hoje; `deploy/systemd/peart.service` e `compose.yaml` já
> assumem `peart serve --config`, e `make migrate`/`make backup`/`make backup-roundtrip` falham.
> `cmd/peart-portal serve` também não aceita `--config` ainda, apesar do systemd unit já chamá-lo
> assim; use `internal/config` (tarefa 9.8) nos dois.
>
> `serve` sobe a superfície interna completa, com a autenticação da tarefa 9.9 já wireada.
> `migrate` e `backup`/`backup-roundtrip` expõem o que `internal/store` já tem e já testa.
>
> Corrija os dois `deploy/systemd/*.service` e o `compose.yaml` para bater com a interface real.

### 9.11 Release

Contexto: `.github/workflows/ci.yml`, `docs/security.md` seção 12

> Tarefa 9.11 do plano. Implemente o workflow de release.
>
> Binários com `-trimpath`, assinados. SBOM gerado e publicado junto. Imagem base fixada por digest.
> Dependências Python do sidecar fixadas por versão e hash, com `--require-hashes` na instalação.
>
> Inclua no release a verificação de que os controles dos artefatos de deploy continuam presentes,
> reaproveitando o job que já existe no CI.

### 9.12 Perfis de relatório

Contexto: `migrations/0001_init.sql`, `internal/store/profile.go`, `internal/domain/profile.go`,
`internal/httpapi/router.go`, `docs/prd.md` seção 10

> Tarefa 9.12 do plano. Implemente a criação de perfil de relatório e semeie os três embutidos.
>
> `internal/store/profile.go` hoje só lê (`Get`/`List*`); não existe `CreateReportProfile` nem
> nenhuma linha em `report_profile` fora de teste. `POST /engagements/{id}/reports` exige
> `profile_id` e o valida contra o banco, então hoje nenhum relatório pode ser gerado numa
> instalação real.
>
> Uma migration nova insere os três perfis que `docs/prd.md` seção 10 promete de fábrica —
> executivo, técnico completo, reteste — com `is_builtin = 1`. Rotas HTTP: `GET`/`POST
> /report-profiles`, `PATCH`/`DELETE /report-profiles/{id}`, `PUT
> /report-profiles/{id}/overrides/{findingId}`. `PATCH` e `DELETE` recusam quando `is_builtin = 1`.
> `web/js/api.js` já tem o cliente pronto; nenhuma página nova é escopo desta tarefa.

### 9.13 Biblioteca de achados

Contexto: `internal/store/finding.go`, `internal/httpapi/router.go`, `docs/prd.md` seção 9

> Tarefa 9.13 do plano. Implemente CRUD de item de biblioteca.
>
> `internal/store/finding.go` já lê um item para copiá-lo num achado
> (`CreateFindingFromLibraryItem`), mas nada escreve um item novo. Rotas: `GET`/`POST
> /library/items`, `PATCH /library/items/{id}`, com busca por título, texto e mapeamento CWE/OWASP
> em `GET`. O critério de aceite do PRD é o que já está coberto do lado da cópia: editar um item não
> pode alterar nenhum achado existente, publicado ou não.

### 9.14 Rotas HTTP de cadeia de ataque

Contexto: `internal/store/attackchain.go`, `internal/httpapi/router.go`, `docs/prd.md` seção 8

> Tarefa 9.14 do plano. Exponha `internal/store/attackchain.go` por HTTP.
>
> A camada de domínio já existe inteira — `CreateAttackChain`, `AddAttackChainStep`,
> `ListAttackChains`, `ListAttackChainSteps` — e hoje só é chamada por `cmd/peart/seed.go`. Rotas:
> `GET`/`POST /engagements/{id}/attack-chains`, `PATCH`/`DELETE /attack-chains/{id}`. A severidade
> resultante é campo autorado pelo pentester no corpo da requisição, nunca calculada a partir dos
> achados referenciados.

### 9.15 Adoção e importação de framework por HTTP

Contexto: `internal/store/framework.go`, `internal/framework/import.go`, `internal/httpapi/router.go`

> Tarefa 9.15 do plano. Implemente a adoção de framework por um engajamento e a importação de
> catálogo, ambas por HTTP.
>
> `internal/store/framework.go` documenta a própria lacuna: "adopting a framework (PUT
> /engagements/{id}/frameworks) has no store method of its own yet". Rotas: `GET /frameworks`
> (catálogo instalado), `PUT /engagements/{id}/frameworks` (adoção, usando o congelamento da tarefa
> 9.2), `POST /frameworks/import` (envelope em torno de `internal/framework.Import`, mesmas recusas
> de campo desconhecido e âncora YAML), `GET /frameworks/{id}/export`.

### 9.16 Expurgo de engajamento

Contexto: `internal/store/purge.go`, `internal/httpapi/engagement.go`, `docs/security.md` seção 10

> Tarefa 9.16 do plano. Exponha `store.PurgeEngagement` por HTTP.
>
> A função já existe completa, com código de confirmação e ator; hoje não tem nenhum chamador fora
> de teste. Rota: `POST /engagements/{id}/purge`, exigindo `confirm_code` no corpo e papel
> autorizado a expurgar (veja `RequireRole`/`AdminOnly` em `internal/httpapi/router.go`). Depois do
> expurgo, nenhuma consulta pode devolver dado do engajamento, e a auditoria registra a operação —
> nunca o conteúdo apagado.

### 9.17 Completar autenticação da superfície interna

Contexto: `internal/httpapi/auth.go`, `internal/portal/handlers_auth.go`, `docs/security.md` seção 3

> Tarefa 9.17 do plano. Implemente `POST /auth/password` e `POST /users/{id}/password-reset`.
>
> A troca da própria senha exige a senha atual, não só a nova. O reset administrativo (por um papel
> autorizado) não pede a senha atual, mas encerra toda sessão existente do usuário afetado — do
> contrário um reset não bloqueia quem já estava logado com a credencial antiga.

### 9.18 Download de relatório e leitura de auditoria

Contexto: `internal/httpapi/reports.go`, `internal/store/audit.go`, `internal/httpapi/router.go`

> Tarefa 9.18 do plano. Implemente `GET /reports/{id}/download` e `GET /audit-events`.
>
> A superfície interna hoje só tem metadado de relatório (`GET /reports/{id}`) e o fluxo de
> liberação; baixar o artefato antes de liberar não existe. Download recusa um relatório cujo estado
> ainda não é "gerado". `GET /audit-events` é paginado e só leitura — a auditoria continua
> apenas-inserção (invariante 12 do `CLAUDE.md`), esta tarefa só lê o que já é gravado.

### 9.19 Ajuste pontual de achado por HTTP

Contexto: `internal/httpapi/finding.go`, `internal/store/finding.go`, `internal/httpapi/evidence.go`

> Tarefa 9.19 do plano. Implemente `PUT`/`DELETE /findings/{id}/severity-adjustment`,
> `PUT /findings/{id}/mappings` e `GET /evidence/{id}/rendition`.
>
> `internal/httpapi/finding.go` já documenta a lacuna desde a tarefa 5.6: `findingPatch.applyTo`
> carrega `SeverityAdjusted` e `Mappings` do registro atual sem tocar no corpo da requisição, porque
> nenhuma rota grava nenhum dos dois campos hoje. A cópia de item de biblioteca é o único caminho que
> os popula, indiretamente, e só uma vez, na criação.
>
> A rota de rendition foi documentada como fora de escopo desde a tarefa 5.10, quando nenhum caminho
> de publicação ainda gerava uma. Recusa clara quando a evidência não tem rendition ainda, em vez de
> 404 indistinguível de "evidência não existe".

### 9.20 Inscrição do primeiro administrador

Contexto: `internal/store/account.go`, `internal/auth/bootstrap.go`, `internal/httpapi/auth.go`,
`api/openapi.yaml`, `web/index.html`, `web/js/api.js`

> Tarefa 9.20 do plano. `internal/auth/bootstrap.go` já implementa `StartAdminEnrollment` e
> `ConfirmAdminEnrollment`, testados, seguindo `docs/ux-flows.md` seção 3. Falta a implementação de
> `auth.AdminAccountStore` em `internal/store` (`HasAdminAccount`, `CreateInactiveAdmin`,
> `ActivateAdminWithTOTP`, seguindo exatamente o padrão de `CreateInternalAccount`/
> `CompleteEnrollment` já existentes no mesmo arquivo), o contrato em `api/openapi.yaml` e as rotas
> HTTP em `internal/httpapi/auth.go`.
>
> O segredo TOTP não é persistido entre o passo 1 (gera segredo, mostra QR) e o passo 2 (confirma
> código, ativa a conta): carregue os dois campos que o passo 2 precisa através de um mecanismo
> assinado como `ChallengeSigner` já faz para login, sem inventar um segundo (o `subject` de
> `Issue`/`Verify` aceita qualquer string; um payload próprio, codificado em base64url antes de
> virar `subject`, evita colidir com o separador `|` que `Verify` já usa por conta própria).
>
> `ConfirmAdminEnrollment` bem sucedido deve terminar com sessão já estabelecida (mesmo mecanismo de
> `establishSession`), não com um segundo login: `docs/ux-flows.md` seção 3 passo 6 é
> "redirecionamento para o painel", não para a tela de login.
>
> Página nova: reaproveite `web/portal/login.html` como referência de estrutura (import map, um
> componente Lit por formulário). Uma rota GET de status (existe administrador?) é o que o script da
> página usa para decidir se mostra o formulário ou redireciona.

### 9.21 Página de login da superfície interna

Contexto: `internal/httpapi/webui.go`, `web/index.html`, `web/js/api.js`, `web/portal/login.html`,
`web/portal/js/components/login-form.js`

> Tarefa 9.21 do plano. `web/index.html` hoje é um shell vazio -- sem script, sem formulário --
> porque nenhuma tarefa da Fase 8 cobriu a superfície interna; o portal já tem o equivalente
> completo em `web/portal/login.html`, use como referência de estrutura sem importar nada de lá
> (`portal` nunca compartilha código com a superfície interna além dos tokens CSS).
>
> `index.html` (rota `/`) passa a checar sessão via `GET /auth/session`: sem sessão válida, mostra
> ou redireciona para o formulário de login; com sessão, populate `<nav class="app-nav">` com links
> reais para as páginas que já existem (`findings.html`, `coverage.html`, `components.html`).

### 9.22 Resgate de convite e reset por link

Contexto: `internal/auth/account.go`, `internal/httpapi/auth.go`, `api/openapi.yaml`, `web/`

> Tarefa 9.22 do plano. `BeginAccountEnrollment`/`ConfirmAccountEnrollment` (internal/auth/account.go)
> e a camada de `internal/store` (`LookupEnrollmentToken`, `CompleteEnrollment`) já existem e estão
> testados; falta rota HTTP e tela para quem recebe um link de `account_enrollment_token` --
> convite inicial (tarefa 4.6), TOTP perdido (`ResetSecondFactor`, tarefa 9.17) e reset de senha
> (`ResetPassword`, tarefa 9.17) reaproveitam o mesmo mecanismo de token, então uma única rota e uma
> única tela resgatam os três casos.

---

## Fase 10: administração pela interface

### 10.1 Menu de navegação e cadastro de cliente/engajamento

Contexto: `web/index.html`, `web/js/components/engagement-panel.js`, `web/js/components/header-identity.js`,
`web/js/api.js`, `internal/httpapi/engagement.go`, `internal/httpapi/webui.go`, `web/embed.go`

> Tarefa 10.1 do plano. `POST /clients` e `POST /engagements` já existem, testados, registrados em
> `internal/httpapi/engagement.go`, e `web/js/api.js` já expõe `createClient`/`createEngagement`;
> falta a interface. `PeartEngagementPanel` (tarefa 9.21) só lista o que já existe -- nenhuma tela
> cria um cliente ou um engajamento, e não existe menu persistente ligando as páginas que já
> existem (`findings.html`, `coverage.html`, `components.html`), lacuna que o próprio prompt da
> tarefa 9.21 já previa e que a implementação daquela tarefa não fechou.
>
> Um componente de menu (`<peart-nav>`, mirando `PeartHeaderIdentity`'s próprio padrão de guarda de
> sessão) entra em toda página autenticada -- `index.html`, `findings.html`, `finding.html`,
> `coverage.html`, `components.html` e a nova `web/clients.html` -- cada uma recebendo o mesmo
> `<script type="module" src="/js/components/nav-menu.js">`, o mesmo padrão de `web/embed.go` já
> usa para `login.html`/`enroll.html`. Um item de menu sem página real por trás não deve existir;
> uma página sem item de menu também não.
>
> `web/clients.html` lista clientes e cria um novo (`display_name`, `legal_name`); um formulário de
> criação de engajamento -- inline no painel, ou uma segunda tela, decida pelo que ficar mais
> simples -- exige escolher um cliente já cadastrado (`GET /clients` para popular o seletor) antes
> de chamar `createEngagement`. Depois de criado, o painel deve mostrar o engajamento novo sem
> recarregar a página manualmente.

### 10.2 Gestão de usuários

Contexto: `internal/httpapi/users.go`, `api/openapi.yaml`, `web/js/api.js`, `web/enroll.html`,
`web/js/components/nav-menu.js` (tarefa 10.1)

> Tarefa 10.2 do plano, depende da 10.1 só para herdar o item de menu que leva à tela nova.
> `POST /users`, `GET /users`, `POST /users/{userId}/password-reset` e o reset de TOTP já existem em
> `internal/httpapi/users.go`, testados; falta a interface.
>
> Três respostas hoje carregam só o token cru sob um nome de campo que promete URL:
> `createUserHandler` e `resetTOTPHandler` devolvem `enrolment_url`, `resetPasswordHandler` devolve
> `reset_url` -- corrija os três nomes em `api/openapi.yaml` e nos handlers (`enrolment_token`,
> `reset_token`) em vez de propagar o nome errado para a tela nova; a tela mesma é quem monta o link
> completo (`${location.origin}/enroll.html?token=...`), já que o servidor não sabe sua própria URL
> pública por trás de um proxy reverso.
>
> `web/users.html` lista usuários (`GET /users`), convida um novo (email, nome, papel -- admin ou
> pentester) mostrando o link de `enroll.html` pronto para copiar, e por usuário já existente expõe
> os dois resets (`POST /users/{userId}/password-reset` e o de TOTP) cada um gerando seu próprio
> link da mesma forma. Nenhum desses links é reexibido depois de fechada a tela: se perdido, é um
> novo reset, não uma segunda exibição do mesmo token -- o mesmo motivo pelo qual os códigos de
> recuperação da tarefa 9.20 só aparecem uma vez.

---

## Fase 11: fluxo principal do pentester pela interface

### 11.1 Criação de achado e do ativo que ele referencia

Contexto: `internal/httpapi/finding.go`, `internal/httpapi/engagement.go`, `web/js/api.js`,
`web/js/components/findings-list.js`, `web/js/components/finding-editor.js`, `web/finding.html`

> Tarefa 11.1 do plano, a mais crítica: `POST /engagements/{id}/findings` existe e está testado
> desde a Fase 5, mas `finding-editor.js` só sabe editar um achado que já existe -- exige `?id=` na
> URL, nunca cria um. Sem esta tarefa não há como popular um engajamento pela interface, e nada do
> resto da Fase 11 tem o que mostrar.
>
> `FindingInput.asset_id` é obrigatório e `POST /engagements/{id}/assets` (AdminOnly, diferente de
> `POST /engagements/{id}/findings`, que é Authenticated para as duas funções) também não tem
> nenhuma tela -- cubra os dois: um seletor de ativo já existente, com a opção de criar um inline
> quando o engajamento ainda não tem nenhum.
>
> Duas origens para o conteúdo do achado nesta primeira tela: em branco, ou a partir de um item da
> biblioteca (`library_item_id` em `createFinding`) -- mas a tarefa 11.4 é quem constrói a tela da
> biblioteca em si; aqui basta o parâmetro existir no formulário, mesmo que a lista de itens para
> escolher fique vazia até lá. Depois de criado, redirecione para `finding.html?id=<novo id>`, onde
> `finding-editor.js` já sabe preencher o resto dos campos de conteúdo -- não duplique esse formulário
> aqui.

### 11.2 Responsável do engajamento e troca da própria senha

Contexto: `web/js/components/engagement-panel.js`, `web/js/api.js`, `web/js/components/header-identity.js`

> Tarefa 11.2 do plano: dois itens pequenos e independentes, agrupados só por conveniência de
> sequência. `EngagementInput.lead_user_id` já existe no contrato e no client HTTP; o formulário de
> criação de engajamento que a tarefa 10.1 construiu não o inclui -- adicione um seletor (`GET
> /users`, papel indiferente) na criação e permita alterá-lo depois (`PATCH /engagements/{id}`).
>
> `POST /auth/password` (tarefa 9.17) exige a senha atual e revoga as demais sessões; não existe
> nenhuma tela para chamá-la. Um componente novo de perfil, alcançável a partir do próprio nome em
> `PeartHeaderIdentity` (hoje só mostra o nome e "Sign out"), cobre isso.

### 11.3 Metodologia: vínculo ao engajamento e catálogo

Contexto: `internal/httpapi/framework.go`, `web/js/api.js`, `web/js/components/engagement-panel.js`

> Tarefa 11.3 do plano. `PUT /engagements/{id}/frameworks` (tarefa 9.15, framework adotado por essa
> rota fica imutável) e `GET /frameworks`/`POST /frameworks/import` (tarefas 9.1-9.4, 9.15) existem,
> testados; zero interface. `web/methodologies.html` lista os frameworks já adotados na instalação e
> permite importar um catálogo novo (arquivo YAML, o mesmo formato que `tools/asvs-import`/
> `tools/wstg-import` já produzem); o painel do engajamento ganha uma seção para escolher quais
> frameworks esse engajamento usa, a partir da lista que já existe -- nunca cria um framework a
> partir daqui.

### 11.4 Biblioteca de achados

Contexto: `internal/httpapi/library.go`, `web/js/api.js`

> Tarefa 11.4 do plano. `internal/store/library.go`/`internal/httpapi/library.go` (tarefa 9.13)
> existem, testados: editar um item de biblioteca nunca altera um achado já criado a partir dele
> (ADR 0006, conteúdo copiado na criação, nunca referenciado). `web/library.html` lista, cria e edita
> itens; a tarefa 11.1 já deixou o parâmetro `library_item_id` pronto no formulário de criação de
> achado, então o resultado desta tarefa é o que preenche a lista que aquele seletor hoje mostra
> vazia.

### 11.5 Conta de portal (cliente)

Contexto: `internal/auth/account.go`, `internal/store/account.go`, `internal/httpapi/users.go`,
`api/openapi.yaml`, `web/js/components/user-list.js`

> Tarefa 11.5 do plano, diferente das outras cinco: falta também no backend, não só na tela.
> `auth.CreateAccount` só sabe criar `kind: internal`; `createUserHandler` já documenta a lacuna
> como deliberada desde a tarefa 5.12 ("Fase 6's job"), nunca cumprida. `store.GetPortalCredential`
> já lê uma conta `kind: client` pelo login do portal -- falta só quem a cria.
>
> A CHECK de `migrations/0001_init.sql` permite `kind = 'client'` sem TOTP habilitado (diferente de
> uma conta interna, onde é obrigatório): uma conta de portal pode nascer ativa direto, ou reaproveitar
> o mesmo mecanismo de `account_enrollment_token` só para a senha, sem o passo de TOTP -- decida com
> base no que `internal/auth/bootstrap.go`/`account.go` já expõem, sem duplicar a máquina de estados
> que a tarefa 9.22 já resolveu para o caso interno. `POST /users` ganha um `client_id` obrigatório
> quando `kind: client`; `web/js/components/user-list.js` ganha o campo correspondente, visível só
> quando esse tipo é escolhido.

### 11.6 Avatar de usuário

Contexto: `internal/httpapi/users.go`, `internal/httpapi/engagement.go` (RegisterClientLogoRoutes
como referência), `web/js/api.js`

> Tarefa 11.6 do plano. `migrations/0001_init.sql` já reserva `avatar_path` em `user_account`, mas
> nenhuma rota jamais leu ou escreveu essa coluna -- ao contrário do logo de cliente
> (`RegisterClientLogoRoutes`, upload/leitura/remoção completos e testados desde a Fase 5), que é a
> referência direta a seguir: mesmo pipeline de ingestão (detecção de magic byte, reencodificação,
> remoção de metadata), mesmas três rotas, mesmo padrão de storage. Sem ADR novo: isso é extensão de
> um padrão já aprovado, não uma decisão de arquitetura nova.

### 12.1 Detalhe e edição do engajamento, gestão de ativos

Contexto: `web/js/api.js`, `web/js/components/engagement-panel.js`, `web/js/labels.js`,
`web/library.html`/`web/js/components/library-list.js` (padrão de edição inline por linha, como
referência), `web/portal/js/components/engagement-detail.js` (só para a convenção `?id=`, sem
compartilhar código)

> Tarefa 12.1 do plano. `internal/httpapi/engagement.go` já expõe `GET`/`PATCH /engagements/{id}` e
> `GET`/`POST`/`PATCH`/`DELETE /engagements/{id}/assets/{assetId}`, testados, e `web/js/api.js` já
> embrulha todos eles (`getEngagement`, `updateEngagement`, `listAssets`, `createAsset`,
> `updateAsset`, `deleteAsset`) -- não precisa de rota nova nem de contrato novo, só da tela. Crie
> `web/engagement.html` (mesmo shell das outras páginas) e um componente novo,
> `<peart-engagement-detail>`, lido por `?id=`. Edição de título, status, `starts_on`, `ends_on`,
> `test_window_start`, `test_window_end`, `timezone`, `report_locale`, `scope_text` e
> `methodology_text` -- `EngagementInput` aceita todos. Gestão de ativos (listar, criar, editar,
> remover) usando o mesmo padrão de edição inline por linha que `library-list.js` já estabeleceu,
> não um formulário novo inventado do zero. `web/js/components/engagement-panel.js` ganha um
> terceiro link de saída ao lado de `findings.html?engagement=` e `coverage.html?engagement=`, para
> `engagement.html?id=`. `web/js/labels.js` ganha `engagementStatusLabels()`, no mesmo padrão das
> outras funções desse arquivo; `engagement-panel.js` também passa a usar essa função para mostrar o
> status, em vez do valor cru que exibe hoje.
>
> Fora do escopo, cada um por ser uma lacuna própria e maior: gestão de membros do engajamento
> (`GET`/`PUT /engagements/{id}/members`), purga (`POST /engagements/{id}/purge`), achados em cadeia
> e qualquer geração ou listagem de relatório gerado.

### 12.2 Catálogo de metodologia empacotado com a instalação

Contexto: `catalogs/` (os três arquivos `.yaml` e `LICENSE-CATALOGS`, já existentes), `locales/embed.go`
(padrão de pacote embutido, como referência), `internal/httpapi/framework.go`, `internal/store/framework.go`,
`web/js/api.js`, `web/js/components/framework-list.js`, `cmd/peart/serve.go`

> Tarefa 12.2 do plano. `catalogs/peart-web-baseline-1.0-en.yaml`, `catalogs/owasp-wstg-4.2-en.yaml`
> e `catalogs/owasp-asvs-5.0.0-en.yaml` já existem, já convertidos, já testados
> (`internal/framework/import_test.go` importa os três a cada `make check`) -- não precisam de
> conversão nova nem de busca em rede alguma, `docs/framework-format.md` seção 1 já proíbe isso.
> Faltam alcançáveis: `Dockerfile` só copia os binários compilados e diretórios de dado vazios para
> o estágio final, nunca `catalogs/`, então uma instalação Docker não tem como ler esses arquivos por
> caminho de disco algum, o que `cmd/peart seed -catalog` ainda faz. Crie um pacote novo `catalogs`
> na raiz do repositório com `//go:embed *.yaml`, no mesmo padrão de `locales/embed.go`. Adicione
> `GET /frameworks/bundled` (lista família/versão/locale/nome/descrição/licença/atribuição de cada
> arquivo, via `framework.Import`, sem gravar nada) e `POST /frameworks/bundled` (recebe
> família+versão+locale, importa o arquivo correspondente exatamente como `POST /frameworks/import`
> já faz, `CreateFramework(ctx, cat, true)` -- `isSeed: true`, "catálogo que veio com a instalação",
> o mesmo sentido que `cmd/peart seed` já dá a essa flag). `RegisterFrameworkRoutes` ganha um
> parâmetro `fs.FS` para isso, injetado como `web.FS`/`locales.FS` já são em
> `RegisterWebUIRoutes`, nunca importado direto -- todo call site precisa do ajuste, inclusive os de
> teste, cada um com seu próprio catálogo mínimo de fixture. `web/js/components/framework-list.js`
> ganha uma seção nova, visível só para admin, listando os catálogos empacotados com um botão
> "Importar" cada, antes do formulário de upload já existente, que continua funcionando sem mudança
> nenhuma. Confira `storeErrorProblem` (`internal/httpapi/engagement.go`): se
> `store.ErrFrameworkIdentityConflict` não estiver mapeado para 409 ali, reimportar a mesma
> identidade duas vezes cai no `default` e vira 500 -- corrija isso também, já que afeta as duas
> rotas de importação por igual.

### 13.1 Desfazer no anotador de evidência

Contexto: `web/js/components/evidence-annotator.js`

> Tarefa 13.1 do plano. `_shapes` já é a lista de formas desenhadas; adicione `_undoStack`, uma
> pilha de snapshots de `_shapes` com tamanho máximo (algo como 20 é razoável), empilhada antes de
> qualquer mutação de `_shapes` (desenhar uma forma em `_onCanvasMouseUp`, texto em
> `_onCanvasMouseDown`, remover em `_removeShape`). Um botão "Desfazer" no toolbar, desabilitado
> quando a pilha está vazia, restaura o topo da pilha. A pilha reseta ao trocar de evidência
> selecionada (`_selectEvidence`) ou fechar o canvas (`_closeCanvas`) -- desfazer nunca deve
> atravessar duas imagens diferentes. Sem refazer (redo): não foi pedido.

### 13.2 Achado expansível/contraível na listagem

Contexto: `web/js/components/findings-list.js`, `web/js/components/finding-editor.js` (seção
somente-leitura, como referência de quais campos mostrar), `web/js/labels.js` (`fieldLabels`)

> Tarefa 13.2 do plano. Adicione um `Set<string>` de ids expandidos (não um único id: mais de um
> achado pode ficar aberto ao mesmo tempo, é o pedido explícito). Um botão por linha alterna a
> expansão; ao expandir pela primeira vez, busca `api.getFinding(id)` (a listagem só tem
> `FindingSummary`, sem os campos de conteúdo) e guarda em cache por id, para não buscar de novo ao
> contrair e reabrir. A linha expandida (`colspan` cobrindo todas as colunas, o mesmo padrão que
> `library-list.js` já usa para sua própria linha de edição) mostra todo o conteúdo do achado,
> inclusive campos internos -- esta tela é do pentester, não do portal. Reaproveite `fieldLabels()`
> para os rótulos, não invente rótulos novos para os mesmos campos que `finding-editor.js` já
> nomeia.

### 13.3 Área de criação sempre visível abaixo da listagem

Contexto: `web/findings.html`, `web/js/components/finding-create.js`

> Tarefa 13.3 do plano. Troque a ordem de `<peart-finding-create>` e `<peart-findings-list>` em
> `web/findings.html` (a listagem primeiro, o formulário de criação depois). Em
> `finding-create.js`, remova o botão que hoje esconde o formulário atrás de `_open`: o formulário
> fica sempre visível quando há `engagementId`, o mesmo comportamento de hoje quando `_open` já era
> `true`. Não mexa no redirecionamento para `finding.html` após criar, nem tente trazer a colagem de
> evidência ou os campos de conteúdo completo para este formulário -- isso já existe em
> `finding.html` e fica fora do escopo desta tarefa (ver a racional da Fase 13 no plano).

### 14.1 Instalação recusa subir com schema desatualizado

Contexto: `cmd/peart/serve.go`, `cmd/peart-portal/serve.go`, `internal/store/migrate.go`

> Tarefa 14.1 do plano. Nasceu do diagnóstico da Fase 14: `ListAccounts` seleciona `avatar_mime`
> (migration 0008), e uma instalação que rodou `git pull` sem rodar `make migrate` sobe
> normalmente e só quebra na primeira query que toca a coluna nova -- "Could not load users" sem
> nenhuma pista de que a causa é uma migration pendente. Adicione uma verificação de boot, em
> `internal/store/migrate.go`, que compara `schema_migration` contra `migrations.FS` e devolve um
> erro nomeando exatamente quais migrations faltam quando algo está pendente (reaproveite
> `embeddedNames`/`appliedVersions`, já existentes ali). Os dois `serve.go` chamam essa verificação
> antes de aceitar conexões e saem com uma mensagem clara, nunca com um `panic` ou uma tela em
> branco. Não confunda com `Migrate`: essa continua aplicando migrations pendentes quando chamada
> explicitamente (`make migrate`); esta tarefa só faz o `serve` recusar iniciar quando `Migrate`
> nunca foi chamado.

### 14.2 Edição de cliente pela interface

Contexto: `web/js/components/client-list.js`

> Tarefa 14.2 do plano. `PATCH /clients/{id}` já existe e tem teste (`internal/httpapi/engagement_test.go`).
> Adicione um formulário de edição por linha (mesmo padrão de expandir-uma-linha que
> `engagement-panel.js` já usa para seu próprio formulário de frameworks), cobrindo os campos que
> `ClientInput` aceita. Salvar atualiza a linha na própria listagem, sem recarregar a página.

### 14.3 Desativar usuário, com guarda contra o último admin

Contexto: `internal/httpapi/users.go`, `internal/auth/account.go`, `web/js/components/user-list.js`

> Tarefa 14.3 do plano. `PATCH /users/{id}` com `is_active: false` já existe e tem teste, mas
> `auth.DeactivateAccount` não impede desativar o último administrador ativo -- faz isso sem
> reclamar hoje. Adicione a contagem de administradores ativos dentro da mesma transação da
> desativação (não uma checagem separada antes, que teria uma corrida de tempo entre checar e
> escrever) e recuse com um erro de validação claro quando o alvo for o único. Teste de tabela
> cobrindo: desativar um pentester (sucesso), desativar um admin havendo outro ativo (sucesso),
> desativar o único admin ativo (recusado). Só depois disso a interface ganha um botão por linha
> chamando a rota; a proteção real é a do servidor, o botão é só conveniência.

### 14.4 Excluir usuário sem histórico

Contexto: `internal/httpapi/users.go`, `internal/store/account.go`, `web/js/components/user-list.js`

> Tarefa 14.4 do plano. Não existe hoje nenhuma rota de exclusão de conta. Toda FK de
> `user_account` é `ON DELETE RESTRICT` (`lead_user_id`, `created_by`, `performed_by`, e outras em
> `migrations/0001_init.sql`), então o `DELETE` só pode ter sucesso para uma conta nunca referenciada
> por nenhuma delas -- exatamente "sem pentest vinculado". Adicione `DELETE /users/{id}` (`AdminOnly()`,
> mesmo padrão de `RegisterUserRoutes`), tente o `DELETE` em `internal/store`, e traduza a violação
> de chave estrangeira (`isConstraintViolation`, já usado em outros pontos do pacote) num erro de
> validação nomeando que a conta tem histórico -- nunca deixe a violação estourar como erro interno.
> Teste de tabela cobrindo uma conta sem nenhum vínculo (sucesso) e uma que já é `lead_user_id` de
> algum engajamento, ou autora de algum achado (recusada, com o erro certo). Na interface, um botão
> por linha que tenta a exclusão e mostra o erro devolvido quando ela é recusada.

### 14.5 Consulta aos itens de uma metodologia importada

Contexto: `web/js/components/framework-list.js`

> Tarefa 14.5 do plano. `GET /frameworks/{id}/test-cases` já existe e tem teste. Adicione, por
> framework listado, uma ação de expandir que busca e mostra seus test cases (código, categoria,
> descrição), o mesmo padrão de linha expansível que `findings-list.js` (tarefa 13.2) e
> `engagement-panel.js` (frameworks por engajamento) já usam cada um à sua própria maneira -- não
> invente um quarto padrão para o mesmo gesto.

### 14.6 Cabeçalho condensado

Contexto: `web/shell.css`, todo `web/*.html` (superfície interna; o portal fica fora do escopo --
ninguém relatou o mesmo problema lá)

> Tarefa 14.6 do plano. O cabeçalho azul hoje só mostra "PEART"; o título da tela vem depois, solto
> dentro de `<main>` como um `<h2>`, ocupando uma linha inteira antes de qualquer conteúdo útil
> aparecer -- caro em tela de notebook (~1366px de largura, ~768 a 800px de altura). Mova o título
> para dentro do cabeçalho, ao lado de "PEART" (a ordem entre os dois -- "PEART" à esquerda ou à
> direita -- fica a critério de quem implementa; escolha o que ficar estético e aplique a mesma
> ordem em toda página, não uma escolha por tela). O `<h2>` solto em `<main>` sai quando o título
> passa a viver no cabeçalho. Páginas cujo título depende de dado carregado (por exemplo, o nome do
> achado em `finding.html`) continuam podendo atualizá-lo depois da carga -- CLAUDE.md invariante 16
> ("página estática por rota, sem dado dentro") permite o texto mudar depois de carregado, só não
> permite a página nascer já sabendo o dado.

### 14.7 Copiar metodologia para editar

Contexto: `internal/httpapi/framework.go`, `internal/store/framework.go`, `web/js/components/framework-list.js`

> Tarefa 14.7 do plano. Framework é catálogo global à instalação (ADR 0003), já adotado por
> engajamentos reais (`coverage.test_case_id`, `finding.origin_test_case_id`); editar um importado
> no lugar mudaria silenciosamente o que todo engajamento que já o adotou está vendo. Aplique aqui
> o mesmo princípio que o invariante 11 já aplica à biblioteca de achados: cópia, nunca edição do
> original. Nova rota (`POST /frameworks/{id}/copy`, ou nome equivalente -- siga a convenção de
> `api/openapi.yaml`) cria uma metodologia nova com seus próprios test cases, clonados da origem, sem
> nenhuma referência de volta a ela. A metodologia original nunca ganha uma rota de edição; a cópia
> ganha `PATCH` para seus próprios metadados e test cases. Atualize `api/openapi.yaml` com a rota
> nova antes de implementar (CLAUDE.md: alteração de rota acompanha atualização da spec). Na
> interface, uma ação "Copiar para editar" por framework na listagem, que leva à tela de edição da
> cópia recém-criada.

### 14.8 Metodologia como roteiro para o achado

Contexto: `web/js/components/finding-create.js`, `web/js/components/finding-editor.js`,
`web/js/components/coverage-matrix.js`

> Tarefa 14.8 do plano. `finding.origin_test_case_id` já existe de ponta a ponta -- coluna,
> `FindingInput`, resposta da API, e já excluído da resposta do portal (`internal/portal/read.go`,
> comentário próprio) -- só nenhuma tela usa. Em `finding-create.js`, adicione um seletor opcional de
> test case, listando os test cases dos frameworks já adotados pelo engajamento (reaproveite
> `api.listEngagementFrameworks` + `api.listTestCases`, o mesmo par que `coverage-matrix.js` já usa).
> Em `finding-editor.js`, mostre o test case de origem quando houver um, só na visão do pentester
> (o backend já garante que o portal nunca recebe o campo; esta tarefa não precisa e não deve
> reimplementar essa checagem no frontend). Em `coverage-matrix.js`, cada linha de test case ganha
> uma ação "Criar achado a partir deste item", que navega para `findings.html` com o `asset_id` e o
> `test_case_id` já pré-selecionados no formulário de criação (tarefa 13.3 já deixou esse formulário
> sempre visível na própria tela de achados).

### 14.9 Fluxo de achado começando pela evidência

Contexto: `internal/httpapi/finding.go`, `internal/store/finding.go`, `web/js/components/finding-create.js`,
`web/js/components/evidence-annotator.js`

> Tarefa 14.9 do plano, a mais arriscada das nove: cria a única rota nova capaz de destruir dado de
> verdade. O relato foi específico -- começar pelo print, colar dois ou três, às vezes cancelar e
> apagar tudo, às vezes preencher a descrição e continuar investigando depois. Hoje isso não é
> possível: `POST /findings/{id}/evidence` exige um `finding_id` real, e não existe
> `DELETE /findings/{id}` (está em `api/openapi.yaml`, nunca foi registrada -- `make check`'s
> `spec-diff` já apontava isso). Registre a rota (`AdminOnly()` não -- mesma autorização de
> `PATCH /findings/{id}`, o pentester dono também pode apagar o que criou), exclua em cascata a
> evidência e qualquer anotação associada na mesma transação, e recuse (não silencie) a exclusão de
> um achado já publicado -- `published_revision_id` não nulo -- com um erro claro, já que o
> invariante 8 torna uma `finding_revision` publicada imutável e uma exclusão que a deixasse órfã
> quebraria isso por baixo. Na interface, `finding-create.js` cria o achado subjacente assim que o
> primeiro dado real chega -- o primeiro print colado ou o título digitado, o que vier primeiro,
> nunca exigindo os dois de uma vez antes de existir algo para editar -- e a partir daí o anotador de
> evidência (tarefa 13.1, já com desfazer) fica disponível dentro do próprio formulário. Um botão
> "Cancelar e apagar tudo" chama a exclusão de verdade quando o achado ainda não tem conteúdo
> substantivo preenchido; com conteúdo já preenchido, o botão vira uma confirmação antes de excluir,
> não uma ação de um clique só.

---

## Quando o agente propuser algo diferente do plano

Avalie a proposta pelo mérito. Este plano foi escrito antes do código existir, e a implementação
descobre coisas que o planejamento não enxergava.

Aceite quando a proposta melhorar o resultado, e atualize este documento. Recuse quando ela
contrariar um ADR sem apresentar o ADR substituto, quando antecipar generalização para um segundo
caso que ainda não existe, ou quando afrouxar uma asserção de teste para fazê-la passar.
