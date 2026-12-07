package fault

import (
	"errors"
	"fmt"
	"net"
	"net/http"

	"github.com/chaos-proxy/chaos-proxy/internal/config"
)

type lingerer interface {
	SetLinger(sec int) error
}

// AbortConnection hijacks the underlying client connection and drops it according to cfg.Mode.
func AbortConnection(w http.ResponseWriter, cfg *config.AbortFault) error {
	hj, ok := w.(http.Hijacker)
	if !ok {
		return errors.New("response writer does not support http.Hijacker")
	}

	conn, bufrw, err := hj.Hijack()
	if err != nil {
		return fmt.Errorf("hijack connection: %w", err)
	}

	mode := config.AbortModeTCPRST
	if cfg != nil && cfg.Mode != "" {
		mode = cfg.Mode
	}

	if mode == config.AbortModeMidStream {
		// Advertise a 4096-byte JSON payload, flush a truncated fragment, and close with FIN
		// so the kernel delivers the partial response reliably and triggers io.ErrUnexpectedEOF
		// when the client attempts to read/parse the body.
		raw := "HTTP/1.1 200 OK\r\n" +
			"Content-Type: application/json; charset=utf-8\r\n" +
			"X-Chaos-Proxy: abort-mid-stream\r\n" +
			"Content-Length: 4096\r\n" +
			"Connection: close\r\n\r\n" +
			`{"chaos":"mid_stream_drop","partial_payload":"truncated_`
		_, _ = bufrw.WriteString(raw)
		_ = bufrw.Flush()
		return conn.Close()
	}

	// For tcp_rst, SetLinger(0) instructs the OS TCP stack to discard queued buffers
	// and emit a TCP RST packet immediately upon Close(), triggering ECONNRESET on the client.
	setZeroLinger(conn)
	return conn.Close()
}

func setZeroLinger(conn net.Conn) {
	if l, ok := conn.(lingerer); ok {
		_ = l.SetLinger(0)
		return
	}
	if tcpConn, ok := conn.(*net.TCPConn); ok {
		_ = tcpConn.SetLinger(0)
	}
}
