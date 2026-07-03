# seatbelt-capture

Serviço em Go responsável pela **captura periódica de frames** de uma câmera RTSP,
como parte do sistema de detecção de cinto de segurança (`detector-cinto`).

Este serviço tem uma responsabilidade única: conectar-se à câmera, extrair snapshots
JPEG em intervalos regulares e salvá-los em disco, aplicando limpeza automática por
retenção. Ele **não** processa, analisa ou envia as imagens — um serviço externo
(de terceiros, responsável pela detecção via IA) é quem consome os arquivos gerados.

## Arquitetura

```
seatbelt-capture/
├── main.go              # ponto de entrada: orquestra os componentes e o graceful shutdown
├── config/config.go      # leitura e validação de variáveis de ambiente
├── capture/capture.go    # laço de captura RTSP via ffmpeg + reconexão com backoff
├── storage/storage.go    # limpeza automática de arquivos expirados (retenção)
├── health/health.go      # servidor HTTP com o endpoint /healthz
├── go.mod
├── Makefile              # build, run, test, docker-build, docker-run, etc.
├── .env.example          # modelo de configuração (copie para .env)
└── Dockerfile
```

O serviço sobe três goroutines concorrentes, todas encerradas de forma limpa ao
receber `SIGINT`/`SIGTERM`:

1. **Captura** — a cada `CAPTURE_INTERVAL_SEC`, invoca o `ffmpeg` para extrair um
   frame da URL RTSP e salva como `.jpg`. Em caso de falha (câmera offline, rede
   instável, etc.), aplica backoff exponencial (1s → 2s → 4s → ... até 60s) entre
   as tentativas, logando cada uma.
2. **Limpeza (retenção)** — periodicamente varre o diretório de saída e remove
   arquivos `capture_*.jpg` mais antigos que `RETENTION_HOURS`.
3. **Healthcheck HTTP** — expõe `GET /healthz`, retornando `200 OK` se a última
   captura foi bem-sucedida ou `503 Service Unavailable` caso contrário.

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

## Configuração (variáveis de ambiente)

| Variável               | Obrigatório | Default       | Descrição                                                        |
|-------------------------|:-----------:|---------------|--------------------------------------------------------------------|
| `RTSP_URL`              | **sim**     | —             | URL da câmera, ex: `rtsp://user:pass@192.168.1.100:554/stream`     |
| `CAPTURE_INTERVAL_SEC`  | não         | `5`           | Intervalo entre capturas, em segundos                              |
| `OUTPUT_DIR`            | não         | `./captures`  | Diretório onde os `.jpg` são salvos                                |
| `RETENTION_HOURS`       | não         | `24`          | Arquivos mais antigos que isso são removidos automaticamente       |
| `LOG_LEVEL`             | não         | `info`        | `debug`, `info`, `warn` ou `error`                                  |
| `HEALTH_PORT`           | não         | `8080`        | Porta do servidor HTTP de healthcheck (`/healthz`)                  |

> **Segurança:** a URL RTSP pode conter usuário/senha. O serviço mascara essas
> credenciais antes de escrever a URL nos logs (ex: `rtsp://***:***@host/stream`).

## Formato dos arquivos gerados

```
capture_YYYYMMDD_HHmmss_fff.jpg
```

Exemplo: `capture_20260702_143205_123.jpg` (2026-07-02, 14:32:05.123). O
timestamp com milissegundos evita colisão de nomes mesmo em capturas muito
próximas. Cada arquivo é escrito primeiro como `.tmp` e só então renomeado para
`.jpg` de forma atômica — assim, o serviço externo que consome os arquivos nunca
enxerga um `.jpg` parcialmente escrito.

## Configuração via arquivo `.env`

Um modelo com todas as variáveis está em [`.env.example`](.env.example). Copie e
ajuste conforme o seu ambiente:

```bash
cp .env.example .env
# edite .env e preencha RTSP_URL com os dados reais da câmera
```

## Makefile

Todos os comandos comuns estão disponíveis via `make` (rode `make help` para a
lista completa):

| Comando             | O que faz                                                        |
|----------------------|-------------------------------------------------------------------|
| `make build`         | Compila o binário (`CGO_ENABLED=0`)                                |
| `make run`           | Compila e executa localmente, carregando o `.env` automaticamente |
| `make test`          | Roda `go test ./...`                                               |
| `make fmt` / `make vet` | Formatação e checagem estática                                 |
| `make check-ffmpeg`  | Confere se o `ffmpeg` está no PATH                                  |
| `make healthz`       | Faz `curl` no endpoint `/healthz` local                            |
| `make clean`         | Remove o binário e a pasta de capturas locais                      |
| `make docker-build`  | `docker build` da imagem                                           |
| `make docker-run`    | Sobe o container em background usando `--env-file .env`            |
| `make docker-stop`   | Para e remove o container                                          |
| `make docker-logs`   | Acompanha os logs do container (`docker logs -f`)                  |
| `make docker-clean`  | Para o container e remove a imagem local                           |

`make run` e `make docker-run` esperam um arquivo `.env` na raiz do projeto
(veja a seção anterior). O `run` local carrega o `.env` direto no shell da
receita — de propósito, **não** usamos `include .env` no Makefile, porque o
parser do GNU Make trata `$` como início de variável (ex: `$@`) mesmo dentro de
arquivos incluídos, o que corromperia silenciosamente senhas de câmera que
contenham `$`.

## Build e execução local (sem Makefile)

```bash
# dentro de seatbelt-capture/
go build -o seatbelt-capture .

export RTSP_URL="rtsp://user:senha@192.168.1.100:554/stream"
export CAPTURE_INTERVAL_SEC=5
export OUTPUT_DIR=./captures
export RETENTION_HOURS=24
export LOG_LEVEL=info
export HEALTH_PORT=8080

./seatbelt-capture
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

Execução usando o arquivo `.env` (recomendado) — ou `make docker-run`:

```bash
docker run -d \
  --name seatbelt-capture \
  --env-file .env \
  -p 8080:8080 \
  -v $(pwd)/captures:/app/captures \
  seatbelt-capture:latest
```

Ou passando as variáveis diretamente:

```bash
docker run -d \
  --name seatbelt-capture \
  -e RTSP_URL="rtsp://user:senha@192.168.1.100:554/stream" \
  -e CAPTURE_INTERVAL_SEC=5 \
  -e RETENTION_HOURS=24 \
  -e LOG_LEVEL=info \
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
  instância por câmera (cada uma com seu próprio `OUTPUT_DIR` e `HEALTH_PORT`).
