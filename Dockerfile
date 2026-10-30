# ─── Build stage ──────────────────────────────────────────────────────────────
FROM golang:1.25-alpine AS builder
WORKDIR /app
RUN apk add --no-cache git
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-w -s" -o kumbh-api ./cmd/api

# ─── Production stage ─────────────────────────────────────────────────────────
FROM alpine:3.19
RUN apk add --no-cache ca-certificates tzdata
ENV TZ=Asia/Kolkata
WORKDIR /app
COPY --from=builder /app/kumbh-api .
COPY --from=builder /app/migrations ./migrations
COPY --from=builder /app/internal/mailer/templates ./internal/mailer/templates
# Admin console static files — served at /admin
COPY --from=builder /app/web ./web
EXPOSE 8080
CMD ["./kumbh-api"]