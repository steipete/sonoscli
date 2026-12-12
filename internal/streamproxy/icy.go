package streamproxy

import (
	"errors"
	"fmt"
	"io"
	"strings"
)

const ICYMetaInterval = 8192

func writeICY(w io.Writer, r io.Reader, title, sourceURL string) (int64, error) {
	meta := icyBlock(title, sourceURL)
	buf := make([]byte, ICYMetaInterval)
	remaining := ICYMetaInterval
	var written int64
	for {
		n, err := r.Read(buf[:remaining])
		if n > 0 {
			count, writeErr := w.Write(buf[:n])
			written += int64(count)
			if writeErr != nil {
				return written, writeErr
			}
			if count != n {
				return written, io.ErrShortWrite
			}
			remaining -= n
			if remaining == 0 {
				if _, writeErr := w.Write(meta); writeErr != nil {
					return written, writeErr
				}
				remaining = ICYMetaInterval
			}
		}
		if err == nil {
			continue
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return written, nil
		}
		return written, err
	}
}

func icyBlock(title, sourceURL string) []byte {
	text := fmt.Sprintf("StreamTitle='%s';StreamUrl='%s';", escapeICY(title), escapeICY(sourceURL))
	l := (len(text) + 15) / 16
	if l > 255 {
		text = text[:255*16]
		l = 255
	}
	out := make([]byte, 1+l*16)
	out[0] = byte(l)
	copy(out[1:], text)
	return out
}

func escapeICY(s string) string {
	return strings.NewReplacer("\\", "\\\\", "'", "\\'").Replace(s)
}
