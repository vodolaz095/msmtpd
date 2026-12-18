package msmtpd

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// Write renders properly formatted message with headers and body into given writer
func (t *Transaction) Write(ctx context.Context, input io.Writer) (bytesWritten int64, err error) {
	_, span := t.server.Tracer.Start(ctx, "msmtpd.transaction.write",
		trace.WithSpanKind(trace.SpanKindInternal), // важно
	)
	defer span.End()
	var n int

	tlsDetails := ""
	if t.TLS != nil {
		version := "unknown"
		if val, ok := TLSVersions[t.TLS.Version]; ok {
			version = val
		}
		cipher := tls.CipherSuiteName(t.TLS.CipherSuite)
		tlsDetails = fmt.Sprintf(
			"\r\n\t(version=%s cipher=%s);",
			version,
			cipher,
		)
	}
	peerIP := ""
	if addr, ok := t.Addr.(*net.TCPAddr); ok {
		peerIP = addr.IP.String()
	}
	line := wrap([]byte(fmt.Sprintf(
		"Received: from %s ([%s]) by %s with %s;%s\r\n\t%s\r\n",
		t.HeloName,
		peerIP,
		t.ServerName,
		t.Protocol,
		tlsDetails,
		time.Now().Format(timeFormatForHeaders),
	)))
	n, err = input.Write(line)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		span.RecordError(err)
		return 0, fmt.Errorf("error received header: %w", err)
	}
	bytesWritten += int64(n)
	span.AddEvent("received header is written")

	for k, v := range t.Parsed.Header {
		for _, val := range v {
			n, err = fmt.Fprintf(input, "%s: %s\r\n", k, val)
			if err != nil {
				span.SetStatus(codes.Error, err.Error())
				span.RecordError(err)
				return 0, fmt.Errorf("error writing header %s: %s: %w", k, val, err)
			}
			bytesWritten += int64(n)
		}
	}
	n, err = fmt.Fprintf(input, "\r\n")
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		span.RecordError(err)
		return 0, fmt.Errorf("error writing separator: %w", err)
	}
	bytesWritten += int64(n)
	span.AddEvent("headers are written", trace.WithAttributes(
		attribute.Int("n_headers", len(t.Parsed.Header)),
		attribute.Int64("total_bytes_written", bytesWritten),
	))

	bodyBytesWritten, err := io.Copy(input, t.Parsed.Body)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		span.RecordError(err)
		return 0, fmt.Errorf("error writing body: %w", err)
	}
	result := bytesWritten + bodyBytesWritten
	span.AddEvent("body is written", trace.WithAttributes(
		attribute.Int64("body_bytes_written", bodyBytesWritten),
		attribute.Int64("total_bytes_written", bytesWritten),
	))

	span.SetAttributes(attribute.Int64("msmtpd.transaction.body.bytes.written", result))
	return result, nil
}
