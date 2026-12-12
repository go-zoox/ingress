package compression

import (
	"bytes"
	"fmt"
	"io"
)

// NewReadCloser wraps src so that reads return a compressed stream. The encoder
// is flushed after every source read (bounded by readChunkSize) so streaming
// responses keep their latency characteristics; Close finishes the encoder and
// releases pooled resources.
func NewReadCloser(coding Coding, level int, src io.ReadCloser) (io.ReadCloser, error) {
	if src == nil {
		return nil, fmt.Errorf("compression: nil source body")
	}
	rc := &compressReadCloser{
		src: src,
		buf: &bytes.Buffer{},
		tmp: make([]byte, readChunkSize),
	}
	enc, err := acquireEncoder(coding, level, rc.buf)
	if err != nil {
		return nil, err
	}
	rc.enc = enc
	return rc, nil
}

const readChunkSize = 32 << 10

type compressReadCloser struct {
	src io.ReadCloser
	enc encoderWriter
	buf *bytes.Buffer
	tmp []byte

	srcDone  bool
	encDone  bool
	released bool
	closed   bool
	err      error
}

func (r *compressReadCloser) Read(p []byte) (int, error) {
	for {
		if r.err != nil {
			return 0, r.err
		}
		if r.buf.Len() > 0 {
			return r.buf.Read(p)
		}
		if r.encDone {
			return 0, io.EOF
		}
		if r.srcDone {
			if err := r.enc.Close(); err != nil {
				r.err = err
				return 0, err
			}
			r.encDone = true
			r.release()
			continue
		}

		n, err := r.src.Read(r.tmp)
		if n > 0 {
			if _, werr := r.enc.Write(r.tmp[:n]); werr != nil {
				r.err = werr
				return 0, werr
			}
			if ferr := r.enc.Flush(); ferr != nil {
				r.err = ferr
				return 0, ferr
			}
		}
		if err == io.EOF {
			r.srcDone = true
			continue
		}
		if err != nil {
			r.err = err
			return 0, err
		}
		// (0, nil): keep reading; io.Reader allows it, and the next loop
		// iteration either produces buffered output or blocks on src again.
	}
}

func (r *compressReadCloser) Close() error {
	if r.closed {
		return nil
	}
	r.closed = true
	var firstErr error
	if !r.encDone {
		if err := r.enc.Close(); err != nil {
			firstErr = err
		}
		r.encDone = true
	}
	r.release()
	if err := r.src.Close(); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

func (r *compressReadCloser) release() {
	if r.released || r.enc == nil {
		return
	}
	r.released = true
	releaseEncoder(r.enc)
}
