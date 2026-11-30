lint:
	golangci-lint run --fix $(TEST)

test:
	go test ./...

release:
	@set -eu; \
	next="$$(git tag --sort=-v:refname | awk -F. '/^v[0-9]+\.[0-9]+\.[0-9]+$$/ { printf "%s.%s.%d", $$1, $$2, $$3 + 1; exit }')"; \
	[ -n "$$next" ] || { echo "No vMAJOR.MINOR.PATCH tag found" >&2; exit 1; }; \
	printf 'Tag and push %s? [y/N] ' "$$next"; read -r answer; case "$$answer" in [yY]|[yY][eE][sS]) ;; *) echo "Release canceled"; exit 1;; esac; \
	git tag "$$next"; \
	git push origin "$$next"