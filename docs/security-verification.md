# PEART — Verificação de segurança

Rastreabilidade de cada propriedade normativa de `docs/security.md` ao teste que a impõe.

## Como ler este documento

`docs/security.md` é o modelo normativo: todo "deve" ali é requisito. Este documento não repete
essa política — ele responde a uma pergunta diferente: **para cada requisito, qual teste, executável
hoje neste repositório, prova que ele está implementado?**

Cada linha cita o nome exato de uma função de teste e o arquivo onde ela vive. Nenhum nome é
inventado: um teste de guarda (`TestSecurityVerificationCitesOnlyRealTests`,
`internal/securitydoc/verification_test.go`) lê este arquivo, extrai todo identificador de teste
(prefixo "Test") citado entre crases e falha o build se algum deles não existir de fato como função
de teste no repositório — o mesmo espírito de `spec-diff` e `i18n-check`: o documento não pode divergir do
código em silêncio.

Onde não há teste, a linha diz **"Verificação: pendente"**, com o motivo. Onde a prova só pode vir
de um teste vivo contra um ambiente real (pentest, infraestrutura), a linha diz **"Verificação:
teste vivo (pentest), ainda pendente"**. Onde o controle é aplicado por configuração de CI/build em
vez de por uma função de teste Go, a linha cita o workflow, o job e o passo, sem fingir que é um
`go test`.

Nenhuma citação deste documento usa número de linha, e isso é regra verificada, não estilo: uma
checagem em `internal/securitydoc` reprova o build se alguma aparecer. O motivo é que número de
linha muda a cada edição acima dele, então a citação nasce para apodrecer, e apodrece em silêncio.
Quando esta regra entrou, sete das onze citações por linha que o documento tinha já apontavam para
outra coisa: uma caía em linha vazia, uma num `if err != nil`, uma num `return false, err`, e
quatro na função ou no passo errados. Caminho mais símbolo (função, job, passo) sobrevive a qualquer
edição que não renomeie o símbolo, e quando o símbolo é renomeado a citação fica procurável com
`grep` em vez de silenciosamente errada. A troca é consciente: o documento passa a não dizer em que
linha olhar, e passa a continuar certo depois da próxima edição, que é o que importa num documento
cuja função é ser conferido meses depois de escrito.

Este documento não afirma que o PEART é seguro, nem que foi auditado. Ele afirma exatamente o que
cada teste citado prova, nada além disso — e, onde a leitura de `docs/security.md` linha a linha
encontrou uma lacuna real entre a política e o código, ela está listada, não escondida. A seção
final, "Lacunas conhecidas", reúne as mais materiais.

Rode você mesmo: `go test ./... -run '<NomeDoTeste>' -v`.

---

## 2. Modelo de ameaça

| Propriedade (seção) | Teste(s) | O que o teste afirma |
|---|---|---|
| Fronteira portal × interna: `peart-portal` abre o SQLite em modo somente leitura (2.3, 3.1) | `TestOpenReadOnlyRejectsWrites` (internal/store/db_test.go) | Uma conexão aberta pelo caminho do portal recusa qualquer escrita, mesmo que o binário tenha um bug que tente uma. |
| Sidecar de renderização sem estado, um diretório de trabalho por job | `TestClient_Render_RequiresVersionCheck` (internal/report/render_test.go) | O cliente Go recusa enviar um job de renderização antes de confirmar a versão do sidecar; não prova isolamento de rede do processo (ver "Lacunas conhecidas"). |

---

## 3. Autenticação, sessão e autorização

### 3.1 Separação das superfícies

| Propriedade | Teste(s) | O que o teste afirma |
|---|---|---|
| Cookie de sessão com nome e `Path` distintos por superfície | `TestCookieNameAndPathDifferPerSurface` (internal/auth/session_test.go) | O cookie da superfície interna e o do portal têm nome e caminho diferentes, construídos a partir do mesmo helper. |
| Cookie do portal nunca é enviado à aplicação interna | `TestPortalCookieNotSentToInternalPathThroughRealCookieJar` (internal/auth/session_test.go) | Usando um `http.CookieJar` real (não uma leitura manual de atributo), o cookie do portal não é anexado a uma requisição contra o caminho da superfície interna. |
| Cookie de CSRF também tem nome e caminho distintos por superfície | `TestCSRFCookieNameDiffersFromInternalSurface`, `TestCSRFCookiePathIsRootNotPortal` (internal/portal/middleware_test.go) | O cookie de CSRF do portal usa um nome próprio e `Path=/`, nunca o caminho da superfície interna. |
| `peart-portal` não importa `internal/httpapi`, nem transitivamente (task C-04) | `TestPortalBinaryNeverLinksInternalHTTPAPI` (internal/portal/import_isolation_test.go) | O fecho transitivo de dependências de `cmd/peart-portal` (`go list -deps`, chamado pelo próprio teste) nunca inclui `internal/httpapi`; uma edição futura que introduza o import, direto ou indireto, quebra o CI em vez de só violar a política em silêncio. Comprovado ao escrever este teste: um import temporário de `internal/httpapi` em `internal/portal/auth.go` fez o teste falhar, revertido depois. |
| Nenhuma rota registrada nos dois roteadores | `TestRouterBuildFailsOnRouteWithoutAuthorization` (internal/httpapi/router_test.go e internal/portal/router_test.go) | Prova a negação por padrão (linha abaixo), não a disjunção de rotas entre os dois roteadores diretamente; não há teste dedicado a "nenhum padrão de rota aparece nos dois". |

### 3.2 Autenticação

| Propriedade | Teste(s) | O que o teste afirma |
|---|---|---|
| Senha com Argon2id, hash distinto a cada chamada (sal não reaproveitado) | `TestHashPasswordTwiceProducesDifferentHashes` (internal/auth/password_test.go) | Duas chamadas de `HashPassword` para a mesma senha produzem hashes diferentes. |
| Parâmetros de Argon2id vêm de configuração | `TestHashPasswordUsesRequestedParameters` (internal/auth/password_test.go) | O hash produzido reflete os parâmetros de custo passados, não uma constante fixa no código. |
| Comparação de hash em tempo constante | Verificação: código citado, não teste dedicado — `VerifyPassword` (internal/auth/password.go) usa `subtle.ConstantTimeCompare`; `VerifyTOTP` e `RecoveryCodeMatches` (internal/auth/totp.go) e `TokenMatches` (internal/auth/session.go) fazem o mesmo para código TOTP, código de recuperação e hash de sessão. Nenhum teste mede tempo de execução (o que seria estatisticamente frágil); a garantia vem de revisão de código nesse ponto específico. |
| TOTP RFC 6238, passo de 30 segundos | `TestGenerateTOTPUsesRFC6238TimeStep` (internal/auth/totp_test.go) | O código gerado usa o passo de tempo de 30s definido pela RFC. |
| Tolerância de uma janela, código não reutilizável | `TestVerifyTOTPRejectsReusedCodeAndAcceptsPreviousWindowExactlyOnce`, `TestVerifyTOTPRejectsFutureWindowCode` (internal/auth/totp_test.go) | Um código da janela anterior é aceito uma única vez; o mesmo código não é aceito de novo; um código da janela seguinte (futura) é rejeitado. |
| Segredo TOTP de conta interna cifrado em repouso com a identidade mestra (ADR 0009, task C-02) | `TestConfirmAccountEnrollmentEncryptsTOTPSecretForMaster` (internal/auth/account_test.go), `TestInternalAccountTOTPSecretIsEncryptedAtRestAndLoginStillWorks` (internal/httpapi/auth_test.go) | `totp_secret_enc` de uma conta interna nunca é o segredo em claro, é ciphertext `age`; decifrar com a mesma identidade mestra recupera o segredo original, e o login TOTP interno completo (gerar, cifrar, gravar, ler, decifrar, verificar) funciona ponta a ponta. |
| Decifrar segredo interno com identidade mestra errada é recusado | `TestConfirmAccountEnrollmentRejectsWrongMasterIdentity` (internal/auth/account_test.go), `TestCompleteTOTPRejectsSecretEncryptedForADifferentMasterIdentity` (internal/httpapi/auth_test.go) | A autenticação do `age` recusa a identidade errada em vez de devolver lixo; `CompleteTOTP` dobra essa falha na mesma resposta genérica de código inválido. |
| Segredo TOTP de conta de portal permanece em claro, por desenho (ADR 0009, ADR 0007) | `TestGetPortalCredentialReturnsSecretAsStored` (internal/store/account_test.go), `TestPortalTOTPSecretStaysPlaintextAndLoginStillWorks` (internal/portal/handlers_test.go) | O portal nunca detém a identidade mestra; cifrar para uma identidade que o próprio verificador não possui tornaria o segundo fator do portal irrecuperável. `totp_secret_enc` de uma conta de portal é devolvido exatamente como gravado, e o login TOTP do portal continua funcionando — não é uma lacuna, é a assimetria que o ADR agora documenta explicitamente. |
| Códigos de recuperação guardados como hash, invalidados no uso | `TestConsumeRecoveryCodeMarksUsedAndRejectsSecondUse`, `TestRecoveryCodeMatchesAcceptsCorrectAndRejectsWrong`, `TestGenerateRecoveryCodeProducesDistinctCodes` (internal/auth/totp_test.go) | Um código de recuperação usado uma vez é recusado na segunda tentativa; a verificação nunca compara o código em claro armazenado (é hash). Estes provam a primitiva pura, em memória; ver a linha abaixo para a redenção real, contra o banco, em `POST /auth/totp`. |
| Código de recuperação resgatável no login, uso único mesmo sob concorrência (task C-05, contrato já previsto em api/openapi.yaml) | `TestConsumeRecoveryCodeMarksUsedAndReturnsTrue`, `TestConsumeRecoveryCodeSameCodeTwiceFailsSecondTime`, `TestConsumeRecoveryCodeWrongCodeReturnsFalseNoWrite`, `TestConsumeRecoveryCodeConcurrentConsumptionOnlyOneWins` (internal/store/recovery_code_test.go); `TestCompleteTOTPWithValidRecoveryCodeEstablishesSession`, `TestCompleteTOTPWithRecoveryCodeIsSingleUse`, `TestCompleteTOTPWithWrongRecoveryCodeFailsGeneric`, `TestEnrollThenLoginWithRecoveryCodeOverHTTP` (internal/httpapi/auth_test.go) | Um código real e não usado estabelece sessão em `POST /auth/totp`, via `recovery_code` em vez de `code`; o mesmo código apresentado de novo, ou um código nunca emitido, falha com o mesmo erro genérico que um código TOTP errado já dá. O `UPDATE ... WHERE used_at IS NULL` com checagem de linhas afetadas garante uso único mesmo sob duas requisições concorrentes apresentando o mesmo código — provado com goroutines reais, não só sequencialmente. O teste de ponta a ponta inscreve uma conta de verdade, pega um dos códigos que a inscrição de fato devolve, e loga com ele pela rota HTTP real. |
| Verificação de TOTP limitada em taxa por conta, nas duas superfícies | `TestCompleteTOTPLimitIsPerAccountAndSurvivesAFreshChallengeFromAnotherOrigin`, `TestCompleteTOTPLockoutOfOneAccountLeavesAnotherAlone`, `TestCompleteTOTPRefusalWhileLockedIsByteForByteTheWrongCodeRefusal`, `TestCompleteTOTPSucceedsOnceTheDelayPassesAndTheSuccessClearsTheCount`, `TestCompleteTOTPCountsARecoveryCodeAttemptInTheSameCounter` (internal/httpapi/auth_test.go); `TestPortalCompleteTOTPLimitIsPerAccountAndSurvivesAFreshChallengeFromAnotherOrigin`, `TestPortalCompleteTOTPLockoutOfOneAccountLeavesAnotherAlone`, `TestPortalCompleteTOTPSucceedsOnceTheDelayPassesAndTheSuccessClearsTheCount` (internal/portal/auth_test.go), `TestPortalCompleteTOTPRefusalWhileLockedIsTheSameRefusalAsAWrongCode` (internal/portal/handlers_test.go) | `CompleteTOTP` consulta e alimenta um contador por conta, com a chave `totp:<email>` e a mesma forma `IsLocked`/`RecordFailure`/`RecordSuccess` que a `Login` usa. O primeiro varia a origem e emite um `challenge_id` novo entre as tentativas, que é o que o atacante de posse da senha faria, e prova que nem a origem diferente nem o sucesso da senha destravam; o segundo prova que a trava de uma conta não alcança outra; o terceiro compara status e corpo byte a byte entre a recusa por trava e a de um código errado, sobre a rota real; o quarto prova que o sucesso zera a contagem, medido pelo atraso progressivo que dobraria se não zerasse; o quinto prova que o código de recuperação conta no mesmo contador e que um código válido recusado sob trava não é consumido. O bloco do portal (task THE-PORTAL-SECOND-FACTOR-IS-LIMITED-TOO) afirma as mesmas quatro primeiras propriedades contra `internal/portal.AuthService`, com um caminho a menos, porque conta de cliente não tem código de recuperação (ADR 0009); lá o teste de igualdade das recusas corre sobre o router real, e a conta que fica alheia à trava da outra é atacada do mesmo endereço, de modo que uma chave de origem no lugar da chave de conta reprovaria. Os dois processos não compartilham contador: cada binário constrói o seu `auth.NewInMemoryAttemptTracker`, então o namespace `totp:` de um é independente do outro. Até a task THE-SECOND-FACTOR-IS-LIMITED-PER-ACCOUNT esta linha citava os testes do limitador genérico, que provavam o limitador e não a propriedade: o único limite na rota era por IP, e no portal isso valeu até a task seguinte. |
| Limite por IP na rota do segundo fator, independente do limite por conta | `TestTOTPRouteStillLimitsPerClientIPAcrossDifferentAccounts` (internal/httpapi/auth_test.go), `TestRateLimiterAllowsUpToLimitThenRejects`, `TestRateLimiterTracksKeysIndependently`, `TestRateLimiterMiddlewareReturns429` (internal/httpapi/middleware_test.go) | Onze tentativas do mesmo IP contra onze contas distintas, nenhuma conta tocada duas vezes, recebem 401 até a décima e 429 na décima primeira: o 429 só pode vir do limitador por IP da rota. Os outros três provam o limitador genérico em si. |
| Tentativas de login limitadas por conta e por origem, com atraso progressivo | `TestLoginLockoutIsPerAccountAndPerOrigin` (internal/portal/auth_test.go), `TestProgressiveDelayDoublesAndCaps` (internal/auth/ratelimit_test.go) | O bloqueio é chaveado por conta e por origem separadamente; o atraso dobra a cada tentativa falha até um teto. |
| Mensagem de erro idêntica para conta inexistente e senha incorreta | `TestLoginWrongPasswordReturnsGenericError`, `TestLoginNoSuchAccountReturnsSameGenericError`, `TestLoginDeactivatedAccountReturnsSameGenericError` (internal/portal/auth_test.go) | As três situações (senha errada, conta inexistente, conta desativada) retornam a mesma mensagem genérica ao cliente. |
| Tempo de resposta não permite enumeração de conta | Verificação: teste vivo (pentest), ainda pendente — nenhum teste mede diferença de tempo entre os três casos acima; seria um teste estatisticamente frágil em CI. |
| Sem credencial padrão; primeiro boot exige criação do administrador | `TestAuthServiceStartBootstrapRefusesOnceAnAdminExists`, `TestStartBootstrapConflictOnceAnAdminExists` (internal/httpapi/auth_test.go), `TestAdminSetupFullFlowOverBrowser` (internal/webtest/bootstrap_test.go) | O fluxo de bootstrap só pode ser iniciado uma vez; depois de existir um administrador, ele é recusado. O teste de navegador prova o fluxo completo de primeiro acesso, ponta a ponta. |

### 3.3 Sessão

| Propriedade | Teste(s) | O que o teste afirma |
|---|---|---|
| Token de sessão de `crypto/rand`, distinto a cada geração | `TestGenerateSessionTokenProducesDistinctTokens` (internal/auth/session_test.go) | Duas chamadas produzem tokens diferentes. |
| Token armazenado apenas como hash | `TestCreateSessionThenGetByTokenHashRoundTrips`, `TestGetSessionByTokenHashScopesToSurface` (internal/store/session_test.go) | A sessão é recuperada pelo hash do token, nunca pelo valor em claro — o esquema de armazenamento não guarda o token original. |
| Cookie `Secure` reflete o transporte real (HTTP local × HTTPS) | `TestNewSessionCookieSecureFlagMatchesTransport` (internal/auth/session_test.go) | O atributo `Secure` do cookie de sessão segue o parâmetro de transporte, não um valor fixo — evita o problema documentado em `CLAUDE.md` de o Safari descartar cookie `Secure` em `http://localhost`. |
| Sessão invalidada em troca de senha | `TestSetPasswordUpdatesHashAndRevokesSessions` (internal/store/account_test.go) | Trocar a senha de uma conta revoga toda sessão existente dela na mesma escrita. |
| Sessão invalidada em reset de segundo fator | `TestResetSecondFactorDeactivatesClearsAndIssuesNewToken` (internal/store/account_test.go) | Resetar o TOTP de uma conta desativa a conta e revoga sua sessão, junto da emissão de um novo token de inscrição. |
| Sessão invalidada em desativação de conta | `TestDeactivateAccountRevokesSessionsAndPreservesRow`, `TestDeactivateAccountRevokesSessionsOnlyWhenItSucceeds` (internal/store/account_test.go), `TestDeactivateAccountRevokesSessions` (internal/auth/account_test.go) | Os dois primeiros rodam contra o banco real: desativar uma conta revoga a sessão ativa dela, a linha da conta sobrevive, e a revogação acontece dentro da transação de `DeactivateAccount`, porque quando a chamada é recusada, por ser o último administrador ativo, a sessão continua não revogada. O terceiro roda contra o `fakeAccountStore` declarado no próprio arquivo dele, e prova outra coisa: que `auth.DeactivateAccount`, a camada de orquestração, delega ao store em vez de desativar por conta própria. Os sinais que ele lê (`IsActive`, `SessionsRevoked`) são escrita do próprio dublê, então ele não afirma nada sobre o banco nem sobre transação; um dublê não tem transação para desfazer. Nenhum dos dois lados cobre o outro: sem o terceiro, nada prova que a camada acima chega a chamar a função. |
| Token de inscrição pendente invalidado em desativação de conta | `TestTheTokenIssuedBeforeTheWithdrawalIsRefusedAfterIt`, `TestTheWithdrawalInvalidatesOnlyTheTokensStillRedeemable` (internal/store/account_test.go) | Um token de inscrição que era resgatável antes da retirada de acesso passa a ser recusado com `ErrEnrollmentTokenInvalid` depois dela, afirmado pelo erro que o portador encontraria e não pela coluna. O segundo cobre a outra metade da mesma cláusula: token já redimido conserva o `used_at` que tinha, com a data retroagida no setup, porque `formatTime` escreve até o segundo e sem retroagir a comparação passaria contra um `UPDATE` que reescrevesse a coluna. |
| Token de inscrição anterior aposentado por emissão nova | `TestTheLinkIssuedFirstIsRefusedOnceTheSecondIsIssued`, `TestIssuingWithNothingPendingSucceedsAndLeavesTheNewLinkRedeemable` (internal/store/account_test.go) | O primeiro roda os quatro pares de `ResetPassword` e `ResetSecondFactor`: o link emitido primeiro é recusado assim que o segundo é emitido, e o segundo é aceito. O segundo prova a ordem da escrita, que invalidar vem antes de inserir, numa conta sem nada pendente, onde não há emissão anterior em que tropeçar: com a ordem invertida a emissão aposenta o próprio link e a conta fica sem nenhum, que é o modo de falha pior dos dois. |
| Rotação do identificador de sessão na autenticação | `TestEveryAuthenticationGetsItsOwnSessionIdentifier` (internal/httpapi/auth_test.go), `TestTheSessionTableHasOneDoor`, `TestCreateSessionTakesNoIdentifier` (internal/store/session_door_test.go) | Duas autenticações consecutivas da mesma credencial, pelo caminho real de `Login` mais `CompleteTOTP`, produzem identificadores de sessão diferentes, gerados pelo store. O que fecha fixação de sessão é isso mais duas regras de construção, cada uma cobrindo o que a outra não vê: em código de produção de `internal/store` existe exatamente uma inserção na tabela `session`, e ela é a de `CreateSession`; e a assinatura compilada de `CreateSession` não tem parâmetro de identificador, afirmada por reflexão pelo número e pelos tipos dos parâmetros. A primeira regra continua verde quando um parâmetro é acrescentado, a segunda continua verde quando uma inserção nova aparece, e por isso as duas são o mecanismo e nenhuma delas sozinha é a garantia. Alcance declarado: as regras leem SQL escrito como literal neste pacote, então um `INSERT` montado por concatenação, ou um caminho fora de `internal/store`, passa por baixo das duas. |
| CSRF: método seguro dispensa token; método que altera estado exige token sincronizado | `TestCSRFAllowsSafeMethodWithoutToken`, `TestCSRFRejectsStateChangingRequestWithoutToken`, `TestCSRFRejectsMismatchedHeaderAndCookie`, `TestCSRFAcceptsStateChangingRequestWithMatchingTokenIssuedByAnEarlierRequest` (internal/httpapi/middleware_test.go e internal/portal/middleware_test.go, mesmos nomes nas duas superfícies) | GET/HEAD/OPTIONS passam sem token; POST/PUT/PATCH/DELETE sem token, ou com header e cookie divergentes, são recusados; um token emitido por uma requisição anterior é aceito na seguinte. |

### 3.4 Autorização

| Propriedade (invariante) | Teste(s) | O que o teste afirma |
|---|---|---|
| Negação por padrão no boot (invariante 2) | `TestRouterBuildFailsOnRouteWithoutAuthorization` (internal/httpapi/router_test.go **e** internal/portal/router_test.go) | Registrar uma rota sem declarar sua autorização impede a inicialização do roteador, nas duas superfícies. |
| Escopo obrigatório / sem referência direta a objeto (invariante 1) | `TestGetFindingByIdentifierFromAnotherEngagementIsNotFound` (internal/httpapi/finding_test.go), `TestGetEvidenceRenditionNonMemberGetsNotFoundNotForbidden` (internal/httpapi/evidence_test.go), `TestUpdateAttackChainNonMemberGetsNotFound` (internal/httpapi/attackchain_test.go), `TestListCoverageNonMemberGetsNotFoundNotForbidden` (internal/httpapi/coverage_test.go), `TestGetEngagementNonMemberGetsNotFoundNotForbidden` (internal/httpapi/engagement_test.go) | Acessar um recurso de um engajamento ao qual o ator não pertence retorna 404, nunca 403 — a existência do recurso não vaza, e o escopo é aplicado na consulta, não depois dela. O mesmo padrão (`...NonMemberGetsNotFoundNotForbidden` ou `...FromAnotherEngagement...`) se repete em mais de vinte testes por `internal/httpapi/*_test.go` (retest, report, asset, publish, framework, mapeamento de severidade); os cinco acima são a amostra citada pela tarefa que originou este documento. |
| Portal: só revisão publicada é visível, nunca rascunho | `TestPortalIsolationDraftFindingInvisibleToOwner`, `TestPortalIsolationDraftFindingAlsoUnreachableCrossTenant`, `TestPortalIsolationGetFindingPublished` (internal/portal/isolation_test.go) | Um achado ainda em rascunho é invisível mesmo para o dono do engajamento, e a mesma regra vale entre tenants diferentes. |
| Portal: campo `internal_only` nunca é carregado do banco (não é filtrado depois) | `TestGetFindingNeverTouchesInternalOnlyColumns` (internal/portal/read_test.go), `TestFieldVisibilityNeverExposesInternalOnlyEvenIfConfigured` (internal/portal/read_test.go), `TestFindingDetailNeverExposesInternalOnlyContent` (internal/portaltest/browser_test.go, teste de navegador ponta a ponta) | A consulta do portal para um achado nunca inclui as colunas `*_internal_only` na projeção SQL — não é uma questão de o template esconder o campo depois. |
| Portal: só documento liberado é listado e servido | `TestListReportsOnlyReleased` (internal/portal/read_test.go), `TestGetReportContentOnlyReleased` (internal/portal/download_test.go), `TestGetReportDownloadNotFoundWhenUnreleased`, `TestListReportsOnlyShowsReleased` (internal/portal/handlers_read_test.go, internal/portal/handlers_evidence_test.go) | Documento gerado e não liberado não aparece na listagem do portal e não é baixável pelo identificador direto. A verificação é feita duas vezes, na listagem e no download, e não uma só na listagem. |
| Liberação automática de trava de edição nunca força a de outra pessoa | `TestAutomaticReleaseNeverForcesAnothersLock`, `TestReleaseFindingLockByAdminForceReleasesAnyonesLock`, `TestReleaseFindingLockByNonHolderNonAdminForbidden` (internal/httpapi/lock_test.go) | A liberação que o cliente web dispara sozinho pede apenas a própria trava e deixa intacta a de outro usuário, mesmo quando quem está logado é administrador; a liberação forçada continua existindo como gesto explícito de administrador. |
| Portal: só engajamentos do cliente vinculado à conta | `TestPortalIsolationGetEngagement`, `TestPortalIsolationListFindings`, `TestPortalIsolationOwnDataStillReachable` (internal/portal/isolation_test.go), `TestGetEngagementNotFoundForOtherClient` (internal/portal/read_test.go), `TestGetRenditionNotFoundForOtherClient` (internal/portal/handlers_evidence_test.go) | Uma conta de cliente nunca alcança engajamento, achado ou rendition de outro cliente; os próprios dados continuam alcançáveis (não é um bloqueio geral por engano). |

---

## 4. Conteúdo hostil

| Propriedade (seção) | Teste(s) | O que o teste afirma |
|---|---|---|
| HTML bruto tokenizado como texto, não interpretado nem omitido (4.1, 4.3 — a armadilha do goldmark) | `TestPayloadHTML` (internal/content/corpus_test.go) | Para cada payload do corpus marcado `preserve` nos contextos `html`/`pdf_html`, o texto sobrevive íntegro no HTML de saída **e** nenhuma tag interpretável aparece na árvore resultante — as duas metades da regra da seção 4.1, verificadas juntas, o que pega exatamente o modo em que uma biblioteca de Markdown com "unsafe" desligado silenciosamente descarta o HTML bruto em vez de escapá-lo. |
| Validação recusa por codificação, nunca por conteúdo parecer hostil | `TestPayloadValidation` (internal/content/corpus_test.go) | Entradas marcadas como `reject` no corpus (bytes inválidos em UTF-8, por exemplo) são recusadas; nenhuma entrada é recusada por "parecer" um ataque. |
| Injeção de fórmula em XLSX neutralizada | `TestPayloadSpreadsheet` (internal/content/corpus_test.go), `TestGenerateXLSXCorpusNeverProducesAFormulaCell` (internal/report/xlsx_test.go) | O primeiro prova a neutralização: um valor iniciado por `=`, `+`, `-`, `@`, tab ou CR recebe o prefixo, e o conteúdo não se perde. O segundo prova a outra metade, a escrita como texto: ele abre a planilha gerada e exige, para todo payload de contexto `xlsx`, que a célula não seja `CellTypeFormula`, que não tenha fórmula associada e que ainda contenha o payload original. A produção escreve com `SetCellStr`, nunca `SetCellValue`. |
| Nome de arquivo sem travessia de caminho, sem CR/LF | `TestPayloadFileName` (internal/content/corpus_test.go), `TestFileNameBoundaries` (internal/content/boundary_test.go), `TestEvidenceDownloadEscapesFilenameInHeader` (internal/httpapi/evidence_test.go) | Um nome de arquivo com `../`, `/` ou quebra de linha não produz um `Content-Disposition` malformado nem escapa do diretório de destino. |
| Sequências ANSI neutralizadas antes de qualquer saída de terminal | `TestPayloadTerminal` (internal/content/corpus_test.go), `TestRunUserListEscapesEveryControlIntoOneLineAndKeepsTheNameReadable` (cmd/peart/user_test.go), `TestWritefNeutralisesAControlTheArgumentPassCannotReach` (cmd/peart/output_test.go, com gêmeo em cmd/peart-portal/output_test.go) | O primeiro prova a função: uma sequência de escape ANSI presente no valor de um campo não chega íntegra à saída destinada a terminal. O segundo prova o caminho, que é onde a propriedade vale ou não vale: o `peart user list` lê `display_name` do banco e imprime a tabela, e nenhum ESC, retorno de carro ou tabulação cru sai dali; o nome aparece inteiro com o controle visível (`\e[2J`, `\n`, `\r`), uma linha por conta, e o acento e o caractere de largura dupla intactos. O terceiro prova a metade que os dois primeiros não alcançam: a fronteira de escrita sanitiza duas vezes, e a passagem sobre a linha já formatada é a única que vê valor que não é `string` nem `error`, como um `Stringer` sob `%s`; o teste chama o `writef` direto com um desses e afirma que nenhum ESC sai, que o corpo da sequência não fica para trás e que a quebra de linha do próprio format sobrevive. Até a task THE-TERMINAL-DEFENCE-GETS-INSTALLED a `content.Terminal` não tinha chamador de produção nenhum, e esta linha citava só o teste da função, que é o caso em que a citação está certa e a propriedade não existe no caminho. |
| Log estruturado nunca grava valor de campo de conteúdo; CR/LF escapados | `TestPayloadLogValue` (internal/content/corpus_test.go) | Um valor com quebra de linha, gravado como campo de log estruturado, não injeta uma linha de log falsa. |
| Cerca de bloco de código do Markdown exportado mais longa que a maior sequência de crases do conteúdo | `TestPayloadMarkdownFence` (internal/content/corpus_test.go), `TestMarkdownFenceEmpty` (internal/content/boundary_test.go) | Um payload contendo várias crases seguidas não escapa do bloco de código no Markdown exportado pelo kit. |
| Link fora do allowlist de esquema (`javascript:`, etc.) vira texto, nunca `href` | `TestPayloadHTML` (internal/content/corpus_test.go), corpus `testdata/payloads/payloads.yaml` id `url-javascript-scheme` | O mesmo teste de contexto HTML cobre o vetor: o texto do link sobrevive, mas nenhum atributo `href="javascript:..."` interpretável aparece na saída. |
| Imagem restrita a `evidence:<id>`, URL arbitrária vira texto | `TestEvidenceImageSurvives`, `TestPayloadHTML` (internal/content/corpus_test.go), `TestGenerateHTMLResolvesAllowlistedEvidenceImage` (internal/report/html_test.go) | Os dois primeiros provam a metade positiva: a referência `evidence:<id>` sobrevive à renderização e é resolvida para o asset local correspondente. A negativa é do `TestPayloadHTML`, que parseia a saída e reprova qualquer `src` de esquema `http` ou `https`, nomeando o vetor de SSRF, sobre os payloads `image-external-host`, `ssrf-metadata-endpoint`, `lfi-file-scheme` e `ssrf-css-import`, exigindo no mesmo caso que o texto do payload continue visível. |
| CSS do tema nunca recebe conteúdo de usuário | `TestGenerateHTMLKeepsUserContentOutOfEveryStyleContext` (internal/report/html_test.go) | O tema é `internal/report/theme.css`, embutido pelo lado Go e injetado em `<style>{{.CSS}}</style>` por `GenerateHTML` (internal/report/html.go); o sidecar recebe HTML que já traz o CSS dentro, então quem decide isto é `internal/report` e não `render/`. Para cada payload `preserve` do corpus com contexto `pdf_html`, o teste gera o documento com o payload em **todo** campo de usuário e afirma duas coisas: que existe exatamente um bloco `<style>` e que ele é, byte a byte, o tema; e que o documento não carrega nenhum atributo `style`. A forma forte foi escolhida de propósito: afirmar que o texto do payload não aparece no bloco valeria para os payloads do corpus e nada diria sobre uma forma que ninguém pensou, enquanto igualdade com o tema não deixa espaço para conteúdo de usuário de forma nenhuma. O que ele **não** afirma é sobre o CSS do portal ou da interface interna, que são outro caminho. |

---

## 5. Pipeline de upload de evidência

| Propriedade (passo) | Teste(s) | O que o teste afirma |
|---|---|---|
| Limite de tamanho por arquivo/requisição | `TestEvidenceUploadTooLarge` (internal/httpapi/evidence_test.go) | Um upload acima do limite configurado é recusado. |
| Tipo detectado por magic bytes, não por extensão ou `Content-Type` do cliente | `TestEvidenceUploadFollowsMagicBytesNotClientClaims` (internal/httpapi/evidence_test.go) | Um arquivo com `Content-Type` ou extensão falsos é classificado pelos bytes reais, não pela alegação do cliente. |
| Allowlist de tipos | `TestIngestRejectsUnsupportedType`, `TestIngestRejectsVideoAsNotYetSupported` (internal/evidence/ingest_test.go), `TestEvidenceUploadRejectsUnsupportedType` (internal/httpapi/evidence_test.go) | Os tipos aceitos são PNG, JPEG, WebP e texto puro, e um tipo fora disso é recusado no ingest e na rota HTTP. Vídeo MP4 e WebM são reconhecidos pelos magic bytes e recusados, que é o passo 3 da seção 5 de `docs/security.md` como ele ficou na task THE-POLICY-STOPS-PROMISING-THE-VIDEO-IT-REFUSES; o teste do meio afirma a recusa de um MP4 e afirma também qual erro a recusa carrega, por `errors.Is` contra `ErrVideoNotSupported`, de modo que um MP4 caindo no caso genérico do switch reprova em vez de passar. |
| Dimensão verificada antes da decodificação completa (bomba de descompressão) | `TestIngestRejectsAbsurdImageDimensionsBeforeDecoding` (internal/evidence/ingest_test.go) | Uma imagem cujo cabeçalho declara dimensões absurdas é recusada sem decodificar o arquivo inteiro. |
| Reencode obrigatório destrói payload embutido | `TestIngestAcceptsPNGAndReencodesToPNG`, `TestIngestAcceptsJPEGAndReencodesToJPEG`, `TestIngestAcceptsWebPAndReencodesToPNG`, `TestIngestReencodePNGStripsPayloadAfterEndMarker` (internal/evidence/ingest_test.go) | Toda imagem aceita é decodificada e recodificada; um payload anexado depois do marcador de fim de um PNG não sobrevive ao reencode. |
| Nome em disco aleatório (ULID), sem parte do nome original | `TestEvidenceOnDiskIsNamedByTheGeneratedIdentifierOnly` (internal/store/evidence_test.go) | `CreateEvidence` monta o caminho como `engagementID + "/" + id`, com `id` vindo de `s.ids.NewULID`. O teste grava evidência com o nome original `acme-prod-db-dump-SEGREDO.png` e afirma as duas coisas separadamente: que o caminho resultante não contém **nenhum fragmento** do nome original (cada pedaço conferido à parte, porque um caminho montado como `id-original` não conteria a string inteira e mesmo assim a nomearia), e que contém o identificador gerado e o engajamento. A primeira é a propriedade de privacidade, sobre o que uma listagem de diretório ou um backup mostra; a segunda é o invariante 17, nenhum caminho de arquivo derivado de dado de usuário. O que ele **não** afirma é sobre o conteúdo do arquivo, que é assunto da linha de cifragem. |
| Hash SHA-256 e tamanho registrados | `TestCreateEvidenceEncryptsAndPersists` (internal/store/evidence_test.go) | O registro persistido inclui o SHA-256 e o tamanho dos bytes como foram gravados, que são o ciphertext `age` e não o arquivo enviado. É assim de propósito: é esse digest que o `peart fsck` confere, o que lhe permite verificar a integridade do armazenamento sem nunca precisar da chave mestra. Como o `age` é aleatorizado, o digest não é reproduzível a partir do arquivo original, de modo que conferi-lo contra o arquivo enviado nunca fecha. |
| Cifragem antes da gravação | `TestCreateEvidenceEncryptsAndPersists`, `TestWriteEvidenceContentDecryptsToOriginalBytes` (internal/store/evidence_test.go), `TestEncryptFileThenDecryptFileRoundTrips`, `TestDecryptFileRejectsWrongIdentity`, `TestDecryptFileRejectsTamperedCiphertext` (internal/crypto/file_test.go) | Os três primeiros provam que o arquivo em disco não é o plaintext, que o conteúdo volta idêntico ao passar por `WriteEvidenceContent`, e que o ciphertext não contém o plaintext. A exclusividade, só voltar ao conteúdo original com a identidade correta, é dos dois últimos: decifrar com outra identidade de engajamento é recusado, e um único byte virado no meio do ciphertext também. |
| Armazenamento em diretório 0700, sem bit de execução | `TestOriginalEvidenceStaysClosedToTheGroup` (internal/store/served_mode_test.go) | `CreateEvidence` (internal/store/evidence.go) cria o diretório com `os.MkdirAll(..., 0o700)` e o arquivo com `os.OpenFile(..., 0o600)`, e o teste roda sob umask conhecida, cria evidência de verdade e faz `os.Stat` nos dois. Afirma duas coisas por caminho: que nada está aberto para grupo nem para outros (`Perm()&0o077 == 0`) e que o modo é **exatamente** 0700 no diretório e 0600 no arquivo. As duas juntas é que cobrem a propriedade: a primeira sozinha aprova um arquivo 0700, que fecha grupo e outros carregando justamente o bit de execução que a linha diz não existir, e aprova um diretório 0500. A asserção de modo exato entrou por esta tarefa, e foi vista reprovando contra as duas mutações. |
| Entrega por handler autenticado com `Content-Disposition: attachment`, `X-Content-Type-Options: nosniff`, tipo MIME fixo | `TestEvidenceListDownloadDeleteRoundTrip`, `TestEvidenceRoutesNonMemberGetsNotFoundNotForbidden` (internal/httpapi/evidence_test.go), `TestEveryDeclaredAuthorizationIsEnforced` (internal/httpapi/authorization_enforced_test.go) | O download de um arquivo de evidência recém-criado retorna `nosniff`, `Content-Type` derivado da detecção do ingest (não `application/octet-stream`) e `Content-Disposition: attachment` nomeando o arquivo original. A metade "handler autenticado" é dos dois últimos: quem não é membro do engajamento recebe 404, e não 403, nas cinco rotas de evidência, a de conteúdo entre elas; e toda autorização que uma rota declara é exercida na rota registrada. |
| `Content-Security-Policy: sandbox` na entrega | `TestGetRenditionServesBytesWithAttachmentHeaders` (internal/portal/handlers_evidence_test.go), `TestEvidenceListDownloadDeleteRoundTrip` (internal/httpapi/evidence_test.go) | As duas entregas são afirmadas. No portal, a de rendition exige o cabeçalho ao lado de `nosniff`, `attachment` e do `Content-Type` detectado. Na superfície interna, a de conteúdo original (`getEvidenceContentHandler`, internal/httpapi/evidence.go) exige o mesmo cabeçalho, no mesmo download que já afirmava os outros três. |

---

## 6. Renderização de PDF

| Propriedade (camada) | Teste(s) | O que o teste afirma |
|---|---|---|
| Camada 1 — HTML gerado não emite referência externa | `TestGenerateHTMLNeverEmitsNetworkOrFileReference` (internal/report/html_test.go) | O HTML produzido pelo gerador de relatório não contém nenhuma referência de rede ou de arquivo fora dos assets locais resolvidos. |
| Camada 2 — `url_fetcher` do sidecar rejeita esquema de rede e `file://` fora do diretório do job | `test_network_schemes_are_refused`, `test_a_url_with_no_scheme_is_refused`, `test_file_url_with_a_host_is_refused`, `test_a_path_that_does_not_exist_is_refused`, `test_an_absolute_path_outside_the_job_is_refused`, `test_a_path_that_climbs_out_and_back_is_refused`, `test_a_symlink_inside_the_job_pointing_out_is_refused`, `test_a_directory_is_refused`, `test_the_job_root_itself_is_refused`, `test_a_symlink_inside_the_job_pointing_inside_is_allowed`, `test_a_contained_file_is_returned_with_its_mime_type` (render/test_app.py) | `make_url_fetcher` é exercitado contra URL hostil, pela suíte própria do sidecar, que roda no grupo `check-render` do portão. Recusa: todo esquema de rede, URL sem esquema, `file://` com host, caminho inexistente, caminho absoluto fora do job, caminho que sai do job e volta, link simbólico dentro do job apontando para fora, diretório, e a própria raiz do job. Aceita: link simbólico que aponta para dentro, e arquivo contido, com o tipo MIME certo. As duas últimas importam tanto quanto as recusas, porque um fetcher que recusasse tudo satisfaria uma lista só de recusas sem servir o relatório. Esta é a camada 2 de três, e `docs/adr/0005` registra que ela não é a defesa principal: a CVE-2025-68616 mostrou esta camada falhando em silêncio uma vez. |
| Camada 3 — processo de renderização sem saída de rede | Verificação: teste vivo (pentest) / configuração de infraestrutura, ainda pendente — é uma propriedade do Compose (`internal: true`) ou da unit do systemd (`PrivateNetwork=yes`), não algo que um teste de unidade Go ou Python confirme. |
| Camada 3 — o sidecar é alcançável sem afrouxar o isolamento, pelo descritor que a unit de socket entrega (ADR 0020) | `TestSidecarServesOnTheSocketItWasHanded`, `TestSidecarStillBindsItsOwnPortWithoutActivation` (internal/report/sidecar_socket_test.go) | O `app.py` atende requisições num socket que já estava ouvindo quando lhe foi entregue por `LISTEN_FDS`, e volta a fazer `bind` por conta própria quando nenhum descritor é passado. O que os testes **não** provam é o lado do systemd: que o filtro `IPAddressDeny=any` não alcance o socket criado fora do cgroup da unit não é verificável na máquina de desenvolvimento, e a verificação é do operador na primeira instalação (`handbook/installation/verifying.md`). |
| Diretório de job como única fronteira entre `peart` e `peart-render`, e só de leitura | `TestCheckDirShare` (internal/report/render_test.go), `TestJobPreparationCarriesTheSharedModes`, `TestRendererWritesNothingInTheJobDirectory`, `TestSidecarRendersARealJobThroughTheSharedDirectory` (internal/report/sidecar_job_test.go) | O diretório de job e os arquivos nele nascem legíveis pelo grupo e sem nada para outros, sem nenhum `chmod` e sem pedir o bit setgid ao kernel; depois de uma renderização real o diretório contém só o que o chamador preparou, porque o PDF volta no corpo da resposta; a preparação recusa um diretório que não carregue o grupo da raiz de trabalho; e um job real atravessa o diretório até um PDF. Os testes rodam como um único usuário: eles provam os modos e o caminho, **não** que um segundo uid leia o que o primeiro escreveu, o que exigiria root. |
| Falha de renderização legível no journal sem vazar nada ao chamador | `TestRenderFailureNamesItselfInTheLog` (internal/report/sidecar_job_test.go) | Um job cujo `index.html` é ilegível faz o sidecar responder 500 genérico, sem caminho nem toolchain no corpo, e registrar localmente a classe da exceção e o caminho — um `PermissionError` diz que é um `PermissionError`. |
| Versão mínima do WeasyPrint (68.0) verificada antes de renderizar | `TestMeetsMinVersion`, `TestClient_CheckVersion`, `TestClient_Render_RequiresVersionCheck` (internal/report/render_test.go) | O cliente Go recusa prosseguir com a renderização se o sidecar reportar versão abaixo de 68.0. |
| Metadados do PDF definidos explicitamente, não herdados | `TestNormalizeMetadata` (internal/report/render_test.go) | O PDF final tem `Title` e `Creator` definidos pelo código a partir do engajamento, não herdados do processo de geração. |
| Tema fixo, sem CSS de usuário | Ver "CSS do tema nunca recebe conteúdo de usuário", na seção 4 | É a mesma propriedade, e passou a ser medida uma vez só em vez de argumentada duas. A linha da seção 4 carrega o teste porque é onde o risco mora, no caminho de geração do documento; esta seção trata do tema como decisão de produto, e repetir a asserção aqui criaria dois lugares para ela divergir. |
| SHA-256 do PDF registrado no manifesto de entrega | `TestFinalizeGeneratedReportWritesPlaintextAndManifest` (internal/store/report_test.go) | O relatório finalizado grava, na mesma transação, o SHA-256, o tamanho, quem gerou e quando. |

---

## 7. Criptografia e gestão de chaves

| Propriedade (seção) | Teste(s) | O que o teste afirma |
|---|---|---|
| Evidências cifradas por padrão (7.1) | `TestCreateEvidenceEncryptsAndPersists`, `TestWriteEvidenceContentDecryptsToOriginalBytes` (internal/store/evidence_test.go) | Já citado na seção 5: todo arquivo de evidência é gravado cifrado. |
| Renditions client-facing guardadas em texto claro, por desenho (7.1, 13, task C-03) | `TestGenerateRenditionsCreatesFileAndRow` (internal/store/rendition_test.go), `TestGetRenditionContentRefusesEncryptedArtifact` (internal/portal/download_test.go) | `r.EncScheme` é `"none"`, nunca cifrado: o portal não tem identidade mestra e precisa ler o arquivo diretamente (comentário do próprio teste). O segundo teste confirma o reverso: se uma rendition estivesse cifrada, o portal a recusaria em vez de decifrá-la — nunca teve essa capacidade. Não é mais tratado como divergência: `docs/adr/0008` e `docs/security.md` seções 7.1/13 foram corrigidos para descrever isto como o design real. |
| Relatórios gerados guardados em texto claro, por desenho (7.1, 13, task C-03) | `TestCreateGeneratedReportStartsPending`, `TestFinalizeGeneratedReportWritesPlaintextAndManifest` (internal/store/report_test.go) | `EncScheme` é `"none"` desde a criação da linha pendente e permanece assim ao finalizar; o segundo teste também confere os bytes em disco contra o conteúdo em claro que entrou. Mesma razão das renditions: um relatório liberado precisa ser lido pelo portal, e um relatório interno apenas duplica conteúdo que o banco já guarda em claro. |
| Identidade mestra em arquivo 0600 | `TestSaveWritesMode0600` (internal/crypto/keys_test.go) | O arquivo da identidade mestra é gravado com permissão 0600. |
| Identidade mestra nunca gerada por cima de uma real | `TestEnsureMasterIdentityNeverOverwritesARealKey` (internal/crypto/keys_test.go) | Chamar o mecanismo de "garanta que existe" sobre um arquivo que já contém uma identidade real não a substitui. |
| Identidade por engajamento, chave privada cifrada pela mestra | `TestGenerateEngagementIdentityProducesDistinctIdentities`, `TestWrapThenUnwrapRoundTrips`, `TestUnwrapEngagementIdentityRejectsWrongMaster` (internal/crypto/engagement_test.go) | Cada engajamento tem identidade própria; a versão guardada no banco só é recuperável com a identidade mestra correta. |
| Destruição criptográfica como mecanismo de expurgo | `TestDestroyingWrappedEngagementIdentityMakesPriorCiphertextUnreadable` (internal/crypto/engagement_test.go) | Destruir a identidade cifrada de um engajamento torna o ciphertext anterior permanentemente ilegível, mesmo com a identidade mestra intacta. |
| Cifragem de arquivo por construção de fluxo revisada (age), autenticada | `TestEncryptFileThenDecryptFileRoundTrips`, `TestEncryptFileThenDecryptFileRoundTripsLargerThanReadBuffer`, `TestDecryptFileRejectsTamperedCiphertext`, `TestDecryptFileRejectsWrongIdentity` (internal/crypto/file_test.go) | Ida e volta preserva o conteúdo, inclusive maior que o buffer de leitura; um ciphertext adulterado ou decifrado com a identidade errada é recusado — a autenticação da construção `age` está ativa, não é só cifragem sem integridade. |
| Chave mestra nunca sai no backup | `TestBackupNeverIncludesMasterKey` (internal/store/backup_test.go) | O artefato de backup, mesmo apontando `MasterKeyPath` para dentro de uma das raízes copiadas, nunca inclui esse arquivo. |
| `master_key_path` recusado dentro de qualquer diretório de dados configurado | `TestValidateRefusesMasterKeyInsideAnyDataRoot`, `TestValidatePortalAppliesSameMasterKeyRule` (internal/config/config_test.go) | A configuração recusa subir se o caminho da chave mestra estiver dentro de (ou igual a) qualquer diretório de dados, nas duas superfícies. |
| Segredos nunca aparecem em despejo de configuração | `TestMasterIdentityNeverLeaksThroughConfigDump`, `TestEngagementIdentityNeverLeaksThroughConfigDump` (internal/crypto/keys_test.go, internal/crypto/engagement_test.go) | Formatar a identidade mestra ou de engajamento para exibição (`%v`, `%+v`, JSON) não inclui o material de chave. |
| Comando de exportação de chave, com aviso | `TestExportKeyRefusesWithoutKey`, `TestExportKeyRefusesWithoutConfirm`, `TestExportKeyRefusesAnUnreadableKey`, `TestExportKeyPrintsTheIdentityOnStdout`, `TestExportKeyWarnsOnBothPathsThatPrintIt`, `TestExportKeyPrintsNothingOnStdoutUnlessItSucceeds` (cmd/peart/export_key_test.go) | `runExportKey` (cmd/peart/export_key.go) recusa sem `-key`, recusa sem `-confirm`, e recusa uma chave que não consegue ler. No caminho de sucesso a identidade sai em stdout, para poder ser redirecionada, e o aviso de que perder a chave é perder toda a evidência sai em stderr, para não contaminar esse redirecionamento. Os dois últimos testes são os que cobrem o resto da propriedade: que o aviso aparece nos dois caminhos que chegam a imprimir a chave, e que nada além do segredo alcança stdout em caminho nenhum. |
| Rotação de chave documentada como ausente da v1 | Não é uma propriedade testável; é uma limitação declarada em prosa, e a declaração está no `README.md`, no parágrafo que segue o aviso de que perder a chave mestra é perder toda a evidência: rotação de chave está fora da v1, nenhum comando rotaciona a identidade mestra nem a de um engajamento, e a consequência é que uma chave exposta não se troca. É a frase que a seção 7.2 de `docs/security.md` exige que exista. Nenhuma linha de verificação aplicável, e nenhuma guarda afere a frase: busca por texto passaria também por uma menção que afirmasse o contrário. |

---

## 8. Backup e restore

| Propriedade | Teste(s) | O que o teste afirma |
|---|---|---|
| `VACUUM INTO`, nunca cópia do arquivo em uso | `TestBackupRestoreFullCycle` (internal/store/backup_test.go) | O backup usa o mecanismo de retrato consistente do SQLite; o ciclo completo de backup e restore preserva os dados. |
| Backup cifrado por padrão, sem opção de desligar (task C-01) | `TestBackupRequiresMasterIdentity`, `TestBackupArtifactIsEncryptedNotPlainGzip`, `TestRestoreDatabaseRejectsWrongMasterIdentity` (internal/store/backup_test.go) | `Backup` recusa rodar sem uma identidade mestra; o artefato produzido não é um gzip legível em claro (falha `gzip.NewReader`, começa com o cabeçalho STREAM do `age`); restaurar com a identidade errada falha em vez de devolver lixo. Fecha a lacuna que `docs/adr/0016` registrava — ver o próprio ADR, atualizado. |
| Restore separado para banco e para arquivos | `TestRestoreDatabaseAloneDoesNotRequireFiles`, `TestRestoreFilesSkipsRootsThatWerentRequested` (internal/store/backup_test.go) | Restaurar só o banco não exige os diretórios de arquivos; restaurar arquivos não toca raízes não solicitadas. |
| Restore recusa artefato corrompido ou com hash divergente | `TestRestoreDatabaseRejectsCorruptArtifact`, `TestRestoreDatabaseRejectsHashMismatch`, `TestRestoreDatabaseRejectsArtifactWithoutDatabaseEntry` (internal/store/backup_test.go) | Um artefato corrompido, sem a entrada do banco, ou cujo hash não confere com o manifesto é recusado em vez de restaurado silenciosamente. |
| Evidência com arquivo ausente aparece como marcador no relatório, nunca como erro | `TestReportConcludesAndMarksEvidenceWhoseFileIsGone`, `TestReportStillFailsWhenTheRenditionCannotBeRead`, `TestGenerateHTMLMarksAnUnavailableReferenceInBothPlaces` (internal/report/evidence_unavailable_test.go) | Com a linha de rendição no banco e o arquivo removido do disco, a geração conclui e o documento traz um marcador nomeando a evidência, com a legenda preservada ao lado. O marcador aparece nos dois caminhos do gerador: a galeria automática do achado e uma referência `evidence:<id>` digitada à mão no conteúdo. Erro de leitura que não seja ausência de arquivo (modo que proíbe ler, diretório no lugar do arquivo) continua abortando a geração, porque é falha de armazenamento e não restore incompleto. Duas fronteiras, deliberadas: ausência da **linha** de rendição no banco continua sendo salto silencioso, por ser o estado normal de evidência anexada depois da última publicação (`evidence_rendition` tem uma linha por evidência e só `GenerateRenditions` a escreve, na publicação); e a interface ainda não tem marcador, porque a miniatura que ela exibe é o arquivo original e não a rendição. |
| Comando de verificação de integridade lista hash/arquivo divergente | `TestRunFsckReportsHashMismatch`, `TestRunFsckReportsVerificationStatusDivergence` (cmd/peart/fsck_test.go) | O comando `fsck` reporta divergência de hash de arquivo e divergência de `verification_status` calculado. |
| CI executa um ciclo completo de backup e restore | `TestBackupRoundTrip` (cmd/peart/backup_test.go), invocado por `.github/workflows/ci.yml`, job `go`, passo "Backup and restore round trip" | O CI roda especificamente este teste a cada execução, não apenas como parte de `go test ./...`. |

---

## 9. Integridade e trilha de auditoria

| Propriedade | Teste(s) | O que o teste afirma |
|---|---|---|
| Revisão de achado imutável; publicar cria revisão nova | `TestPublishNeverMutatesAnExistingRevision`, `TestPublishCreatesFirstRevision`, `TestPublishRevisionNumbersAreSequentialWithoutGaps` (internal/store/publish_test.go) | Publicar de novo nunca altera uma revisão existente; os números de revisão são sequenciais sem lacuna. |
| Lista de campos alterados entre revisões é calculada | `TestPublishFirstRevisionDiffHasNoPredecessor` (internal/httpapi/publish_test.go), `TestFindingPublishAfterEditShowsChangedFieldsList` (internal/webtest/finding_publish_test.go) | O diff entre a revisão nova e a anterior é produzido pelo próprio sistema, não digitado pelo pentester. |
| Manifesto de entrega: perfil, revisões, data, responsável, SHA-256 | `TestFinalizeGeneratedReportWritesPlaintextAndManifest` (internal/store/report_test.go) | Já citado na seção 6: o manifesto grava todos esses campos na mesma transação que finaliza o relatório. |
| Auditoria é tabela apenas de inserção | `TestAuditEventNeverUpdatedOrDeleted` (internal/store/audit_test.go) | Não existe caminho de código, testado diretamente, que faça `UPDATE` ou `DELETE` sobre um evento de auditoria já gravado. |
| Auditoria sobrevive a expurgo de engajamento e de cliente | `TestAuditEventSurvivesEngagementAndClientPurge`, `TestPurgeEngagementRemovesAllDataDeletesFilesAndKeepsAuditRecord` (internal/store/audit_test.go, internal/store/purge_test.go) | O expurgo remove todo o resto, mas o próprio registro de auditoria do expurgo permanece. |
| Auditoria nunca grava valor de campo de conteúdo | `TestListAuditEventsRouteOmitsInternalOnlyFields` (internal/httpapi/audit_test.go) | A rota de listagem de auditoria não expõe campo de conteúdo interno; a asserção é sobre o que a rota devolve, refletindo o que a tabela guarda (identificadores, não texto de achado). |
| Liberar e retirar documento são idempotentes e auditados | `TestReleaseAndWithdrawReportFullCycle`, `TestReleasingTwiceOverHTTPAnswersWithTheFirstRelease`, `TestWithdrawIsIdempotentOverHTTP` (internal/httpapi/reports_test.go), `TestWithdrawGeneratedReportClearsReleaseAndIsIdempotent` (internal/store/report_test.go) | Liberar o que já está liberado devolve a primeira liberação sem sobrescrever data, responsável ou nota; retirar o que não está liberado não faz nada. O ciclo completo grava os eventos de auditoria de liberação e de retirada. |
| Geração de relatório auditada nos dois desfechos, a falha com a razão do próprio registro | `TestFinalizeGeneratedReportAuditsTheFingerprint`, `TestMarkReportFailedAuditsTheFailure`, `TestMarkReportFailedAuditReasonMatchesTheRow` (internal/store/report_test.go) | A transição para `failed` grava `generated_report.failed` na mesma transação do `UPDATE`, com a mesma superfície, ator e rótulo que o `generated_report.ready` já usava -- a asserção é contra a entrada do `ready`, não contra literais, porque uma falha registrada por outro ator lê-se como outra coisa tendo acontecido. O detalhe é a razão que foi para a coluna `error` e nada além dela. Antes disto só o sucesso era registrado, e a trilha descrevia um sistema em que a geração nunca dá errado. O que os testes cobrem é o caminho que toda falha comum de geração percorre, o `MarkReportFailed`; qualquer transição para `failed` escrita por outro caminho precisaria da sua própria prova. |
| Retirar um documento completo retira os resumos liberados do engajamento | `TestWithdrawingAFullReportTakesReleasedSummariesWithIt`, `TestWithdrawingASummaryTouchesNothingElse` (internal/store/report_withdrawal_cascade_test.go) | A cascata acontece na mesma transação e alcança só o que deve: retirar um resumo não mexe em mais nada. |
| Assinatura externa importada só sobre documento liberado, e só por administrador | `TestImportGeneratedReportSignatureSuccess`, `TestImportGeneratedReportSignatureRequiresAdmin`, `TestImportGeneratedReportSignatureRefusedWhenNotReleased` (internal/httpapi/report_signature_test.go) | O artefato assinado entra como arquivo próprio, com hash próprio, e a importação é recusada para quem não é administrador e para documento ainda não liberado. |
| Regra generativa do que se audita, aplicada aos eventos concretos listados na política | `TestGetEngagementRecordsAuditOnSuccess`, `TestGetEngagementRecordsAuditOnDenial`, `TestGetFindingRecordsAuditOnSuccess`, `TestGetFindingRecordsAuditOnDenial`, `TestGetReportContentRecordsAuditOnSuccessAndDenial` (internal/portal/read_test.go, internal/portal/download_test.go) | Acesso do cliente a engajamento, a achado e a relatório é auditado tanto no sucesso quanto na negação — a categoria 2 da regra ("muda o que o cliente enxerga") aplicada ao acesso de leitura em si. |

---

## 10. Retenção e expurgo

| Propriedade | Teste(s) | O que o teste afirma |
|---|---|---|
| Expurgo remove achados, revisões, coberturas, retestes, evidências, renditions, manifestos | `TestPurgeEngagementRemovesAllDataDeletesFilesAndKeepsAuditRecord` (internal/store/purge_test.go) | Depois do expurgo, nenhuma dessas tabelas ou arquivos permanece para o engajamento, exceto o próprio registro de auditoria do expurgo. |
| Expurgo destrói a chave do engajamento | `TestPurgeEngagementRemovesAllDataDeletesFilesAndKeepsAuditRecord` (internal/store/purge_test.go) | O mesmo teste cobre a destruição da identidade cifrada do engajamento como parte do expurgo. |
| Expurgo exige confirmação explícita, recusa código errado | `TestPurgeEngagementRefusesWrongConfirmationCode` (internal/store/purge_test.go), `TestPurgeEngagementWrongConfirmCode` (internal/httpapi/purge_test.go) | Um código de confirmação incorreto não executa o expurgo, nas duas camadas (store e rota HTTP). |
| Política de retenção (prazo, responsável) registrada como dado do engajamento | `TestRetentionPolicyRoundTripsThroughCreateUpdateAndRead` (internal/store/engagement_test.go), e `TestCloneEngagementCopiesShellAndResetsState` (internal/store/engagement_clone_test.go) para o comportamento na clonagem | O primeiro grava `retention_until` e `retention_owner` na criação, lê de volta, atualiza para valores **diferentes** e lê de novo, afirmando os dois campos em cada uma das quatro etapas. Valores diferentes na atualização de propósito: repetir os mesmos passaria contra um update que ignorasse as duas colunas e deixasse os da criação no lugar. O segundo prova outra coisa, e é por isso que os dois são citados: que um clone **não** herda a retenção, porque ela pertence ao engajamento que de fato aconteceu. O que nenhum dos dois afirma é que a política seja aplicada por algum expurgo automático; não há expurgo automático na v1, e a linha é sobre o dado estar registrado. |

---

## 11. Padrões de instalação segura

| Propriedade | Teste(s) | O que o teste afirma |
|---|---|---|
| Serviço recusa subir em HTTP sem aceite explícito de risco | `TestValidateRefusesInsecureHTTPWithoutExplicitAcceptance` (internal/config/config_test.go) | `tls: false` sozinho é recusado na validação da configuração; `tls: false` com `accept_insecure_http: true` passa. |
| HSTS enviado apenas sobre transporte seguro | `TestSecurityHeadersSendsHSTSOnlyOverSecureTransport` (internal/httpapi/middleware_test.go, internal/portal/middleware_test.go) | O cabeçalho HSTS só é enviado quando o transporte é marcado como seguro, nas duas superfícies. |
| CSP sem `unsafe-inline`/`unsafe-eval`, com `object-src`, `base-uri`, `frame-ancestors`, `form-action` restritivos | `TestSecurityHeadersSetsExpectedHeaders`, `TestCSPHasNoUnsafeInlineOrUnsafeEval` (internal/httpapi/middleware_test.go), `TestWebUISecurityHeaders` (internal/httpapi/webui_test.go) | O CSP emitido contém as quatro diretivas restritivas e não contém `unsafe-inline` nem `unsafe-eval`. |
| `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, `Permissions-Policy` negando exatamente `camera`, `geolocation`, `microphone`, `payment` e `usb` | `TestSecurityHeadersSetsExpectedHeaders`, `TestPermissionsPolicyDeniesExactlyTheExpectedFeatures` (internal/httpapi/middleware_test.go, internal/portal/middleware_test.go) | Os dois primeiros cabeçalhos estão presentes com o valor exato em toda resposta. O terceiro é conferido feature por feature, nas duas direções e nas duas superfícies: feature que sai do cabeçalho e feature que entra nele reprovam, cada uma nomeada. Cada feature é conferida com a lista de permissão vazia, `()`, e não só pelo nome, porque `camera=(self)` nomearia a mesma feature sem negá-la. Até a task THE-POLICY-DOES-NOT-NAME-A-FEATURE-THE-BROWSER-DROPPED a única afirmação era que o cabeçalho não estava vazio, e foi assim que ele continuou nomeando por anos o opt-out do FLoC, feature que o navegador descontinuou e cujo nome um Chrome atual recusa com uma entrada de log de segurança em toda carga de página. |
| Sem `<script>` inline, sem manipulador de evento inline (arquitetura, não configuração) | O `Watcher` de `internal/webtest` e `internal/portaltest` (internal/webtest/watch.go) falha qualquer teste de navegador que observe uma violação real de CSP no console do Chrome — é a verificação viva, contra o navegador real, não uma varredura estática isolada. Complementado por `TestShellHTMLHasNoInlineScriptsOrHandlers` (internal/httpapi) e `TestNoPageHasInlineScriptsOrHandlers` (web/portal/embed_test.go), que varrem o HTML embutido por fonte. | Nenhuma página servida contém `<script>` inline (além do bloco de importmap, isento por desenho) nem atributo `onXxx=`; e nenhum teste de navegador, ao longo de toda a suíte, jamais observou uma violação de CSP real. |
| Limitação de taxa nas rotas de autenticação | `TestLoginLockoutIsPerAccountAndPerOrigin` (internal/portal/auth_test.go), `TestTOTPRouteStillLimitsPerClientIPAcrossDifferentAccounts` (internal/httpapi/auth_test.go), mais os testes genéricos de `RateLimiter` já citados na seção 3.2 | As rotas de login e TOTP das duas superfícies têm limitador por IP aplicado, e a verificação do segundo fator tem, além dele, o contador por conta provado na linha da seção 3.2: são duas perguntas diferentes, um flood de uma origem qualquer que seja o alvo, e tentativas repetidas contra uma conta de onde quer que venham. |
| Limitação de taxa na geração de relatório (rota mais cara do sistema) | `TestReportGenerationRefusesAboveTheLimitPerAccount`, `TestReportGenerationAcceptsUpToTheLimit`, `TestReportListingIsNotRateLimited` (internal/httpapi/reports_rate_limit_test.go) | `POST /engagements/{id}/reports` admite trinta submissões por conta em dez minutos e recusa a seguinte com 429, no mesmo formato de problema que o resto da superfície usa. A chave é a conta e não o endereço: os testes provam os dois sentidos, que esgotar o orçamento de uma conta não afeta outra do mesmo endereço, e que a mesma conta de dois endereços compartilha um orçamento só. Ler os relatórios já gerados não é limitado, e isso também é afirmado. Duas fronteiras declaradas: o contador é em memória, então zera no reinício do processo e não é compartilhado entre instâncias; e por ser por conta ele contém abuso individual, não uso coordenado de muitas contas. |
| Geração de relatório limitada a dois trabalhos simultâneos no sidecar | `test_the_ceiling_is_two`, `test_no_more_than_the_ceiling_renders_at_once` (render/test_concurrency.py) | O `BoundedSemaphore` de `render/app.py` é medido e não presumido: seis submissões concorrentes deixam exatamente duas dentro de `render` ao mesmo tempo, e as outras esperam um slot em vez de serem recusadas. O valor dois é afirmado em separado, para a frase deste documento não poder divergir da constante. |
| Cada chamada ao sidecar é limitada no tempo | `TestNewClient`, `TestClient_Render_TimeoutDestroysJobDir` (internal/report/render_test.go) | `NewClient` recusa um timeout que não seja positivo, incluindo zero e negativo, e cada chamada roda sob `context.WithTimeout` com esse valor. O segundo teste força um sidecar que nunca responde e afirma que a chamada termina por timeout em vez de esperar indefinidamente. |
| Diretório de job removido em todo caminho, inclusive por timeout e por erro | `TestClient_Render_SidecarErrorDestroysJobDir`, `TestClient_Render_TimeoutDestroysJobDir` (internal/report/render_test.go) | O `defer` posterior a `mkdirJob` remove o diretório também quando a chamada termina mal. Os dois testes afirmam que a raiz de trabalho fica vazia depois de um sidecar que responde 500 e depois de um que não responde a tempo: o que um trabalho ocupa em disco vive o tempo de uma chamada, e não há vazamento a limpar depois. |
| Diretório de evidências recusado no arranque quando aberto ao grupo ou a outros | `TestCheckEvidenceRoot`, `TestCheckEvidenceRootAcceptsAMissingPath`, `TestRunServeRefusesAWideOpenEvidenceRoot`, `TestRunServeAcceptsA0700EvidenceRoot` (cmd/peart/evidence_root_test.go) | Um diretório de evidências pré-existente com qualquer bit fora do dono para o processo, nomeando o caminho, o modo encontrado e o `chmod` que resolve; um caminho ausente é aceito, porque a primeira instalação precisa poder criá-lo. O processo recusa em vez de corrigir sozinho: reescrever a permissão que o operador pôs é pior que parar. |

---

## 12. Cadeia de suprimentos e build

Esta seção é majoritariamente imposta por configuração de CI/release, não por função de teste Go —
citada aqui pelo arquivo, pelo job e pelo passo, não pelo nome de uma função de teste, para não
fingir uma cobertura que não é desse tipo. Pelo job e pelo passo, e não pela linha, pela razão que a
introdução dá: a citação por linha deste documento já havia apodrecido quando a regra entrou.

| Propriedade | Verificação | O que garante |
|---|---|---|
| `govulncheck` bloqueia merge | `.github/workflows/ci.yml`, job `vuln`, passo "Gate checks that need govulncheck" (`make check-vuln`) | Toda alteração passa pela varredura antes de poder ser mesclada, e falha do job bloqueia o PR. O job roda o grupo `check-vuln`, que depende do alvo `vuln` do `Makefile`: a varredura é `govulncheck -format json ./...` sob o toolchain fixado, e o veredito não é o código de saída dela, é o de `peart vuln-exception-check` sobre aquele JSON contra `.govulncheck-exceptions`. Duas consequências que a citação anterior escondia: achado de nível de símbolo declarado naquele arquivo, com data de expiração que ainda não passou, não bloqueia; e varredura que falhe sai com 1 sem julgar nada. |
| SBOM gerado e publicado no release | `.github/workflows/release.yml`, job `binaries`, passo "Generate the SBOM" (`make sbom`) | Todo release publica um SBOM junto dos binários. |
| Binários com `-trimpath`, releases assinados (cosign, keyless) | `.github/workflows/release.yml`, job `binaries`, passos "Build linux/amd64 and linux/arm64" (`-trimpath`) e "Sign the checksum manifest and the SBOM (keyless)" (`cosign sign-blob`) | O build de release remove caminho de máquina do binário e assina o manifesto de checksums e o SBOM. |
| Versão mínima do WeasyPrint verificada em runtime, não só declarada | `TestMeetsMinVersion`, `TestClient_CheckVersion` (internal/report/render_test.go), já citados na seção 6 | A verificação é de runtime e não de documentação: o `CheckVersion` consulta o `/healthz` do sidecar, compara a versão relatada com o piso e deixa o `Client` fechado enquanto não a confirmar, de modo que o `Render` recusa em vez de confiar num build que ninguém conferiu. A frequência é uma por processo, e não uma por documento gerado: o `render` interno só chama o `CheckVersion` enquanto `c.verified` for falso, então um sidecar rebaixado depois de um sucesso não é pego por aqui. A outra metade da defesa é o `check_version` do próprio `render/app.py`, que sai em vez de servir abaixo do `MIN_VERSION`, e a concordância entre os dois pisos é aferida pelo `weasyprint-floor-guard`. |
| Dependência nova exige justificativa no PR | Não é uma propriedade testável automaticamente; é processo de revisão humana, declarado em `CONTRIBUTING.md`. Nenhuma linha de verificação aplicável. |

---

## 13-14. O que o PEART não protege / Divulgação de vulnerabilidades

Sem tabela: a seção 13 é uma lista de limitações declaradas, não de propriedades a impor por teste
— o objetivo dela é justamente dizer onde não há controle técnico. A seção 14 descreve processo
(`SECURITY.md`), não código. Nenhuma linha de verificação se aplica a nenhuma das duas.

---

## Lacunas conhecidas

**O estado da verificação não é "nenhuma lacuna conhecida".** A seção 3 foi lida linha a linha e
aquela leitura achou treze linhas que prometiam mais do que o teste citado provava, duas delas por
divergência entre política e código e não por falta de teste. Dessas treze, onze seguem abertas hoje;
as duas divergências foram fechadas no dia seguinte à leitura, por commits que ela própria originou, e
estão nomeadas adiante. As seções 4 a 12 nunca foram lidas assim. A seção abaixo separa três coisas
que são fáceis de confundir e que valem muito diferente: o que foi lido linha a linha e quando, o
que foi apenas reconferido por existência de teste, e o que nunca foi lido de nenhuma das duas
formas.

### O que foi lido linha a linha, e quando

A seção 3 (separação das superfícies, autenticação, sessão, autorização), em 17/11/2026, pela task
THE-CITED-TEST-ASSERTS-WHAT-THE-ROW-CLAIMS: as 38 linhas de tabela, uma a uma, cada teste citado
lido contra a propriedade que a linha promete. As 83 funções de teste que a seção cita existem todas
com o nome citado. Aquelas 38 linhas não são as 38 de hoje: `fce0ffa` removeu uma e `1d36f0a`
acrescentou outra, de modo que o total coincidir é coincidência e não estabilidade. A classificação
daquela leitura, com o que resta aberto dela:

| Veredito em 17/11/2026 | Linhas então | Dessas, abertas em 26/11/2026 |
|---|---|---|
| o teste citado afirma a propriedade da linha | 22 | não é lacuna |
| afirma em parte: o teste prova menos do que a linha promete, ou a terceira coluna descreve mais do que o teste faz | 9 | 9 |
| não afirma: a propriedade está no código e nenhum teste citado a prova | 2 | 2 |
| não afirma: a linha descreve um controle que o código não tem, o que é divergência entre política e código | 2 | 0 |
| a linha não cita teste, e o diz na própria linha | 2 | não é lacuna |
| a linha é aviso e não alegação, o que ela própria declara | 1 | não é lacuna |

A faixa de divergência entre política e código está zerada hoje, e as duas que ela contava foram
fechadas em 18/11/2026, no dia seguinte à leitura e por causa dela. O limite de taxa por conta na
verificação do segundo fator passou a existir na superfície interna em `1d36f0a` e no portal em
`76be681`, sob a chave `totp:<email>` e com teste que fixa a conta, varia a origem e emite desafio
novo entre as tentativas, que é o que faltava: até ali o único limite na rota era por endereço de
origem. E a linha que prometia autenticação de API por token saiu do documento em `fce0ffa`, junto com
a isenção de CSRF por cabeçalho `Authorization` e com a frase de `docs/security.md` que a sustentava,
porque o recurso que as justificava nunca existiu. Nomear defeito que não existe mais não entrega mapa
de nada; o que continua fora é a itemização das onze abertas.

As onze restantes seguem abertas, e isso foi reconferido em 26/11/2026 e não suposto: nenhuma das
onze linhas mudou de texto desde `333e5a0`, e os vinte e seis testes que elas citam têm corpo
idêntico byte a byte entre aquele commit e hoje. A itemização não está aqui, e a ausência é
deliberada por duas razões. A lista completa sai quando a leitura das seções restantes terminar, e
uma lista parcial de onde um controle não é provado lê como completa sem ser, o que é pior para quem
confia nela do que uma contagem honesta.

Essa leitura é datada e não corrente, e carrega duas qualificações que a mantêm assim. Ela foi feita
contra a `main` em `333e5a0`, e desde então mudaram cinco dos arquivos de teste que a seção 3 cita
(`internal/httpapi/auth_test.go`, `internal/httpapi/middleware_test.go`,
`internal/portal/auth_test.go`, `internal/portal/handlers_test.go` e
`internal/portal/middleware_test.go`), por quatro commits, os três de 18/11 citados acima e o
`280047a`, que mudou linha da seção 11 e nenhuma da seção 3. A reconferência de 26/11 leu esses
quatro e os corpos dos testes citados pelas linhas abertas, o que é estreito de propósito: ela
mostra que nada se moveu por baixo daquelas classificações, e não que as classificações estejam
certas. Essa segunda pergunta só uma leitura nova responde. E "afirma" ali quer dizer que o teste
citado prova a propriedade escrita na linha, nunca que o controle resiste a um atacante: essa é a
pergunta do teste vivo, e as linhas que dependem dele seguem nomeadas como tal no corpo deste
documento.

### O que foi apenas reconferido por existência de teste

Em 23/09/2026, uma reconferência parcial, que não repetiu a leitura seção por seção, fez duas coisas:
verificou que todos os 152 testes que este documento então citava ainda existiam com o mesmo nome, e
acrescentou as propriedades de segurança que entraram entre agosto e setembro (liberação e retirada
de documento, cascata de retirada, assinatura externa importada, e liberação de trava que nunca força
a de outro usuário).

Existência com o nome citado é tudo o que isso prova. A guarda que roda a cada `go test`
(`TestSecurityVerificationCitesOnlyRealTests`, `internal/securitydoc/verification_test.go`) mantém
essa garantia contínua para o documento inteiro, e ela também é só isso. Um teste pode existir,
passar, e afirmar menos do que a linha que o cita promete, que é precisamente o que a leitura de
novembro encontrou em treze linhas da seção 3.

### O que nunca foi lido linha a linha

As seções 4 a 12, que são a maior parte deste documento. Nada autoriza supor que a proporção que a
seção 3 mostrou, treze linhas de trinta e oito prometendo mais do que provam, não se repita ali. Essa
leitura tem tarefa própria e ainda não foi feita. Antes dela, o que este documento oferece sobre
aquelas seções é a existência dos testes citados e a leitura de 23/08/2026, que foi por seção e não
por linha.

### As quatro lacunas que foram fechadas

As quatro lacunas que este documento chegou a listar aqui, em revisões anteriores, foram todas
fechadas. Backup nunca cifrado (task C-01, 2026-08-22): `Backup` agora recusa rodar sem uma
identidade mestra e cifra o artefato inteiro com `age`, provado por
`TestBackupRequiresMasterIdentity` e `TestBackupArtifactIsEncryptedNotPlainGzip` (seção 8 acima);
`docs/adr/0016` registra o fechamento. Segredo TOTP de conta interna gravado em claro (task C-02,
2026-08-22): agora cifrado com a identidade mestra, provado pelos testes já citados na seção 3.2
acima; `docs/adr/0009` registra a assimetria (interna cifrada, portal em claro por desenho) como
decisão consciente, não pendência. Renditions e relatórios gerados descritos como cifrados quando
não são (task C-03, 2026-08-22): `docs/security.md` seções 7.1 e 13 e `docs/adr/0008` foram
corrigidos para descrever o texto claro como o design real, pela mesma razão arquitetural do
TOTP — o portal os serve diretamente e nunca detém a identidade mestra — provado pelos testes já
citados na seção 7 acima. Nenhuma barreira automatizada contra `internal/portal` importar
`internal/httpapi` (task C-04, 2026-08-23): `TestPortalBinaryNeverLinksInternalHTTPAPI` agora
verifica o fecho transitivo de dependências do binário do portal a cada `go test`, citada na
seção 3.1 acima.

Isto não é uma alegação de que o sistema é seguro ou auditado, nem a alegação de que toda divergência
conhecida entre o texto de `docs/security.md` e o comportamento real do código já foi reconciliada.
Essa segunda frase esta seção carregou por meses, perdeu em 17/11/2026 e não recupera por ter fechado
as duas: afirmá-la exige ter lido as seções 4 a 12 linha a linha, e isso não foi feito. O que se pode
afirmar é a forma estreita, que é a que ficou escrita acima: duas divergências achadas e fechadas, não
nenhuma divergência aberta. O compromisso que fica é o que sempre sustentou este documento:
divergência achada é reconciliada de um lado ou do outro, ou o código corrigido para cumprir a
política, ou a política corrigida para descrever o código honestamente, e enquanto não for, ela
aparece aqui em vez de desaparecer. Uma leitura nova pode sempre encontrar a próxima; é exatamente
para isso que este documento existe.
