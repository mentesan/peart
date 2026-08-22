# ADR 0016: Mecânica de backup implementada antes da cifragem existir

Status: Aceito. **Resolvido em 2026-08-22** — o artefato de backup passou a ser cifrado com a
identidade mestra da instalação, via `age`; ver a tarefa C-01. A lacuna que este ADR registrava está
fechada: `docs/security.md` seção 8 ("tudo cifrado") agora é verdade para backups. O histórico abaixo
permanece como registro do porquê a mecânica foi implementada antes da cifragem, não apagado.
Data: 2026-08-05

## Contexto

A tarefa 2.12 do plano pede backup e restore, e `docs/security.md` seção 8 declara o artefato
"tudo cifrado". A tarefa 2.12 pertence à Fase 2 (persistência); a cifragem de arquivo, a geração da
identidade mestra da instalação e o pacote que os implementa (`internal/crypto`) pertencem à Fase 3,
que ainda não começou. `internal/crypto` é, neste ponto, um pacote vazio com apenas o comentário de
pacote.

O `ADR 0008` já decide o modelo: identidade mestra da instalação em arquivo com permissão 0600,
gerada no primeiro boot; uma identidade por engajamento, com a chave privada cifrada pela mestra e
guardada no banco; construção de fluxo revisada pela comunidade (age), não um encadeamento montado à
mão. O que falta não é a decisão — é a implementação, e `CLAUDE.md` lista "modelo de cifragem" entre
os temas que exigem um ADR antes de mudar. Implementar uma cifragem alternativa aqui, só para esta
tarefa, correria o risco de divergir do que a Fase 3 vai construir, e trocar de esquema depois é
pior do que não cifrar ainda.

## Decisão

A tarefa 2.12 implementa a mecânica completa de backup e restore — `VACUUM INTO` para o retrato
consistente do banco, empacotamento de banco, evidências e renditions num único artefato, manifesto
com versão de schema, versão do PEART e hash de cada arquivo, recusa comprovada de incluir a chave
mestra, e restore separado para banco e para arquivos — sem cifrar o artefato produzido.

`internal/store/backup.go` documenta isso no comentário da própria função `Backup`, apontando para
este ADR. O critério de aceite da tarefa no plano ("ciclo completo verificado; chave nunca entra no
artefato") é satisfeito integralmente; a frase "tudo cifrado" de `docs/security.md` seção 8 não é,
até a Fase 3 fechar esta lacuna.

Quando `internal/crypto` existir, a cifragem entra como uma etapa adicional dentro de `Backup` —
cifrar o artefato já montado, ou cada arquivo antes de entrar no `tar`, à identidade mestra da
instalação — sem mudar o formato do artefato, o manifesto ou a API de restore que esta tarefa fixa.

**Atualização (C-01, 2026-08-22):** foi exatamente isso que aconteceu. `internal/crypto` já existia
e já estava testado (Fase 3 havia fechado havia tempo); faltava apenas ligar o artefato de backup a
ele. `Backup` agora exige `BackupOptions.MasterIdentity` e cifra o artefato inteiro para o recipient
da identidade mestra, na cadeia `arquivo ← age ← gzip ← tar`; `RestoreDatabase` e `RestoreFiles`
decifram com a mesma identidade, recebida como parâmetro, nunca carregada por eles próprios. O
formato interno do artefato (manifesto primeiro, depois cada arquivo, com hash SHA-256 por entrada)
não mudou — a camada `age` envolve o `tar.gz` inteiro, autenticando o artefato como um todo, sem
tocar no que já estava dentro dele.

## Alternativas descartadas

**Implementar cifragem própria com uma biblioteca de fluxo (age), gerando uma identidade mestra
só para esta tarefa.** Adiantaria a Fase 3 parcialmente, mas fora do desenho de hierarquia de
chaves que o ADR 0008 já fixa (mestra + uma identidade por engajamento cifrada por ela). Um
artefato de backup cifrado direto para uma identidade "avulsa" da instalação, sem o restante da
hierarquia, teria que ser refeito quando a Fase 3 chegasse — código descartável, não uma base.

**Adiar a tarefa 2.12 inteira até a Fase 3.** Descartada por bloquear sem necessidade: a mecânica de
backup/restore (retrato consistente, empacotamento, manifesto, recusa da chave mestra, restore
dividido) não depende de cifragem para ser correta e testável, e é exatamente o que o critério de
aceite do plano pede.

## Consequências

Um backup gerado por este código, antes da Fase 3, não está cifrado, apesar do que
`docs/security.md` seção 8 declara como comportamento padrão. Isso é uma limitação declarada, não
um bug silencioso: registrada aqui, no comentário de `Backup`, e deve ser registrada de novo no
próprio `docs/security.md` quando a Fase 3 for planejada, como pré-requisito explícito antes de
qualquer instalação real depender deste comando para proteger evidência em backup.

Nenhuma instalação de produção deve rodar este comando esperando confidencialidade do artefato
até a Fase 3 fechar esta lacuna e este ADR ser atualizado ou substituído.

**Isso não vale mais a partir de C-01 (2026-08-22).** Um backup gerado pelo código atual está
cifrado por padrão, sem opção de desligar; `Backup` recusa rodar sem uma identidade mestra
(`TestBackupRequiresMasterIdentity`), e `TestBackupArtifactIsEncryptedNotPlainGzip` prova que o
artefato produzido não é mais legível como gzip em claro. `docs/security-verification.md` cita os
testes que impõem isso e removeu esta lacuna da própria lista de lacunas conhecidas.
