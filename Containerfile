# syntax=docker/dockerfile:1

FROM docker.io/library/golang:1.27-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -trimpath -ldflags="-s -w" -o /out/commissions ./cmd/commissions

FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=builder /out/commissions /commissions
COPY --from=builder /src/config/default.yaml /etc/forge/default.yaml

EXPOSE 8084
USER nonroot:nonroot

ENTRYPOINT ["/commissions"]
