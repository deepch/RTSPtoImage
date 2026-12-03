package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"log"
	"time"

	"github.com/deepch/vdk/av"
	"github.com/deepch/vdk/codec/h264parser"
	"github.com/deepch/vdk/format/rtspv2"
)

var (
	errNoVideo     = errors.New("stream exit no video")
	errDisconnect  = errors.New("stream exit rtsp disconnect")
	errNoViewer    = errors.New("stream exit on demand no viewer")
	errStopped     = errors.New("stream stopped")
	errUnsupported = errors.New("stream video codec is not h264")
)

var (
	noKeyTimeout      = 20 * time.Second
	viewerCheckEvery  = 20 * time.Second
	restartDelay      = time.Second
	openStreamDecoder = decoderFromCodecs
	encodeFrame       = encodeJPEG
)

// packetSession is the piece of an RTSP client the publish loop reads.
type packetSession interface {
	Close()
	Packets() <-chan *av.Packet
	Signals() <-chan int
	Codecs() []av.CodecData
}

type rtspSession struct {
	c *rtspv2.RTSPClient
}

func (s *rtspSession) Close()                     { s.c.Close() }
func (s *rtspSession) Packets() <-chan *av.Packet { return s.c.OutgoingPacketQueue }
func (s *rtspSession) Signals() <-chan int        { return s.c.Signals }
func (s *rtspSession) Codecs() []av.CodecData     { return s.c.CodecData }

type frameDecoder interface {
	Decode([]byte) (*image.YCbCr, error)
	Close()
}

func serveStreams(ctx context.Context) {
	for _, st := range Config.staticStreams() {
		go RTSPWorkerLoop(ctx, st.Name, st.URL, false)
	}
}

func RTSPWorkerLoop(ctx context.Context, name, url string, onDemand bool) {
	defer Config.RunUnlock(name)
	for {
		if ctx.Err() != nil {
			return
		}
		log.Println(name, "stream try connect")
		err := RTSPWorker(ctx, name, url, onDemand)
		if err != nil {
			log.Println(name, err)
		}
		if errors.Is(err, errStopped) || errors.Is(err, errNoViewer) {
			return
		}
		if onDemand && !Config.HasViewer(name) {
			log.Println(name, errNoViewer)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(restartDelay):
		}
	}
}

func RTSPWorker(ctx context.Context, name, rawURL string, onDemand bool) error {
	if _, ok := Config.options(name); !ok {
		return errStopped
	}
	client, err := rtspv2.Dial(rtspv2.RTSPClientOptions{
		URL:              rawURL,
		DisableAudio:     true,
		DialTimeout:      3 * time.Second,
		ReadWriteTimeout: 5 * time.Second,
		Debug:            Config.Server.Debug,
	})
	if err != nil {
		return err
	}
	defer client.Close()
	return runSession(ctx, name, onDemand, &rtspSession{c: client})
}

func runSession(ctx context.Context, name string, onDemand bool, client packetSession) error {
	opt, ok := Config.options(name)
	if !ok {
		return errStopped
	}
	fps := opt.MJPEGFps
	if fps <= 0 {
		fps = defaultMJPEGFPS
	}
	keyTest := time.NewTimer(noKeyTimeout)
	clientTest := time.NewTimer(viewerCheckEvery)
	defer keyTest.Stop()
	defer clientTest.Stop()

	dec, videoIDX, err := openStreamDecoder(client.Codecs())
	if err != nil {
		return err
	}
	defer func() {
		if dec != nil {
			dec.Close()
		}
	}()

	var videoStart bool
	var lastPublish time.Time
	var posterWritten bool
	interval := time.Second / time.Duration(fps)

	for {
		select {
		case <-ctx.Done():
			return errStopped
		case <-clientTest.C:
			clientTest.Reset(viewerCheckEvery)
			if onDemand && !Config.HasViewer(name) {
				return errNoViewer
			}
		case <-keyTest.C:
			return errNoVideo
		case signal := <-client.Signals():
			switch signal {
			case rtspv2.SignalCodecUpdate:
				next, idx, err := openStreamDecoder(client.Codecs())
				if err != nil {
					return err
				}
				if next == nil {
					continue
				}
				if dec != nil {
					dec.Close()
				}
				dec = next
				videoIDX = idx
			case rtspv2.SignalStreamRTPStop:
				return errDisconnect
			}
		case packet := <-client.Packets():
			if packet == nil || dec == nil || packet.Idx != videoIDX {
				continue
			}
			if packet.IsKeyFrame {
				keyTest.Reset(noKeyTimeout)
				videoStart = true
			}
			if !videoStart {
				continue
			}
			// Every picture is decoded so later P-frames still have references.
			// JPEG output is limited to mjpeg_fps.
			img, err := dec.Decode(packet.Data)
			if err != nil {
				log.Println(name, "decode", err)
				continue
			}
			if img == nil {
				continue
			}
			now := time.Now()
			if !lastPublish.IsZero() && now.Sub(lastPublish) < interval {
				continue
			}
			buf, err := encodeFrame(img, opt.JPEGQuality)
			if err != nil {
				log.Println(name, "jpeg", err)
				continue
			}
			lastPublish = now
			Config.Broadcast(name, buf)
			if opt.Poster && (packet.IsKeyFrame || !posterWritten) {
				if err := writePoster(name, buf); err != nil {
					log.Println(name, "poster", err)
				} else {
					posterWritten = true
				}
			}
		}
	}
}

func decoderFromCodecs(codecs []av.CodecData) (frameDecoder, int8, error) {
	if len(codecs) == 0 {
		return nil, 0, nil
	}
	for i, codec := range codecs {
		if codec == nil || !codec.Type().IsVideo() {
			continue
		}
		h264, ok := codec.(h264parser.CodecData)
		if !ok || codec.Type() != av.H264 {
			return nil, 0, errUnsupported
		}
		dec, err := newH264Decoder(h264.AVCDecoderConfRecordBytes())
		if err != nil {
			return nil, 0, err
		}
		return dec, int8(i), nil
	}
	return nil, 0, errNoVideo
}

func encodeJPEG(img image.Image, quality int) ([]byte, error) {
	if img == nil {
		return nil, errors.New("jpeg: nil image")
	}
	buf := bytes.NewBuffer(make([]byte, 0, 64*1024))
	if quality <= 0 || quality > 100 {
		quality = defaultJPEGQuality
	}
	if err := jpeg.Encode(buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
