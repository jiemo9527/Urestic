# syntax=docker/dockerfile:1
# check=skip=SecretsUsedInArgOrEnv

FROM --platform=$BUILDPLATFORM node:26.14.0-trixie-slim AS frontend-builder
WORKDIR /src/frontend
COPY frontend/package*.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.26.11-trixie AS backend-builder
ARG TARGETOS
ARG TARGETARCH
# Date-based release identifier (YYMMDD or YYMMDD.N), set by CI.
ARG URESTIC_VERSION=dev
WORKDIR /src/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags "-X github.com/urestic/urestic/backend/internal/httpapi.Version=${URESTIC_VERSION}" \
    -o /out/urestic ./cmd/urestic

FROM debian:trixie-slim
ARG TARGETARCH
# Upstream static binaries pinned by version and the SHA-256 published in each release's SHA256SUMS.
ARG RESTIC_RELEASE=0.20.0
ARG RESTIC_SHA256_AMD64=0ccd9fa7885074a24603b051e01bf9bd8b5e45d6a1791e9d9887e9e9372107f7
ARG RESTIC_SHA256_ARM64=1188daded239bccb5952a01d2ad33e77a0d3dc34f9d9fc1e7fdda618d44938ef
ARG RCLONE_RELEASE=1.76.0
ARG RCLONE_SHA256_AMD64=b00f00b3266c3764413afe599d3ec316f6f43b3e0ea8a0bc1d186d2133e46df7
ARG RCLONE_SHA256_ARM64=ee169016675e23a69d77240565133ff7dbc9b33d16fa8f7053d4af39f1eaeb78
WORKDIR /app
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates tzdata curl unzip bzip2 \
    && case "$TARGETARCH" in \
        amd64) restic_sha="$RESTIC_SHA256_AMD64"; rclone_sha="$RCLONE_SHA256_AMD64" ;; \
        arm64) restic_sha="$RESTIC_SHA256_ARM64"; rclone_sha="$RCLONE_SHA256_ARM64" ;; \
        *) echo "unsupported TARGETARCH: $TARGETARCH" >&2; exit 1 ;; \
    esac \
    && curl -fsSL -o /tmp/restic.bz2 "https://github.com/restic/restic/releases/download/v${RESTIC_RELEASE}/restic_${RESTIC_RELEASE}_linux_${TARGETARCH}.bz2" \
    && echo "${restic_sha}  /tmp/restic.bz2" | sha256sum -c - \
    && bunzip2 -c /tmp/restic.bz2 > /usr/local/bin/restic \
    && chmod 0755 /usr/local/bin/restic \
    && restic version \
    && curl -fsSL -o /tmp/rclone.zip "https://downloads.rclone.org/v${RCLONE_RELEASE}/rclone-v${RCLONE_RELEASE}-linux-${TARGETARCH}.zip" \
    && echo "${rclone_sha}  /tmp/rclone.zip" | sha256sum -c - \
    && unzip -q /tmp/rclone.zip -d /tmp \
    && mv "/tmp/rclone-v${RCLONE_RELEASE}-linux-${TARGETARCH}/rclone" /usr/local/bin/rclone \
    && chmod 0755 /usr/local/bin/rclone \
    && rclone version \
    && rm -rf /tmp/restic.bz2 /tmp/rclone* \
    && apt-get purge -y --auto-remove curl unzip bzip2 \
    && rm -rf /var/lib/apt/lists/* \
    && mkdir -p /app/data /app/web /backups /restore
COPY --from=backend-builder /out/urestic /usr/local/bin/urestic
COPY --from=frontend-builder /src/frontend/dist /app/web
ENV URESTIC_ADDR=:8085 \
    URESTIC_LANG=zh-CN \
    URESTIC_DATA_DIR=/app/data \
    URESTIC_DATABASE_PATH=/app/data/urestic.db \
    URESTIC_WEB_DIR=/app/web \
    URESTIC_AUTH_ENABLED=true \
    URESTIC_ADMIN_USERNAME=admin \
    URESTIC_SESSION_TTL_HOURS=12 \
    URESTIC_RCLONE_CONFIG=/app/data/rclone/rclone.conf \
    URESTIC_RCLONE_IMPORT_PATH=/host-rclone/rclone.conf \
    URESTIC_RCLONE_CACHE_DIR=/app/data/rclone/cache \
    GIN_MODE=release
EXPOSE 8085
CMD ["urestic"]
