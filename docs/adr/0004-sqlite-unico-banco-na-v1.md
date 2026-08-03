# ADR 0004: SQLite como único banco na v1

Status: Aceito
Data: 2026-07-31

## Contexto

Os requisitos iniciais indicavam SQLite e PostgreSQL, ambos não embarcados. Suportar dois bancos
desde o começo custa disciplina de SQL portável e dobra a matriz de teste, e precisa ser uma escolha
consciente e não um item de lista de desejos.

O perfil de uso é uma equipe pequena de pentest, com escrita concorrente baixa e volume de dados na
casa de milhares de achados, não milhões. O modelo de distribuição do ADR 0002 valoriza a instalação
que se resume a um binário, um arquivo de banco e um diretório de arquivos.

## Decisão

SQLite é o único banco suportado na v1, com driver **puro Go**, modo WAL e as queries concentradas
em um único pacote de acesso a dados.

"Preparado para PostgreSQL" significa exatamente duas coisas: SQL sem extensões exclusivas do SQLite
e queries em um só lugar. Não significa abstração de dois dialetos, nem ORM, nem camada de
repositório genérica.

## Alternativas descartadas

**PostgreSQL desde a v1.** Acrescenta um serviço a operar, um processo de backup separado e uma
dependência de rede, em troca de capacidade de concorrência que o perfil de carga não exige.

**Suportar os dois desde o início.** Dobra a matriz de teste e cobra imposto de portabilidade em
toda query para atender a um usuário hipotético. Se o PostgreSQL vier, será a reescrita de um
pacote com o teste de integração já pronto para validar, que é trabalho honesto e delimitado.

**Driver SQLite baseado em CGO.** Mais rápido, mas elimina a compilação estática e a compilação
cruzada, que são justamente as propriedades que sustentam a distribuição escolhida.

## Consequências

Escritor único no banco. Não conflita com nada: a trava de edição por primeiro editor já é lógica de
aplicação, e o volume de escrita concorrente da equipe está muito abaixo do limite.

Backup fica trivial: `VACUUM INTO` para um arquivo consistente, mais os diretórios de arquivos, mais
o manifesto. Copiar o arquivo em uso é proibido e produz corrupção silenciosa sob WAL.

Cifragem de banco em repouso fica inviável sem CGO, o que é a razão técnica por trás do ADR 0008.

A disponibilidade de FTS5 na build do driver escolhido precisa ser confirmada no spike inicial. Se
faltar, a busca full-text degrada para `LIKE` com índice auxiliar, o que é pior mas não bloqueia.
