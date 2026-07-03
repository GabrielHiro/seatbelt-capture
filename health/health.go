// Package health expõe um endpoint HTTP simples para verificação de saúde do serviço,
// usado por orquestradores (Docker, Kubernetes, etc.) para saber se a stream está ativa.
package health

import (
	"fmt"
	"log/slog"
	"net/http"
	"time"
)

// StreamChecker é implementado por qualquer componente capaz de reportar se a stream RTSP está saudável.
type StreamChecker interface {
	IsHealthy() bool
}

// NovoServidor cria (mas não inicia) o servidor HTTP de healthcheck na porta informada.
// O chamador é responsável por chamar ListenAndServe/Shutdown.
func NovoServidor(porta int, checker StreamChecker, logger *slog.Logger) *http.Server {
	mux := http.NewServeMux()

	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if checker.IsHealthy() {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("stream RTSP desconectada"))
	})

	return &http.Server{
		Addr:              fmt.Sprintf(":%d", porta),
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
}
