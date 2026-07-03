// Package config é responsável por carregar e validar a configuração do serviço
// a partir de variáveis de ambiente, aplicando valores default quando necessário.
package config

import (
	"errors"
	"os"
	"strconv"
)

// Config contém todos os parâmetros de execução do serviço de captura.
type Config struct {
	RTSPURL            string // URL de conexão com a câmera (obrigatório)
	CaptureIntervalSec int    // intervalo entre capturas, em segundos
	OutputDir          string // diretório onde os arquivos .jpg são salvos
	RetentionHours     int    // tempo máximo de retenção dos arquivos, em horas
	LogLevel           string // nível de log: debug, info, warn, error
	HealthPort         int    // porta do servidor HTTP de healthcheck
}

// Load lê as variáveis de ambiente, aplica os defaults e valida os valores obrigatórios.
func Load() (*Config, error) {
	rtspURL := os.Getenv("RTSP_URL")
	if rtspURL == "" {
		return nil, errors.New("variável de ambiente RTSP_URL é obrigatória")
	}

	cfg := &Config{
		RTSPURL:            rtspURL,
		CaptureIntervalSec: getEnvInt("CAPTURE_INTERVAL_SEC", 5),
		OutputDir:          getEnvString("OUTPUT_DIR", "./captures"),
		RetentionHours:     getEnvInt("RETENTION_HOURS", 24),
		LogLevel:           getEnvString("LOG_LEVEL", "info"),
		HealthPort:         getEnvInt("HEALTH_PORT", 8080),
	}

	if cfg.CaptureIntervalSec <= 0 {
		return nil, errors.New("CAPTURE_INTERVAL_SEC deve ser maior que zero")
	}
	if cfg.RetentionHours <= 0 {
		return nil, errors.New("RETENTION_HOURS deve ser maior que zero")
	}
	if cfg.HealthPort <= 0 || cfg.HealthPort > 65535 {
		return nil, errors.New("HEALTH_PORT deve ser uma porta válida (1-65535)")
	}

	return cfg, nil
}

func getEnvString(chave, padrao string) string {
	if valor := os.Getenv(chave); valor != "" {
		return valor
	}
	return padrao
}

func getEnvInt(chave string, padrao int) int {
	valor := os.Getenv(chave)
	if valor == "" {
		return padrao
	}
	n, err := strconv.Atoi(valor)
	if err != nil {
		return padrao
	}
	return n
}
