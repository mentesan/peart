# Spike do tema em CSS — tarefa 0.4

Respostas às quatro perguntas, medidas contra `web/theme/report.css` e `web/theme/fixture.html`,
renderizados pelo código de `render/app.py` (a mesma função `render()` que o sidecar expõe por
HTTP), WeasyPrint 68.0, a versão fixada em `render/requirements.txt` quando esta medição foi feita.

**Sobre o ambiente**: as respostas abaixo foram medidas duas vezes. Primeiro localmente, sem
Docker — Pango, gdk-pixbuf, DejaVu e WeasyPrint 68.0 instalados direto no host, chamando a mesma
função `render()` que o handler HTTP do sidecar chama, com o mesmo `url_fetcher` e a mesma
restrição de diretório de trabalho. Depois, com o Colima disponível, contra a imagem real
construída a partir de `render/Dockerfile` via `docker-compose build peart-render`, rodada isolada
(sem o stack completo, que ainda depende de `peart`/`peart-portal`, imagens que não existem), com
o fixture montado em `/work` e o mesmo `POST /render` que a aplicação faria. As duas rodadas
produziram PDF com a mesma contagem de página e a mesma quebra visual em cada ponto verificado —
tabela, imagem larga, cabeçalho e rodapé. A única diferença mensurável foi 214 bytes no arquivo
final, coerente com a fonte DejaVu vir de pacote Debian num caso e do Homebrew no outro, não com
comportamento de layout.

## 1. Como o WeasyPrint quebra tabela entre páginas

Bem, e com uma superfície: a matriz de 36 linhas quebra exatamente entre `2026-014-24` (fim da
página 2) e `2026-014-25` (início da página 3) — nenhuma linha é cortada ao meio, e
`display: table-header-group` no `thead` repete o cabeçalho corretamente na página seguinte, com o
mesmo estilo.

O que não esperava: renderizei a mesma tabela **sem** `break-inside: avoid` em `tr` para comparar,
e a quebra ficou idêntica, byte a byte. O WeasyPrint já evita partir uma linha por padrão. Mantive
a regra explícita mesmo assim — custo zero, e deixa a exigência visível no CSS em vez de depender
de um comportamento implícito do motor que pode mudar entre versões — mas o critério de aceite
"tabela quebra sem cortar linha" não dependia dela neste caso.

## 2. O que acontece com a imagem larga

Sem `max-width: 100%; height: auto`, a imagem de 1800×500px é desenhada no tamanho intrínseco —
muito mais larga que a área de conteúdo — e **é cortada na borda da página**, sem erro, sem aviso,
sem quebrar para uma página seguinte. A metade direita da captura simplesmente não existe no PDF
entregue. Renderizei essa variante para confirmar; a imagem está em
`web/theme/fixture-evidence-wide.png` e o corte é visível no resultado.

Isso importa mais aqui do que num projeto qualquer: uma evidência cortada silenciosamente é o
mesmo tipo de falha que `docs/security.md` seção 4.1 proíbe para texto — conteúdo destruído sem
aviso. Com `max-width: 100%; height: auto` a mesma imagem escala para caber inteira na coluna,
sem cortar nada. A regra é simples; o que não é óbvio é que sem ela o modo de falha é silencioso,
não um erro de renderização que alguém notaria.

## 3. Cabeçalho, rodapé e número de página

Funcionam como esperado, incluindo os dois pontos que eu esperava que dessem problema e não deram:

- `content: var(--footer-text)` dentro de `@bottom-left` resolveu a custom property corretamente
  em todas as 7 páginas. Motor de geração de conteúdo para paged media costuma ter suporte
  incompleto a variável CSS; aqui funcionou de primeira.
- `counter(pages)` (o total de páginas) resolveu para `7` — WeasyPrint faz a passada dupla
  necessária para saber o total antes de desenhar a primeira página, sem configuração adicional.
- `@page :first` suprimiu o cabeçalho de topo só na capa, sem afetar o rodapé, que aparece em
  todas as páginas incluindo a primeira.

## 4. Quanto tempo isso custou

Duas contas separadas, porque são custos de natureza diferente:

**Ambiente** (Pango, gdk-pixbuf, fontes, Poppler para inspecionar o PDF, venv com WeasyPrint
68.0 fixado): um punhado de instalações via Homebrew/pip, a maior parte esperando download —
minutos, não horas, mas é tempo que uma instalação com Docker Compose não paga, porque
`docker compose build` já resolve Pango e HarfBuzz dentro da imagem. Isso é o preço específico de
não ter Docker neste ambiente, não uma medida do custo real do time quando a Fase 7 chegar.

**Renderização em si**: 0.2s em média (5 execuções, 0.194s–0.239s) chamando `render()` direto, sem
HTTP, para as 7 páginas do fixture — tabela de 36 linhas, três achados, uma imagem embutida, um
bloco de código de mais de 70 linhas quebrando página. Via `POST /render` contra o container real
(HTTP mais volume `virtiofs` da VM do Colima mais o próprio WeasyPrint), 0.53s na primeira chamada
e estabilizando em 0.26s–0.32s nas quatro seguintes — a diferença é o round trip de rede e I/O de
volume, não o motor de renderização. Os dois cenários ficam bem dentro da meta de 60s da PRD para
um engajamento de 100 achados, mesmo considerando que aquele caso real tem muito mais conteúdo.

**O CSS em si**: não foi caro. As três coisas que eu esperava que dessem trabalho — quebra de
tabela, cabeçalho/rodapé com contador, imagem larga — funcionaram com uma regra cada, sem
iteração de tentativa e erro. O tempo real foi montar o fixture (três achados, matriz sintética,
imagem larga sintética, bloco de código longo) e verificar visualmente cada página gerada, não
ajustar CSS que não funcionava.

## O que fica registrado para a Fase 7

- `max-width: 100%; height: auto` em imagem de evidência não é estético, é a defesa contra corte
  silencioso de conteúdo. Vale um comentário equivalente em `internal/report/html.go` quando esse
  código existir, e um caso de teste que meça a imagem cortada, não só a existência do arquivo.
- `break-inside: avoid` em `tr` fica no tema por documentar a exigência, não porque tenha sido
  necessário neste teste. Não confiar cegamente nisso sem revalidar se a versão do WeasyPrint
  mudar.
- Nada aqui teve solução impossível ou desproporcional em CSS. Não há nenhum ponto para levar como
  risco à Fase 7 além do já registrado no ADR 0005 (o motor em si, não o tema).
