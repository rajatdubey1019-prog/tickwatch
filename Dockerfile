FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Every image is gated on vet and the race-enabled test suite.
RUN go vet ./... && CGO_ENABLED=1 go test -race ./...
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/tickwatch .

FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata
COPY --from=build /out/tickwatch /app/tickwatch
COPY scripts/run.sh /app/run.sh
ENV DB_PATH=/data/tickwatch.db PORT=8080
EXPOSE 8080
ENTRYPOINT ["/bin/sh", "/app/run.sh"]
