FROM node:22-bookworm-slim AS frontend
WORKDIR /build
COPY web/package.json ./
RUN npm install --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM golang:1.23-bookworm AS backend
WORKDIR /build
COPY go.mod ./
RUN go mod download
COPY *.go ./
COPY internal/ ./internal/
RUN CGO_ENABLED=0 go build -mod=mod -trimpath -o /erp .

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends fonts-dejavu-core ca-certificates && rm -rf /var/lib/apt/lists/*
WORKDIR /app
COPY --from=backend /erp /usr/local/bin/erp
COPY --from=frontend /build/dist ./web/dist
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/erp"]
