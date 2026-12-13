.PHONY: web build run dev clean

web:
	cd web && npm install && npm run build

build: web
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o leopanel ./cmd/leopanel

run: build
	./leopanel

dev:
	cd web && npm run dev

clean:
	rm -f leopanel
	rm -rf internal/webui/dist/assets
