# syntax=docker/dockerfile:1

# ---- Etapa 1: build da aplicação Go -----------------------------------------
FROM golang:1.22-alpine AS builder

WORKDIR /build

COPY go.mod ./
COPY . .

# CGO_ENABLED=0 gera um binário estático, sem dependências dinâmicas em runtime.
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /build/seatbelt-capture .

# ---- Etapa 2: imagem final mínima, com FFmpeg instalado ---------------------
FROM alpine:3.19

# ffmpeg: usado para extrair os frames da stream RTSP (dependência externa obrigatória)
# ca-certificates: necessário caso a URL RTSP use TLS ou haja chamadas HTTPS futuras
# tzdata: garante timestamps corretos em ambientes com fuso horário configurado
RUN apk add --no-cache ffmpeg ca-certificates tzdata \
    && addgroup -S app && adduser -S app -G app

WORKDIR /app

COPY --from=builder /build/seatbelt-capture /app/seatbelt-capture

RUN mkdir -p /app/captures && chown -R app:app /app

USER app

EXPOSE 8080

# config.json é obrigatório e deve ser montado em runtime (ex: -v $(pwd)/config.json:/app/config.json:ro)
VOLUME ["/app/captures"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -q -O- "http://127.0.0.1:8080/healthz" || exit 1

ENTRYPOINT ["/app/seatbelt-capture"]
