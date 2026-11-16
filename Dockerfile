FROM golang:1.25-alpine AS builder
WORKDIR /build
COPY . .
RUN go build -o /app/apiserver ./cmd/apiserver

FROM alpine:latest
WORKDIR /app
COPY --from=builder /app/apiserver .
EXPOSE 8080
CMD ["./apiserver", "-keys", "./data/api-keys.json"]
