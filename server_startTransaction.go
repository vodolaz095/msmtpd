package msmtpd

import (
	"bufio"
	"context"
	"crypto/tls"
	"net"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.37.0"
	"go.opentelemetry.io/otel/trace"
)

// startTransaction takes network connection and wraps it into Transaction object to handle all remote
// client interactions via (E)SMTP protocol.
func (srv *Server) startTransaction(c net.Conn) (t *Transaction) {
	var err error
	var ptrs []string
	now := time.Now()
	mu := sync.Mutex{}
	atomic.AddUint64(&srv.transactionsAll, 1)
	atomic.AddInt32(&srv.transactionsActive, 1)
	srv.lastTransactionStartedAt = now
	ctx, cancel := context.WithCancel(srv.Context)
	remoteAddr := c.RemoteAddr().(*net.TCPAddr)
	ctxWithTracer, span := srv.Tracer.Start(ctx, "msmtpd.transaction",
		trace.WithSpanKind(trace.SpanKindServer), // важно
		trace.WithAttributes(
			semconv.OSName(runtime.GOOS),
			semconv.HostArchKey.String(runtime.GOARCH),
			semconv.ServerAddress(srv.Address().String()),
			semconv.HostName(srv.Hostname),
			semconv.ClientAddress(remoteAddr.IP.String()),
			semconv.ClientPort(remoteAddr.Port),
			semconv.TelemetrySDKLanguageGo,
		),
	)
	t = &Transaction{
		ID:        span.SpanContext().TraceID().String(),
		StartedAt: now,

		server:     srv,
		ServerName: srv.Hostname,
		Logger:     srv.Logger,

		Span: span,

		conn:   c,
		reader: bufio.NewReader(srv.wrapWithCounters(c)),
		writer: bufio.NewWriter(srv.wrapWithCounters(c)),
		Addr:   c.RemoteAddr(),
		PTRs:   make([]string, 0),
		ctx:    ctxWithTracer,
		cancel: cancel,

		Aliases:  nil,
		facts:    make(map[string]string, 0),
		counters: make(map[string]float64, 0),
		flags:    make(map[string]bool, 0),
		mu:       &mu,
	}
	t.LogInfo("Starting transaction %s for %s.", t.ID, t.Addr.String())
	// Check if the underlying connection is already TLS.
	// This will happen if the Listener provided Serve()
	// is from tls.Listen()
	var tlsConn *tls.Conn
	tlsConn, t.Encrypted = c.(*tls.Conn)
	span.SetAttributes(semconv.TLSEstablished(false))
	if t.Encrypted {
		err = tlsConn.Handshake()
		if err != nil {
			t.LogError(err, "while performing handshake")
			t.Secured = false
			t.Hate(tlsHandshakeFailedHate)
		} else {
			t.Secured = true
			version, found := TLSVersions[tlsConn.ConnectionState().Version]
			if found {
				t.LogInfo("Connection with %s is already encrypted for server `%s` with %s",
					t.Addr.String(), tlsConn.ConnectionState().ServerName, version,
				)
				span.SetAttributes(semconv.TLSProtocolVersion(version),
					semconv.TLSServerSubject(tlsConn.ConnectionState().ServerName))
			} else {
				t.LogWarn("Connection with %s is already encrypted for server `%s` with unknown protocol version %v",
					t.Addr.String(), tlsConn.ConnectionState().ServerName, tlsConn.ConnectionState().Version,
				)
			}
		}
		span.SetAttributes(semconv.TLSEstablished(t.Secured))
		state := tlsConn.ConnectionState()
		t.TLS = &state
	}
	if !srv.SkipResolvingPTR {
		ptrs, err = t.Resolver().LookupAddr(t.Context(), remoteAddr.IP.String())
		if err != nil {
			if strings.Contains(err.Error(), "no such host") {
				t.LogDebug("unable to resolve PTR record for %s: %s",
					remoteAddr.IP.String(), err,
				)
			} else {
				t.LogError(err, "while resolving remote address PTR record")
			}
			t.PTRs = make([]string, 0)
		} else {
			t.LogDebug("PTR addresses resolved for %s : %v",
				remoteAddr, ptrs,
			)
			t.PTRs = ptrs
			span.SetAttributes(attribute.StringSlice("msmtpd.PTRs", ptrs))
		}
	} else {
		t.LogDebug("PTR resolution disabled")
	}
	t.scanner = bufio.NewScanner(t.reader)
	return
}
