FROM golang:1.27.5-alpine AS builder
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/steamauto ./cmd/steamauto

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata
ENV TZ=Asia/Shanghai
WORKDIR /app
COPY --from=builder /out/steamauto /app/steamauto
VOLUME ["/app/data"]
EXPOSE 8443
ENTRYPOINT ["/app/steamauto"]
CMD ["--listen", ":8443", "--data-dir", "/app/data"]
