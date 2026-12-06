# Self-contained image: the binary links a minimal static FFmpeg
# (tools/ffmpeg/build.sh) and needs no libraries at run time.
FROM golang:1.27-alpine AS build
RUN apk add --no-cache build-base nasm pkgconf curl xz make git
WORKDIR /src
# FFmpeg first, so that its layer is reused while the Go code changes.
COPY Makefile ./
COPY tools/ffmpeg tools/ffmpeg
RUN make ffmpeg FFMPEG=/ffmpeg
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN make static FFMPEG=/ffmpeg VERSION=$VERSION OUT=/rtsptoimage

FROM gcr.io/distroless/static-debian12
WORKDIR /app
COPY --from=build /rtsptoimage /app/rtsptoimage
COPY config.json /app/config.json
VOLUME /app/posters
EXPOSE 8083
ENTRYPOINT ["/app/rtsptoimage"]
CMD ["-config", "/app/config.json"]
