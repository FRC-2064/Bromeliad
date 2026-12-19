.PHONY: web pwa build test vet clean pit presenter presenter-kit

web:
	cd web && npm run build

pwa:
	cd web && npm run build:pwa

build: web
	go build -o bromeliad .

test:
	cd web && npm run check
	go vet ./...
	go test -race ./...

vet:
	go vet ./...

pit: build
	./bromeliad pit

presenter: build
	./bromeliad presenter

presenter-kit: web
	@set -eu; \
	tmp=$$(mktemp -d); trap 'rm -rf "$$tmp"' EXIT; \
	kit="$$tmp/bromeliad-presenter"; mkdir -p "$$kit/presentations"; \
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$$kit/bromeliad" .; \
	cp -R presentations/bandit "$$kit/presentations/"; \
	cp docs/PRESENTER.md "$$kit/README.md"; \
	for license in web/node_modules/@fontsource-variable/*/LICENSE web/node_modules/@panzoom/panzoom/MIT-License.txt web/node_modules/svelte/LICENSE.md web/node_modules/three/LICENSE web/node_modules/uqr/LICENSE web/node_modules/lucide-svelte/LICENSE; do \
		printf '\n%s\n' "$$license"; cat "$$license"; \
	done > "$$kit/NOTICES.txt"; \
	tar -C "$$tmp" -czf bromeliad-linux-amd64-presenter.tar.gz bromeliad-presenter

clean:
	rm -f bromeliad bromeliad-linux-* bromeliad-darwin-* bromeliad-windows-*
