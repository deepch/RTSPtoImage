# Build and runtime on the same Debian release, so that the FFmpeg
# libraries the binary links against are the ones installed below.
FROM golang:1.27-trixie AS build
RUN apt-get update && apt-get install -y --no-install-recommends \
        pkg-config libavcodec-dev libavutil-dev libswscale-dev \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=1 go build -trimpath -ldflags "-s -w" -o /rtsptoimage .

FROM debian:trixie-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
        ca-certificates libavcodec61 libavutil59 libswscale8 \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /app
COPY --from=build /rtsptoimage /app/rtsptoimage
COPY config.json /app/config.json
VOLUME /app/posters
EXPOSE 8083
ENTRYPOINT ["/app/rtsptoimage"]
CMD ["-config", "/app/config.json"]
