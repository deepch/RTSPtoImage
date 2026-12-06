// Package decode turns H.264 and H.265 frames into pictures with FFmpeg's
// libavcodec (cgo). It needs FFmpeg 5 or newer: libavcodec, libavutil and
// libswscale with their headers.
package decode

/*
#cgo pkg-config: libavcodec libavutil libswscale
#include <libavcodec/avcodec.h>
#include <libavutil/error.h>
#include <libavutil/log.h>
#include <libswscale/swscale.h>
#include <stdlib.h>
#include <string.h>

static int open_decoder(AVCodecContext **out, int hevc) {
	const AVCodec *codec = avcodec_find_decoder(hevc ? AV_CODEC_ID_HEVC : AV_CODEC_ID_H264);
	AVCodecContext *ctx;
	if (!codec) {
		return -1;
	}
	ctx = avcodec_alloc_context3(codec);
	if (!ctx) {
		return -2;
	}
	ctx->thread_count = 1;
	if (avcodec_open2(ctx, codec, NULL) < 0) {
		avcodec_free_context(&ctx);
		return -3;
	}
	*out = ctx;
	return 0;
}

static int send_packet(AVCodecContext *ctx, uint8_t *data, int size) {
	AVPacket *pkt = av_packet_alloc();
	int ret;
	if (!pkt) {
		return AVERROR(ENOMEM);
	}
	ret = av_new_packet(pkt, size);
	if (ret < 0) {
		av_packet_free(&pkt);
		return ret;
	}
	memcpy(pkt->data, data, (size_t)size);
	ret = avcodec_send_packet(ctx, pkt);
	av_packet_free(&pkt);
	return ret;
}

static int is_eagain(int err) { return err == AVERROR(EAGAIN); }

static struct SwsContext *make_sws(struct SwsContext *old, int w, int h, int fmt) {
	return sws_getCachedContext(old, w, h, fmt, w & ~1, h & ~1, AV_PIX_FMT_YUV420P, SWS_BILINEAR, NULL, NULL, NULL);
}

static int to_yuv420(struct SwsContext *sws, AVFrame *src, uint8_t *y, uint8_t *u, uint8_t *v, int w) {
	uint8_t *dst[4] = {y, u, v, NULL};
	int lines[4] = {w, w / 2, w / 2, 0};
	return sws_scale(sws, (const uint8_t *const *)src->data, src->linesize, 0, src->height, dst, lines);
}

static void quiet(void) { av_log_set_level(AV_LOG_FATAL); }
*/
import "C"

import (
	"errors"
	"fmt"
	"image"
	"unsafe"

	"github.com/deepch/vdk/av"
	"github.com/deepch/vdk/codec/h264parser"
	"github.com/deepch/vdk/codec/h265parser"
)

// ErrCodec means the stream has no H.264 or H.265 video.
var ErrCodec = errors.New("decode: no H.264 or H.265 video")

func init() {
	// Broken frames after packet loss are normal for cameras; the errors
	// come back from Decode, FFmpeg need not print them as well.
	C.quiet()
}

// Decoder decodes one video track. It is not safe for concurrent use.
type Decoder struct {
	ctx    *C.AVCodecContext
	sws    *C.struct_SwsContext
	frame  *C.AVFrame
	params []byte // parameter sets in Annex B, sent before each key frame
	buf    []byte
}

// New opens a decoder for H.264 or H.265 codec data.
func New(cd av.CodecData) (*Decoder, error) {
	var sets [][]byte
	hevc := 0
	switch c := cd.(type) {
	case h264parser.CodecData:
		sets = [][]byte{c.SPS(), c.PPS()}
	case h265parser.CodecData:
		sets = [][]byte{c.VPS(), c.SPS(), c.PPS()}
		hevc = 1
	default:
		return nil, ErrCodec
	}
	d := &Decoder{}
	for _, s := range sets {
		d.params = append(append(d.params, 0, 0, 0, 1), s...)
	}
	if rc := C.open_decoder(&d.ctx, C.int(hevc)); rc != 0 {
		return nil, fmt.Errorf("decode: cannot open the %v decoder (%d)", cd.Type(), int(rc))
	}
	if d.frame = C.av_frame_alloc(); d.frame == nil {
		d.Close()
		return nil, errors.New("decode: out of memory")
	}
	return d, nil
}

// Close frees the decoder.
func (d *Decoder) Close() {
	if d.sws != nil {
		C.sws_freeContext(d.sws)
		d.sws = nil
	}
	if d.frame != nil {
		C.av_frame_free(&d.frame)
	}
	if d.ctx != nil {
		C.avcodec_free_context(&d.ctx)
	}
}

// Decode sends one frame (Annex B or length-prefixed NAL units) and
// returns the newest picture the decoder produced, or nil when it has
// none yet. Pictures are YUV 4:2:0 with even dimensions.
func (d *Decoder) Decode(data []byte, keyFrame bool) (*image.YCbCr, error) {
	if len(data) == 0 {
		return nil, nil
	}
	nalus, _ := h264parser.SplitNALUs(data)
	if len(nalus) == 0 {
		return nil, nil
	}
	d.buf = d.buf[:0]
	if keyFrame {
		d.buf = append(d.buf, d.params...)
	}
	for _, n := range nalus {
		d.buf = append(append(d.buf, 0, 0, 0, 1), n...)
	}
	var last *image.YCbCr
	for try := 0; try < 2; try++ {
		ret := C.send_packet(d.ctx, (*C.uint8_t)(unsafe.Pointer(&d.buf[0])), C.int(len(d.buf)))
		img, err := d.drain()
		if img != nil {
			last = img
		}
		if err != nil {
			return last, err
		}
		if ret >= 0 {
			return last, nil
		}
		if C.is_eagain(ret) == 0 {
			return last, avError(ret)
		}
	}
	return last, nil
}

func (d *Decoder) drain() (*image.YCbCr, error) {
	var last *image.YCbCr
	for {
		ret := C.avcodec_receive_frame(d.ctx, d.frame)
		if C.is_eagain(ret) != 0 {
			return last, nil
		}
		if ret < 0 {
			return last, avError(ret)
		}
		img, err := d.picture()
		C.av_frame_unref(d.frame)
		if err != nil {
			return last, err
		}
		last = img
	}
}

// picture converts the current frame to YUV 4:2:0 (cameras also send
// 4:2:2, full-range and 10-bit formats).
func (d *Decoder) picture() (*image.YCbCr, error) {
	w, h := int(d.frame.width)&^1, int(d.frame.height)&^1
	if w < 2 || h < 2 {
		return nil, nil
	}
	d.sws = C.make_sws(d.sws, d.frame.width, d.frame.height, C.int(d.frame.format))
	if d.sws == nil {
		return nil, errors.New("decode: unsupported pixel format")
	}
	img := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	rc := C.to_yuv420(d.sws, d.frame,
		(*C.uint8_t)(unsafe.Pointer(&img.Y[0])),
		(*C.uint8_t)(unsafe.Pointer(&img.Cb[0])),
		(*C.uint8_t)(unsafe.Pointer(&img.Cr[0])),
		C.int(w))
	if rc <= 0 {
		return nil, errors.New("decode: scaling failed")
	}
	return img, nil
}

func avError(code C.int) error {
	buf := make([]C.char, 128)
	C.av_strerror(code, &buf[0], C.size_t(len(buf)))
	return errors.New("decode: " + C.GoString(&buf[0]))
}
