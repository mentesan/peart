# Convenções de teste de browser

Este documento é sobre o processo de triagem de um teste de browser (`internal/webtest`,
`internal/portaltest`) ou de um teste que só parece um, e sobre os desfechos já registrados —
não sobre como escrever um teste novo (isso é `CLAUDE.md`, seção "Protocolo de tarefa", e o padrão
de cada arquivo `*_test.go` existente).

## Por que este documento existe

O job `browser` da CI reroda a suíte inteira até três vezes: uma falha transitória se autocura, uma
falha real reprova em toda tentativa. Isso protege o build de um flake genuíno, mas tem um efeito
colateral: dois vermelhos podem sobreviver por semanas sem ninguém nomeá-los, porque conviver com
"a suíte de browser as vezes falha, roda de novo" nunca obriga a dizer qual teste, em qual pacote,
por qual motivo. "Flake pré-existente" não examinado é exatamente a classe de falso verde que a
disciplina de integridade de gate deste repositório existe para eliminar (`CLAUDE.md`, seção
"Verificação por mutação").

## Árvore de decisão

Isolar primeiro, sempre — nunca julgar pela suíte inteira rodando junto:

```
pkill -f -i chrome; go test -race -run '^TestX$' -count=20 ./pacote/...
```

1. **Falha determinística em isolamento** (falha todas as N vezes, sempre pelo mesmo motivo) —
   não é flake, é teste quebrado. Geralmente uma asserção que não acompanhou uma mudança real de
   contrato (o teste ficou defasado). Destino: consertar o teste.
2. **Falha só sob contenção real de CPU, limpa em isolamento** — timeout falso, não defeito de
   lógica. Reproduza a contenção de propósito (não espere ela aparecer por acaso) antes de aceitar
   essa categoria: uma dezena de laços `yes > /dev/null &` em background eleva a load average o
   bastante para reproduzir de forma confiável o que um runner CI-free-tier saturado faz. Destino:
   higiene de recurso no próprio teste (timeout mais realista, eliminar o artefato que está sendo
   esperado), nunca mudar uma constante de produção para acomodar o ambiente de teste.
3. **Falha intermitente mesmo isolado e limpo** — não-determinismo real. Se `-race` acusar corrida
   em código de produção (não no teste), o bug é de produção, é o mais grave dos três, e é ele que
   se corrige, não o teste.

Nenhuma das três categorias termina em "conviver silenciosamente". Um teste consertado, ou uma
quarentena explícita (`t.Skip` com o motivo escrito, a categoria, e o que destravaria) — nunca as
duas coisas por omissão.

## Desfechos registrados (task TRIAGE-BROWSER-FLAKES, 2026-09-08)

Dois vermelhos observados numa baseline limpa durante o trabalho da task NOTIFICATIONS-2, nenhum
causado por ela. Nenhum dos dois era, na verdade, um teste de `internal/webtest`/
`internal/portaltest`: ambos vivem fora da suíte isolada pelo job `browser`, o que por si só já é
parte do porquê sobreviveram sem nome — o comentário do job `browser` fala de "runner faminto perde
o deadline de 20s", mas nenhum dos dois mede esse deadline específico.

### `TestRunServeAnswersHealthzThenShutsDownCleanly` (`cmd/peart-portal`)

**Categoria 2** — falso timeout sob contenção, não teste quebrado.

Isolado (`-count=30`, Chrome nem entra nessa: este teste não usa browser, é HTTP puro), 30/30
passou, nunca falhou. Sob contenção real reproduzida de propósito (22 laços `yes` em background,
load average acima de 14), falhou 4 de 10 execuções com `serve: shutdown: context deadline
exceeded` — o `http.Client` de teste mantinha a conexão viva (keep-alive) entre requisições, e
`server.Shutdown` (que aguarda essa conexão ficar ociosa antes de fechar) ocasionalmente não
conseguia terminar dentro dos 5s de `shutdownTimeout` sob CPU saturada.

Esta é a mesma causa, byte a byte, que o commit `9799a5e` ("cmd/peart: disable keep-alive in
TestRunServeAnswersHealthzThenShutsDownCleanly") já tinha diagnosticado e corrigido — só que na
cópia gêmea deste teste, `cmd/peart/serve_test.go` (a superfície interna). A cópia do portal,
`cmd/peart-portal/serve_test.go`, nunca recebeu o mesmo ajuste. Fix: `DisableKeepAlives: true` no
`http.Transport` do cliente de teste, timeout elevado de 1s para 10s — exatamente o que o commit
original já fez, agora espelhado na cópia que ficou de fora.

Verificado: sob a mesma contenção reproduzida (load average bem mais alta na segunda rodada, acima
de 200), 20/20 execuções passaram depois do fix, contra 4/10 falhas antes dele.

### `TestAPIClientHandlesCSRFPaginationAndProblemJSON` (`internal/httpapi`)

**Categoria 1** — teste quebrado, não flake, apesar de usar um browser real (chromedp) e por isso
"parecer" um flake de browser à primeira vista.

Isolado (`-count=15`, Chrome limpo entre execuções), 15/15 falhou, sempre da mesma forma, sempre no
timeout total de 20s — o sinal claro de que não é timing, é lógica. Instrumentando a página com
captura de console/rede (`chromedp.ListenTarget`), a causa apareceu direto: toda chamada de rede
completava (paginação, criação, e a atualização que deveria falhar com 422), mas em seguida uma
excepção não-capturada ("Uncaught (in promise)") impedia `window.__result` de ser atribuído, o que
o teste então esperava por 20s até desistir.

Causa raiz: o fixture JS deste teste chamava `listClients()` diretamente (bypassando
`collectAllPages`) e lia `page1.value.map(...)`, assumindo que cada página do gerador ainda era um
array simples. O commit `3468737` ("web/js: surface hasMore from paginate instead of guessing it
optimistically") mudou `paginate()` para produzir `{items, hasMore}` por página — e atualizou
`collectAllPages` e as ~18 chamadas que passam por ele, mas este fixture não passa por
`collectAllPages`, e ficou de fora da contagem daquele commit. `page1.value.map` lançava
`TypeError` desde aquele commit, todas as vezes, porque `page1.value` virou um objeto
`{items, hasMore}`, não mais um array.

Fix: o fixture agora lê `page1.value.items`/`page2.value.items`, e o teste passou a afirmar também
`hasMore` (`true` na primeira página, `false` na segunda) — o próprio sinal que aquele commit
introduziu, e que este teste não verificava antes.

Verificado: 20/20 execuções isoladas limpas depois do fix (antes: 15/15 falhas, sempre nos ~20s do
timeout total). Sob a mesma contenção reproduzida do outro teste (load average entre 14 e 41),
15/15 execuções continuaram passando, em cerca de 1s cada — nenhuma sensibilidade a contenção uma
vez corrigida a causa real.

## O retry da CI agora nomeia o que falhou

`.github/workflows/ci.yml`, job `browser`: cada tentativa do retry agora captura a saída do
`go test` (sem precisar de `-v` — `--- FAIL: TestName` já aparece por padrão) e, se a tentativa
falhar, emite as linhas de falha como uma anotação `::warning::` multi-linha, além de continuarem
no log bruto do job. Um build quebrado ou um panic sem `--- FAIL:` nenhum ainda gera um aviso, só
com um texto diferente dizendo que não foi uma asserção de teste. A lógica do retry em si (três
tentativas, `sleep 5` entre elas) não mudou.
