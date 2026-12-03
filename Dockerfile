FROM golang:1.27

RUN apt-get update && apt-get install -y --no-install-recommends \
        ca-certificates \
        ffmpeg \
        pkg-config \
        gcc \
        libc6-dev \
        libavcodec-dev \
        libavutil-dev \
        libswscale-dev \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=1 go build -o /usr/local/bin/rtsptoimage .
RUN mkdir -p /app/posters

EXPOSE 8083
CMD ["rtsptoimage"]
