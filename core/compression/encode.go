package compression

import (
	"bytes"
	"fmt"
	"io"
	"sync"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/gzip"
	"github.com/klauspost/compress/zlib"
	"github.com/klauspost/compress/zstd"
)

// encoderWriter is the common interface of all supported stream encoders.
type encoderWriter interface {
	io.WriteCloser
	Flush() error
}

type poolKey struct {
	coding Coding
	level  int
}

type pooledEncoder struct {
	coding Coding
	level  int

	gz *gzip.Writer
	zl *zlib.Writer
	br *brotli.Writer
	zs *zstd.Encoder
}

var encoderPools sync.Map // map[poolKey]*sync.Pool

func newPooledEncoder(coding Coding, level int) (*pooledEncoder, error) {
	e := &pooledEncoder{coding: coding, level: level}
	switch coding {
	case Gzip:
		z, err := gzip.NewWriterLevel(io.Discard, level)
		if err != nil {
			return nil, err
		}
		e.gz = z
	case Deflate:
		z, err := zlib.NewWriterLevel(io.Discard, level)
		if err != nil {
			return nil, err
		}
		e.zl = z
	case Brotli:
		e.br = brotli.NewWriterLevel(io.Discard, level)
	case Zstd:
		z, err := zstd.NewWriter(io.Discard,
			zstd.WithEncoderLevel(zstd.EncoderLevelFromZstd(level)),
			zstd.WithEncoderConcurrency(1),
		)
		if err != nil {
			return nil, err
		}
		e.zs = z
	default:
		return nil, fmt.Errorf("unsupported compression algorithm %q", coding)
	}
	return e, nil
}

func (e *pooledEncoder) Write(p []byte) (int, error) {
	switch e.coding {
	case Gzip:
		return e.gz.Write(p)
	case Deflate:
		return e.zl.Write(p)
	case Brotli:
		return e.br.Write(p)
	case Zstd:
		return e.zs.Write(p)
	}
	return 0, fmt.Errorf("unsupported compression algorithm %q", e.coding)
}

func (e *pooledEncoder) Flush() error {
	switch e.coding {
	case Gzip:
		return e.gz.Flush()
	case Deflate:
		return e.zl.Flush()
	case Brotli:
		return e.br.Flush()
	case Zstd:
		return e.zs.Flush()
	}
	return fmt.Errorf("unsupported compression algorithm %q", e.coding)
}

func (e *pooledEncoder) Close() error {
	switch e.coding {
	case Gzip:
		return e.gz.Close()
	case Deflate:
		return e.zl.Close()
	case Brotli:
		return e.br.Close()
	case Zstd:
		return e.zs.Close()
	}
	return fmt.Errorf("unsupported compression algorithm %q", e.coding)
}

func (e *pooledEncoder) reset(w io.Writer) {
	switch e.coding {
	case Gzip:
		e.gz.Reset(w)
	case Deflate:
		e.zl.Reset(w)
	case Brotli:
		e.br.Reset(w)
	case Zstd:
		e.zs.Reset(w)
	}
}

func encoderPool(coding Coding, level int) *sync.Pool {
	key := poolKey{coding: coding, level: level}
	if v, ok := encoderPools.Load(key); ok {
		return v.(*sync.Pool)
	}
	np := &sync.Pool{New: func() any {
		e, err := newPooledEncoder(key.coding, key.level)
		if err != nil {
			return nil
		}
		return e
	}}
	actual, _ := encoderPools.LoadOrStore(key, np)
	return actual.(*sync.Pool)
}

// acquireEncoder borrows an encoder writing to w. The caller must Close it and
// then call releaseEncoder.
func acquireEncoder(coding Coding, level int, w io.Writer) (encoderWriter, error) {
	pool := encoderPool(coding, level)
	v := pool.Get()
	if v == nil {
		return nil, fmt.Errorf("compression: could not initialise %s encoder", coding)
	}
	e := v.(*pooledEncoder)
	e.reset(w)
	return e, nil
}

// releaseEncoder returns an already-closed encoder to its pool.
func releaseEncoder(e encoderWriter) {
	pe, ok := e.(*pooledEncoder)
	if !ok || pe == nil {
		return
	}
	pe.reset(io.Discard)
	encoderPool(pe.coding, pe.level).Put(pe)
}

// CompressBuffer compresses src with coding/level and returns the encoded bytes.
func CompressBuffer(coding Coding, level int, src []byte) ([]byte, error) {
	var buf bytes.Buffer
	enc, err := acquireEncoder(coding, level, &buf)
	if err != nil {
		return nil, err
	}
	if _, err := enc.Write(src); err != nil {
		_ = enc.Close()
		releaseEncoder(enc)
		return nil, err
	}
	if err := enc.Close(); err != nil {
		releaseEncoder(enc)
		return nil, err
	}
	releaseEncoder(enc)
	return buf.Bytes(), nil
}

// SmallBodyLimit is the largest known Content-Length that build.go buffers
// before compressing (larger responses are streamed through compressReadCloser).
const SmallBodyLimit int64 = 1 << 20
