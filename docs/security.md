# PEART — Segurança

Documento normativo. O que está escrito aqui como "deve" é requisito de implementação, não
sugestão, e uma alteração de comportamento que contrarie este documento exige um ADR que o
substitua explicitamente.

Público: quem implementa o PEART (humano ou agente de codificação), quem revisa PRs e quem opera
uma instalação. Este documento deve ser lido antes de qualquer alteração em código que manipule
entrada de usuário, arquivos, autenticação, autorização ou geração de documento.

---

## 1. Por que este documento existe

O PEART armazena, em um único lugar, a lista consolidada de vulnerabilidades **ainda não
corrigidas** dos clientes de uma consultoria, acompanhada de passo a passo de exploração e de
evidências que frequentemente contêm credenciais, tokens de sessão e dados pessoais. É um dos
alvos mais valiosos que uma consultoria de segurança pode hospedar, e parte dele fica exposta à
internet por decisão de produto, já que o cliente acessa o portal.

Some-se a isso que o conteúdo manipulado pelo sistema é, por definição, hostil: o pentester
registra payloads de XSS, SQLi, SSTI e deserialização como texto de achado, porque é exatamente
isso que ele precisa documentar. O PEART é obrigado a armazenar, exibir, exportar e imprimir essas
strings sem jamais executá-las, em cinco contextos de saída diferentes.

Um produto de segurança que falhe nisso perde a razão de existir. Casa de ferreiro não pode ter
espeto de pau.

---

## 2. Modelo de ameaça

### 2.1 Ativos, em ordem de valor

1. **Evidências.** Prints, capturas de requisição e resposta, vídeos. Contêm credenciais, tokens,
   PII e respostas completas de sistemas do cliente. É o ativo cujo vazamento causa mais dano.
2. **Passo a passo de exploração e checklists internos.** Instruções acionáveis contra sistemas em
   produção de terceiros que ainda estão vulneráveis.
3. **Catálogo de achados abertos.** Mesmo sem o passo a passo, saber quais sistemas de quais
   clientes estão vulneráveis e desde quando já é suficiente para um ataque direcionado.
4. **Chaves de cifragem e credenciais de conta.**
5. **Integridade do relatório entregue.** Alteração não autorizada de um achado publicado, ou de um
   PDF já entregue, é uma falha de integridade com consequência contratual.
6. **Disponibilidade.** Importante, mas subordinada às anteriores. Uma indisponibilidade de horas é
   um transtorno; um vazamento é o fim da consultoria.

### 2.2 Atores e capacidades assumidas

| Ator | Capacidade assumida |
|---|---|
| Anônimo na internet | Alcança a superfície do portal. Pode tentar enumeração, força bruta, exploração de falha de autenticação e de autorização |
| Usuário cliente autenticado | Credencial válida do portal. Pode tentar acessar engajamentos de outros clientes, campos internos e evidências originais |
| Pentester autenticado | Acesso amplo à superfície interna. Pode inserir conteúdo arbitrário em qualquer campo, inclusive com intenção maliciosa |
| Administrador da instalação | Confiado por design. Não há defesa técnica contra ele, apenas trilha de auditoria |
| Operador do host | Confiado por design. Acesso ao sistema de arquivos derrota a maior parte dos controles |
| Contribuidor externo do projeto | Pode propor código malicioso via PR. Defesa é revisão humana obrigatória mais CI |

O ator mais frequentemente esquecido é o **pentester legítimo inserindo payload legítimo**. Ele não
é um atacante, mas o efeito do conteúdo que ele grava é indistinguível do de um atacante, e é por
isso que todo campo de texto do PEART é tratado como entrada hostil, inclusive os preenchidos por
usuários de confiança.

### 2.3 Fronteiras de confiança

```mermaid
flowchart TB
    subgraph EXT["Internet"]
        CLI["Navegador do cliente do pentest"]
    end
    subgraph RES["Rede restrita ou VPN da consultoria"]
        PT["Navegador do pentester"]
    end
    subgraph HOST["Host da consultoria"]
        PORTAL["peart-portal<br/>processo separado"]
        APP["peart-app<br/>superficie interna"]
        REND["peart-render<br/>WeasyPrint, sem rede externa"]
        DB[("peart.db<br/>SQLite")]
        EV["evidence/<br/>cifrado"]
        RD["renditions/<br/>client-facing"]
        KEY["master.key<br/>modo 0600"]
    end
    CLI -->|HTTPS| PORTAL
    PT -->|HTTPS| APP
    PORTAL -->|conexao mode=ro| DB
    PORTAL --> RD
    APP -->|leitura e escrita| DB
    APP --> EV
    APP --> RD
    APP --> KEY
    APP -->|HTML e assets locais| REND
    REND -->|PDF| APP
```

A fronteira principal do sistema **não** é entre autenticado e anônimo. É entre a superfície do
portal e a superfície interna. Comprometer o `peart-portal` não pode dar acesso a evidência
original, a chave de cifragem, a campo `internal_only` nem a escrita no banco.

As três fronteiras, em ordem de importância:

**Portal contra interna.** Processos distintos, roteadores distintos, sessões e cookies distintos.
O portal abre o banco em modo somente leitura pela DSN, não recebe a chave mestra e não tem acesso
de leitura ao diretório `evidence/`. Um erro de autorização na aplicação interna não é alcançável a
partir da internet.

**Aplicação contra renderizador.** O `peart-render` executa código Python que processa HTML derivado
de conteúdo hostil. Ele roda sem saída de rede, sem acesso ao banco, sem acesso a `evidence/` e sem
a chave. Recebe um diretório de trabalho com o HTML e os assets já resolvidos, devolve um PDF.

**Sistema contra host.** Deliberadamente fraca. O PEART não tenta se defender do operador do host,
e isso está declarado na seção 13.

### 2.4 Ameaças priorizadas

| Ameaça | Vetor | Controle principal | Seção |
|---|---|---|---|
| XSS armazenado via campo de achado | Payload legítimo gravado pelo pentester | Markdown restrito, escape por contexto de saída, CSP sem inline | 4 |
| SSRF e leitura de arquivo local na geração de PDF | Referência externa no HTML enviado ao renderizador | HTML sem referência externa possível, fetcher com allowlist, sandbox sem rede | 6 |
| Vazamento de evidência por acesso ao portal | Comprometimento do processo exposto | Portal sem chave e sem acesso a `evidence/`, serve apenas renditions | 3, 7 |
| Acesso a engajamento de outro cliente | Falha de autorização no portal | Escopo obrigatório em toda query, negação por padrão | 3.4 |
| Injeção de fórmula no XLSX exportado | Título de achado iniciado por `=` | Prefixo de neutralização e escrita como tipo texto | 4.2 |
| Execução de payload embutido em imagem | Upload de polyglot | Detecção por magic bytes e reencode obrigatório | 5 |
| Vazamento por backup mal guardado | Cópia do `.tar.gz` | Backup cifrado por padrão, chave fora do backup | 8 |
| Força bruta de credencial no portal | Superfície exposta | Argon2id, limitação de taxa, bloqueio progressivo, TOTP interno | 3.2 |
| Alteração silenciosa de achado entregue | Edição após publicação | Revisões imutáveis, diff calculado, hash do PDF entregue | 9 |
| Comprometimento via dependência | Cadeia de suprimentos | `govulncheck`, versões e hashes fixados, SBOM, releases assinados | 12 |

---

## 3. Autenticação, sessão e autorização

### 3.1 Separação das superfícies

São **dois binários distintos**, `peart` e `peart-portal`, ouvindo em portas distintas, com conjuntos
de rotas que não se sobrepõem. Não existe rota registrada nos dois, e o portal não importa o pacote
de handlers interno.

Um único binário com dois subcomandos de serviço foi considerado e descartado: manteria os dois
roteadores compilados no mesmo processo, e a fronteira passaria a depender de qual deles foi
inicializado, em vez de depender de o código do outro simplesmente não existir ali.

A API não é um terceiro processo. Cada binário expõe a própria API HTTP e serve, do mesmo endereço,
os arquivos estáticos da interface correspondente, embutidos por `go:embed`. Mesma origem elimina
requisição entre origens, o que dispensa CORS e permite `SameSite` estrito no cookie de sessão.
Separar a API custaria uma porta e um proxy a mais sem criar fronteira alguma, porque API interna e
interface do pentester têm o mesmo público e a mesma autenticação.

O portal abre o SQLite com `mode=ro` na DSN, o que é imposto pelo driver. Permissão somente leitura
no nível do sistema de arquivos não é usada, porque o WAL exige escrita nos arquivos auxiliares.
Confirme esse comportamento com um teste de integração que tente uma escrita pelo portal e espere
falha; não confie na leitura deste parágrafo.

Cookies de sessão usam nomes distintos e `Path` distintos por superfície, de modo que um cookie do
portal nunca seja enviado à aplicação interna.

### 3.2 Autenticação

Senhas são armazenadas com **Argon2id**, com parâmetros em configuração e padrões seguros
documentados no `config.example`. Nunca SHA de qualquer variante, nunca sal compartilhado. A
comparação de hash e de token usa comparação em tempo constante.

**TOTP (RFC 6238) é obrigatório para contas internas** e opcional para contas de cliente. Passo de
30 segundos, tolerância de uma janela, segredo cifrado em repouso com a chave mestra, códigos de
recuperação armazenados apenas como hash e invalidados no uso. Verificação de TOTP é limitada em
taxa por conta.

Essa assimetria (obrigatório/interno, opcional/cliente) se estende ao armazenamento do próprio
segredo. O de uma conta interna é cifrado com a chave mestra, como o parágrafo acima descreve; o de
uma conta de cliente fica em claro no banco do portal, exatamente como uma rendition de evidência —
o portal nunca detém a chave mestra (seção 2.3), então cifrar para ela é impossível sem antes dar ao
portal uma chave própria (uma segunda superfície de guarda de chave) ou amarrar o segredo à senha do
cliente, e nenhuma das duas alternativas foi aceita. A ativação e a desativação são autosserviço do
próprio cliente, sem código de recuperação: o portal não replica o mecanismo de recuperação da conta
interna porque resolve um problema diferente (segundo fator opcional, não obrigatório). Perda do
dispositivo se resolve pelo reset administrativo (`DELETE /users/{userId}/totp`), que para uma
conta de cliente rebaixa para senha-somente em vez de forçar reenrolamento — a conta continua ativa
com a senha existente. Decisão completa em `docs/adr/0009-totp-obrigatorio-para-contas-internas.md`.

Tentativas de autenticação são limitadas por conta e por origem, com atraso progressivo. Mensagens
de erro são genéricas e idênticas para usuário inexistente e senha incorreta, e o tempo de resposta
não deve permitir enumeração de contas.

Não existe credencial padrão. Na primeira execução o sistema exige a criação do administrador e se
recusa a servir qualquer outra rota antes disso.

### 3.3 Sessão

Token de sessão de 256 bits vindo de `crypto/rand`, armazenado no banco apenas como hash. Cookie
com `HttpOnly`, `Secure` e `SameSite=Lax`. Timeout de inatividade e timeout absoluto, ambos
configuráveis. Toda sessão do usuário é invalidada em troca de senha, em alteração de TOTP e em
desativação da conta. Rotação do identificador de sessão na autenticação, para eliminar fixação.

A desativação da conta invalida também todo token de inscrição dela que não tenha sido redimido, na
mesma transação que revoga as sessões. Resgatar um token de inscrição ativa a conta, então um token
pendente no instante da retirada de acesso seria um caminho de volta que nenhum administrador
concedeu, e a mesma escrita apagaria o registro de que a retirada aconteceu. Pela mesma razão,
emitir um token novo invalida o anterior antes de inserir: vale para a redefinição de senha e para o
reset de segundo fator, os dois verbos que emitem, e deixa a conta com no máximo um token vivo.
Token já redimido conserva a data em que foi redimido nos dois casos, porque essa data é quando
alguém entrou, e não quando o acesso foi retirado ou um link novo foi emitido.

Proteção de CSRF por `SameSite=Lax` somada a token sincronizado em toda requisição que altera
estado, sem exceção por cabeçalho: não existe autenticação de API por token nesta superfície, e toda
requisição que altera estado apresenta o par cookie e cabeçalho.

### 3.4 Autorização

Negação por padrão. O registro de uma rota exige a declaração explícita de quem pode alcançá-la, e
uma rota sem declaração não sobe: isso é verificado na inicialização, não em tempo de requisição.

**Invariante que não pode ser quebrada:** nenhuma função de acesso a dado de engajamento existe sem
parâmetro de escopo. Não há `ListFindings()`; há `ListFindings(ctx, engagementID)`. O escopo vem da
sessão e nunca de parâmetro controlado pelo cliente sem validação de pertinência. Essa regra existe
porque a falha de autorização por referência direta a objeto é a classe de bug mais comum em
sistemas com este formato, e a defesa que funciona é estrutural, não a lembrança do desenvolvedor.

No portal, três restrições adicionais são aplicadas na camada de dados e não na de apresentação: só
revisões publicadas, só campos `client_facing`, e só engajamentos do Cliente vinculado à conta.
Campo `internal_only` não é filtrado no template; ele nunca é carregado do banco.

Papéis internos na v1: administrador e pentester. Vínculo de pentester a engajamento define
visibilidade dentro da superfície interna.

**A trava de edição de achado não é controle de autorização**, e sim de concorrência: ela impede dois
pentesters de sobrescreverem o trabalho um do outro, e expira sozinha. O que interessa aqui é a
liberação: um administrador pode liberar à força a trava de outra pessoa, e esse é um gesto explícito,
registrado na auditoria. Toda liberação automática que o cliente web faz por conta própria (trocar de
achado, sair do modo de edição, desmontar o editor, sair da página) pede explicitamente a liberação
**apenas da própria trava**, e nunca força, mesmo quando quem está logado é administrador. Antes dessa
separação, um administrador que apenas saísse do modo de edição podia tomar a trava de um colega e
gravar um evento de liberação forçada que ninguém pediu.

---

## 4. Conteúdo hostil

Esta é a seção central do documento.

### 4.1 Princípio

**Armazene sempre o texto bruto. Nunca escape na entrada. Escape sempre na saída, de forma
específica para cada contexto.**

Escapar na entrada é o erro clássico: produz duplo escape, corrompe a evidência que o cliente
precisa ler e cria um estado em que ninguém sabe mais se o dado no banco está escapado ou não. O
banco guarda exatamente o que o pentester digitou, byte a byte.

Corolário operacional: um payload gravado em um campo deve aparecer ao leitor **como texto
visível**, jamais executado e jamais removido. Silenciar um payload é tão errado quanto executá-lo,
porque destrói a evidência. Se `<script>alert(1)</script>` foi digitado, o relatório mostra
`<script>alert(1)</script>` na tela e no PDF.

### 4.2 Contextos de saída e regras

| Contexto | Risco | Regra |
|---|---|---|
| HTML da interface, corpo de texto | XSS armazenado | Renderizar a partir da AST do Markdown restrito com escape de entidades. Nunca construir HTML por concatenação, nunca atribuir conteúdo via `innerHTML` |
| HTML, valor de atributo | Quebra de atributo | Nunca interpolar conteúdo de usuário em atributo. Se inevitável, escape específico de atributo e aspas obrigatórias |
| URL em link de Markdown | `javascript:`, `data:`, `vbscript:` | Allowlist de esquemas: `http`, `https`, `mailto`. Qualquer outro vira texto literal, não link |
| CSS do tema | Injeção de CSS, exfiltração via seletor | Proibição absoluta de interpolar conteúdo de usuário em CSS. O tema é fixo e não recebe entrada |
| HTML intermediário do PDF | SSRF, leitura local | Mesmas regras acima, mais a garantia de que nenhuma referência externa pode ser emitida (seção 6) |
| Célula de XLSX | Injeção de fórmula | Célula iniciada por `=`, `+`, `-`, `@`, tabulação ou retorno de carro recebe prefixo de neutralização e é escrita com tipo texto explícito |
| Markdown exportado no kit de montagem | Escape de bloco de código | A cerca do bloco deve ser mais longa que a maior sequência de crases presente no conteúdo |
| `Content-Disposition` e nome de arquivo | Injeção de cabeçalho, travessia de caminho | Nome derivado de dado interno, não do usuário. Sem `/`, sem `..`, sem CR ou LF, ASCII, com `filename*` codificado quando necessário |
| JSON da API | Injeção de estrutura | Serialização pelo encoder da stdlib. Concatenação de string para produzir JSON é proibida |
| SQL | Injeção | Somente parâmetros vinculados. Construir query com `fmt.Sprintf` ou concatenação é proibido, inclusive para nomes de coluna em ordenação, que devem vir de allowlist |
| Log estruturado | Injeção de log, vazamento | Nunca registrar o valor de campo de conteúdo nem de evidência. Registrar identificadores. Escapar CR e LF em qualquer valor de log |
| Saída de terminal da CLI | Sequências de escape ANSI, e forja de registro por quebra de linha | Duas passagens, porque o valor interpolado e a linha renderizada são sumidouros diferentes. O valor vindo do banco é escapado como valor de linha única antes da formatação, com `\n`, `\r`, tabulação e ESC saindo como caracteres visíveis, de modo que a largura da coluna conte o que será impresso de fato. A linha já formatada tem sequência de controle removida |

O contexto de terminal costuma ser esquecido e é real: um título de achado contendo sequências ANSI
pode reescrever a tela de quem roda um comando administrativo, o que abre espaço para induzir o
operador a erro.

A segunda metade do risco é a mesma do log estruturado, e é o que obriga as duas passagens. A tabela
de um comando é um registro por linha, então quebra de linha dentro de um valor forja registro, e
retorno de carro reescreve o que já foi impresso. Remover esses dois da linha renderizada destruiria o
layout que o próprio programa acabou de montar, e preservá-los no valor destrói o registro: a regra
escolhe pelo sumidouro, não pela superfície. Escapar em vez de apagar é deliberado nos dois casos, pela
mesma razão da seção 4.1: o operador vê que o nome carrega um controle, em vez de ver um nome
silenciosamente encurtado.

### 4.3 Markdown restrito

Os campos de conteúdo aceitam um subconjunto de CommonMark, definido por allowlist e não por
denylist:

- parágrafo, ênfase, forte, código inline e bloco de código com linguagem;
- listas ordenadas e não ordenadas, citação, tabela simples, regra horizontal;
- títulos de nível 3 a 6, para não competir com a hierarquia do relatório;
- link, restrito aos esquemas `http`, `https` e `mailto`;
- imagem **apenas** por referência interna a uma evidência do próprio achado, na forma
  `![alt](evidence:<id>)`. URL arbitrária em imagem é rejeitada e renderizada como texto.

HTML bruto **não é interpretado e não é removido**. O parser de HTML bruto do renderizador de
Markdown deve ser desabilitado, de modo que `<script>` seja tokenizado como texto comum e escapado
na saída. Atenção: a configuração padrão de várias bibliotecas de Markdown em Go, quando o modo
inseguro não está ativado, **omite** o HTML bruto em vez de escapá-lo, o que viola o corolário da
seção 4.1 por destruir a evidência. Isso precisa ser verificado com teste explícito, e o teste é
requisito de merge.

Limites de tamanho por campo aplicados no front e no backend, com o backend como autoridade. O
limite existe tanto por usabilidade quanto para evitar consumo desproporcional no renderizador.

### 4.4 Testes obrigatórios

Um conjunto de payloads de referência, versionado no repositório, deve passar por todos os
contextos de saída em teste de tabela, verificando duas propriedades em cada um: o payload aparece
íntegro como texto e o payload não é interpretado. O conjunto inclui, no mínimo, vetores de XSS em
corpo e em atributo, `javascript:` em link, `=cmd|...` para XLSX, travessia de caminho em nome de
arquivo, sequências ANSI, CR e LF para cabeçalho e log, crases múltiplas para Markdown, e uma
string com bytes inválidos em UTF-8.

Esse arquivo de payloads é um artefato de segurança do projeto. Acrescentar um vetor a ele ao
descobrir uma classe nova é parte da correção, não um extra.

---

## 5. Pipeline de upload de evidência

Ordem obrigatória, cada passo antes do seguinte:

1. **Limite de tamanho** aplicado antes de ler o corpo da requisição, por arquivo e por requisição.
2. **Detecção de tipo por magic bytes.** A extensão do nome enviado e o `Content-Type` do cliente
   são ignorados para qualquer decisão; servem apenas como metadado exibido.
3. **Allowlist de tipos.** Aceitos: imagem PNG, JPEG e WebP; texto puro. Vídeo MP4 e WebM são
   tipos reconhecidos e recusados, por `ErrVideoNotSupported`, enquanto não existir a
   reencodificação que o passo 6 exige: sem ela não há como sustentar a remoção de metadado, e
   aceitar o tipo sem a garantia seria alegação falsa e não garantia menor. Arquivos compactados não
   são aceitos na v1. PDF, se habilitado por configuração, é servido apenas como anexo para download
   e nunca embutido na renderização.
4. **Verificação de dimensões antes da decodificação completa**, para recusar bomba de
   descompressão. Ler apenas o cabeçalho da imagem e comparar contra o limite de megapixels.
5. **Reencode obrigatório de imagem.** Decodificar e recodificar destrói payload embutido,
   polyglots e metadados de forma mais confiável do que qualquer assinatura de antivírus. O
   original enviado não é preservado.
6. **Remoção de metadados**, garantida como efeito do reencode para imagem e feita explicitamente
   para os demais tipos.
7. **Nome em disco aleatório** (ULID), sem extensão derivada do usuário e sem qualquer parte do
   nome original. O nome original é guardado como metadado no banco e sempre exibido escapado.
8. **Hash SHA-256 e tamanho** registrados no banco, conforme o requisito de retenção.
9. **Cifragem** antes da gravação (seção 7).
10. **Armazenamento** em diretório fora de qualquer raiz servida, com permissão 0700 e sem bit de
    execução. Nenhum arquivo é servido diretamente pelo sistema de arquivos; tudo passa por handler.

Na entrega, todo arquivo é servido por handler autenticado com `Content-Disposition: attachment`,
`X-Content-Type-Options: nosniff`, `Content-Security-Policy: sandbox` e tipo MIME fixo, derivado da
detecção feita no ingest e nunca de dado do cliente.

**Sobre antivírus.** ClamAV está deliberadamente fora da v1, e a decisão está registrada em ADR. O
motivo funcional é decisivo: em uma ferramenta de pentest, o analista sobe payload malicioso como
evidência porque é o trabalho dele, um antivírus na frente do upload bloqueia evidência verdadeira,
e a resposta previsível da equipe é desligar o controle ou criar exceções amplas, o que deixa a
situação pior do que não tê-lo. Os controles acima protegem mais e custam menos. Uma instalação com
exigência de política pode habilitar um gancho de verificação externa, desligado por padrão.

---

## 6. Renderização de PDF

### 6.1 O renderizador é superfície de ataque

Se conteúdo de achado alimenta HTML, então `<img src="http://169.254.169.254/...">` no corpo de um
achado vira SSRF a partir do servidor e `file:///etc/passwd` vira leitura local, com o resultado
entregue dentro do PDF. Isso não é hipotético para a ferramenta escolhida: a **CVE-2025-68616**
descreve um bypass da proteção contra SSRF no `default_url_fetcher` do WeasyPrint via
redirecionamento HTTP, no qual o fetcher customizado validava apenas a URL inicial e o
redirecionamento seguinte não era revalidado, alcançando endpoints internos e o serviço de
metadados de nuvem. A correção está na versão 68.0.

### 6.2 Três camadas, nenhuma delas suficiente sozinha

**Camada 1, a principal: o HTML gerado não pode conter referência externa.** O conteúdo é Markdown
restrito com HTML bruto desabilitado e imagem limitada a referência interna, portanto o gerador de
HTML emite exclusivamente caminhos de asset locais resolvidos a partir de uma allowlist. Se essa
camada estiver correta, não existe URL controlada pelo atacante para o fetcher buscar.

**Camada 2: o `url_fetcher` rejeita por padrão.** Aceita apenas caminhos dentro do diretório de
trabalho do job corrente. Rejeita todo esquema de rede, todo `file://` fora da raiz, e não segue
redirecionamento. Esta camada **não pode ser a defesa principal**, e a CVE citada é a demonstração
de que ela já falhou de forma silenciosa uma vez.

**Camada 3: o processo de renderização não tem saída de rede.** Em Docker Compose, o serviço
`peart-render` fica em rede marcada como `internal: true`, alcançável pela aplicação e sem rota
para a internet nem para o endereço de metadados. Em instalação bare-metal, é uma unit do systemd
com `PrivateNetwork=yes` e `IPAddressDeny=any`.

Em bare metal o sidecar continua alcançável apesar disso porque ele nunca faz `bind`: a unit
`peart-render.socket` abre o socket no namespace de rede do host e entrega o descritor já ouvindo,
e o serviço sobe na primeira conexão. É essa entrega que permite manter o `PrivateNetwork=yes` em
vez de afrouxá-lo para o chamador chegar. Ver [ADR 0020](adr/0020-sidecar-de-render-por-ativacao-de-socket.md).

Os três artefatos vêm prontos no repositório; não são instrução de documentação a ser seguida
manualmente.

### 6.3 Demais requisitos do renderizador

Versão mínima do WeasyPrint é **70.0**, verificada na inicialização do sidecar, que se recusa a
subir com versão inferior. O piso nasceu em 68.0, por causa da CVE-2025-68616 citada em 6.1, e subiu
na emenda de 09/12/2026 da ADR 0005: a PYSEC-2026-3940 contorna o `url_fetcher` do documento por dois
canais do próprio `write_pdf()`, o `xmp_metadata` e o `stylesheets`, e a PYSEC-2026-4311 entrega os
bytes de imagem obtidos ao despachante genérico de formatos do Pillow. As duas estão corrigidas em
70.0. As dependências Python são fixadas por versão e hash.

O WeasyPrint entra como sidecar com API mínima, não como invocação da CLI, porque a CLI não oferece
ponto de injeção para o `url_fetcher` customizado e portanto não permite a camada 2.

O sidecar roda como usuário sem privilégio, com sistema de arquivos raiz somente leitura, diretório
de trabalho em `tmpfs`, limite de memória, limite de CPU e timeout por job. Ele é sem estado: cada
job recebe um diretório próprio, que é destruído ao fim.

O diretório de job é fronteira **de leitura** entre a aplicação e o renderizador, e é a única. A
aplicação escreve ali o HTML e as evidências; o renderizador só lê, e devolve o PDF pela mesma
conexão que pediu a renderização. Os dois processos são membros de `peart-work` (gid próprio no
caminho de container), o diretório carrega esse grupo por setgid com modo `2750`, e os arquivos
dentro dele nascem `0640`. O renderizador não escreve em lugar nenhum da árvore de dados: a unit dele
declara o diretório de trabalho como somente leitura, e o que sobra para ele escrever é o próprio
`PrivateTmp`. Banco, evidências originais e chave mestra continuam fora do alcance dele.

CSS fornecido pelo usuário não é aceito em nenhuma hipótese. O tema é único e fixo, com apenas
logotipo, cores de marca e texto de rodapé parametrizáveis, validados como cor e como imagem antes
do uso. Tema livre significaria aceitar código no pipeline de renderização de instalações que o
projeto não audita.

Os metadados do PDF gerado são definidos explicitamente e nunca herdados, para não vazar caminho de
arquivo, nome de usuário do sistema ou versão de ferramenta interna. O PDF produzido tem SHA-256
registrado no manifesto de entrega.

---

## 7. Criptografia e gestão de chaves

### 7.1 O que é cifrado

| Dado | Estado |
|---|---|
| Arquivos de evidência | Cifrados por padrão, sempre |
| Renditions client_facing | **Texto claro** |
| Relatórios gerados | **Texto claro** |
| Backups | Cifrados por padrão |
| Segredos TOTP | Cifrados com a chave mestra |
| Banco de dados | **Texto claro** |

Renditions e relatórios gerados em texto claro é decisão consciente, não lacuna: o portal os serve
diretamente e nunca detém a identidade mestra (seção 3.1, ADR 0007), então cifrá-los contra ela os
tornaria irrecuperáveis pela própria superfície que precisa entregá-los. A redação de uma rendition
já é destrutiva antes de chegar a esse ponto (seção 5), e um relatório interno apenas duplica
conteúdo que o banco já guarda em claro. Ver a seção 13 e `docs/adr/0008`.

O banco em texto claro é uma decisão consciente e está declarada na seção 13. A cifragem de banco
com as soluções maduras exige CGO, o que elimina a compilação estática e a compilação cruzada que
sustentam a distribuição do projeto, e o LUKS já cobre o cenário de disco em repouso para quem o
adotar.

Como o LUKS é recomendação e não requisito, a cifragem de arquivos em nível de aplicação é a única
garantia de proteção em repouso que o PEART pode oferecer por conta própria. Por isso ela vem
ligada por padrão e desligá-la exige configuração explícita com aviso.

### 7.2 Hierarquia de chaves

Identidade mestra da instalação, gerada na primeira execução, gravada em arquivo com permissão 0600
pertencente ao usuário do serviço, ou carregada de caminho indicado por configuração. Nunca fica no
banco.

Uma identidade por engajamento, cuja chave privada é cifrada com a identidade mestra e guardada no
banco. Evidências, renditions e artefatos daquele engajamento são cifrados para essa identidade.

A separação por engajamento não é enfeite: ela viabiliza **destruição criptográfica** como mecanismo
de expurgo. Encerrado o período de retenção contratual, destruir a chave do engajamento torna o
material ilegível mesmo em backups antigos que a consultoria não controla mais, o que nenhuma
exclusão de linha consegue fazer.

Para a cifragem de arquivo, use uma construção de fluxo já revisada pela comunidade em vez de
encadear AES-GCM à mão, porque o particionamento correto de blocos grandes com nonce por bloco é
exatamente o ponto onde implementações caseiras falham. A biblioteca `age` cobre o caso de arquivo e
o de backup com a mesma dependência.

Rotação de chave está fora da v1 e essa ausência deve estar documentada no README, não implícita.

### 7.3 Regras operacionais

A chave mestra **não pode estar no mesmo backup que os dados**. Se estiver, a cifragem é teatro. O
comando de backup deve recusar-se a incluir o arquivo de chave.

Perder a chave mestra significa perder todas as evidências, sem recuperação. O sistema oferece um
comando explícito de exportação da chave, com aviso claro, e o primeiro boot instrui o operador a
guardá-la em local separado.

Chaves e segredos nunca aparecem em log, em mensagem de erro, em resposta de API ou em despejo de
configuração. O comando que imprime a configuração corrente deve mascarar todo valor sensível.

---

## 8. Backup e restore

O backup produz um artefato único contendo o dump consistente do banco, o diretório de evidências,
o diretório de renditions e um manifesto com versão de schema, versão do PEART, data e inventário
com hash de cada arquivo. Tudo cifrado.

No SQLite, o dump consistente usa `VACUUM INTO` ou a API de backup. Copiar o arquivo em uso é
proibido e produz corrupção silenciosa sob WAL.

O restore é separado para banco e para arquivos, conforme requisito. Restaurar apenas o banco não
pode quebrar o sistema: evidência cujo arquivo esteja ausente é exibida como marcador visual
explícito de mídia faltante, tanto na interface quanto no relatório gerado, e nunca como erro.

O restore verifica o manifesto e recusa combinação incompatível de versão de schema em vez de
tentar adivinhar. Um comando de verificação de integridade lista evidências cujo arquivo sumiu ou
cujo hash não confere.

Backup não testado é backup inexistente: o CI executa um ciclo completo de backup e restore contra
diretório temporário a cada release.

---

## 9. Integridade e trilha de auditoria

Revisões de achado são **imutáveis**. Publicar cria uma revisão nova; nunca altera uma existente. O
que o cliente vê é sempre a última revisão publicada, e a lista de campos alterados entre revisões é
calculada, não digitada.

Cada geração de relatório registra um manifesto de entrega: perfil usado, revisões incluídas, data,
responsável e SHA-256 do arquivo produzido. É o que responde, seis meses depois, se um PDF
apresentado em disputa é mesmo o que foi entregue.

A trilha de auditoria é uma tabela **apenas de inserção**, sem update e sem delete pela aplicação,
e é distinta das revisões de achado.

**A regra do que se audita é generativa, não uma lista a decorar.** Registra-se todo evento que se
enquadre em uma destas quatro categorias:

1. muda uma fronteira de autorização (quem existe, quem é o quê, quem alcança o quê);
2. muda o que o cliente enxerga;
3. toca material criptográfico;
4. tira dado do sistema.

Uma lista fechada envelhece: ela é escrita quando o sistema tem certas funcionalidades e ninguém se
lembra de estendê-la quando aparecem outras. Funcionalidade nova que se enquadre em qualquer uma
das quatro categorias já nasce auditada, sem depender de alguém lembrar de editar este parágrafo.

Aplicando a regra ao sistema como ele está hoje, o mínimo é: autenticação bem sucedida e
malsucedida; bloqueio de conta; criação, alteração e desativação de conta; reset de segundo fator e
emissão de link de inscrição ou de redefinição de senha; troca de senha; alteração do vínculo de
pentester com engajamento; publicação de achado; liberação e retirada de relatório no portal, com a
retirada em cascata nomeando o documento que a causou; importação de assinatura externa; geração de
relatório bem ou malsucedida, a falha com a mesma razão que fica no registro do relatório; download de
relatório; liberação forçada de trava de edição; acesso do cliente a engajamento e a
achado; expurgo; exportação de chave; e alteração de configuração.

Note que criação de conta e alteração de vínculo com engajamento pertencem à primeira categoria
tanto quanto a publicação pertence à segunda: as três mudam quem pode ver o quê.

A trilha registra identificadores e nunca valores de conteúdo. Um registro de auditoria que copie o
texto do achado transforma a tabela de auditoria em uma segunda cópia não cifrada do ativo mais
sensível do sistema.

---

## 10. Retenção e expurgo

Consultoria tem obrigação contratual de destruir dado de cliente ao fim do período de retenção, e o
PEART precisa oferecer o mecanismo em vez de deixar isso para `rm -rf`.

O comando de expurgo de engajamento remove achados, revisões, coberturas, retestes, evidências,
renditions e manifestos, destrói a chave do engajamento e grava um registro de auditoria do próprio
expurgo, que é a única coisa que sobrevive. Exige confirmação explícita e não é reversível.

A política de retenção por engajamento é registrada como dado (prazo e responsável), e o painel
interno mostra o indicador visual de prazo vencido, sem bloquear nada, conforme decidido.

---

## 11. Padrões de instalação segura

Sem credencial padrão e sem conta de demonstração habilitada. Criação obrigatória do administrador
no primeiro acesso, antes de qualquer outra rota ser servida.

O serviço se recusa a subir em HTTP sem uma flag explícita de aceitação de risco, para o caso
legítimo de operar atrás de proxy reverso que termina TLS. Com TLS, envia HSTS.

Cabeçalhos de segurança em ambas as superfícies: CSP sem `unsafe-inline` e sem `unsafe-eval`,
`object-src 'none'`, `base-uri 'none'`, `frame-ancestors 'none'`, `form-action 'self'`,
`X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer` e `Permissions-Policy` restritiva.

A proibição de `unsafe-inline` é uma restrição de arquitetura de front-end, não uma configuração:
nenhum manipulador de evento inline, nenhum `<script>` embutido, nenhum estilo inline gerado a
partir de dado. Vale registrar isso também no `CLAUDE.md`, porque é a regra mais facilmente violada
por conveniência.

Limitação de taxa nas rotas de autenticação e nas rotas caras, com destaque para a geração de
relatório, que é a operação mais custosa do sistema e um alvo natural de exaustão de recursos.

---

## 12. Cadeia de suprimentos e build

`govulncheck` no CI, bloqueando o merge. Atualização automatizada de dependências com revisão
humana. Dependências mínimas: cada uma nova exige justificativa no PR, porque em um produto de
segurança a superfície de dependência é superfície de ataque.

SBOM gerado no build e publicado junto do release. Releases assinados e binários com `-trimpath`
para não vazar caminhos da máquina de build. Imagens base fixadas por digest, não por tag.

As dependências Python do sidecar são fixadas por versão e hash. A lição da CVE-2025-68616 é
específica: uma correção de segurança upstream que não chega à instalação é uma correção que não
existe, então a versão mínima é verificada em tempo de execução e não apenas declarada.

Como o projeto é aberto a contribuição, toda alteração passa por revisão humana, e
alterações em código de autenticação, autorização, upload, cifragem ou renderização exigem revisão
com atenção redobrada e teste que demonstre a propriedade de segurança preservada.

---

## 13. O que o PEART não protege

Esta seção existe porque promessa vaga de "dados protegidos em repouso" é pior do que uma limitação
declarada, e porque a comunidade de um projeto de segurança open source verifica.

**O banco de dados fica em texto claro.** Títulos, descrições técnicas, passo a passo de exploração
e notas internas são legíveis para quem tiver acesso ao arquivo `peart.db`. Cifrar isso exige LUKS
no host, que é recomendado e opcional.

**Renditions client-facing e relatórios gerados também ficam em texto claro em repouso**, pela mesma
razão e com a mesma mitigação do banco: o portal os serve diretamente e nunca detém a identidade
mestra (ADR 0007), então cifrá-los contra ela os tornaria irrecuperáveis pela própria superfície que
precisa entregá-los, não mais seguros. LUKS no host é o controle, o mesmo já recomendado para o
banco. A rendition já chega redigida de forma destrutiva antes disso (seção 5); o relatório gerado
apenas duplica em disco conteúdo que o banco já guarda em claro.

**O PEART não se defende do operador do host.** Quem tem root na máquina lê a chave mestra, lê a
memória do processo e derrota todos os controles de cifragem.

**O PEART não se defende do administrador da instalação.** Ele vê tudo, por design. A trilha de
auditoria registra, mas não impede.

**O PEART não se defende do pentester malicioso** além do escopo por engajamento e da auditoria.
Quem tem acesso legítimo a um engajamento pode exfiltrar o conteúdo dele.

**Não há proteção contra ataque volumétrico de negação de serviço.** A limitação de taxa embutida
cobre abuso pontual; proteção real é responsabilidade do proxy reverso e da infraestrutura.

**O relatório entregue sai do controle do sistema.** Marca d'água e hash ajudam a rastrear, não a
impedir redistribuição.

**Hardening do sistema operacional, TLS, firewall e segmentação de rede são responsabilidade do
operador.** O projeto fornece unit do systemd e Compose com padrões razoáveis, não um sistema
endurecido.

---

## 14. Divulgação de vulnerabilidades

Canal de contato, prazo de primeira resposta e postura sobre emissão de CVE ficam no `SECURITY.md`
da raiz do repositório. Relatos não são discutidos em issue pública antes da correção.

Uma ferramenta de pentest open source vai receber relatos, e a forma como o projeto responde ao
primeiro deles define a reputação dele por anos. Responder rápido, corrigir, creditar quem relatou
e publicar o aviso é a única postura defensável.

---

## 15. Checklist de revisão

Aplicável a todo PR e a toda alteração feita por agente de codificação.

- [ ] Nenhuma query montada por concatenação ou formatação de string, inclusive ordenação
- [ ] Toda função de acesso a dado de engajamento recebe escopo explícito
- [ ] Toda rota nova declara sua autorização e o teste de negação por padrão existe
- [ ] Nenhum conteúdo de usuário escapado na entrada
- [ ] Todo novo contexto de saída consta na tabela da seção 4.2 e tem teste com o arquivo de payloads
- [ ] Nenhum HTML construído por concatenação; nenhum estilo ou script inline
- [ ] Upload novo passa por magic bytes, allowlist, limite de dimensão e reencode
- [ ] Nenhum caminho de arquivo derivado de dado do usuário
- [ ] Nenhum log com valor de campo de conteúdo, chave, token ou senha
- [ ] Erro retornado ao usuário não revela caminho, versão nem detalhe interno
- [ ] Nenhuma referência externa possível no HTML entregue ao renderizador
- [ ] Dependência nova justificada no PR e verificada por `govulncheck`
- [ ] Comportamento novo que contrarie este documento acompanhado do ADR que o altera

`docs/security-verification.md` rastreia cada propriedade normativa deste documento ao teste que a
impõe, ou declara honestamente onde não há um. Ao adicionar um requisito aqui com um "deve" novo,
adicione a linha correspondente lá — com o teste real ou com "pendente".

---

## Referências

- [CVE-2025-68616, bypass de proteção SSRF no WeasyPrint via redirecionamento](https://github.com/advisories/GHSA-983w-rhvv-gwmv)
- [Aviso de segurança do projeto WeasyPrint](https://github.com/Kozea/WeasyPrint/security/advisories/GHSA-983w-rhvv-gwmv)
- [WeasyPrint, primeiros passos e dependências](https://doc.courtbouillon.org/weasyprint/stable/first_steps.html)
