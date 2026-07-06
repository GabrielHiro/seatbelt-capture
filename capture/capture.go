// Package capture implementa a captura periódica de frames de uma câmera RTSP
// utilizando o binário externo ffmpeg, com reconexão automática via backoff exponencial.
package capture

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"time"

	"seatbelt-capture/config"
)

// tempoLimiteFFmpeg é o tempo máximo de espera por uma captura antes de considerar falha
// (evita que um processo ffmpeg travado bloqueie o serviço indefinidamente).
const tempoLimiteFFmpeg = 15 * time.Second

// Política de backoff exponencial usada quando a captura falha (ex.: câmera offline).
const (
	backoffInicial = 1 * time.Second
	backoffMaximo  = 60 * time.Second
)

// Capturer extrai frames de uma stream RTSP em intervalos regulares e os salva em disco.
type Capturer struct {
	cfg     *config.Config
	logger  *slog.Logger
	healthy atomic.Bool // true somente se a última captura foi bem-sucedida
}

// New cria um novo Capturer a partir da configuração e do logger fornecidos.
func New(cfg *config.Config, logger *slog.Logger) *Capturer {
	return &Capturer{cfg: cfg, logger: logger}
}

// IsHealthy indica se a stream está ativa (usado pelo endpoint /healthz).
func (c *Capturer) IsHealthy() bool {
	return c.healthy.Load()
}

// Run inicia o laço principal de captura periódica e bloqueia até que ctx seja cancelado.
// Em caso de falha, aplica backoff exponencial (máx. 60s) entre as tentativas de reconexão.
func (c *Capturer) Run(ctx context.Context) {
	intervalo := time.Duration(c.cfg.CaptureIntervalSec) * time.Second
	backoff := backoffInicial
	tentativa := 0

	timer := time.NewTimer(0) // dispara a primeira captura imediatamente
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			c.logger.Info("encerrando laço de captura de frames")
			return
		case <-timer.C:
			if err := c.capturarFrame(ctx); err != nil {
				c.healthy.Store(false)
				tentativa++

				if ctx.Err() != nil {
					// contexto já cancelado (shutdown em andamento); não agenda nova tentativa
					return
				}

				c.logger.Warn("falha ao capturar frame da câmera RTSP",
					"erro", err,
					"tentativa", tentativa,
					"proxima_tentativa_em", backoff.String(),
				)

				timer.Reset(backoff)
				backoff *= 2
				if backoff > backoffMaximo {
					backoff = backoffMaximo
				}
				continue
			}

			if tentativa > 0 {
				c.logger.Info("conexão com a câmera RTSP restabelecida", "tentativas_ate_sucesso", tentativa)
			}
			c.healthy.Store(true)
			tentativa = 0
			backoff = backoffInicial
			timer.Reset(intervalo)
		}
	}
}

// capturarFrame executa o ffmpeg para extrair um único frame da stream RTSP e salvá-lo em disco.
func (c *Capturer) capturarFrame(ctx context.Context) error {
	agora := time.Now()
	nomeArquivo := fmt.Sprintf("capture_%s_%03d.jpg", agora.Format("20060102_150405"), agora.Nanosecond()/1_000_000)
	caminhoFinal := filepath.Join(c.cfg.OutputDir, nomeArquivo)
	caminhoTemp := caminhoFinal + ".tmp"

	ctxCmd, cancel := context.WithTimeout(ctx, tempoLimiteFFmpeg)
	defer cancel()

	// -rtsp_transport tcp: mais confiável que UDP em redes com NAT/perda de pacotes
	// -frames:v 1: extrai apenas um frame da stream
	// -q:v 2: qualidade JPEG alta (escala do ffmpeg vai de 2 a 31, menor é melhor)
	// -f image2: força o muxer JPEG explicitamente, já que o nome do arquivo
	// temporário termina em ".tmp" (não ".jpg"), o que impede o ffmpeg de
	// deduzir o formato de saída pela extensão.
	cmd := exec.CommandContext(ctxCmd, "ffmpeg",
		"-y",
		"-loglevel", "error",
		"-rtsp_transport", "tcp",
		"-i", c.cfg.RTSPURL,
		"-frames:v", "1",
		"-q:v", "2",
		"-f", "image2",
		caminhoTemp,
	)

	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		_ = os.Remove(caminhoTemp)
		return fmt.Errorf("ffmpeg falhou: %w (stderr: %s)", err, stderr.String())
	}

	// Renomeio atômico: o serviço externo que consome os arquivos nunca deve
	// enxergar um .jpg parcialmente escrito.
	if err := os.Rename(caminhoTemp, caminhoFinal); err != nil {
		_ = os.Remove(caminhoTemp)
		return fmt.Errorf("erro ao renomear arquivo capturado: %w", err)
	}

	c.logger.Debug("frame capturado com sucesso", "arquivo", caminhoFinal)
	return nil
}
