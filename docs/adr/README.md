# Registros de decisão de arquitetura

Uma decisão por arquivo. Formato fixo: contexto, decisão, alternativas descartadas, consequências.

Um ADR não é revisado depois de aceito. Quando uma decisão muda, escreve-se um ADR novo que
substitui o anterior, e o anterior é marcado como substituído com o link. O histórico de por que se
pensava diferente é parte do valor do registro.

Estes documentos existem para impedir que uma decisão já tomada seja relitigada a cada poucas
semanas, por humano ou por agente de codificação. Antes de propor mudança em qualquer dos temas
abaixo, leia o ADR correspondente.

| # | Decisão | Status |
|---|---|---|
| [0001](0001-licenca-apache-2.md) | Licença Apache-2.0 com DCO | Substituída por [0019](0019-licenca-agpl-3-only.md) |
| [0002](0002-distribuicao-auto-hospedada.md) | Distribuição open source auto-hospedada | Aceito |
| [0003](0003-instalacao-monotenant.md) | Instalação monotenant | Aceito |
| [0004](0004-sqlite-unico-banco-na-v1.md) | SQLite como único banco na v1 | Aceito |
| [0005](0005-weasyprint-em-sidecar-isolado.md) | WeasyPrint em sidecar isolado | Aceito |
| [0006](0006-revisoes-imutaveis-de-achado.md) | Revisões imutáveis de achado | Aceito |
| [0007](0007-separacao-das-superficies-http.md) | Separação das superfícies HTTP | Aceito |
| [0008](0008-cifragem-de-arquivos-banco-em-texto-claro.md) | Cifragem de arquivos, banco em texto claro | Aceito |
| [0009](0009-totp-obrigatorio-para-contas-internas.md) | TOTP obrigatório para contas internas | Aceito |
| [0010](0010-sem-antivirus-no-upload.md) | Sem antivírus no upload de evidência | Aceito |
| [0011](0011-tema-visual-fixo.md) | Tema visual único e fixo | Aceito |
| [0012](0012-markdown-restrito-como-formato-de-conteudo.md) | Markdown restrito como formato de conteúdo | Aceito |
| [0013](0013-estado-de-verificacao-derivado.md) | Estado de verificação derivado e armazenado | Aceito |
| [0014](0014-frontend-lit-sem-build.md) | Front-end em Lit, sem build e sem página única | Aceito |
| [0015](0015-transacao-por-arquivo-com-excecao-de-pragma.md) | Uma transação por arquivo de migration, com exceção nomeada para o pragma de chave estrangeira | Aceito |
| [0016](0016-backup-implementado-antes-da-cifragem.md) | Mecânica de backup implementada antes da cifragem existir | Aceito |
| [0017](0017-resumo-de-reteste-como-artefato-proprio.md) | Resumo de reteste como artefato | Decisão 1 substituída por [0018](0018-tipo-de-documento-separado-do-formato.md) |
| [0018](0018-tipo-de-documento-separado-do-formato.md) | Tipo de documento separado do formato, e as regras do resumo de reteste | Aceito |
| [0019](0019-licenca-agpl-3-only.md) | Licença AGPL-3.0-only com DCO, catálogos em CC-BY-SA-4.0 | Aceito |
| [0020](0020-sidecar-de-render-por-ativacao-de-socket.md) | Sidecar de renderização alcançado por ativação de socket | Aceito |
| [0021](0021-portal-escreve-fato-do-cliente.md) | O portal escreve fato declarado pelo cliente, nunca conteúdo do relatório | Aceito |
| [0022](0022-vocabulario-de-mapeamento-do-achado.md) | Vocabulário de mapeamento do achado | Aceito |
| [0023](0023-corpo-estrito-recusa-campo-nao-declarado.md) | Corpo de requisição recusa campo não declarado | Aceito |
| [0024](0024-excecao-datada-no-portao-de-vulnerabilidade.md) | Exceção datada no portão de vulnerabilidade | Aceito |
| [0025](0025-desativacao-nao-mexe-na-participacao.md) | A desativação não mexe na participação; as leituras dizem quem está desativado | Aceito |
| [0026](0026-assinatura-de-release-em-bundle-sigstore.md) | A assinatura de release é publicada como bundle Sigstore | Aceito |
| [0027](0027-painel-renderiza-progressivamente-com-altura-reservada.md) | O painel do engajamento renderiza progressivamente, com altura reservada em lugar de barreira | Aceito |
| [0028](0028-sensor-externo-e-feed-o-portao-e-da-arvore.md) | Sensor externo é feed, o portão é da árvore | Aceito |
