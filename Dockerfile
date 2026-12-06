# syntax=docker/dockerfile:1
#
# One static burrow binary: pgx is pure Go (database/sql with no libpq), so the
# build needs nothing but the Go toolchain, as with modernc SQLite before
# ADR-0002 moved the store to Postgres. The runtime image adds git, because the
# Library source clones and refreshes its skills repo at load time
# (internal/skills.refreshGit shells out to git).
#
# DEPLOY SAFETY: the image keeps /usr/local/bin/burrow as its ENTRYPOINT and
# is run with no command override by the StumpCloud edge stack
# (stumpcloud/ansible, playbooks/services/templates/cloud01-edge/compose.yaml.j2), so the
# entrypoint is the deploy contract; existing deployments start the server
# unchanged.

FROM golang:1.27-alpine AS build
WORKDIR /src
# Cache module downloads before copying the full tree.
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# VERSION lands in internal/buildinfo.Version, which the startup log line and
# the MCP `initialize` serverInfo report. ship.yaml passes `sha-<short sha>`,
# the same string as the image's sha tag; a bare `docker build`, or an empty
# build-arg, says "dev" like a bare `go build`. Declared here rather than at
# the top so a new version does not invalidate the module download above.
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath \
    -ldflags="-s -w -X gitea.stump.rocks/stump.wtf/burrow/internal/buildinfo.Version=${VERSION:-dev}" \
    -o /out/burrow ./cmd/burrow

# Named `runtime` so CI's image job passes `no-cache-filter: runtime`: the
# apk upgrade layer must rebuild on every image build, or the Trivy scan (and
# the push behind it) sees whatever package snapshot was current when the
# cached layer was first made. The cairn Dockerfile carries the incident that
# taught this.
FROM alpine:3.24 AS runtime
# burrow's pinned pair is created before any package work. An upgraded busybox
# now registers its klogd group at gid 101, so adding burrow after `apk upgrade`
# died with "addgroup: gid '101' in use" and took the whole image build with it
# (every pull request's image job, and the ship build that deploys). Reserving
# the gid first keeps the pair the volume is chowned to; the package's own group
# takes whatever busybox allocates next.
RUN addgroup -S -g 101 burrow && adduser -S -u 100 -G burrow burrow \
    && apk upgrade --no-cache && apk add --no-cache ca-certificates git wget
COPY --from=build /out/burrow /usr/local/bin/burrow
# UID/GID 100/101, pinned above rather than left to busybox allocation
# order: the deployment creates /volumes/burrow owned by exactly this
# pair, since the host has no burrow user to name.
USER burrow
ENV BURROW_ADDR=:8080
EXPOSE 8080
# The root path serves the sign-in page (internal/httpapi handleRoot) and is
# the liveness signal the server always answers, OIDC configured or not.
HEALTHCHECK --interval=10s --timeout=3s --start-period=20s --retries=6 \
    CMD wget -qO- http://127.0.0.1:8080/ >/dev/null 2>&1 || exit 1
ENTRYPOINT ["/usr/local/bin/burrow"]
