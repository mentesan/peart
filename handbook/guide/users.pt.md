# Usuários, papéis, permissões

A gestão de usuários é só de administrador. Há dois tipos de conta, e a diferença é uma fronteira de
confiança, não uma preferência.

## Contas internas

Contas internas são os pentesters e leads que trabalham na superfície interna. Uma conta interna tem um
papel (administrador ou pentester), e o **TOTP é obrigatório**: a exigência vive no schema do banco,
então nenhuma rota, script ou migração consegue criar uma conta interna ativa sem segundo fator. Códigos
de recuperação são emitidos para o segundo fator, guardados só como hash e invalidados no uso; um
dispositivo perdido é recuperado por eles ou por um reset de administrador.

## Contas de cliente

Contas de cliente alcançam só o portal, somente leitura, para baixar seus relatórios liberados. Elas são
baseadas em senha. O deploy pretendido fica atrás de uma borda que pode impor um segundo fator (por
exemplo o Cloudflare Access), então uma conta de portal é uma credencial de menor valor por desenho: sem
campos internos, sem passo a passo de exploração, somente leitura.

## Convidar uma conta

Não existe credencial padrão. Você convida uma conta, e o PEART emite um link de inscrição de uso único
que a pessoa resgata para definir a senha e, para uma conta interna, inscrever o TOTP. O link é montado a
partir da URL pública configurada da superfície certa (a interna para uma conta interna, o portal para um
cliente), então aponta para onde a pessoa de fato alcança o sistema. Se essa URL pública não estiver
configurada, o PEART recusa fabricar um link e te entrega o token cru com uma instrução, em vez de
imprimir um host que não resolveria.

## Desativar e excluir

Uma conta pode ser desativada (mantida, mas sem conseguir entrar) ou excluída. A proteção contra trancar
a instalação para fora do seu último administrador vive no servidor, que recusa a operação em vez de
depender da interface para prevê-la. Excluir uma conta é recusado quando ela tem histórico que precisa
ser preservado (uma atribuição de lead, autoria de achado), então a interface oferece a ação e o servidor
decide.
