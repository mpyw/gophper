//declscope:namespace stream

package gophper

import (
	"errors"
	"io"
	"math"
	"sync/atomic"
)

// Stream is a PHP stream in an any: what fopen returns. Close is fclose. To
// seek, assert the ReadWriteCloser to an io.Seeker.
type Stream struct{ io.ReadWriteCloser }

// phpStream is the PHP side of a Stream, or of an io.Reader argument.
//
//declscope:shared
type phpStream struct {
	conv   *conversion
	object *Object
	// empty counts the reads in a row that gave nothing, as from a stream
	// that does not block.
	//
	//declscope:private
	empty atomic.Int32
}

func (s *phpStream) ask(op byte, rest func(*wireWriter), decode func(*wireReader) error) error {
	w := &wireWriter{b: []byte{op}}
	if err := s.object.encode(s.conv, w); err != nil {
		return ErrNotInCall
	}
	rest(w)
	return s.conv.ask(w, decode)
}

// phpStreamChunk bounds what one Read asks for.
const phpStreamChunk = 1 << 20

func (s *phpStream) Read(p []byte) (n int, err error) {
	if len(p) == 0 {
		return 0, nil
	}
	err = s.ask('r', func(w *wireWriter) { w.u32(uint32(min(len(p), phpStreamChunk))) }, func(r *wireReader) error {
		switch r.tag() {
		case wireString:
			if n = copy(p, r.str()); n > 0 {
				s.empty.Store(0)
			} else if s.empty.Add(1) >= 100 {
				return io.ErrNoProgress
			}
			return nil
		case wireNull:
			return io.EOF
		}
		return errors.New("gophper: reading the PHP stream failed")
	})
	return n, err
}

func (s *phpStream) Write(p []byte) (n int, err error) {
	for n < len(p) && err == nil {
		chunk := p[n:min(len(p), n+phpStreamChunk)]
		err = s.ask('w', func(w *wireWriter) { w.str(string(chunk)) }, func(r *wireReader) error {
			r.tag()
			wrote := int64(r.u64())
			if wrote <= 0 {
				return errors.New("gophper: writing to the PHP stream failed")
			}
			n += int(wrote)
			return nil
		})
	}
	return n, err
}

func (s *phpStream) Seek(offset int64, whence int) (pos int64, err error) {
	err = s.ask('k', func(w *wireWriter) { w.u64(uint64(offset)); w.u32(uint32(whence)) }, func(r *wireReader) error {
		r.tag()
		if pos = int64(math.Float64frombits(r.u64())); pos < 0 {
			return errors.New("gophper: the PHP stream cannot seek there")
		}
		return nil
	})
	return pos, err
}

func (s *phpStream) Close() error {
	return s.ask('l', func(*wireWriter) {}, func(*wireReader) error { return nil })
}
