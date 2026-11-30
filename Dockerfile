# Reirista container image: one static binary on an empty base image.
#   docker build -t reirista .        (or use deploy/docker-compose.yml)
# Needs the real font/icon files: clone with Git LFS (git lfs pull), not LFS pointers.

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
# Fail early if Git LFS files are pointers instead of real fonts/icons.
RUN if head -c 40 web/static/fonts/Montserrat-Regular.woff | grep -q "git-lfs"; then \
      echo "web/static/fonts are Git LFS pointers: run 'git lfs pull' before building" >&2; exit 1; fi
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/reirista ./cmd/reirista \
 && mkdir -p /out/data /out/backups

FROM scratch
COPY --from=build /out/reirista /reirista
# Owned by the unprivileged user, so named volumes start out writable.
COPY --from=build --chown=10001:10001 /out/data /data
COPY --from=build --chown=10001:10001 /out/backups /backups
USER 10001:10001
ENV REIRISTA_DATA_DIR=/data REIRISTA_PORT=8080
EXPOSE 8080
VOLUME ["/data", "/backups"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 CMD ["/reirista", "healthcheck"]
ENTRYPOINT ["/reirista"]
