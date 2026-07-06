// Package stream expõe o vídeo ao vivo da câmera via HTTP, remuxando o H.264
// da câmera direto para MP4 fragmentado — sem decodificar nem recodificar —
// para manter a latência e o custo de CPU mínimos.
package stream

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os/exec"

	"seatbelt-capture/config"
)

// Streamer serve o vídeo da câmera remuxado para MP4 fragmentado via HTTP. Cada
// conexão HTTP abre sua própria conexão RTSP com a câmera: como o remux (-c copy)
// não decodifica nem recodifica nada, o custo de CPU por viewer é desprezível.
type Streamer struct {
	cfg    *config.Config
	logger *slog.Logger
}

// New cria um novo Streamer a partir da configuração e do logger fornecidos.
func New(cfg *config.Config, logger *slog.Logger) *Streamer {
	return &Streamer{cfg: cfg, logger: logger}
}

// ServeHTTP entrega o vídeo da câmera como MP4 fragmentado, remuxado ao vivo a
// partir da stream RTSP (sem recodificação), até o cliente desconectar.
func (s *Streamer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// -an: descarta áudio (irrelevante para este serviço, e nem toda câmera tem)
	// -c copy: remuxa o H.264 original sem decodificar/recodificar (CPU e latência mínimos)
	// -movflags: gera MP4 fragmentado, reproduzível progressivamente por um <video>
	// assim que os bytes chegam, sem esperar o arquivo inteiro.
	cmd := exec.CommandContext(r.Context(), "ffmpeg",
		"-loglevel", "error",
		"-rtsp_transport", "tcp",
		"-i", s.cfg.RTSPURL,
		"-an",
		"-c", "copy",
		"-f", "mp4",
		"-movflags", "frag_keyframe+empty_moov+default_base_moof",
		"pipe:1",
	)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		s.logger.Error("erro ao criar pipe de stdout do ffmpeg (stream ao vivo)", "erro", err)
		http.Error(w, "erro ao iniciar o stream", http.StatusInternalServerError)
		return
	}

	if err := cmd.Start(); err != nil {
		s.logger.Error("erro ao iniciar ffmpeg (stream ao vivo)", "erro", err)
		http.Error(w, "erro ao iniciar o stream", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "video/mp4")
	w.WriteHeader(http.StatusOK)

	flusher, _ := w.(http.Flusher)
	if _, err := io.Copy(escritorComFlush{w: w, flusher: flusher}, stdout); err != nil {
		s.logger.Debug("stream ao vivo interrompido", "erro", err)
	}

	if err := cmd.Wait(); err != nil && r.Context().Err() == nil {
		s.logger.Warn("processo ffmpeg do stream ao vivo encerrou com erro", "erro", err)
	}
}

// ServeHTTPVisualizacao serve uma página HTML mínima que exibe o stream ao vivo
// via <video>, para visualização direta em qualquer navegador.
func (s *Streamer) ServeHTTPVisualizacao(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprint(w, `<!DOCTYPE html>
<html lang="pt-BR">
<head><meta charset="utf-8"><title>seatbelt-capture — stream ao vivo</title></head>
<body style="margin:0;background:#000">
<video src="/stream" autoplay muted playsinline controls style="width:100%;height:100vh;object-fit:contain"></video>
</body>
</html>`)
}

// escritorComFlush força o flush da conexão HTTP a cada escrita, para que o
// cliente receba cada fragmento MP4 assim que ele chega do ffmpeg, em vez de
// esperar o buffer interno do servidor encher.
type escritorComFlush struct {
	w       io.Writer
	flusher http.Flusher
}

func (e escritorComFlush) Write(p []byte) (int, error) {
	n, err := e.w.Write(p)
	if err == nil && e.flusher != nil {
		e.flusher.Flush()
	}
	return n, err
}
