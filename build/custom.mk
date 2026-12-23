# Include custom targets and environment variables here

## Starts the local Mattermost + Postgres dev server.
.PHONY: dev-up
dev-up: .env
	docker compose up -d --wait

# The database keeps the password it was first created with, so never overwrite this file.
.env:
	printf 'POSTGRES_PASSWORD=%s\n' "$$(openssl rand -hex 16)" > .env

## Stops the local dev server, keeping its data.
.PHONY: dev-down
dev-down:
	docker compose down

## Installs and enables the built bundle on the local dev server (run make dist first).
.PHONY: dev-install
dev-install:
	docker compose cp dist/$(BUNDLE_NAME) mattermost:/tmp/$(BUNDLE_NAME)
	docker compose exec -T mattermost mmctl --local plugin add --force /tmp/$(BUNDLE_NAME)
	docker compose exec -T mattermost mmctl --local plugin enable $(PLUGIN_ID)
