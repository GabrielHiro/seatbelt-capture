// Package storage cuida da limpeza automática (retenção) dos frames salvos em disco,
// evitando que o diretório de saída cresça indefinidamente.
package storage

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"seatbelt-capture/config"
)

// intervaloLimpeza define a frequência com que o diretório é varrido em busca de arquivos expirados.
const intervaloLimpeza = 15 * time.Minute

const (
	prefixoCaptura = "capture_"
	extensaoJPG    = ".jpg"
)

// RunCleanupLoop executa a limpeza de arquivos antigos periodicamente até que ctx seja cancelado.
func RunCleanupLoop(ctx context.Context, cfg *config.Config, logger *slog.Logger) {
	maxAge := time.Duration(cfg.RetentionHours) * time.Hour

	// Limpeza inicial ao subir o serviço, útil após reinícios com arquivos acumulados.
	limparUmaVez(cfg.OutputDir, maxAge, logger)

	ticker := time.NewTicker(intervaloLimpeza)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			logger.Info("encerrando laço de limpeza de retenção")
			return
		case <-ticker.C:
			limparUmaVez(cfg.OutputDir, maxAge, logger)
		}
	}
}

// limparUmaVez percorre o diretório de saída e remove arquivos capture_*.jpg mais antigos que maxAge.
func limparUmaVez(dir string, maxAge time.Duration, logger *slog.Logger) {
	entradas, err := os.ReadDir(dir)
	if err != nil {
		logger.Warn("não foi possível ler diretório de saída para limpeza", "erro", err, "diretorio", dir)
		return
	}

	agora := time.Now()
	removidos := 0

	for _, entrada := range entradas {
		if entrada.IsDir() {
			continue
		}

		nome := entrada.Name()
		if !strings.HasPrefix(nome, prefixoCaptura) || !strings.HasSuffix(nome, extensaoJPG) {
			continue
		}

		info, err := entrada.Info()
		if err != nil {
			continue
		}

		if agora.Sub(info.ModTime()) > maxAge {
			caminho := filepath.Join(dir, nome)
			if err := os.Remove(caminho); err != nil {
				logger.Warn("erro ao remover arquivo expirado", "arquivo", caminho, "erro", err)
				continue
			}
			removidos++
			logger.Debug("arquivo expirado removido", "arquivo", caminho)
		}
	}

	if removidos > 0 {
		logger.Info("limpeza de retenção concluída", "arquivos_removidos", removidos)
	}
}
