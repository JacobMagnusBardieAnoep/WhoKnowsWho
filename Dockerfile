# Build stage: full Go toolchain, discarded afterwards
FROM golang:1.27-alpine AS build
WORKDIR /src/backend
# Copy go.mod/go.sum first so the dependency layer is cached between builds
# checks changes, if changes -> re-download all dependencies.
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
# The scraper is a second binary in the same image: it runs on demand (scripts/run-scraper.sh),
# never as a service, but uses the same build so the VM needs no second image.
RUN CGO_ENABLED=0 go build -o /whoknows-app . \
    && CGO_ENABLED=0 go build -o /whoknows-scraper ./cmd/scraper

# Runtime stage: only the binaries and the frontend files
FROM alpine:3.25
# The alpine base image is rebuilt less often than Alpine publishes security fixes, so install
# the fixed packages (busybox, openssl) while building. CI checks the result with Trivy.
RUN apk upgrade --no-cache \
    && addgroup -S -g 10001 app \
    && adduser -S -u 10001 -G app app \
    && mkdir -p /data && chown app:app /data
WORKDIR /app/backend
COPY --from=build /whoknows-app /whoknows-scraper ./
COPY frontend/ /app/frontend/
USER 10001:10001
EXPOSE 8080
CMD ["./whoknows-app"]
