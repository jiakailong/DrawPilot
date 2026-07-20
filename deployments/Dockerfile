FROM golang:1.25.6-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/drawpilot ./cmd/server

FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S drawpilot \
    && adduser -S -G drawpilot drawpilot

WORKDIR /app
COPY --from=builder /out/drawpilot ./drawpilot
COPY configs ./configs

USER drawpilot
EXPOSE 8091
ENTRYPOINT ["./drawpilot", "-env", ""]
