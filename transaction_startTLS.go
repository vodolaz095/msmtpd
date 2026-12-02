package msmtpd

import (
	"bufio"
	"crypto/tls"
	"time"

	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.37.0"
	"go.opentelemetry.io/otel/trace"
)

func (t *Transaction) handleSTARTTLS(cmd command) {
	_, span := t.server.Tracer.Start(t.Context(), "msmtpd.transaction.handle_start_tls",
		trace.WithSpanKind(trace.SpanKindInternal), // важно
	)
	defer span.End()
	cmd.attachToSpan(span)
	var err error
	if t.Encrypted {
		t.LogDebug("Connection is already encrypted!")
		span.AddEvent("Connection is already encrypted!")
		t.reply(502, "Already running in TLS")
		return
	}
	if t.server.TLSConfig == nil {
		t.reply(502, "TLS not supported")
		return
	}
	t.LogDebug("STARTTLS [%s] is received...", cmd.line)
	tlsConn := tls.Server(t.conn, t.server.TLSConfig)
	t.reply(220, "Connection is encrypted, we can talk freely now!")
	err = tlsConn.Handshake()
	if err != nil {
		t.LogError(err, "couldn't perform handshake")
		span.SetStatus(codes.Error, err.Error())
		span.RecordError(err)
		t.Span.SetAttributes(semconv.TLSEstablished(false))
		t.reply(550, "TLS Handshake error")
		return
	}
	t.LogInfo("Connection is encrypted via StartTLS!")
	t.Span.SetAttributes(semconv.TLSEstablished(true))
	// Reset envelope as a new EHLO/HELO is required after STARTTLS
	t.reset()
	// Reset deadlines on the underlying connection before I replace it
	// with a TLS connection
	err = t.conn.SetDeadline(time.Time{})
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		span.RecordError(err)
		t.LogError(err, "error setting deadline for encrypted connection")
		t.reply(550, "TLS Handshake error")
		return
	}

	// Replace connection with a TLS connection
	t.conn = tlsConn
	t.reader = bufio.NewReader(tlsConn)
	t.writer = bufio.NewWriter(tlsConn)
	t.scanner = bufio.NewScanner(t.reader)
	t.Encrypted = true
	// Save connection state on peer
	state := tlsConn.ConnectionState()
	t.TLS = &state
	span.AddEvent("connection is encrypted")
	// Flush the connection to set new timeout deadlines
	t.flush()
	t.Love(commandExecutedProperly)
}
