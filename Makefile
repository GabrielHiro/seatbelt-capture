# Makefile do seatbelt-capture.
# Rode `make` ou `make help` para listar os comandos disponíveis.

BINARY_NAME := seatbelt-capture
IMAGE_NAME  := seatbelt-capture
IMAGE_TAG   := latest

# NÃO usamos `include .env` aqui: o parser do Make trata "$" como início de uma
# variável (ex: "$@") em qualquer arquivo incluído, o que corrompe silenciosamente
# senhas de câmera que contenham "$" (comum em senhas geradas). Por isso HEALTH_PORT
# e OUTPUT_DIR são extraídos do .env via `grep`/`cut` (que não interpretam "$"), e o
# target `run` carrega o .env inteiro por conta própria, direto no shell da recipe.
HEALTH_PORT := $(shell grep -E '^HEALTH_PORT=' .env 2>/dev/null | tail -1 | cut -d= -f2-)
HEALTH_PORT := $(if $(HEALTH_PORT),$(HEALTH_PORT),8080)

OUTPUT_DIR := $(shell grep -E '^OUTPUT_DIR=' .env 2>/dev/null | tail -1 | cut -d= -f2-)
OUTPUT_DIR := $(if $(OUTPUT_DIR),$(OUTPUT_DIR),./captures)

.DEFAULT_GOAL := help

.PHONY: help build run test fmt vet tidy clean check-ffmpeg healthz \
        docker-build docker-run docker-stop docker-logs docker-clean

help: ## Lista os comandos disponíveis
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(firstword $(MAKEFILE_LIST)) | sort | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}'

build: ## Compila o binário (sem CGO)
	CGO_ENABLED=0 go build -ldflags="-s -w" -o $(BINARY_NAME) .

run: build check-ffmpeg ## Compila e executa o serviço localmente (usa variáveis do .env, se existir)
	@if [ -f .env ]; then \
		export $$(grep -vE '^[[:space:]]*(#|$$)' .env | xargs); \
	fi; \
	./$(BINARY_NAME)

test: ## Executa os testes
	go test ./...

fmt: ## Formata o código com gofmt
	gofmt -l -w .

vet: ## Roda o go vet
	go vet ./...

tidy: ## Organiza o go.mod
	go mod tidy

clean: ## Remove o binário compilado e os frames capturados localmente
	rm -f $(BINARY_NAME)
	rm -rf $(OUTPUT_DIR)

check-ffmpeg: ## Verifica se o ffmpeg está disponível no PATH
	@command -v ffmpeg >/dev/null 2>&1 \
		&& echo "ffmpeg encontrado: $$(ffmpeg -version | head -1)" \
		|| (echo "ERRO: ffmpeg não encontrado no PATH. Instale-o antes de rodar o serviço." && exit 1)

healthz: ## Consulta o endpoint /healthz do serviço rodando localmente
	curl -i http://localhost:$(HEALTH_PORT)/healthz

docker-build: ## Constrói a imagem Docker
	docker build -t $(IMAGE_NAME):$(IMAGE_TAG) .

docker-run: ## Sobe o container em background (requer .env; veja .env.example)
	docker run -d \
		--name $(BINARY_NAME) \
		--env-file .env \
		-p $(HEALTH_PORT):$(HEALTH_PORT) \
		-v $(CURDIR)/captures:/app/captures \
		$(IMAGE_NAME):$(IMAGE_TAG)

docker-stop: ## Para e remove o container
	-docker stop $(BINARY_NAME)
	-docker rm $(BINARY_NAME)

docker-logs: ## Acompanha os logs do container em execução
	docker logs -f $(BINARY_NAME)

docker-clean: docker-stop ## Para o container e remove a imagem local
	-docker rmi $(IMAGE_NAME):$(IMAGE_TAG)
