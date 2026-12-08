# Build stage: full Go toolchain, discarded afterwards
FROM golang:1.27-alpine AS build
WORKDIR /src/backend
# Copy go.mod/go.sum first so the dependency layer is cached between builds
# checks changes, if changes -> re-download all dependencies.
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 go build -o /whoknows-app .

# Runtime stage: only the binary and the frontend files
FROM alpine:3.24
# The alpine:3.24 image is rebuilt less often than Alpine publishes security fixes, so install
# the fixed packages (busybox, openssl) while building. CI checks the result with Trivy.
RUN apk upgrade --no-cache \
    && addgroup -S -g 10001 app \
    && adduser -S -u 10001 -G app app \
    && mkdir -p /data && chown app:app /data
WORKDIR /app/backend
ENV DB_PATH=/data/whoknows.db
COPY --from=build /whoknows-app ./
COPY frontend/ /app/frontend/
USER 10001:10001
EXPOSE 8080
CMD ["./whoknows-app"]
