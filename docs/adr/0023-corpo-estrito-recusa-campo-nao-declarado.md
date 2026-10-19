# ADR 0023: Corpo de requisição recusa campo não declarado

Status: Aceito
Data: 2026-10-19

## Contexto

Até aqui, um campo que o contrato não declara era descartado em silêncio pelo decodificador. Um
cliente que escrevesse `severty` em vez de `severity` recebia 200, não mudava nada, e acreditava ter
mudado. Num `PATCH` é pior: campo ausente significa "não altere", então o erro de digitação é
indistinguível de uma intenção, e o servidor não tem como saber que foi um e não o outro.

Medido em 19/10/2026: `DisallowUnknownFields` não aparecia em nenhum arquivo Go da árvore. Todo corpo
de requisição passava por dois helpers de uma linha, um por superfície, com 63 sítios de chamada em
`internal/httpapi` e 6 em `internal/portal`.

A decisão é tomada antes da 1.0 por assimetria, e essa é a razão principal: ligar a estritura depois
de alguém integrar quebra quem integrou; desligá-la depois não quebra ninguém. Permissivo agora é
porta de uma via só.

## Decisão

**1. O corpo que carrega campo não declarado é recusado.** Os dois helpers `decodeJSON` passam por
`jsonbody.Decode`, que liga `DisallowUnknownFields`.

**2. A estritura é sobre recusar, não sobre revelar.** A recusa não diz mais do que a rota já dizia
antes dela, e o critério é mecânico: o que o sítio de chamada já escrevia.

Os 61 sítios que já respondiam um problema legível (60 `ValidationFailed` na superfície interna e o
`BadRequest` de `internal/portal/declare.go`) passam a nomear o campo ofensor, com o mesmo status de
sempre, 422 e 400. Os 8 que respondem `Unauthorized` não mudam: três em `internal/httpapi/auth.go` e
cinco em `internal/portal/handlers_auth.go` continuam byte a byte como estavam. A estritura vale para
eles, o corpo é recusado, e a resposta segue opaca, porque nomear um campo ali diria a um chamador
não autenticado quais campos o payload de login declara.

**3. Erro que não é campo não declarado mantém o texto genérico.** A mensagem da biblioteca padrão
para corpo malformado ou tipo errado nomeia tipos Go e deslocamento de byte, e resposta não é lugar
para nenhum dos dois.

**4. O conjunto de chaves conhecidas nunca é lista mantida à mão.** São as tags do struct, lidas pela
biblioteca padrão. Isso vale inclusive onde o decodificador não alcança: um tipo com `UnmarshalJSON`
próprio recebe os bytes e decide tudo, estritura incluída, e o único que existe hoje
(`engagementPatch`) liga a estritura de novo sobre um alias do próprio tipo.

## Consequências

**O padrão de evolução "acrescenta campo no corpo e servidor antigo ignora" deixa de existir.** A
partir daqui, acrescentar campo de corpo é mudança de contrato: o campo entra no spec e no servidor
antes de qualquer cliente mandá-lo. Para um binário em que o front end viaja junto com o servidor
isso não custa nada. Para um integrador externo custa versionamento explícito, e é essa a troca que
a decisão aceita de propósito.

**Um `UnmarshalJSON` novo nasce permissivo.** A estritura do decodificador não entra nele, e quem
escrever o segundo precisa ligá-la como o `engagementPatch` liga. Está escrito no comentário de
`jsonbody.Decode`, e é candidato a guarda em tarefa própria, não aqui.

**O nome do campo sai de uma mensagem e não de um erro tipado.** A biblioteca padrão não oferece tipo
para esse caso. `jsonbody.UnknownField` casa por prefixo e sufixo exatos sobre a mensagem inteira, e
um teste próprio fixa esse texto: se um Go futuro o reescrever, o teste reprova em vez de a extração
degradar em silêncio para a recusa genérica.

## Alternativas consideradas

**Deixar permissivo e documentar.** Recusada pela assimetria acima: é a escolha que não se desfaz.

**Nomear o campo também nas rotas opacas.** Recusada: entregaria a quem não se autenticou a forma do
payload de autenticação, que é precisamente o que a opacidade daquelas rotas existe para evitar.

**Lista de campos conhecidos por rota.** Recusada: registro mantido à mão ao lado da declaração que
ele deveria espelhar, que é o defeito que esta frente de trabalho eliminou três vezes na mesma semana
(o registro de guarda para padrão, o censo com prefixo vencido, as quatro listas de famílias de rota).
