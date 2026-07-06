// Package stream expõe a imagem ao vivo da câmera via HTTP, usando um único
// processo ffmpeg persistente compartilhado entre todos os viewers conectados
// simultaneamente.
package stream

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os/exec"
	"sync"
	"time"

	"seatbelt-capture/config"
)

// boundaryMultipart é a string de boundary usada pelo muxer "mpjpeg" do ffmpeg
// (formato multipart/x-mixed-replace nativo, um JPEG por parte).
const boundaryMultipart = "ffmpeg"

const tamanhoBufferLeitura = 32 * 1024

// atrasoReconexao é o intervalo entre tentativas de reiniciar o ffmpeg caso o
// processo do stream encerre inesperadamente enquanto ainda há viewers conectados.
const atrasoReconexao = 2 * time.Second

// Streamer mantém uma única conexão RTSP persistente com a câmera e replica os
// frames MJPEG recebidos para todos os clientes HTTP conectados no momento. O
// processo ffmpeg é iniciado sob demanda, no primeiro viewer, e encerrado assim
// que o último desconecta — minimizando o tempo em que uma segunda conexão RTSP
// fica aberta com a câmera, concorrendo com a captura periódica de frames.
type Streamer struct {
	cfg    *config.Config
	logger *slog.Logger

	mu         sync.Mutex
	assinantes map[chan []byte]struct{}
	cancelar   context.CancelFunc
}

// New cria um novo Streamer a partir da configuração e do logger fornecidos.
func New(cfg *config.Config, logger *slog.Logger) *Streamer {
	return &Streamer{
		cfg:        cfg,
		logger:     logger,
		assinantes: make(map[chan []byte]struct{}),
	}
}

// ServeHTTP entrega o stream ao vivo como multipart/x-mixed-replace (MJPEG),
// mantendo a conexão aberta até o cliente desconectar.
func (s *Streamer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming não suportado por este cliente", http.StatusInternalServerError)
		return
	}

	canal := s.inscrever()
	defer s.desinscrever(canal)

	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary="+boundaryMultipart)
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	for {
		select {
		case <-r.Context().Done():
			return
		case dados, ok := <-canal:
			if !ok {
				return
			}
			if _, err := w.Write(dados); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// ServeHTTPVisualizacao serve uma página HTML mínima que exibe o stream ao vivo
// via <img>, para visualização direta em qualquer navegador.
func (s *Streamer) ServeHTTPVisualizacao(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprint(w, `<!DOCTYPE html>
<html lang="pt-BR">
<head><meta charset="utf-8"><title>seatbelt-capture — stream ao vivo</title></head>
<body style="margin:0;background:#000">
<img src="/stream" alt="stream ao vivo da câmera" style="width:100%;height:100vh;object-fit:contain">
</body>
</html>`)
}

func (s *Streamer) inscrever() chan []byte {
	s.mu.Lock()
	defer s.mu.Unlock()

	canal := make(chan []byte, 4)
	primeiroAssinante := len(s.assinantes) == 0
	s.assinantes[canal] = struct{}{}

	if primeiroAssinante {
		ctx, cancel := context.WithCancel(context.Background())
		s.cancelar = cancel
		go s.manterFFmpeg(ctx)
	}

	return canal
}

func (s *Streamer) desinscrever(canal chan []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, existe := s.assinantes[canal]; !existe {
		return
	}
	delete(s.assinantes, canal)
	close(canal)

	if len(s.assinantes) == 0 && s.cancelar != nil {
		s.cancelar()
		s.cancelar = nil
	}
}

func (s *Streamer) temAssinantes() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.assinantes) > 0
}

func (s *Streamer) transmitir(dados []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for canal := range s.assinantes {
		select {
		case canal <- dados:
		default:
			// assinante lento: descarta o pedaço em vez de bloquear os demais
		}
	}
}

// manterFFmpeg mantém um processo ffmpeg rodando enquanto houver ao menos um
// viewer conectado, reiniciando-o com um pequeno atraso caso encerre sozinho
// (ex.: instabilidade momentânea da câmera).
func (s *Streamer) manterFFmpeg(ctx context.Context) {
	s.logger.Info("stream ao vivo iniciado (primeiro viewer conectado)")
	defer s.logger.Info("stream ao vivo encerrado (nenhum viewer conectado)")

	for {
		if ctx.Err() != nil {
			return
		}

		if err := s.executarFFmpeg(ctx); err != nil && ctx.Err() == nil {
			s.logger.Warn("processo ffmpeg do stream ao vivo encerrou com erro", "erro", err)
		}

		if ctx.Err() != nil || !s.temAssinantes() {
			return
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(atrasoReconexao):
		}
	}
}

// executarFFmpeg inicia um único processo ffmpeg e repassa os bytes lidos do
// stdout (já no formato multipart do muxer mpjpeg) para os assinantes atuais.
func (s *Streamer) executarFFmpeg(ctx context.Context) error {
	// -rtsp_transport tcp: mais confiável que UDP em redes com NAT/perda de pacotes
	// -f mpjpeg: muxer nativo do ffmpeg que já produz multipart/x-mixed-replace
	// -r 10: limita a taxa de saída (a câmera pode entregar mais que isso)
	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-loglevel", "error",
		"-rtsp_transport", "tcp",
		"-i", s.cfg.RTSPURL,
		"-f", "mpjpeg",
		"-q:v", "5",
		"-r", "10",
		"pipe:1",
	)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("erro ao criar pipe de stdout do ffmpeg: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("erro ao iniciar ffmpeg: %w", err)
	}

	leitor := bufio.NewReaderSize(stdout, tamanhoBufferLeitura)
	buf := make([]byte, tamanhoBufferLeitura)
	for {
		n, err := leitor.Read(buf)
		if n > 0 {
			dados := make([]byte, n)
			copy(dados, buf[:n])
			s.transmitir(dados)
		}
		if err != nil {
			break
		}
	}

	return cmd.Wait()
}
