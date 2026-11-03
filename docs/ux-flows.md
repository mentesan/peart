# PEART — Fluxos de interface

> Este documento foi congelado em 03/08/2026 como histórico, e saiu parcialmente desse estado em
> 07/10/2026. O motivo: o código o cita 79 vezes como norma, em comentários de Go e de JavaScript,
> inclusive em comentários escritos esta semana, e um documento citado como norma não pode avisar
> que não foi conferido.
>
> **Reconferidas contra o código em 07/10/2026: as seções 3, 5, 8 e 9**, que concentram 59 das 72
> citações que o código faz a este documento nomeando seção. As demais continuam históricas,
> descrevem os fluxos como foram desenhados para a v1, e não foram conferidas; para o comportamento
> vigente delas, veja `docs/prd.md` e o código.

Este documento cobre os fluxos onde errar é caro: os que envolvem visibilidade para o cliente,
estado derivado, operação em massa ou perda de dado. Não é uma especificação de todas as telas.
Cadastro simples de cliente e de ativo não está aqui porque não tem nada de sutil.

Cada fluxo traz gatilho, passos, estados de erro e uma seção **o que não acontece**. Essa última é
a mais importante: descreve o comportamento que a implementação tende a introduzir por conveniência
e que quebraria uma garantia do produto.

O contrato de cada operação está em `api/openapi.yaml` e `api/openapi-portal.yaml`. Aqui está a
sequência e o que o usuário vê.

---

## 1. Princípios

O pentester passa o dia nesta ferramenta escrevendo texto técnico. A interface existe para sair da
frente disso. Toda tela que exige três cliques para começar a escrever é uma tela mal desenhada.

Quando o Engajamento tem um único Ativo, nenhum seletor de Ativo aparece em lugar nenhum e o
vínculo é preenchido automaticamente. Hierarquia visual que não corresponde a hierarquia real é
ruído.

Cor nunca é o único portador de informação. Severidade aparece por cor **e** por rótulo textual, o
que resolve daltonismo, relatório impresso em preto e branco e leitura por tecnologia assistiva com
a mesma decisão.

Ação destrutiva ou irreversível exige confirmação por digitação de um identificador, não por um
botão "tem certeza". Confirmação que se resolve com um clique reflexo não é confirmação.

---

## 2. Convenções transversais

**Estados de lista.** Toda listagem tem três estados desenhados: carregando, vazia com ação de
saída, e erro com opção de repetir. Lista vazia sem indicação do que fazer é a falha de usabilidade
mais comum em ferramenta interna.

**Salvamento.** Campos de conteúdo salvam por ação explícita, não automaticamente. Salvamento
automático em um sistema com trava de edição e publicação por revisão gera confusão sobre o que
está publicado. O indicador mostra "não salvo" enquanto houver alteração pendente.

**Erros de validação.** Exibidos junto ao campo, com o texto vindo do formato de erro da API, nunca
como alerta genérico no topo.

**Conteúdo hostil na própria interface.** Todo texto vindo do banco é renderizado a partir da AST do
Markdown restrito. A interface do PEART é o primeiro lugar onde um payload mal tratado dispara, e a
pessoa afetada é o próprio pentester.

---

## 3. Primeiro acesso da instalação

> Reconferido contra o código em 07/10/2026.

**Gatilho:** instalação recém-subida, sem administrador.

1. A página inicial pergunta ao servidor se a instalação já tem administrador e, enquanto não tiver,
   serve a configuração inicial no lugar do painel. As demais páginas não fazem essa pergunta: quem
   abrir uma delas direto encontra as telas vazias e os erros de uma sessão que não existe. O
   encaminhamento é conveniência, e quem garante que nada acontece antes do primeiro administrador é
   a autorização das rotas, somada ao `CHECK` do schema citado no fim desta seção.
2. Formulário de criação do administrador: nome, e-mail, senha.
3. Inscrição de TOTP na mesma sequência, com QR code e confirmação de um código válido. A conta só
   fica ativa depois disso.
4. Exibição única dos códigos de recuperação, com confirmação explícita de que foram guardados.
5. Aviso sobre a chave mestra de cifragem: que ela acabou de ser gerada, qual comando a exporta, e
   que o valor exportado precisa ser guardado em local separado do backup dos dados, porque perdê-la
   significa perder todas as evidências, permanentemente.
6. Seguir para o painel. Não há etapa de login depois: a sessão já foi estabelecida na confirmação.

**Erros.** Código TOTP inválido mantém a etapa e não cria a conta. Recarregar a página no meio não
deixa uma conta ativa sem segundo fator, porque a ativação é a última operação.

**O que não acontece.** Não existe credencial padrão. Não existe conta de demonstração habilitada.
Não é possível pular a etapa de TOTP, nem pela API, porque o schema recusa conta interna ativa sem
segundo fator: `CHECK (kind = 'client' OR totp_enabled = 1 OR is_active = 0)`.

---

## 4. Registrar um achado

**Gatilho:** pentester encontrou algo durante o teste.

1. No engajamento, ação "novo achado". Se houver mais de um ativo, o seletor aparece; se houver um
   só, ele já vem vinculado.
2. Escolha entre começar do zero ou a partir da biblioteca. A busca na biblioteca é por texto e por
   mapeamento CWE ou OWASP.
3. Ao escolher um item da biblioteca, os campos são **preenchidos por cópia** e ficam imediatamente
   editáveis. Um aviso discreto informa a origem.
4. Preenchimento: título, classe, severidade, e os campos de conteúdo. O bloco de CVSS só aparece
   quando a classe é vulnerabilidade.
5. Upload de evidência por arrastar ou colar da área de transferência. Colar é o caminho principal:
   o pentester tem a captura de tela no clipboard.
6. Anotação sobre a imagem, quando necessário: retângulo, seta, texto e tarja de redação.
7. Salvar. O achado nasce como rascunho, invisível ao cliente.

Salvar não é o único caminho pelo qual o rascunho nasce, e o segundo não é um passo 8: fechar o
formulário não faz parte do caminho de criar, é o que acontece quando alguém sai pelo meio. Fechar
com algo digitado salva o texto, e o rascunho nasce com ele, inclusive com o que foi escrito
enquanto a criação ainda estava em trânsito. Sem título, o rascunho nasce com o nome que o catálogo
de i18n dá a rascunho sem título, e não com um título inventado na tela. Este parágrafo foi
conferido contra o código e contra os testes de navegador em 03/11/2026; o resto da seção continua
histórico, como o aviso no topo do documento diz.

**Erros.** Arquivo fora da allowlist é recusado com o motivo, informando o tipo detectado e não o
declarado. Arquivo acima do limite é recusado antes do upload completo.

**O que não acontece.** Editar depois o item de biblioteca de origem não altera este achado. O
achado não aparece no portal enquanto não for publicado. O nome do arquivo enviado não vira caminho
em disco. Formulário em que ninguém digitou nada não deixa achado para trás ao fechar, nem quando a
técnica chegou com os campos já preenchidos, nem quando alguém digitou e depois apagou tudo.
Engajamento sem ativo também não cria nada ao fechar: achado pende de ativo, e sem ativo não há o
que vincular.

---

## 5. Publicar edição de um achado já visível ao cliente

> Reconferido contra o código em 07/10/2026.

Este é o fluxo mais sutil do sistema e o que mais recompensa cuidado.

**Gatilho:** um achado já publicado precisa de correção de texto ou de evidência adicional.

1. O pentester abre o achado. A interface mostra o estado de publicação e o número da revisão
   publicada corrente.
2. Ação "editar" adquire a trava. Se outro pentester já a detém, a tela mostra quem e desde quando,
   e a edição fica indisponível.
3. Alterações são feitas na cópia de trabalho. O indicador mostra "alterações não publicadas". A
   cópia de trabalho é gravada sozinha enquanto se digita, por pausa e por teto de tempo, pelo mesmo
   caminho do botão Salvar: nada de rascunho no navegador, e o indicador "Tudo salvo" diz a verdade
   em vez de descrever só o que foi salvo à mão. A gravação automática existe enquanto a trava está
   em mãos; perdida a trava, ela para, e o que estiver digitado volta a viver apenas na tela.
4. Escrever evidência conta como alteração pendente, e isso inclui anexar, remover, mudar legenda ou
   posição e mudar anotação. A razão é que o que o cliente vê de uma evidência é a rendição, e ela só
   é regerada quando se publica.
5. Durante todo esse período, o portal continua exibindo a revisão publicada, acompanhada de um
   indicador neutro de que o achado está em revisão.
6. Ação "publicar". O controle só a oferece quando há motivo: achado em rascunho, ou publicado com
   alterações pendentes. Publicado e idêntico ao que o cliente já tem, o controle fica inerte e diz
   por quê, em vez de levar alguém por um aviso de ação irreversível para informar no fim que nada
   mudou.
7. A validação roda antes de qualquer escrita.
8. Publicação bem sucedida cria a revisão seguinte, regenera as rendições de **todas** as evidências
   do achado, e mostra ao pentester a lista de campos alterados. A regeneração acontece em toda
   publicação bem sucedida, inclusive naquela que não cria revisão nova, porque as formas da anotação
   não entram no hash de conteúdo que a publicação compara: sem isso, corrigir uma anotação deixaria
   a imagem do cliente velha para sempre.
9. A lista de campos alterados permanece visível até ser dispensada ou até a próxima publicação.

**Estados observados por cada lado:**

| Situação | Pentester vê | Cliente vê |
|---|---|---|
| Rascunho nunca publicado | Rascunho | Nada, o achado não existe |
| Publicado, sem alterações | Revisão N, e o controle de publicar inerte | Revisão N |
| Editando | Cópia de trabalho, trava, quem edita | Revisão N mais indicador neutro de revisão |
| Publicado após edição | Revisão N+1 mais campos alterados | Revisão N+1 |

**Erros.** Publicar com campo obrigatório vazio é recusado, indica o que falta e **não cria
revisão**; a revisão anterior segue intacta. Publicar sem alteração de conteúdo não cria revisão e
informa isso ao usuário, situação que agora se alcança quando há pendência sem mudança de conteúdo,
tipicamente uma escrita de evidência. Trava vencida por inatividade é liberada e o próximo editor a
assume, com registro em auditoria.

**O que não acontece.** A edição em andamento nunca vaza para o cliente, nem parcialmente. O cliente
nunca vê o nome de quem edita nem quais campos estão mudando. Ninguém digita um resumo da alteração:
a lista de campos é calculada. Uma revisão publicada nunca é alterada.

---

## 6. Registrar um reteste

**Gatilho:** o cliente informou que corrigiu, e a verificação foi feita.

1. No achado, ação "registrar reteste".
2. Data, resultado (efetivo, parcialmente efetivo, não efetivo), observação e evidência.
3. Salvar. O estado de verificação é recalculado e exibido imediatamente.
4. O histórico mostra todos os ciclos em ordem, com a contagem visível.

**Erros.** Excluir o reteste mais recente recalcula o estado a partir do anterior, e a interface
mostra o novo estado sem exigir recarga.

**O que não acontece.** O estado de verificação não é editável em nenhuma tela, nem por atalho, nem
pela API. Aceitar risco não é uma opção deste formulário: é declarada como disposição, em ação
separada, com justificativa obrigatória. Não há limite de ciclos nem escalonamento automático.

---

## 7. Preencher cobertura de teste

**Gatilho:** encerrando o teste de um ativo, é preciso registrar o que foi coberto.

1. Tela de cobertura do ativo, agrupada por framework e por categoria, com contadores por status.
2. Ação em massa no cabeçalho da categoria: aplicar um status a todos os itens dela.
3. Quando o status exige motivo (não testado, não aplicável), o motivo é pedido uma vez e aplicado à
   categoria.
4. Após aplicar, a interface informa quantos itens foram atualizados e **quantos foram preservados**
   por terem sido definidos individualmente antes.
5. Ajuste item a item quando necessário. Um item ajustado assim fica marcado e passa a resistir a
   ações em massa futuras.

**Erros.** Status que exige motivo sem motivo preenchido é recusado antes de qualquer escrita.

**O que não acontece.** Ação em massa não sobrescreve item definido manualmente, e isso é comunicado
em vez de acontecer em silêncio. O anexo de cobertura entregue ao cliente não expõe qual caso de
teste originou cada achado.

---

## 8. Gerar um relatório

> Reconferido contra o código em 07/10/2026.

**Gatilho:** fim do engajamento, ou entrega parcial.

1. Ação "gerar relatório" no engajamento.
2. Escolha do perfil, do tipo de documento e do formato. Tipo e formato são coisas diferentes desde a
   migração 0031: o tipo diz que documento é aquele (relatório do engajamento, resumo de reteste), e o
   formato diz em que codificação ele sai. A tela mostra um resumo do que o perfil inclui: seções
   ativas, modo da cadeia de ataque, nível do anexo de cobertura, idioma.
3. Aviso quando há achados com alterações não publicadas, porque eles entrarão pela última revisão
   publicada e não pela cópia de trabalho. É a hora de publicar, e a tela oferece o atalho.
4. Confirmar. A geração é assíncrona e a tela acompanha o progresso.
5. Concluída, o relatório aparece na lista com data, perfil, formato, tamanho e **hash SHA-256**, e
   fica disponível para download pela consultoria.
6. **Gerar não é entregar.** O cliente não recebe nada até a liberação, que é ato separado e
   explícito; o portal lista apenas relatórios liberados. A retirada desfaz a liberação, e o
   documento para de ser servido ao cliente sem deixar de existir para a consultoria.

**Erros.** Falha na renderização mostra a causa em linguagem útil, sem expor caminho de arquivo,
versão de ferramenta ou detalhe interno, e o registro completo fica no log do servidor.

**O que não acontece.** A geração não bloqueia a interface. Nenhum formato de saída expõe campo
interno quando o perfil é destinado ao cliente. Gerar duas vezes o mesmo perfil sobre as mesmas
revisões produz conteúdo idêntico. Gerar não publica, não libera e não notifica ninguém.

---

## 9. Portal do cliente

> Reconferido contra o código em 07/10/2026.

**Gatilho:** o cliente quer acompanhar sem esperar o PDF.

1. Autenticação. Segundo fator quando o próprio usuário o habilitou.
2. Lista de engajamentos do cliente, com período e contagem de achados por severidade.
3. Dentro de um engajamento: identificação, escopo, ativos, lista de achados publicados com filtro
   por severidade, classe e estado de verificação.
4. Detalhe do achado: campos destinados ao cliente, evidências, histórico de retestes, e a
   declaração de correção que o próprio cliente tenha registrado.
5. Achado em revisão exibe um indicador neutro. Ele acende enquanto houver alteração não publicada,
   o que inclui escrita de evidência, e apaga quando a consultoria republica.
6. Aba de relatórios liberados, com download e hash de cada arquivo.
7. **Declarar correção.** O cliente registra o que afirma ter feito, em `fixed`, `mitigated` ou
   `withdrawn`, com nota opcional. É a única escrita do portal.

**Erros.** Tentativa de acessar engajamento de outro cliente devolve "não encontrado", nunca
"proibido", para não confirmar existência, e é registrada na auditoria como negada.

**O que não acontece.** O cliente não vê rascunho, campo interno, nome de quem edita, lista de
campos alterados, nem evidência original: apenas as renditions com a redação já aplicada de forma
destrutiva. A declaração que ele escreve não altera nem a verificação nem a disposição, que são
afirmações da consultoria, não entra em revisão publicada e não alcança o relatório: o que o
documento diz sobre remediação continua vindo de reteste. Declaração não se apaga nem se edita;
corrigir é declarar de novo, e retirar é declarar `withdrawn`.

---

## 10. Restaurar backup com arquivos ausentes

**Gatilho:** restauração em máquina nova, ou restauração apenas do banco.

1. Comando de restore verifica o manifesto e a compatibilidade da versão de schema.
2. Versão incompatível é recusada com a informação de qual versão o artefato espera.
3. Restauração concluída, o comando de verificação de integridade lista evidências cujo arquivo
   sumiu ou cujo hash não confere.
4. Na interface e no relatório gerado, evidência ausente aparece como **marcador visual explícito de
   mídia faltante**, com o identificador e a legenda preservados.

**O que não acontece.** Sistema não quebra, tela não mostra erro de aplicação, geração de relatório
não falha. A ausência de arquivo é uma condição prevista, não uma exceção.

---

## 11. Restrições de arquitetura de front-end

Não são preferências de estilo; decorrem de decisões registradas em ADR e de `docs/security.md`.

**Múltiplas páginas, não aplicação de página única.** O servidor entrega uma página HTML estática por
rota, sem nenhum dado dentro, e cada página busca o que precisa na API. O navegador é o roteador, de
modo que não existe roteador no cliente para ter bug e o botão voltar funciona sem ninguém escrever
nada. Ver ADR 0014.

**Componentes em Lit, em light DOM, sem etapa de build.** O arquivo do Lit fica versionado no
repositório, nunca em CDN, porque a instalação pode estar sem saída para a internet. O shadow DOM é
desligado para que as variáveis CSS globais continuem valendo e formulário funcione sem fricção.

**A CSP proíbe `unsafe-inline` e `unsafe-eval`.** Portanto: nenhum manipulador de evento inline,
nenhum `<script>` embutido, nenhum estilo gerado a partir de dado, nenhuma compilação de template no
navegador. É a regra mais facilmente violada por conveniência e a que quebra a proteção contra XSS
armazenado justamente no lugar mais exposto.

Conteúdo nunca é inserido como HTML bruto. A renderização parte da AST do Markdown restrito.

Tokens visuais ficam em variáveis CSS, com uma página única de demonstração de componentes servindo
de referência viva. Não há documento separado de design system: para o tamanho deste produto, a
página de componentes é mais útil e não envelhece.

As duas superfícies compartilham tokens, e nada além disso. Nenhum componente que conheça campo
interno é reaproveitado no portal.

A única tela onde desempenho de atualização importa é a de cobertura, com centenas a mais de mil
linhas. As demais são triviais em qualquer abordagem.

---

## 12. O que fica de fora

Edição colaborativa simultânea, comentários do cliente, notificações, personalização de painel e
atalhos de teclado avançados. Todos estão fora da v1 por decisão de escopo registrada na PRD.

Telas de cadastro simples (cliente, ativo, usuário, perfil de relatório) não têm fluxo documentado
aqui porque seguem o padrão comum de formulário, e documentá-las produziria texto que ninguém lê e
que diverge do código na primeira alteração.
