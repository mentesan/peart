# ADR 0010: Sem antivírus no upload de evidência

Status: Aceito
Data: 2026-07-31

## Contexto

Os requisitos iniciais sugeriam validar uploads com ClamAV ou equivalente, além de extensão e tipo
de arquivo. A intenção é correta: upload é uma das superfícies mais exploradas de qualquer sistema
web, e um produto de segurança não pode ser negligente ali.

O que muda a análise é o que este sistema armazena. Em uma ferramenta de pentest, o analista sobe
payload malicioso como evidência porque é exatamente o trabalho dele.

## Decisão

Nenhum antivírus no caminho de upload na v1. A proteção vem de um pipeline de ingestão descrito em
`docs/security.md`, seção 5: limite de tamanho antes de ler o corpo, detecção de tipo por magic
bytes com a extensão e o `Content-Type` do cliente ignorados, allowlist de tipos, verificação de
dimensões antes da decodificação completa, **reencode obrigatório de imagem**, remoção de metadados,
nome em disco aleatório, hash e tamanho registrados, cifragem, e entrega sempre por handler com
`Content-Disposition: attachment` e `nosniff`.

Uma instalação com exigência de política pode habilitar um gancho de verificação externa, desligado
por padrão.

## Alternativas descartadas

**ClamAV no caminho de upload.** Dois problemas. O operacional: um daemon, uma base de assinaturas
com atualização contínua e memória na ordem de gigabyte, o que o torna a dependência mais pesada de
toda a arquitetura em um produto que se pretende simples de instalar. O funcional, que é decisivo:
ele vai bloquear evidência verdadeira, e a reação previsível da equipe é desligar o controle ou
criar exceções amplas, deixando a situação pior do que não tê-lo.

**Antivírus apenas registrando sem bloquear.** Mantém todo o custo operacional e produz um fluxo de
alertas que ninguém lê, o que é ruído com aparência de controle.

## Consequências

O reencode de imagem destrói payload embutido e polyglots de forma mais confiável do que assinatura
de antivírus, e como efeito colateral remove metadados de câmera e geolocalização.

O original enviado não é preservado: o que fica em disco é o resultado do reencode. Isso é
deliberado e precisa estar claro para o usuário, porque significa que uma imagem não é
bit-a-bit idêntica ao que ele subiu.

Arquivos compactados não são aceitos na v1, justamente por não haver como reencodá-los.

A decisão é revisável se surgir exigência regulatória concreta em alguma instalação, e o gancho
externo existe para esse caso sem impor o custo a todos.
