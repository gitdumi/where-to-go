# Common commands. Run `make` or `make run` to start the server.
CONFIG ?= config.yaml
BIN := bin/bucharest-events

.PHONY: run build assets test vet check clean

# Starts the server with hot reload: Go changes restart it, and template and
# CSS changes show on the next page load.
run: $(CONFIG) assets
	CONFIG=$(CONFIG) ./scripts/dev.sh

build: assets
	go build -o $(BIN) ./cmd/bucharest-events

# Builds the CSS (Tailwind + daisyUI) and copies the Tom Select files into the
# embedded static folder. The outputs are committed, so Go builds need no Node.
assets: node_modules
	npx @tailwindcss/cli -i internal/web/src/app.css -o internal/web/static/app.css --minify
	cp node_modules/tom-select/dist/js/tom-select.complete.min.js internal/web/static/
	cp node_modules/tom-select/dist/css/tom-select.default.min.css internal/web/static/tom-select.css

node_modules: package.json package-lock.json
	npm install
	@touch node_modules

test:
	go test ./...

vet:
	go vet ./...

check: vet test

clean:
	rm -rf bin

# Create the config from the example the first time.
# The example points the database at the Raspberry Pi path, so local runs use
# a database in the project folder instead.
$(CONFIG):
	sed 's|^db_path:.*|db_path: "events.db"|' config.example.yaml > $(CONFIG)
	@echo "created $(CONFIG) from config.example.yaml; edit it as needed"

.DEFAULT_GOAL := run
