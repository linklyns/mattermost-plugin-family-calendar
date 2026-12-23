# Include custom targets and environment variables here

## Starts the local Mattermost + Postgres dev server.
.PHONY: dev-up
dev-up: .env
	docker compose up -d --wait

# The database keeps the password it was first created with, so never overwrite this file.
.env:
	printf 'POSTGRES_PASSWORD=%s\n' "$$(openssl rand -hex 16)" > .env

## Like dev-up, but reachable from phones on the same network. `make dev-up` undoes it.
.PHONY: dev-up-lan
dev-up-lan: .env
	@test -n "$(LAN_IP)" || { echo "Can't find this machine's address: run make dev-up-lan LAN_IP=x.x.x.x"; exit 1; }
	MM_BIND=0.0.0.0 MM_SITEURL=http://$(LAN_IP):8065 docker compose up -d --wait
	@echo "Server URL for the phone: http://$(LAN_IP):8065"

LAN_IP ?= $(shell ipconfig getifaddr en0 2>/dev/null || hostname -I 2>/dev/null | cut -d' ' -f1)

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
