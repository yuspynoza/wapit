.PHONY: build web dev test docker

build: web
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/wapit .

web: web/node_modules
	cd web && npm run build
	touch web/dist/.gitkeep

web/node_modules: web/package-lock.json
	cd web && npm ci
	touch web/node_modules

# Pages with hot reload on http://localhost:5174, next to the server on port 3030.
dev: web/node_modules
	go build -o bin/wapit .
	./bin/wapit & trap "kill $$!" EXIT; cd web && npx vite --port 5174

test:
	go vet ./...
	go test ./...

docker:
	docker build -t wapit .
