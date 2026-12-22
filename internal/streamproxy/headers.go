package streamproxy

import (
	"bufio"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

type streamHeader struct{ key, value string }

// streamHeaders returns the headers in the order and spelling used on a raw connection.
func (s *Server) streamHeaders(src Source, icy bool) []streamHeader {
	headers := []streamHeader{
		{"Content-Type", "audio/mpeg"},
		{"Cache-Control", "no-store"},
		{"Connection", "close"},
	}
	// Finite tracks (e.g. playlist queue items) skip icy-* metadata. Sonos
	// uses those headers to identify radio stations and may refuse to advance
	// the queue when it sees them.
	if src.IsFiniteTrack() {
		return append(headers, streamHeader{"Accept-Ranges", "none"})
	}
	headers = append(headers,
		streamHeader{"icy-name", "Sonos CLI"},
		streamHeader{"icy-description", src.DisplayTitle()},
		streamHeader{"icy-genre", src.DisplayProvider()},
		streamHeader{"icy-br", strings.TrimSuffix(s.cfg.Bitrate, "k")},
	)
	if icy {
		headers = append(headers, streamHeader{"icy-metaint", strconv.Itoa(ICYMetaInterval)})
	}
	return headers
}

func (s *Server) writeRawHeaders(rw *bufio.ReadWriter, src Source, icy bool) {
	_, _ = fmt.Fprint(rw, "HTTP/1.0 200 OK\r\n")
	for _, h := range s.streamHeaders(src, icy) {
		_, _ = fmt.Fprintf(rw, "%s: %s\r\n", h.key, sanitizeHeaderValue(h.value)) //nolint:gosec // header value is CR/LF sanitized.
	}
	_, _ = fmt.Fprint(rw, "\r\n")
	_ = rw.Flush()
}

func (s *Server) writeHeaders(w http.ResponseWriter, src Source, icy bool) {
	for _, h := range s.streamHeaders(src, icy) {
		w.Header().Set(h.key, h.value)
	}
	w.WriteHeader(http.StatusOK)
}

func sanitizeHeaderValue(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
}
