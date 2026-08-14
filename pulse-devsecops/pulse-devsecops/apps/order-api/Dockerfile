# --- build stage ---
FROM golang:1.22-alpine AS builder
WORKDIR /src
COPY go.mod ./
RUN go mod download 2>/dev/null || true
COPY main.go ./
RUN go mod tidy && CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/order-api .

# --- distroless runtime, non-root, no shell ---
FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /
COPY --from=builder /out/order-api /order-api
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/order-api"]
