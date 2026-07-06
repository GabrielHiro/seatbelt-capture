# seatbelt-capture

Serviço em Go responsável pela **captura periódica de frames** de uma câmera RTSP,
como parte do sistema de detecção de cinto de segurança (`detector-cinto`).

Este serviço tem uma responsabilidade única: conectar-se à câmera, extrair snapshots
JPEG em intervalos regulares e salvá-los em disco, aplicando limpeza automática por
retenção. Ele **não** processa, analisa ou envia as imagens — um serviço externo
(de terceiros, responsável pela detecção via IA) é quem consome os arquivos gerados.
Adicionalmente, expõe um endpoint HTTP com o stream ao vivo da câmera, para
visualização/diagnóstico humano (não é consumido pelo serviço de detecção).

## Arquitetura

```
seatbelt-capture/
├── main.go               # ponto de entrada: orquestra os componentes e o graceful shutdown
├── config/config.go      # leitura e validação do arquivo config.json
├── capture/capture.go    # laço de captura RTSP via ffmpeg + reconexão com backoff
├── storage/storage.go    # limpeza automática de arquivos expirados (retenção)
├── health/health.go      # servidor HTTP com os endpoints /healthz, /stream e /live
├── stream/stream.go      # stream ao vivo via ffmpeg -c copy (remux H.264, sem recodificar)
├── go.mod
├── Makefile              # build, run, test, docker-build, docker-run, etc.
├── config.json.example   # modelo de configuração (copie para config.json)
└── Dockerfile
```

O serviço sobe quatro goroutines concorrentes, todas encerradas de forma limpa ao
receber `SIGINT`/`SIGTERM`:

1. **Captura** — a cada `capture_interval_sec`, invoca o `ffmpeg` para extrair um
   frame da URL RTSP e salva como `.jpg`. Em caso de falha (câmera offline, rede
   instável, etc.), aplica backoff exponencial (1s → 2s → 4s → ... até 60s) entre
   as tentativas, logando cada uma.
2. **Limpeza (retenção)** — periodicamente varre o diretório de saída e remove
   arquivos `capture_*.jpg` mais antigos que `retention_hours`.
3. **Healthcheck HTTP** — expõe `GET /healthz`, retornando `200 OK` se a última
   captura foi bem-sucedida ou `503 Service Unavailable` caso contrário.
4. **Stream ao vivo HTTP** — expõe `GET /stream` (MJPEG bruto) e `GET /live`
   (página HTML com `<img>` apontando para `/stream`), sob demanda (ver seção
   [Stream ao vivo](#stream-ao-vivo-http)).

## Por que FFmpeg via `exec` (sem CGO)?

Decodificar um stream RTSP H.264/H.265 e extrair um frame como JPEG exige um
decodificador de vídeo completo. As opções em Go puro para isso são limitadas e,
na prática, inviáveis sem CGO (bindings para libav/openh264) ou imaturas para uso
em produção. A abordagem adotada aqui — invocar o binário `ffmpeg` via
`os/exec` — mantém o binário Go 100% `CGO_ENABLED=0` (compilação estática,
fácil de distribuir) e delega a complexidade de decodificação de vídeo para uma
ferramenta madura e amplamente testada.

**Dependência externa obrigatória:** o binário `ffmpeg` precisa estar disponível
no `PATH` do sistema/contêiner em que o serviço roda. O serviço verifica isso na
inicialização e encerra com erro caso não seja encontrado.

## Pré-requisitos

- Go 1.21 ou superior (usa `log/slog` e `sync/atomic.Bool`)
- `ffmpeg` instalado e disponível no `PATH`
  - Debian/Ubuntu: `sudo apt-get install ffmpeg`
  - macOS: `brew install ffmpeg`
  - Alpine (usado no Dockerfile): `apk add ffmpeg`

## Configuração (arquivo `config.json`)

O serviço lê toda a sua configuração de um arquivo JSON, informado via a flag
`-config` (default: `config.json`, no diretório de trabalho atual).

| Campo                    | Obrigatório | Default       | Descrição                                                        |
|--------------------------|:-----------:|---------------|--------------------------------------------------------------------|
| `rtsp_url`               | **sim**     | —             | URL da câmera, ex: `rtsp://user:pass@192.168.1.100:554/stream`     |
| `capture_interval_sec`   | não         | `5`           | Intervalo entre capturas, em segundos                              |
| `output_dir`             | não         | `./captures`  | Diretório onde os `.jpg` são salvos                                |
| `retention_hours`        | não         | `24`          | Arquivos mais antigos que isso são removidos automaticamente       |
| `log_level`              | não         | `info`        | `debug`, `info`, `warn` ou `error`                                  |
| `health_port`            | não         | `8080`        | Porta do servidor HTTP de healthcheck (`/healthz`)                  |

Um modelo com todos os campos está em [`config.json.example`](config.json.example).
Copie e ajuste conforme o seu ambiente:

```bash
cp config.json.example config.json
# edite config.json e preencha rtsp_url com os dados reais da câmera
```

Exemplo de `config.json`:

```json
{
  "rtsp_url": "rtsp://usuario:senha@host:porta/caminho",
  "capture_interval_sec": 5,
  "output_dir": "./captures",
  "retention_hours": 24,
  "log_level": "info",
  "health_port": 8080
}
```

> **Segurança:** a URL RTSP pode conter usuário/senha. O serviço mascara essas
> credenciais antes de escrever a URL nos logs (ex: `rtsp://***:***@host/stream`).
> O `config.json` real (com credenciais) nunca deve ser commitado — ele está no
> `.gitignore`; apenas `config.json.example` é versionado.

## Formato dos arquivos gerados

```
capture_YYYYMMDD_HHmmss_fff.jpg
```

Exemplo: `capture_20260702_143205_123.jpg` (2026-07-02, 14:32:05.123). O
timestamp com milissegundos evita colisão de nomes mesmo em capturas muito
próximas. Cada arquivo é escrito primeiro como `.tmp` e só então renomeado para
`.jpg` de forma atômica — assim, o serviço externo que consome os arquivos nunca
enxerga um `.jpg` parcialmente escrito.

## Stream ao vivo (HTTP)

Além das capturas periódicas em disco, o serviço expõe o vídeo ao vivo da
câmera na porta de healthcheck (`health_port`):

| Endpoint  | Descrição                                                                 |
|-----------|-----------------------------------------------------------------------------|
| `/stream` | MP4 fragmentado (H.264 remuxado, sem recodificação) — para `<video src="/stream">` ou consumir direto (ex: `ffplay`, VLC). |
| `/live`   | Página HTML mínima com `<video src="/stream">`, pronta pra abrir no navegador. |

```bash
# no navegador
http://<host>:8080/live

# ou embutido em outra página
<video src="http://<host>:8080/stream" autoplay muted controls></video>
```

**Como funciona:** cada conexão em `/stream` (ou `/live`) abre sua própria
conexão RTSP com a câmera e roda `ffmpeg -c copy` — ou seja, **remuxa** o H.264
já codificado pela câmera direto para um container MP4 fragmentado, sem
decodificar nem recodificar nada. Isso mantém o custo de CPU desprezível e a
latência mínima (só o overhead de rede + GOP), ao contrário de uma conversão
para MJPEG, que exige decodificar e recodificar cada frame e tende a acumular
atraso crescente em hardware mais limitado. O processo é encerrado assim que o
cliente desconecta.

> **Requisito:** só funciona bem no navegador se a câmera gravar em **H.264**
> (não H.265/HEVC, que a maioria dos navegadores não decodifica nativamente).

> **Atenção:** cada viewer conectado abre **sua própria conexão RTSP** com a
> câmera, além da já usada pela captura periódica. Câmeras baratas que só
> aceitam uma sessão RTSP simultânea podem apresentar falhas intermitentes
> (tanto na captura periódica quanto no stream) com mais de um viewer
> conectado ao mesmo tempo. Use `/live` para diagnóstico pontual, evitando
> múltiplos viewers simultâneos nesses casos.

## Makefile

Todos os comandos comuns estão disponíveis via `make` (rode `make help` para a
lista completa):

| Comando             | O que faz                                                        |
|----------------------|-------------------------------------------------------------------|
| `make build`         | Compila o binário (`CGO_ENABLED=0`)                                |
| `make run`           | Compila e executa localmente, lendo `config.json`                  |
| `make test`          | Roda `go test ./...`                                               |
| `make fmt` / `make vet` | Formatação e checagem estática                                 |
| `make check-ffmpeg`  | Confere se o `ffmpeg` está no PATH                                  |
| `make healthz`       | Faz `curl` no endpoint `/healthz` local                            |
| `make clean`         | Remove o binário e a pasta de capturas locais                      |
| `make docker-build`  | `docker build` da imagem                                           |
| `make docker-run`    | Sobe o container em background montando `config.json`              |
| `make docker-stop`   | Para e remove o container                                          |
| `make docker-logs`   | Acompanha os logs do container (`docker logs -f`)                  |
| `make docker-clean`  | Para o container e remove a imagem local                           |

`make run` e `make docker-run` esperam um arquivo `config.json` na raiz do
projeto (veja a seção anterior).

## Build e execução local (sem Makefile)

```bash
# dentro de seatbelt-capture/
go build -o seatbelt-capture .

cp config.json.example config.json
# edite config.json com os dados reais da câmera

./seatbelt-capture
# ou, para um arquivo de configuração em outro caminho:
./seatbelt-capture -config /caminho/para/config.json
```

Verificar a saúde do serviço:

```bash
curl -i http://localhost:8080/healthz
# ou: make healthz
```

Encerrar de forma limpa: `Ctrl+C` (SIGINT) ou `kill <pid>` (SIGTERM) — o serviço
finaliza a requisição HTTP em andamento e encerra os laços de captura/limpeza
antes de sair.

## Docker

Build da imagem (já inclui o `ffmpeg`) — ou `make docker-build`:

```bash
docker build -t seatbelt-capture:latest .
```

Execução montando o `config.json` (recomendado) — ou `make docker-run`:

```bash
docker run -d \
  --name seatbelt-capture \
  -v $(pwd)/config.json:/app/config.json:ro \
  -p 8080:8080 \
  -v $(pwd)/captures:/app/captures \
  seatbelt-capture:latest
```

O volume `/app/captures` é onde os frames são gravados — monte-o em um diretório
persistente (ou compartilhado com o serviço externo de detecção, se aplicável).

## Logs

Todos os logs são estruturados em JSON via `log/slog`, prontos para ingestão em
ferramentas como Loki, ELK ou CloudWatch. Exemplo de linha de log:

```json
{"time":"2026-07-02T14:32:05.123-03:00","level":"WARN","msg":"falha ao capturar frame da câmera RTSP","erro":"ffmpeg falhou: exit status 1 (stderr: Connection refused)","tentativa":3,"proxima_tentativa_em":"8s"}
```

## Limitações conhecidas

- Cada captura invoca um processo `ffmpeg` novo (abre e fecha a conexão RTSP a
  cada snapshot). Isso é simples e resiliente, mas menos eficiente que manter uma
  conexão persistente — adequado para os intervalos default (segundos), não para
  capturas sub-segundo de alta frequência.
- Não há suporte nativo a múltiplas câmeras nesta versão; para isso, execute uma
  instância por câmera, cada uma com seu próprio arquivo de configuração (via
  `-config`) definindo `output_dir` e `health_port` distintos.
