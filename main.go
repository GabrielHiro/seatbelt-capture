// Comando seatbelt-capture é um serviço de captura periódica de frames a partir de uma
// câmera RTSP, para uso posterior por um serviço externo de detecção de cinto de segurança.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"seatbelt-capture/capture"
	"seatbelt-capture/config"
	"seatbelt-capture/health"
	"seatbelt-capture/storage"
	"seatbelt-capture/stream"
)

func main() {
	caminhoConfig := flag.String("config", "config.json", "caminho para o arquivo de configuração JSON")
	flag.Parse()

	cfg, err := config.Load(*caminhoConfig)
	if err != nil {
		slog.Error("erro ao carregar configuração", "erro", err)
		os.Exit(1)
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: parseNivelLog(cfg.LogLevel),
	}))
	slog.SetDefault(logger)

	logger.Info("iniciando serviço de captura de frames",
		"rtsp_url", mascararCredenciais(cfg.RTSPURL),
		"intervalo_segundos", cfg.CaptureIntervalSec,
		"diretorio_saida", cfg.OutputDir,
		"retencao_horas", cfg.RetentionHours,
		"porta_health", cfg.HealthPort,
	)

	if _, err := exec.LookPath("ffmpeg"); err != nil {
		logger.Error("ffmpeg não encontrado no PATH; é uma dependência obrigatória deste serviço", "erro", err)
		os.Exit(1)
	}

	if err := os.MkdirAll(cfg.OutputDir, 0o755); err != nil {
		logger.Error("erro ao criar diretório de saída", "erro", err, "diretorio", cfg.OutputDir)
		os.Exit(1)
	}

	// Contexto cancelado automaticamente ao receber SIGINT ou SIGTERM, para permitir graceful shutdown.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	capturador := capture.New(cfg, logger)
	streamer := stream.New(cfg, logger)

	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		capturador.Run(ctx)
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		storage.RunCleanupLoop(ctx, cfg, logger)
	}()

	servidorHealth := health.NovoServidor(cfg.HealthPort, capturador,
		http.HandlerFunc(streamer.ServeHTTP), http.HandlerFunc(streamer.ServeHTTPVisualizacao), logger)
	wg.Add(1)
	go func() {
		defer wg.Done()
		logger.Info("servidor de healthcheck iniciado", "porta", cfg.HealthPort)
		if err := servidorHealth.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("erro no servidor de healthcheck", "erro", err)
		}
	}()

	<-ctx.Done()
	logger.Info("sinal de encerramento recebido, iniciando graceful shutdown")

	// Dá até 10s para o servidor HTTP encerrar conexões em andamento; as demais
	// goroutines já observam ctx.Done() e encerram seus laços por conta própria.
	ctxShutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := servidorHealth.Shutdown(ctxShutdown); err != nil {
		logger.Error("erro ao encerrar servidor de healthcheck", "erro", err)
	}

	wg.Wait()
	logger.Info("serviço encerrado com sucesso")
}

func parseNivelLog(nivel string) slog.Level {
	switch strings.ToLower(nivel) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// mascararCredenciais remove usuário/senha da URL RTSP antes de logar, evitando vazamento de credenciais nos logs.
func mascararCredenciais(rtspURL string) string {
	u, err := url.Parse(rtspURL)
	if err != nil || u.User == nil {
		return rtspURL
	}
	u.User = url.UserPassword("***", "***")
	return u.String()
}
