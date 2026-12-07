# PEART

**Pentest Execution And Reporting Tool.** Ferramenta de execução e relatório de pentest para
consultorias de segurança, auto-hospedada e open source.

**Documentação de uso: [peart.minima.net.br](https://peart.minima.net.br/).** É o handbook do PEART,
de instalação e configuração a operação, uso diário e segurança, em inglês na raiz e em português em
[peart.minima.net.br/pt/](https://peart.minima.net.br/pt/). A fonte dele é `handbook/`.

> **Versões lançadas, com binários, checksums, SBOM e assinatura, estão na [página de
> releases](https://github.com/mentesan/peart/releases).** Para trabalhar no código, comece por
> `docs/`: arquitetura, modelo de dados, contratos de API e política de segurança estão definidos e
> versionados neste repositório.

---

## O problema

Relatório de pentest é produzido em processador de texto. O conteúdo vive em arquivos soltos, as
evidências ficam em pastas paralelas, achados equivalentes são reescritos do zero a cada
engajamento, retestes viram planilha, e a versão exata que o cliente recebeu se perde. O custo
aparece em horas gastas com formatação em vez de análise, em inconsistência entre relatórios da
mesma equipe, e na incapacidade de responder com precisão o que foi entregue e quando.

## A proposta

O PEART separa conteúdo de apresentação. O pentester registra achados, evidências e cobertura de
teste como dado estruturado. O documento é gerado a partir de um perfil que decide o que entra e em
que formato: o mesmo conjunto de achados produz o relatório executivo, o técnico completo, a matriz
em planilha e o relatório de reteste, sem duplicar uma linha de texto.

O cliente acessa um portal somente leitura e acompanha os achados publicados sem esperar pelo PDF.

## O que ele faz

- Engajamentos com múltiplos ativos, vários frameworks de referência adotados e uma metodologia
  de execução
- Achados com evidências anotadas, incluindo tarja de redação aplicada de forma destrutiva
- Publicação por revisão: editar um achado já entregue não altera o que o cliente vê até a
  republicação, e a lista de campos alterados é calculada, não digitada
- Ciclos de reteste com estado de verificação derivado, nunca editado à mão, e resumo de reteste como
  documento próprio em PDF, que congela na geração a referência ao relatório completo que resume
- Cobertura de teste com preenchimento em massa por categoria
- Cadeias de ataque entre achados
- Mapeamento de compliance derivado do CWE do achado: controles NIST 800-53 rev5 e nexo de privacidade
  LGPD/GDPR, por crosswalk curado e versionado, com exclusão explícita do que não se aplica
- Biblioteca de achados reutilizável entre engajamentos
- Geração em PDF, Markdown e XLSX, mais um kit de conteúdo para montagem manual
- Portal do cliente somente leitura
- Backup cifrado, verificação de integridade e expurgo por retenção com destruição de chave
- API pública versionada, para que terceiros construam interfaces próprias

## Como funciona

Dois binários em Go e um sidecar Python, com um arquivo SQLite e um diretório de arquivos.

| Processo | O que é | O que serve |
|---|---|---|
| `peart` | Binário Go | API interna em `/api/v1` e os arquivos da interface do pentester |
| `peart-portal` | Binário Go | API do portal em `/portal/api/v1` e os arquivos da interface do cliente |
| `peart-render` | Sidecar Python | Renderização de PDF, sem rota de rede |

**A API não é um processo separado**, e as interfaces também não. Cada binário expõe a própria API
HTTP e serve, do mesmo endereço, os arquivos estáticos embutidos por `go:embed` da interface
correspondente. Essa interface roda no navegador e conversa por JSON com a API que a entregou.

Servir os dois do mesmo endereço é deliberado: elimina requisição entre origens, o que dispensa CORS
e permite `SameSite` estrito no cookie de sessão. Separar a API em um terceiro processo custaria
mais uma porta e um proxy reverso, sem criar fronteira de confiança nenhuma, porque API interna e
interface do pentester atendem ao mesmo público com a mesma autenticação.

A fronteira de confiança que importa é outra: entre `peart` e `peart-portal`. O portal é exposto à
internet, abre o banco somente leitura, não recebe a chave de cifragem, não enxerga as evidências
originais e não compartilha um único handler com a aplicação interna.

Quem quiser rodar apenas a API, sem interface, usa uma flag e não outro binário.

Para o desenho completo, veja `docs/security.md` e `docs/adr/0007-separacao-das-superficies-http.md`.

## Instalação

Há duas formas, e a escolha é sobre o que você quer rodar. Uma **versão lançada** vem com binário
compilado, checksums e assinatura sigstore verificável, e é o que uma instalação de produção usa: os
artefatos estão na [página de releases](https://github.com/mentesan/peart/releases), e o
procedimento de instalação direta e o de verificação da assinatura estão no handbook, em
[Instalação direta](https://peart.minima.net.br/pt/installation/direct/) e [Verificar a
instalação](https://peart.minima.net.br/pt/installation/verifying/). Não são repetidos aqui de
propósito: o handbook é dono daquele procedimento, e duas cópias divergem.

O que segue é a outra forma, a partir deste repositório, que é o caminho primário e suportado por
Docker Compose e também o que se usa para trabalhar no código.

```
git clone https://github.com/mentesan/peart.git
cd peart
cp config.example.yaml config.yaml
cp .env.example .env               # edite PEART_RENDER_TOKEN com o valor de `openssl rand -hex 32`
mkdir -p secrets && touch secrets/master.key && sudo chown 65532:65532 secrets/master.key
docker compose up -d
```

O `chown` para 65532 é o usuário sem privilégio embutido na imagem base (`distroless/static-debian12:nonroot`),
o mesmo que os processos `peart` e `peart-portal` rodam: sem ele, o processo não consegue escrever a
chave que gera sozinho no primeiro boot, e sem pré-criar o arquivo, o Docker monta um diretório vazio
no lugar dele em vez de um arquivo.

No primeiro acesso o sistema exige a criação do administrador, incluindo a inscrição do segundo
fator. Não existe credencial padrão.

Instalação em máquina sem Docker é suportada com as units de systemd em `deploy/systemd/`, que
carregam o isolamento de rede do renderizador. Esse isolamento não é opcional.

### Desenvolvimento local sem Docker

Para trabalhar no código e testar mudanças interativamente, sem subir o stack completo. Não é um
caminho de produção — falta o isolamento de rede do renderizador que as units de systemd carregam;
use `deploy/systemd/` para isso.

```
cp config.example.yaml config.yaml
```

Em `config.yaml`, ajuste:

- `tls: false` e `accept_insecure_http: true` — sem TLS local, e a alternativa é recusada por padrão
  (`docs/security.md` seção 11).
- `render.base_url: "http://127.0.0.1:8090"` (o valor padrão, `http://peart-render:8090`, só
  resolve dentro da rede do Compose) e `render.work_root` para um diretório real, por exemplo
  `./data/work`.
- `render.token` para um valor gerado (`openssl rand -hex 32`) — o mesmo valor vai para
  `PEART_RENDER_TOKEN` do sidecar, abaixo.

Todo caminho em `config.yaml` precisa já existir antes do primeiro boot, exceto o diretório pai de
`master_key_path`:

```
mkdir -p secrets data/db data/evidence data/renditions data/reports data/logos data/avatars data/installation data/work
```

A chave local vive em `./secrets/master.key`, nunca dentro de `./data`: aponte `master_key_path`
para lá. `./data/db/master.key` (ou qualquer outro caminho dentro de `data/`) é recusado no boot —
docs/security.md seção 7.3, a chave mestra não pode estar no mesmo backup que os dados.

Sidecar de renderização (`render/app.py`), num terminal à parte — no macOS o WeasyPrint precisa do
Pango primeiro (`brew install pango`; em Linux, o pacote equivalente é algo como
`libpango-1.0-0 libpangocairo-1.0-0`, não verificado nesta sessão):

```
cd render
python3 -m venv .venv
source .venv/bin/activate
pip install --require-hashes -r requirements.txt

PEART_RENDER_TOKEN="<o mesmo valor de render.token acima>" \
PEART_RENDER_WORK="$(cd ../data/work && pwd)" \
python3 app.py
```

Banco e binários, cada um no seu próprio terminal:

```
make migrate
make seed        # opcional: popula um engajamento fictício completo
make run         # superfície interna, :8080 por padrão
make run-portal  # superfície do portal, :8081 por padrão — opcional
```

O primeiro acesso a `make run` exige a criação do administrador com TOTP, igual à instalação via
Docker. Reiniciar `make run` depois de um `git pull` que trouxe uma migration nova exige rodar
`make migrate` de novo antes: o processo recusa subir contra um banco desatualizado.

A chave mestra de cifragem fica fora do volume de dados de propósito, para nunca cair no mesmo
backup: em instalação Docker é o arquivo `secrets/master.key` já no host, criado pelo `touch` acima
(bind mount, não um volume só do container); em instalação systemd é o caminho de `master_key_path`
em `config.yaml`. Assim que o primeiro administrador for criado, exporte uma cópia legível do valor
e guarde-a em local separado do backup dos dados:

```
docker compose exec peart export-key -key /etc/peart/master.key -confirm
```

Perdê-la significa perder todas as evidências, sem recuperação.

Rotação de chave está fora da v1. Nenhum comando rotaciona a identidade mestra nem a identidade de um
engajamento: rotacionar exigiria decifrar e recifrar todo o material já cifrado para a chave antiga, e
esse caminho não está implementado. A consequência operacional é que uma chave exposta não se troca, o
material cifrado para ela segue legível por quem tenha a cópia, e a única operação que o PEART oferece
sobre a chave de um engajamento é destruí-la, pelo expurgo por retenção, o que torna aquele material
ilegível para todos, inclusive para a consultoria.

## Segurança

O PEART armazena a lista consolidada de vulnerabilidades ainda não corrigidas dos clientes de uma
consultoria, com passo a passo de exploração e evidências que frequentemente contêm credenciais.
Parte disso fica exposta à internet por decisão de produto, já que o cliente acessa o portal.

`docs/security.md` é normativo e descreve o modelo de ameaça, as fronteiras de confiança, o
tratamento de conteúdo hostil e o modelo de chaves. Ele também declara explicitamente **o que não
está protegido**, porque limitação declarada vale mais do que promessa vaga. Em resumo: o banco de
dados fica em texto claro, o sistema não se defende do operador do host nem do administrador da
instalação, e cifragem de disco no host é recomendada e não substituível pela aplicação.

Para relatar uma vulnerabilidade, veja `SECURITY.md`. Relatos não são discutidos em issue pública
antes da correção.

## Documentação

A tabela abaixo é a documentação de engenharia deste repositório: contratos, invariantes e decisões.
A documentação de uso não está aqui, é o handbook publicado em
[peart.minima.net.br](https://peart.minima.net.br/).

| Documento | Conteúdo |
|---|---|
| `docs/prd.md` | O que o produto faz, para quem, com critérios de aceite |
| `docs/security.md` | Normativo. Modelo de ameaça e requisitos de segurança |
| `docs/security-verification.md` | Rastreabilidade: cada requisito de segurança ao teste que o impõe, ou à lacuna declarada |
| `docs/data-model.md` | Invariantes, máquinas de estado e semântica de exclusão |
| `docs/ux-flows.md` | Histórico: fluxos críticos como foram desenhados para a v1 |
| `docs/adr/` | Por que cada decisão de arquitetura foi tomada |
| `api/openapi.yaml` | Contrato da API interna |
| `api/openapi-portal.yaml` | Contrato da API do portal |
| `migrations/` | Schema, que é a fonte de verdade sobre os dados |
| `CLAUDE.md` | Convenções, invariantes e armadilhas conhecidas |

## Contribuindo

Contribuições são bem-vindas. Leia `CONTRIBUTING.md`: todo commit precisa de `Signed-off-by` (DCO),
e alterações em autenticação, autorização, upload, cifragem ou renderização exigem teste que
demonstre a propriedade de segurança preservada.

Antes de propor mudança em uma decisão de arquitetura, leia o ADR correspondente. Se a mudança se
sustentar, ela vem acompanhada de um ADR novo que substitui o anterior.

## Licença

O PEART é licenciado em duas camadas.

O **código-fonte** está sob a **GNU Affero General Public License v3.0 only
(AGPL-3.0-only)**; veja `LICENSE` e `NOTICE`. Distribuir, ou disponibilizar por rede uma
versão modificada, obriga a oferecer o código-fonte correspondente sob a mesma licença. A
AGPL não impede uso comercial, SaaS de uma versão não modificada, consultoria paga ou
reimplementação independente.

O **conteúdo** em `catalogs/` (frameworks, técnicas e metodologias) está sob
**CC-BY-SA-4.0**; veja `catalogs/LICENSE-CATALOGS` e `licenses/CC-BY-SA-4.0.txt`. Parte é
derivada do OWASP WSTG 4.2 e do OWASP ASVS 5.0 (ambos CC-BY-SA-4.0) e referencia
identificadores CWE da MITRE. Os crosswalks de `catalogs/crosswalks/` são obra original do
projeto sob **CC-BY-4.0**, mais permissiva de propósito.

"PEART" é marca dos PEART Authors; as licenças acima não concedem direitos de marca.
