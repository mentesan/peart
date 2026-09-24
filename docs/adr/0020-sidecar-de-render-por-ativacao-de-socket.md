# ADR 0020: Sidecar de renderização alcançado por ativação de socket

Status: Aceito
Data: 2026-09-24

Estende a [ADR 0005](0005-weasyprint-em-sidecar-isolado.md), que não é editada. A 0005 decidiu o
sidecar isolado e citou `PrivateNetwork` mais `IPAddressDeny` como a forma do isolamento em bare
metal. Ela não disse como o chamador chega até ele, e a resposta óbvia estava errada.

## Contexto

Numa instalação bare metal seguindo os artefatos do repositório, a geração de relatório falhava
sempre. O `peart` discava `http://127.0.0.1:8090` e a conexão nunca completava.

A causa é `PrivateNetwork=yes`. A diretiva dá à unit um namespace de rede próprio, com um loopback
próprio. O `app.py` fazia `bind` em `127.0.0.1:8090` **dentro** desse namespace; o `peart`, no
namespace do host, discava o `127.0.0.1:8090` **dele**. São duas interfaces de loopback distintas
com o mesmo endereço, e nada as liga. O sidecar subia, respondia à própria checagem de saúde de
dentro, e era inalcançável de fora. Nenhum erro dizia isso: a falha chegava como conexão recusada,
que se lê como "o serviço não está de pé".

O defeito valia para toda instalação bare metal, desde sempre. O caminho por container nunca foi
afetado, porque lá o isolamento é uma rede Docker `internal: true`, que continua sendo uma rede
comum entre os dois contêineres.

## Decisão

**O descritor é entregue, e não o isolamento afrouxado.** A unit `peart-render.socket` abre o socket
de escuta no namespace de rede do host e o entrega ao serviço já ouvindo. O `app.py` lê `LISTEN_FDS`
e `LISTEN_PID` e usa o descritor herdado em vez de fazer `bind`; como ele nunca faz `bind`, o
loopback separado do namespace dele deixa de importar. `PrivateNetwork=yes` e `IPAddressDeny=any`
ficam exatamente como a 0005 os deixou.

**O serviço não tem seção `[Install]`.** Habilitar `peart-render.service` sozinho é o estado
quebrado: ele subiria fora de uma conexão, faria `bind` no próprio loopback, e ficaria inalcançável
de novo, em silêncio. Sem `[Install]`, `systemctl enable peart-render.service` falha alto. O que se
habilita é `peart-render.socket`.

**A ordem entre as units é declarada**, com `Requires=` e `After=` do serviço para o socket, e
`Wants=`/`After=` da superfície interna para o socket — `Wants`, porque um renderizador que não sobe
não pode derrubar todo o resto que o `peart` serve.

## Alternativas descartadas

**`IPAddressAllow=localhost` com `PrivateNetwork=no`.** É o conserto que aparece primeiro numa busca,
e é o que um operador faz sozinho quando a geração falha. Ele funciona, e desfaz a camada 3: sem
namespace próprio, o processo que interpreta HTML derivado de conteúdo hostil passa a alcançar todo
serviço no loopback do host, a própria API interna do PEART inclusive. Trocar a terceira camada de
defesa contra a SSRF da CVE-2025-68616 por conveniência de conectividade é exatamente a decisão que
a 0005 existe para impedir. A página de atualização manda remover esse drop-in se ele foi criado.

**Transporte por arquivo, sem socket.** O diretório de job já é compartilhado; o sidecar poderia
observar uma fila de arquivos em vez de escutar. Isso troca uma dependência de systemd por um
protocolo caseiro de sinalização, com as armadilhas de sempre — arquivo parcialmente escrito, job
órfão, ausência de contrapressão — e nenhuma delas vale a pena para evitar uma unit de socket que o
systemd já implementa.

## Consequências

**O que o operador habilita muda.** `systemctl enable --now peart-render.socket`, e nunca o serviço.
Uma instalação anterior precisa de `systemctl disable peart-render.service` no mesmo passo, senão o
serviço habilitado continua subindo por conta própria e voltando ao estado quebrado. Isso está na
página de atualização.

**A primeira conexão sobe o serviço**, e a partida do Python com o WeasyPrint leva alguns segundos.
A checagem que o `peart` faz ao subir é melhor esforço e não fatal, e é refeita preguiçosamente na
primeira geração real, então um aviso de sidecar não verificado logo após o boot se resolve sozinho.

**O comportamento do systemd não é verificável na máquina de desenvolvimento**, que é macOS. O que os
testes deste repositório provam é o lado do `app.py`: que ele usa o descritor quando recebe um, e que
continua fazendo `bind` quando não recebe. Se o filtro de endereços do systemd, aplicado por BPF ao
cgroup da unit, alcança um socket criado fora desse cgroup pelo PID 1 é questão em aberto aqui — a
leitura provável é que não alcança, e é por isso que ativação por socket é o padrão recomendado para
serviços isolados, mas isso não foi medido. A verificação real acontece na primeira instalação, e a
página de verificação traz o procedimento: a linha de log que o `app.py` escreve diz, com estas
palavras e não outras, se o descritor foi herdado.

**Se a conexão não completar mesmo com a linha certa no journal**, o que sobrou é o filtro de
endereços alcançando o socket herdado. A instrução ao operador é não remover `IPAddressDeny=any` nem
`PrivateNetwork=yes` e relatar o caso: é decisão de desenho a tomar, não instalação a remendar.
