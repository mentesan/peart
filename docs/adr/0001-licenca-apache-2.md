# ADR 0001: Licença Apache-2.0 com DCO

Status: Substituída por [0019](0019-licenca-agpl-3-only.md)
Data: 2026-07-31

## Contexto

O PEART será publicado no GitHub como projeto open source. A licença precisa ser decidida antes do
primeiro commit público: alterá-la depois exige a concordância de todos os contribuidores, o que na
prática torna a mudança inviável assim que o projeto recebe a primeira contribuição externa.

O público de instalação são consultorias de segurança, que expõem o portal do PEART aos clientes
delas pela internet. Essa característica interage diretamente com licenças de rede.

O WeasyPrint, dependência da geração de PDF, é BSD 3-Clause e não impõe restrição de licenciamento
ao PEART.

## Decisão

Apache-2.0, com procedência de contribuição por **DCO com sign-off** nos commits.

## Alternativas descartadas

**AGPL-3.0.** Impediria que um terceiro oferecesse um fork fechado do PEART como serviço, o que é
atraente. Foi descartada por uma consequência menos óbvia e específica deste produto: como toda
consultoria expõe o portal aos clientes pela rede, qualquer consultoria que modificasse o PEART
passaria a ter obrigação de disponibilizar suas modificações. Isso transforma uma customização
trivial de tema ou de fluxo interno em obrigação jurídica para o usuário-alvo do projeto, e é o
tipo de atrito que faz departamento jurídico de empresa vetar a adoção.

**MIT.** Equivalente na permissividade, mas sem concessão explícita de patente, o que a Apache-2.0
oferece e é relevante em um domínio onde se implementam técnicas conhecidas.

**CLA.** Descartado em favor de DCO. Acordo assinado dá mais garantia jurídica, mas impõe fricção
que afasta o contribuidor ocasional, que é a maior parte da contribuição em projeto pequeno. O
sign-off resolve procedência com custo próximo de zero.

## Consequências

Um terceiro pode criar um fork fechado do PEART e oferecê-lo como SaaS sem devolver nada. Essa é a
contrapartida aceita em troca de adoção e de contribuição corporativa sem atrito jurídico.

Todo commit precisa de `Signed-off-by`, verificado no CI.

Cabeçalho de licença nos arquivos e `NOTICE` conforme a Apache-2.0 exige.
