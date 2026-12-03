package main

/*
#cgo pkg-config: libavcodec libavutil libswscale
#include <libavcodec/avcodec.h>
#include <libavutil/error.h>
#include <libavutil/imgutils.h>
#include <libswscale/swscale.h>
#include <stdlib.h>
#include <string.h>

static int open_h264(AVCodecContext **out, uint8_t *extra, int extraSize) {
	const AVCodec *codec = avcodec_find_decoder(AV_CODEC_ID_H264);
	AVCodecContext *ctx;
	if (!codec) {
		return -1;
	}
	ctx = avcodec_alloc_context3(codec);
	if (!ctx) {
		return -2;
	}
	if (extra && extraSize > 0) {
		ctx->extradata = av_mallocz((size_t)extraSize + AV_INPUT_BUFFER_PADDING_SIZE);
		if (!ctx->extradata) {
			avcodec_free_context(&ctx);
			return -3;
		}
		memcpy(ctx->extradata, extra, (size_t)extraSize);
		ctx->extradata_size = extraSize;
	}
	ctx->thread_count = 1;
	if (avcodec_open2(ctx, codec, NULL) < 0) {
		avcodec_free_context(&ctx);
		return -4;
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

static int recv_frame(AVCodecContext *ctx, AVFrame *frame) {
	return avcodec_receive_frame(ctx, frame);
}

static int is_eagain(int err) {
	return err == AVERROR(EAGAIN);
}

static struct SwsContext *make_sws(int srcW, int srcH, int srcFmt, int dstW, int dstH) {
	return sws_getContext(srcW, srcH, srcFmt, dstW, dstH, AV_PIX_FMT_YUV420P, SWS_BILINEAR, NULL, NULL, NULL);
}

static int scale_to_yuv420(struct SwsContext *sws, AVFrame *src, uint8_t *y, uint8_t *u, uint8_t *v, int dstW, int srcH) {
	uint8_t *dst[4];
	int lines[4];
	dst[0] = y;
	dst[1] = u;
	dst[2] = v;
	dst[3] = NULL;
	lines[0] = dstW;
	lines[1] = dstW / 2;
	lines[2] = dstW / 2;
	lines[3] = 0;
	return sws_scale(sws, (const uint8_t *const *)src->data, src->linesize, 0, srcH, dst, lines);
}

static void copy_err(int err, char *buf, int n) {
	av_strerror(err, buf, (size_t)n);
}

static AVFrame *probe_frame(int w, int h, int fill) {
	AVFrame *f = av_frame_alloc();
	if (!f) {
		return 0;
	}
	f->width = w;
	f->height = h;
	f->format = AV_PIX_FMT_YUV420P;
	if (!fill) {
		return f;
	}
	if (av_frame_get_buffer(f, 32) < 0) {
		av_frame_free(&f);
		return 0;
	}
	memset(f->data[0], 40, (size_t)f->linesize[0] * (size_t)h);
	return f;
}
*/
import "C"
import (
	"errors"
	"image"
	"unsafe"
)

// h264Decoder turns AVCC H264 access units into YUV420 images.
// vdk's cgo decoder still calls avcodec_decode_video2, which FFmpeg 7 removed.
type h264Decoder struct {
	ctx    *C.AVCodecContext
	sws    *C.struct_SwsContext
	srcW   int
	srcH   int
	dstW   int
	dstH   int
	swsFmt int
}

func newH264Decoder(extradata []byte) (*h264Decoder, error) {
	var ctx *C.AVCodecContext
	var extra *C.uint8_t
	if len(extradata) > 0 {
		extra = (*C.uint8_t)(C.CBytes(extradata))
		defer C.free(unsafe.Pointer(extra))
	}
	rc := C.open_h264(&ctx, extra, C.int(len(extradata)))
	if rc != 0 || ctx == nil {
		return nil, errors.New("ffmpeg: open h264 decoder failed")
	}
	return &h264Decoder{ctx: ctx}, nil
}

func (d *h264Decoder) Close() {
	if d == nil {
		return
	}
	if d.sws != nil {
		C.sws_freeContext(d.sws)
		d.sws = nil
	}
	if d.ctx != nil {
		C.avcodec_free_context(&d.ctx)
	}
}

func (d *h264Decoder) Decode(data []byte) (*image.YCbCr, error) {
	if d == nil || d.ctx == nil || len(data) == 0 {
		return nil, nil
	}
	var last *image.YCbCr
	for try := 0; try < 2; try++ {
		ret := C.send_packet(d.ctx, (*C.uint8_t)(unsafe.Pointer(&data[0])), C.int(len(data)))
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
			return last, ffmpegError(ret)
		}
	}
	return last, nil
}

func (d *h264Decoder) drain() (*image.YCbCr, error) {
	frame := C.av_frame_alloc()
	if frame == nil {
		return nil, errors.New("ffmpeg: av_frame_alloc failed")
	}
	defer C.av_frame_free(&frame)
	var last *image.YCbCr
	for {
		ret := C.recv_frame(d.ctx, frame)
		if C.is_eagain(ret) != 0 {
			return last, nil
		}
		if ret < 0 {
			return last, ffmpegError(ret)
		}
		img, err := d.toImage(frame)
		C.av_frame_unref(frame)
		if err != nil {
			return last, err
		}
		if img != nil {
			last = img
		}
	}
}

// toImageProbe checks size handling with a frame that was not decoded.
// fill allocates a YUV420 buffer so the scaler can run.
func (d *h264Decoder) toImageProbe(w, h int, fill bool) (*image.YCbCr, error) {
	filled := C.int(0)
	if fill {
		filled = 1
	}
	frame := C.probe_frame(C.int(w), C.int(h), filled)
	defer C.av_frame_free(&frame)
	return d.toImage(frame)
}

func (d *h264Decoder) toImage(frame *C.AVFrame) (*image.YCbCr, error) {
	srcW := int(frame.width)
	srcH := int(frame.height)
	w := srcW &^ 1
	h := srcH &^ 1
	if w < 2 || h < 2 {
		return nil, nil
	}
	format := int(frame.format)
	if d.sws == nil || d.srcW != srcW || d.srcH != srcH || d.dstW != w || d.dstH != h || d.swsFmt != format {
		if d.sws != nil {
			C.sws_freeContext(d.sws)
		}
		d.sws = C.make_sws(C.int(srcW), C.int(srcH), C.int(format), C.int(w), C.int(h))
		if d.sws == nil {
			return nil, errors.New("ffmpeg: sws_getContext failed")
		}
		d.srcW, d.srcH, d.dstW, d.dstH, d.swsFmt = srcW, srcH, w, h, format
	}
	y := make([]byte, w*h)
	cw, ch := w/2, h/2
	cb := make([]byte, cw*ch)
	cr := make([]byte, cw*ch)
	rc := C.scale_to_yuv420(
		d.sws,
		frame,
		(*C.uint8_t)(unsafe.Pointer(&y[0])),
		(*C.uint8_t)(unsafe.Pointer(&cb[0])),
		(*C.uint8_t)(unsafe.Pointer(&cr[0])),
		C.int(w),
		C.int(srcH),
	)
	if rc <= 0 {
		return nil, errors.New("ffmpeg: sws_scale failed")
	}
	return &image.YCbCr{
		Y:              y,
		Cb:             cb,
		Cr:             cr,
		YStride:        w,
		CStride:        cw,
		SubsampleRatio: image.YCbCrSubsampleRatio420,
		Rect:           image.Rect(0, 0, w, h),
	}, nil
}

func ffmpegError(code C.int) error {
	buf := (*C.char)(C.CBytes(make([]byte, 128)))
	defer C.free(unsafe.Pointer(buf))
	C.copy_err(code, buf, 128)
	return errors.New("ffmpeg: " + C.GoString(buf))
}
