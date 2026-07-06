// Package config é responsável por carregar e validar a configuração do serviço
// a partir de um arquivo JSON, aplicando valores default quando necessário.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

// Config contém todos os parâmetros de execução do serviço de captura.
type Config struct {
	RTSPURL            string `json:"rtsp_url"`             // URL de conexão com a câmera (obrigatório)
	CaptureIntervalSec int    `json:"capture_interval_sec"` // intervalo entre capturas, em segundos
	OutputDir          string `json:"output_dir"`           // diretório onde os arquivos .jpg são salvos
	RetentionHours     int    `json:"retention_hours"`      // tempo máximo de retenção dos arquivos, em horas
	LogLevel           string `json:"log_level"`            // nível de log: debug, info, warn, error
	HealthPort         int    `json:"health_port"`          // porta do servidor HTTP de healthcheck
}

// Load lê o arquivo de configuração JSON em path, aplica os defaults e valida
// os valores obrigatórios.
func Load(path string) (*Config, error) {
	dados, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("erro ao ler arquivo de configuração %q: %w", path, err)
	}

	cfg := &Config{}
	if err := json.Unmarshal(dados, cfg); err != nil {
		return nil, fmt.Errorf("erro ao interpretar arquivo de configuração %q: %w", path, err)
	}

	if cfg.RTSPURL == "" {
		return nil, fmt.Errorf(`campo "rtsp_url" é obrigatório no arquivo de configuração %q`, path)
	}

	aplicarDefaults(cfg)

	if cfg.CaptureIntervalSec <= 0 {
		return nil, errors.New(`"capture_interval_sec" deve ser maior que zero`)
	}
	if cfg.RetentionHours <= 0 {
		return nil, errors.New(`"retention_hours" deve ser maior que zero`)
	}
	if cfg.HealthPort <= 0 || cfg.HealthPort > 65535 {
		return nil, errors.New(`"health_port" deve ser uma porta válida (1-65535)`)
	}

	return cfg, nil
}

// aplicarDefaults preenche com valores padrão os campos omitidos (zero value) no JSON.
func aplicarDefaults(cfg *Config) {
	if cfg.CaptureIntervalSec == 0 {
		cfg.CaptureIntervalSec = 5
	}
	if cfg.OutputDir == "" {
		cfg.OutputDir = "./captures"
	}
	if cfg.RetentionHours == 0 {
		cfg.RetentionHours = 24
	}
	if cfg.LogLevel == "" {
		cfg.LogLevel = "info"
	}
	if cfg.HealthPort == 0 {
		cfg.HealthPort = 8080
	}
}
