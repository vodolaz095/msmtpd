package msmtpd

import (
	"context"
	"fmt"
	"io"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// Write renders properly formatted message with headers and body into given writer
func (t *Transaction) Write(ctx context.Context, input io.Writer) (bytesWritten int64, err error) {
	span := trace.SpanFromContext(ctx)
	var n int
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

	bodyBytesWritten, err := io.Copy(input, t.Parsed.Body)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		span.RecordError(err)
		return 0, fmt.Errorf("error writing body: %w", err)
	}
	result := bytesWritten + bodyBytesWritten
	span.SetAttributes(attribute.Int64("msmtpd.transaction.bytes.written", result))
	return result, nil
}
