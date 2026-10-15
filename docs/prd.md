# PEART — Pentest Execution And Reporting Tool

## PRD v1: módulo de relatório e portal do cliente

Documento de produto. Descreve o que o sistema faz, para quem e sob quais regras, com critérios de
aceite verificáveis. **Não** descreve escolha de tecnologia, que fica registrada em ADRs, nem
detalhe de implementação de segurança, que fica em `docs/security.md`, documento normativo cujos
requisitos são vinculantes para tudo o que está aqui.

Versão desta PRD: 1.0. Substitui os rascunhos anteriores da seção de relatório.

---

## 1. Produto

### 1.1 Problema

Consultorias de segurança produzem relatórios de pentest em processador de texto. O conteúdo vive
em arquivos soltos, evidências ficam em pastas paralelas, achados equivalentes são reescritos do
zero a cada engajamento, retestes são registrados em planilha, e a versão do documento que o cliente
recebeu se perde. O custo aparece em três lugares: horas gastas em formatação em vez de análise,
inconsistência entre relatórios da mesma equipe, e incapacidade de responder com precisão o que foi
entregue e quando.

### 1.2 Proposta

O PEART separa conteúdo de apresentação. O pentester registra achados, evidências e cobertura de
teste em dados estruturados; o documento é gerado a partir de um perfil que decide o que entra e em
que formato. O mesmo conjunto de achados produz o relatório executivo, o relatório técnico
completo, a matriz em planilha e o relatório de reteste, sem nenhuma duplicação de texto.

O cliente acessa um portal somente leitura e acompanha os achados publicados sem esperar pelo PDF.

### 1.3 Objetivos da v1

Eliminar o processador de texto do fluxo de produção do relatório. Tornar o reteste um dado, não
uma planilha. Garantir que o que foi entregue ao cliente seja reconstituível a qualquer momento.
Reduzir o tempo de produção do segundo relatório de um mesmo tipo de achado a quase zero.

### 1.4 Não-objetivos da v1

Gestão de projeto, controle de horas, integração com scanners, importação de resultados de
ferramentas, edição colaborativa simultânea, geração de conteúdo por IA, aplicativo móvel próprio,
tema white-label e multi-organização. Cada um deles é uma funcionalidade que parece pequena aqui e
consome um ciclo inteiro.

### 1.5 Contexto de distribuição

Projeto open source sob AGPL-3.0-only (catálogos em CC-BY-SA-4.0, crosswalks em CC-BY-4.0),
publicado no GitHub, instalado
e operado pela própria
consultoria. Uma instalação atende uma consultoria (monotenant). Docker Compose é o caminho de
instalação primário e documentado, com unit do systemd como alternativa suportada.

---

## 2. Usuários e papéis

| Papel | Superfície | Capacidades |
|---|---|---|
| Administrador | Interna | Tudo o que o pentester faz, mais gestão de usuários, clientes, frameworks, perfis, backup e expurgo |
| Pentester | Interna | Achados, evidências, cobertura, retestes, cadeias, geração de relatório nos engajamentos aos quais está vinculado |
| Usuário cliente | Portal | Leitura dos engajamentos do próprio Cliente: achados publicados, retestes e relatórios |

Segundo fator TOTP é obrigatório para papéis internos e opcional para usuário cliente.

Papéis mais granulares (revisor, gerente, somente leitura interno) ficam fora da v1. Dois papéis
internos cobrem a operação de uma equipe pequena, e granularidade prematura produz matriz de
permissão que ninguém entende.

---

## 3. Entidades

**Cliente.** Organização contratante. Agrupa engajamentos e é a unidade de escopo das contas de
portal. Guarda razão social, nome de exibição, contatos autorizadores e logotipo opcional.

**Engajamento.** Unidade que agrupa um teste completo: Cliente, código, período de execução,
responsável técnico, janela de teste, IPs de origem do teste, fuso horário, idioma do relatório e
política de retenção. Agrupa um ou mais Ativos e adota um ou mais Frameworks.

**Ativo.** Alvo dentro do Engajamento, com tipo, escopo específico e tipo de teste (Gray Box, Black
Box, White Box). Tipos: Aplicação Web, API, Aplicativo Mobile, Rede/Infraestrutura, Cloud, Aplicação
Desktop, Dispositivo IoT, Outro. Lista fechada, com "Outro" acompanhado de descrição livre. O tipo
de Ativo não restringe quais Frameworks podem ser vinculados; serve para sugestão e agrupamento.

**Framework.** Catálogo de metodologia, global à instalação. A instalação traz ao menos um framework
semente pronto para uso. Frameworks são importáveis e exportáveis como arquivo versionável, o que
os torna revisáveis em repositório e contribuíveis pela comunidade.

**Caso de Teste.** Item do catálogo de um Framework, com identificador estável e categoria. Pertence
a exatamente um Framework.

**Cobertura de Teste.** Liga um Ativo a um Caso de Teste com status: testado sem achado, testado com
achado, não testado com motivo, ou não aplicável com motivo.

**Achado.** Unidade central. Pertence a um Ativo. Possui classe, severidade, disposição, estado de
verificação derivado dos retestes, estado de publicação e o conjunto de campos de conteúdo da
seção 4.

**Revisão de Achado.** Fotografia imutável dos campos client_facing de um Achado em um momento de
publicação. Numerada sequencialmente, com autor, data e nota opcional.

**Reteste.** Tentativa de verificação de correção associada a um Achado: data, resultado, evidência,
responsável e observação.

**Evidência.** Mídia vinculada a um Achado ou a um Reteste, com tipo, tamanho, hash, legenda e
anotações. Possui uma versão original interna e uma rendition client_facing gerada na publicação.

**Cadeia de Ataque.** Relaciona dois ou mais Achados do mesmo Engajamento, em ordem, com resumo
curto e narrativa técnica, e severidade resultante autorada pelo pentester.

**Item de Biblioteca.** Modelo reutilizável de achado, com os mesmos campos de conteúdo, usado como
ponto de partida ao criar um Achado novo.

**Técnica.** Procedimento de teste do plano de execução, com identificador externo estável, título,
a que se aplica, palavras-chave de busca, mapeamentos para vocabulários (WSTG, ASVS, APISEC, CWE) e
referências. A espinha é igual entre idiomas; os campos narrativos variam por idioma.

**Metodologia.** Sequência ordenada de Passos, cada um executando um conjunto de Técnicas em ordem
própria. Um Engajamento adota no máximo uma Metodologia, ao contrário de Framework, onde vários
checklists convivem.

**Cobertura de Execução.** Liga Ativo, Passo de metodologia e Técnica com o mesmo vocabulário de
status da Cobertura de Teste. É o irmão da cobertura de checklist para o plano de execução.

**Vínculo de Técnica ao Achado.** Lista ordenada e mutável de Técnicas que o Achado cobre, com a
primeira como primária. Vincular e desvincular nunca alteram o conteúdo do Achado.

**Perfil de Relatório.** Configuração reutilizável do que entra no documento gerado e de como.

**Relatório Gerado.** Artefato produzido, com perfil usado, revisões incluídas, formato, data,
responsável e hash do arquivo.

**Registro de Auditoria.** Trilha apenas de inserção de eventos de acesso e de operação relevante.

**Notificação.** Fila apenas de inserção, escrita na mesma transação do evento que anuncia
(publicação de achado, relatório pronto), com identificador e classificação, nunca conteúdo. Os
consumidores (entrega por e-mail, reentrega) não existem na v1.

---

## 4. Achado: campos, classe e severidade

### 4.1 Classe e severidade

São eixos distintos. `classe` responde "que tipo de coisa é isto" e `severidade` responde "quanto
importa".

Classes: **vulnerabilidade**, **observação** e **defeito de qualidade**. Severidades: **Crítica**,
**Alta**, **Média**, **Baixa** e **Informativa**.

O rascunho anterior tratava "Informativo/Bug" como um valor de severidade, o que confundia os dois
eixos: um defeito funcional sem impacto de segurança não é uma severidade baixa, é outra categoria
de achado. A separação também resolve a regra de CVSS de forma mais limpa.

Vetor e pontuação CVSS são oferecidos apenas quando `classe = vulnerabilidade`. Nos demais casos o
campo é estruturalmente ausente, não opcional em branco. CVSS é documental: ele nunca sobrescreve a
severidade automaticamente, e a severidade é a única fonte de verdade para ordenação, cor e matriz.
Exceção única: na tela de novo achado, antes de o pentester escolher uma severidade, completar o
vetor CVSS preenche a severidade como sugestão inicial (a escala qualitativa oficial do CVSS v3.1);
a partir do primeiro ajuste manual, essa sugestão para de agir pelo resto da criação. Um achado já
existente nunca tem sua severidade já definida tocada por uma mudança no CVSS.

**Severidade ajustada.** Campo opcional com justificativa obrigatória quando preenchido, para
registrar renegociação com o cliente por controle compensatório ou contexto de exposição. Quando
existe, o relatório exibe severidade original e ajustada lado a lado com o motivo. Registra também
quem ajustou e quando.

### 4.2 Campos e visibilidade

| Campo | Obrigatoriedade | Destino |
|---|---|---|
| Identificador, título, classe, severidade, Ativo vinculado | Obrigatório | client_facing |
| Severidade ajustada e justificativa | Opcional | client_facing |
| Visão executiva | Obrigatório | client_facing |
| Descrição técnica e evidências | Obrigatório | client_facing |
| Riscos ao negócio | Opcional | client_facing |
| Recomendação de correção | Obrigatório | client_facing |
| Prazo de correção acordado | Opcional | client_facing |
| Sustentação e defesa do achado | Opcional | client_facing, tom neutro |
| Resumo de impacto potencial de aprofundamento | Opcional | client_facing |
| Vetor e pontuação CVSS | Opcional, só para classe vulnerabilidade | client_facing |
| Referências | Opcional | client_facing |
| Mapeamento CWE e OWASP | Opcional | client_facing |
| Nota de cadeia de ataque | Condicional ao achado participar de uma | client_facing |
| Reteste(s) | Condicional a existir ao menos um | client_facing |
| Disposição e justificativa | Opcional | client_facing |
| Passo a passo de exploração e escalonamento | Interno | internal_only |
| Checklist de reprodução e pendências de validação | Interno | internal_only |
| Caso de Teste de origem | Interno | internal_only, agregável em anexo de cobertura |
| Rascunhos de objeção em tom bruto | Interno | internal_only |
| Anotações de preparação para apresentação | Interno | internal_only |

Campo `internal_only` nunca é carregado pela superfície do portal, conforme `docs/security.md`,
seção 3.4. A filtragem é de camada de dados, não de apresentação.

### 4.3 Identificador

Cada Engajamento recebe um código no formato `<ANO>-<SEQ>`, por exemplo `2026-014`. Cada Achado
recebe um identificador `<CÓDIGO DO ENGAJAMENTO>-<SEQ>`, por exemplo `2026-014-07`.

O identificador é atribuído na criação e é **imutável para sempre**, inclusive entre versões do
relatório, entre reordenações da matriz e após exclusão de achados vizinhos. É a referência usada
em e-mail, reunião e disputa contratual, e renumerar quebra a comunicação com o cliente.

### 4.4 Formato do conteúdo

Todos os campos de texto aceitam um subconjunto restrito de Markdown, definido em
`docs/security.md`, seção 4.3. Payloads gravados como conteúdo aparecem íntegros como texto visível
em todos os formatos de saída, nunca executados e nunca removidos.

---

## 5. Ciclo de vida do Achado

### 5.1 Estados de publicação

Um Achado está em um de três estados: **rascunho**, nunca publicado e invisível ao cliente;
**publicado**, sem alterações pendentes; **publicado com edição em andamento**, quando existem
alterações no rascunho de trabalho ainda não promovidas.

O cliente sempre vê a última revisão publicada. Editar um achado publicado nunca altera o que o
cliente enxerga. No estado de edição em andamento, o portal exibe um indicador de que o achado está
sendo revisado, sem nome de quem edita e sem detalhe do que muda.

A publicação é ação explícita. Ela valida o achado, cria uma revisão nova e atualiza o ponteiro de
revisão publicada.

### 5.2 Revisões

Cada publicação cria uma revisão imutável com os campos client_facing, numerada, com autor, data e
nota opcional. A lista de campos alterados entre a revisão anterior e a nova é **calculada**, nunca
digitada.

O rascunho anterior previa um "histórico de alterações" com resumo textual escrito pelo pentester.
Esse campo foi eliminado: resumo digitado à mão degrada para "ajustes" em poucas semanas de uso sob
prazo, e o diff calculado é mais confiável, custa menos ao usuário e é auditável de verdade.

Após a publicação de uma edição, a interface interna exibe temporariamente a lista de campos
alterados, até ser dispensada pelo usuário ou até a próxima publicação.

O modelo de revisões sustenta, sem trabalho adicional, três capacidades: reconstituição do que foi
entregue em qualquer data, comparação entre versões do relatório, e relatório de reteste como um
simples perfil que filtra achados com reteste e exibe estado anterior e atual.

### 5.3 Edição concorrente

Trava por primeiro editor. Enquanto um pentester edita, os demais veem o achado com indicação de
quem está editando e não podem alterá-lo. A trava expira por inatividade após um período
configurável, e um administrador pode liberá-la à força, com registro em auditoria. Sem expiração,
um navegador fechado bloqueia o achado indefinidamente.

### 5.4 Validação na publicação

Publicar exige que os campos obrigatórios estejam preenchidos e coerentes. Um achado não pode ser
levado a um estado inválido pela edição: enquanto o rascunho estiver incompleto, a publicação é
recusada com indicação do que falta, e a revisão anterior permanece intacta e visível ao cliente.

**Critérios de aceite**

- Editar um achado publicado não altera nada do que o portal exibe até a publicação.
- Publicar com campo obrigatório vazio é recusado e não cria revisão.
- Duas publicações seguidas sem alteração de conteúdo não criam duas revisões.
- A lista de campos alterados corresponde exatamente ao diff entre as duas últimas revisões.
- Revisão publicada nunca é alterada nem excluída por operação de aplicação.
- Trava expirada é liberada automaticamente e o evento consta na auditoria.

---

## 6. Verificação, disposição e reteste

### 6.1 Dois eixos

`estado_de_verificacao` é **derivado** do reteste mais recente e não é editável diretamente:

| Situação | Estado |
|---|---|
| Nenhum reteste | Aberto |
| Último reteste efetivo | Corrigido |
| Último reteste parcialmente efetivo | Parcialmente corrigido |
| Último reteste não efetivo, sem reteste efetivo anterior | Aberto |
| Último reteste não efetivo, com reteste efetivo anterior | Reaberto |

`disposicao` é **declarada** e independente: nenhuma, aceito pelo risco, falso positivo, ou fora de
escopo. Cada valor diferente de "nenhuma" exige justificativa, autor e data.

O rascunho anterior misturava os dois, tratando "aceito pelo risco" como resultado de reteste.
Aceitação de risco é decisão de gestão, não resultado de verificação técnica, e "falso positivo",
que acontece em engajamento real, não tinha para onde ir.

A matriz mestra exibe a combinação dos dois eixos. Um achado aceito pelo risco que depois seja
corrigido por acaso deixa de ser um caso ambíguo.

### 6.2 Reteste

Múltiplos ciclos por achado, sem limite e sem escalonamento automático na v1. Cada ciclo registra
data, resultado, evidência, responsável e observação.

O resultado consolidado dos ciclos vira, quando a consultoria quiser, um **resumo de reteste**:
documento próprio, em PDF, descrito na seção 12.4.

O painel interno exibe a contagem de ciclos e um indicador visual de prazo de correção vencido,
quando o prazo acordado existe e o estado de verificação não é "corrigido". É sinal visual, não
bloqueio.

Escalonamento automático após N tentativas exige um modelo de notificação e de responsáveis que não
existe na v1, e sem ele viraria ruído. Se o uso real mostrar que faz falta, a regra entra depois com
o N já calibrado pela prática.

**Critérios de aceite**

- O estado de verificação nunca é editável diretamente por nenhuma interface, incluindo a API.
- Registrar um reteste recalcula o estado imediatamente.
- Excluir o reteste mais recente recalcula o estado a partir do anterior.
- Disposição e estado de verificação são independentes e podem coexistir em qualquer combinação.
- O indicador de prazo vencido aparece apenas na superfície interna.

---

## 7. Frameworks e cobertura de teste

### 7.1 Catálogo

Frameworks e seus Casos de Teste são globais à instalação. A instalação traz ao menos um framework
semente utilizável imediatamente, e o formato de importação e exportação é um arquivo estruturado
versionável, o que permite editar o catálogo em repositório, revisar em PR e contribuir com
frameworks novos.

O documento de formato de cadastro de Framework é artefato separado.

### 7.2 Preenchimento em escala

Um framework abrangente tem na ordem de uma centena de casos, e um engajamento com cinco ativos
produz centenas de linhas de cobertura. Preenchimento item a item não acontece na prática: a tela é
ignorada e o anexo de cobertura sai vazio ou incorreto.

Portanto a cobertura precisa de status inicial padrão configurável, **ações em massa por categoria**
do framework, e motivo de não aplicabilidade definível no nível da categoria com herança para os
itens, sobrescrevível item a item.

### 7.3 Anexo de cobertura no relatório

A tabela completa é interna. A versão client_facing agrega **por categoria** por padrão, com
detalhamento item a item disponível como opção do Perfil de Relatório. Cem linhas de checklist não
são lidas; a agregação por categoria comunica rigor sem afogar o leitor.

Quando mais de um Framework está em uso no mesmo Engajamento, a agregação é por Framework e depois
por categoria.

**Critérios de aceite**

- Marcar uma categoria inteira como testada sem achado atualiza todos os itens não sobrescritos.
- Sobrescrever um item individual sobrevive a uma ação em massa posterior na categoria.
- O anexo client_facing nunca expõe o Caso de Teste de origem de um achado individual.

---

### 7.4 Plano de execução: metodologia e técnicas

Cobertura de Framework responde "o checklist foi percorrido". Plano de execução responde "o que foi
efetivamente executado, em que ordem e com qual procedimento". São estruturas paralelas, e coexistem
de propósito: a primeira é o vocabulário que o cliente reconhece (WSTG, ASVS), a segunda é como o
trabalho acontece.

Uma Metodologia ordena Passos, e cada Passo executa Técnicas. O Engajamento adota uma Metodologia, e
a Cobertura de Execução é registrada por (Ativo, Passo, Técnica), com o mesmo vocabulário de status
da cobertura de checklist. Um Achado nasce de uma Técnica ou é vinculado a ela depois, e pode cobrir
várias: a lista é ordenada, e a primeira é a primária.

Vincular um Achado a uma Técnica acende a célula de cobertura correspondente como testada com
achado. Desvincular reverte para testada sem achado apenas quando some o último Achado daquela
célula, e nunca sobrescreve um "não testado" ou "não aplicável" que tenha motivo declarado.

**Critérios de aceite**

- Vincular e desvincular Técnica não altera nenhum campo de conteúdo do Achado.
- A contagem de achados por Técnica conta o Achado uma vez, mesmo com mais de um vínculo.
- Desvincular a Técnica primária promove a seguinte, sem mover conteúdo.

---

### 7.5 Mapeamento de compliance derivado do CWE

O achado não recebe controle de compliance digitado à mão. Ele recebe **mapeamentos** (CWE, OWASP e
outros vocabulários), que vêm por união entre o que o achado declara e o que as técnicas vinculadas a
ele trazem, com **exclusão explícita** do que não se aplica àquele achado. A união é calculada no
servidor, e é a mesma montagem que a publicação usa, para que a tela e o documento nunca discordem.

A partir dos CWE do achado, o sistema **deriva** controles de framework de compliance por crosswalk
curado e versionado, embutido no binário:

- **NIST SP 800-53 rev. 5**, com relação (mitiga, apoia), confiança (alta, condicional) e a condição
  quando houver.
- **Nexo de privacidade LGPD e GDPR**, em dois artefatos separados: o crosswalk de CWE para nexo,
  agnóstico de lei, e a tabela de nexo para artigo, uma por lei. Separados porque um muda sem o outro.

Quando dois CWE do mesmo achado apontam para o mesmo controle por caminhos diferentes, vence o
**vínculo mais forte** (confiança primeiro, depois relação). CWE sem entrada no crosswalk não
contribui nada, e isso é cobertura em branco declarada, não erro nem palpite.

Um especialista pode **corrigir a derivação** por sobreposição por achado: acrescentar, refinar ou
remover um controle, sempre nomeando o framework. O mecanismo é genérico por desenho: um framework
novo é dado novo, não código novo.

O documento gerado congela os controles que citou, com o framework, a relação, a confiança e a
proveniência citável de cada um, porque o crosswalk evolui e o que foi entregue ao cliente não.

**Critérios de aceite**

- A união de mapeamentos exibida na tela e a usada na publicação vêm da mesma montagem no servidor.
- Exclusão explícita de um mapeamento herdado impede que ele reapareça no documento publicado.
- Um CWE ausente do crosswalk produz ausência de controle, e não controle inventado.
- O relatório gerado cita o controle com a proveniência da versão de crosswalk que o produziu.

---

## 8. Cadeia de ataque

Relaciona dois ou mais Achados do mesmo Engajamento, com **ordem explícita**. Carrega dois campos de
conteúdo: um resumo curto, com a lista ordenada dos achados envolvidos e a severidade resultante, e
uma narrativa técnica completa do fluxo.

A severidade resultante é **autorada pelo pentester**, não derivada dos achados componentes.
Encadeamento produz com frequência severidade maior que a de qualquer parte isolada, e isso é
julgamento técnico.

A cadeia não duplica a descrição dos achados: referencia identificadores.

---

## 9. Biblioteca de achados

Modelos reutilizáveis com os mesmos campos de conteúdo de um Achado, pesquisáveis por título, texto
e mapeamento CWE/OWASP.

**Regra que define se a biblioteca ajuda ou destrói:** ao usar um item, os campos são **copiados**
para o Achado, nunca referenciados. Referência viva faria com que corrigir um texto na biblioteca
alterasse retroativamente relatórios já entregues, o que é inaceitável.

O Achado guarda a origem e a versão do modelo apenas para estatística e para oferecer atualização
opcional, jamais automática.

**Critérios de aceite**

- Alterar um item de biblioteca não altera nenhum achado existente, publicado ou não.
- Criar achado a partir de modelo preenche os campos e permite edição livre imediata.

---

## 10. Perfil de Relatório

Configuração reutilizável entre engajamentos que resolve a flexibilidade sem duplicar dado. Define:

- seções do documento ativas (seção 11);
- subseções de achado ativas, globalmente, com exceção pontual por achado;
- modo de exibição da cadeia de ataque: `resumo` ou `completo`. Se a cadeia não for seção ativa,
  nenhum dos modos aparece;
- nível de detalhe do anexo de cobertura: por categoria ou item a item;
- formato de saída;
- idioma do relatório, herdado do Engajamento e sobrescrevível;
- marca d'água e marcação de confidencialidade;
- nome e identificador do perfil.

A exceção pontual por achado é uma sobreposição escassa que registra, para um perfil e um achado,
qual campo tem visibilidade diferente do padrão. A resolução é: padrão do perfil, sobrescrito pela
exceção quando existir. Não é um motor de regras, e generalizar isso seria complexidade sem demanda.

O tema visual é único e fixo, com logotipo, cores de marca e texto de rodapé parametrizáveis. Tema
livre por perfil significaria aceitar código de terceiros no pipeline de renderização de instalações
que o projeto não audita, conforme `docs/security.md`, seção 6.3.

Perfis pré-configurados que acompanham a instalação: executivo, técnico completo, e reteste.

---

## 11. Estrutura do documento

**Obrigatórias.** Capa e identificação do engajamento, incluindo lista de Ativos e de Frameworks
adotados quando houver mais de um, janela de teste e IPs de origem; escopo e metodologia; matriz
mestra de achados; bloco de achados detalhados; conclusão e próximos passos.

**Internas ao time.** Anotações de preparação para apresentação, rascunhos de objeção em tom bruto,
tabela de cobertura completa e trilha de revisões.

**Opcionais.** Cadeias de ataque, recomendações estratégicas, matriz de remediação com prazos,
anexo de cobertura client_facing, anexos técnicos, glossário, riscos residuais.

Com múltiplos Ativos, a matriz mestra e o bloco de achados permitem agrupamento por Ativo. Com Ativo
único, o agrupamento é suprimido para não criar hierarquia visual desnecessária, e o seletor de
Ativo não aparece em nenhuma tela: o vínculo é preenchido automaticamente.

Escopo e metodologia são texto livre na v1. Janela de teste, IPs de origem e contatos autorizadores
são dados estruturados, porque aparecem na capa de todo relatório e são justamente os que viram
disputa.

---

## 12. Modos de saída

### 12.1 Relatório final

Exportação em PDF e em Markdown a partir de um Perfil. A geração produz um registro de Relatório
Gerado com perfil, revisões incluídas, formato, data, responsável e SHA-256 do arquivo.

**Gerar não é entregar.** O documento gerado só chega ao cliente depois de liberado; até lá ele
existe apenas na superfície interna. A seção 12.4 descreve esse ciclo.

A pilha de renderização e seus requisitos de isolamento estão em ADR e em `docs/security.md`,
seção 6.

### 12.2 Matriz em planilha

Exportação da matriz de achados em XLSX, com as mesmas regras de visibilidade do Perfil. Conteúdo
escrito como texto explícito, com neutralização de injeção de fórmula conforme `docs/security.md`,
seção 4.2.

### 12.3 Kit de conteúdo para montagem manual

Exportação dos textos e evidências organizados por Achado, e por Ativo quando houver mais de um,
para colar em processador de texto sem impor estrutura de documento. Herda os filtros de
obrigatoriedade e destino do Perfil.

### 12.4 Tipo de documento, liberação e assinatura

**Tipo e formato são coisas separadas** (ADR 0018). `format` é a codificação (`pdf`, `markdown`,
`xlsx`, mais o `kit`, que é exceção registrada); `document_kind` é o tipo de documento, hoje `full` e
`retest_summary`. O resumo de reteste é um documento próprio, restrito a PDF, que congela na geração
a referência ao relatório completo liberado que ele resume, com identificador, formato, data e hash.
Sem relatório completo liberado, o resumo diz por escrito que não havia um.

**Liberar e retirar.** Um documento gerado fica interno até ser liberado, com data, responsável e
nota de liberação. Retirar desfaz a entrega. As duas operações são idempotentes: liberar o que já
está liberado, ou retirar o que não está, não faz nada e não registra nada. Retirar um documento
`full` retira, na mesma transação, todos os resumos de reteste liberados do mesmo engajamento, porque
os números do resumo passam a afirmar o que já não vale. Liberação e retirada são eventos de
auditoria, e cada retirada em cascata nomeia o documento que a causou.

**Assinatura externa é importada, nunca produzida aqui.** O PDF assinado por autoridade externa entra
como artefato próprio, com hash próprio, associado ao relatório gerado. O PEART guarda e entrega o
arquivo assinado; ele não verifica a validade jurídica da assinatura.

**Critérios de aceite**

- Todos os formatos derivam do mesmo modelo de documento resolvido pelo Perfil, sem reimplementar a
  lógica de filtragem.
- Nenhum formato de saída expõe campo `internal_only` quando o perfil é client_facing.
- Gerar duas vezes o mesmo perfil sobre as mesmas revisões produz conteúdo idêntico.
- O PDF gerado não contém metadados herdados do ambiente de build ou do sistema de arquivos.
- Liberar duas vezes o mesmo documento não muda data, responsável nem nota da primeira liberação.
- Retirar um documento completo retira os resumos de reteste liberados do engajamento, com um evento
  de auditoria por retirada.

---

## 13. Portal do cliente

Superfície separada, somente leitura, acessível pela internet. Uma conta de portal pertence a um
Cliente e alcança apenas os engajamentos daquele Cliente.

O portal exibe, por engajamento: dados de identificação, lista de achados publicados com filtro por
severidade, classe e estado, detalhe do achado com os campos client_facing, histórico de retestes,
cadeias de ataque quando habilitadas, e download dos documentos **liberados** (seção 12.4). Documento
gerado e não liberado não é listado nem baixável pelo portal, e a verificação é feita na listagem e
de novo no download, não só na listagem.

**O que o portal exibe é governado por um Perfil de Relatório designado no Engajamento.** Isso
reaproveita o conceito existente e dá à consultoria controle explícito sobre o que fica visível
online, em vez de criar uma segunda configuração paralela de visibilidade.

Achado em edição recebe indicador neutro de revisão em andamento, sem identificar quem edita e sem
detalhar o que muda.

Evidências no portal são exclusivamente as renditions client_facing, geradas na publicação, com
redação aplicada de forma destrutiva. O arquivo original nunca é servido pelo portal, e o processo
do portal não possui a chave de cifragem, conforme `docs/security.md`, seções 2.3 e 7.

**Critérios de aceite**

- Uma conta de portal não alcança engajamento de outro Cliente por nenhuma rota, incluindo acesso
  direto por identificador.
- Nenhum campo `internal_only` chega ao portal, nem mesmo em resposta de API não renderizada.
- Achado em rascunho nunca aparece no portal.
- Documento gerado e não liberado não aparece no portal, e o acesso direto ao identificador dele
  responde como inexistente.
- O portal não consegue executar escrita no banco.
- A rendition servida não contém o conteúdo original sob a tarja.
- Todo acesso do cliente a engajamento e a achado é registrado na auditoria.

---

## 14. Evidências

Vinculadas a um Achado ou a um Reteste. Cada uma registra tipo, tamanho, hash, legenda e ordem de
exibição.

**Anotação.** Retângulo, seta, texto e tarja de redação, guardados como dado estruturado sobre a
imagem original. A anotação é reeditável enquanto o achado não é publicado, e a rendition
client_facing é gerada na publicação com as marcações **rasterizadas de forma destrutiva**: a região
tarjada não existe no arquivo entregue.

Sobreposição em camada é proibida. Tarja removível em PDF ou HTML significa credencial entregue ao
cliente sob um retângulo preto, e esse é o tipo de incidente que encerra contrato.

O pipeline de ingestão, os tipos aceitos e a política de armazenamento estão em `docs/security.md`,
seção 5. Política de retenção, tamanho e hash são campos do modelo, conforme requisito.

**Critérios de aceite**

- A rendition entregue não permite recuperar o conteúdo sob a tarja por nenhum meio.
- A imagem original permanece disponível na superfície interna para reedição da anotação.
- Metadados de câmera e geolocalização não sobrevivem à ingestão.
- Evidência cujo arquivo esteja ausente é exibida como marcador de mídia faltante, na interface e no
  relatório, sem erro.

---

## 15. Backup, retenção e expurgo

Backup em comando único, produzindo artefato cifrado com dump consistente do banco, arquivos,
renditions e manifesto de versão. Restore separado para banco e para arquivos.

Restaurar apenas o banco não pode quebrar o sistema: evidências ausentes viram marcador visual. O
restore recusa combinação incompatível de versão de schema. Um comando de verificação lista
evidências cujo arquivo sumiu ou cujo hash não confere.

Cada Engajamento registra prazo de retenção e responsável. O expurgo remove todo o material do
engajamento e destrói a chave correspondente, deixando apenas o registro de auditoria do próprio
expurgo. Exige confirmação explícita e é irreversível.

Detalhes normativos em `docs/security.md`, seções 8 e 10.

**Critérios de aceite**

- Ciclo completo de backup e restore verificado automaticamente a cada release.
- Backup nunca inclui o arquivo de chave mestra.
- Após expurgo, nenhuma consulta retorna dado do engajamento e a auditoria registra a operação.

---

## 16. Internacionalização

Dois catálogos independentes.

**Interface.** Idioma padrão inglês. Catálogos por idioma em arquivos versionados no repositório,
para que a contribuição de um idioma novo seja um PR. Chave ausente em uma tradução usa o inglês e
gera registro, nunca exibe a chave crua.

**Rótulos do relatório.** Títulos de seção, cabeçalhos de tabela e legendas de severidade formam um
catálogo separado, cujo idioma é definido no Engajamento e sobrescrevível no Perfil. Uma consultoria
brasileira opera a interface em português e entrega relatório em inglês, e esses dois idiomas não
têm relação entre si.

O conteúdo autorado (títulos e textos de achado) nunca é traduzido pelo sistema.

**Critérios de aceite**

- Nenhuma string de interface embutida em código.
- Verificação de chaves faltantes executada no CI, como aviso e não como bloqueio.
- Trocar o idioma da interface não altera o idioma de nenhum relatório gerado.

---

## 17. API

A API é produto, não detalhe interno: o requisito é que terceiros construam interfaces próprias,
sejam elas móveis, desktop ou web.

Ela é versionada em caminho, especificada em OpenAPI, e a especificação é o contrato, escrita antes
da implementação. Erros seguem um formato único e estável. Listagens são paginadas e filtráveis.
Autenticação programática usa token em cabeçalho, nunca cookie.

**A interface web interna consome exclusivamente essa API.** Essa é a única garantia prática de que
a API é completa: se a interface oficial precisar de um atalho privado, terceiros ficarão sem ele.

O portal, por ser superfície separada e somente leitura, expõe um subconjunto restrito e distinto,
com contrato próprio em `api/openapi-portal.yaml`.

**Critérios de aceite**

- Nenhuma rota da interface interna fora do contrato publicado.
- A especificação é validada pelo portão (`make spec`, dentro de `make check`), que também compara as
  rotas registradas com o contrato e reprova quando divergem. A CI roda os mesmos alvos quando está
  ativa; o portão local é a autoridade enquanto ela não estiver.
- Toda rota declara autorização explicitamente e rota sem declaração impede a inicialização.

---

## 18. Requisitos transversais

**Segurança.** `docs/security.md` é normativo e vinculante. Validação em front e em backend, com o
backend como autoridade. Quando houver conflito entre desempenho e segurança, a decisão não é tomada
no código: o trade-off é apresentado e decidido antes.

**Desempenho.** Metas iniciais, a calibrar com uso real: listagem de achados responde em menos de
300 ms com 5.000 achados na base; geração de PDF de um engajamento com 100 achados e 200 evidências
conclui em menos de 60 segundos. Metas são critério de regressão, não promessa de marketing.

**Auditoria.** Trilha apenas de inserção, registrando identificadores e nunca valores de conteúdo.

**Fuso horário.** Instante registrado pela máquina é armazenado em UTC, com exibição e renderização
no fuso do Engajamento. A janela de teste não é instante: é hora de parede declarada por uma pessoa,
armazenada como foi declarada, com o fuso do Engajamento ao lado dando o sentido, e nunca convertida.
O fuso é o campo que se corrige, e corrigi-lo tem de re-rotular as horas em vez de movê-las.

**Instalação.** Sem credencial padrão, com criação obrigatória de administrador no primeiro acesso.
Um comando popula um engajamento fictício completo para avaliação, captura de tela e reprodução de
bug em issue.

**Acessibilidade.** Contraste suficiente e navegação por teclado nas duas interfaces. Cor nunca é o
único portador de informação: severidade é indicada por cor **e** por rótulo textual, o que também
resolve a leitura do relatório impresso em preto e branco.

---

## 19. Pontos de integração futura com IA

Mapeados como campos que poderão receber sugestão assistida, sempre como rascunho a validar e nunca
aplicados automaticamente: visão executiva e descrição técnica a partir da evidência bruta,
reformulação de nota interna para tom neutro client_facing, sugestão de vetor CVSS quando aplicável
à classe, sugestão de CWE e OWASP, detecção de cadeia de ataque entre achados do mesmo engajamento,
e checagem de lacunas de cobertura contra o catálogo de cada Framework adotado.

Nenhum campo é marcado como aprovado sem ação explícita do pentester responsável, e nenhum conteúdo
gerado por IA é publicado sem passar pelo mesmo fluxo de validação de qualquer edição.

Fora do escopo da v1. O que a v1 deve garantir é que a estrutura de dados e a API não impeçam isso:
campos bem delimitados, evidência acessível por identificador, e operações expostas na API pública.

---

## 20. Critérios de saída da v1

A v1 está pronta quando um engajamento real pode ser conduzido de ponta a ponta sem processador de
texto:

1. Cadastrar cliente, engajamento, ativos e frameworks adotados.
2. Registrar achados com evidências anotadas, a partir da biblioteca ou do zero.
3. Preencher cobertura de teste com ações em massa.
4. Publicar achados e acompanhar o portal do cliente.
5. Editar um achado publicado sem afetar a visão do cliente até a republicação.
6. Registrar ciclos de reteste e ver o estado recalculado.
7. Gerar relatório executivo, técnico e de reteste a partir de perfis distintos, mais a matriz em
   XLSX e o kit de montagem manual.
8. Executar backup, restaurar em máquina limpa e verificar integridade.
9. Expurgar o engajamento ao fim da retenção.

Com o conjunto de payloads de referência passando em todos os contextos de saída, o ciclo de backup
e restore verificado no CI, e a suíte de autorização cobrindo negação por padrão nas duas
superfícies.

---

## 21. Decisões registradas

Cada uma tem ADR próprio em `docs/adr/`. Esta tabela é índice, não justificativa.

| Tema | Decisão |
|---|---|
| Licença | AGPL-3.0-only no código, CC-BY-SA-4.0 nos catálogos (crosswalks em CC-BY-4.0), com DCO por sign-off nos commits |
| Distribuição | Open source, instalado pela consultoria, Compose primário |
| Tenancy | Monotenant, frameworks globais à instalação |
| Banco | SQLite na v1, queries concentradas em um pacote |
| Motor de PDF | WeasyPrint com versão mínima verificada, em sidecar isolado sem rede |
| Trilha de alteração | Revisões imutáveis com diff calculado |
| Superfícies HTTP | Portal separado, somente leitura, sem chave de cifragem |
| Cifragem | Evidências e backups cifrados por padrão, banco em texto claro, LUKS recomendado |
| Autenticação | TOTP obrigatório para papéis internos |
| Antivírus no upload | Fora da v1, substituído por magic bytes, reencode e isolamento de origem |
| Tema visual | Único e fixo, com logotipo, cores e rodapé parametrizáveis |
| Formato de conteúdo | Markdown restrito, armazenado bruto, escapado por contexto de saída |

---

## 22. Lacunas remanescentes

Nenhuma delas bloqueia o início da implementação, e todas devem ser fechadas antes da funcionalidade
correspondente entrar em desenvolvimento.

**Fechadas desde a redação deste PRD:** o formato de cadastro de framework virou
`docs/framework-format.md`, e os fluxos de interface viraram `docs/ux-flows.md`, hoje congelado como
histórico porque as telas mudaram depois dele.

**Calibração das metas de desempenho.** Os números da seção 18 são estimativas iniciais e devem ser
revistos após o primeiro engajamento real.

**Atualização de framework semente.** Quando o catálogo evoluir, engajamentos antigos precisam
continuar coerentes com a versão que adotaram. A política provável é versionar o framework e
vincular o Engajamento à versão, mas isso ainda não foi desenhado.
