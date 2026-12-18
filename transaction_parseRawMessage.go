package msmtpd

import (
	"bufio"
	"context"
	"fmt"
	"net/mail"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// All messages MUST have a 'Date' and 'From' header and a message may not
// contain more than one 'Date', 'From', 'Sender', 'Reply-To', 'To', 'Cc', 'Bcc',
// 'Message-Id', 'In-Reply-To', 'References' or 'Subject' header.
// (c) RFC 5322

// uniqueHeaders are headers that should not have duplicates according to RFC 5322
var uniqueHeaders = []string{
	"Date",
	"From",
	"Sender",
	"Reply-To",
	"To",
	"Cc",
	"Bcc",
	"Message-Id",
	"In-Reply-To",
	"References",
	"Subject",
}

// parseRawMessage reads raw byte stream and tries to parse
func (t *Transaction) parseRawMessage(ctx context.Context, input *bufio.Reader) (err error) {
	span := trace.SpanFromContext(ctx)
	defer func() {
		if err != nil {
			span.SetStatus(codes.Error, err.Error())
			span.RecordError(err)
		}
	}()

	t.Parsed, err = mail.ReadMessage(input)
	if err != nil {
		t.LogWarn("%s : while parsing message body", err)
		t.Hate(malformedMessagePenalty)
		return fmt.Errorf("error parsing body: %w", err)
	}

	// date header is mandatory according to RFC 5322
	t.Date, err = t.Parsed.Header.Date()
	if err != nil {
		t.LogWarn("%s : while parsing message date", err)
		t.Hate(malformedMessagePenalty)
		return fmt.Errorf("error parsing date: %w", err)
	}
	t.LogInfo("Message created on %s - %s ago",
		t.Date.Format(timeFormatForHeaders), time.Since(t.Date).String(),
	)

	// from header is mandatory according to RFC 5322 and should be single!
	from, err := t.Parsed.Header.AddressList("From")
	if err != nil {
		t.LogWarn("%s : while parsing message from header %s",
			err, t.Parsed.Header.Get("From"),
		)
		t.Hate(malformedMessagePenalty)
		return fmt.Errorf("error parsing from header: %w", err)
	}
	if len(from) != 1 {
		t.LogWarn("From should contain 1 address")
		t.Hate(malformedMessagePenalty)
		return fmt.Errorf("error parsing from header: multiple addresses are not allowed")
	}
	t.From = from[0]

	// check for duplicate headers
	for _, header := range uniqueHeaders {
		parts, found := t.Parsed.Header[header]
		if found {
			if len(parts) > 1 {
				t.LogWarn("Duplicate header %s %v is found",
					header, parts,
				)
				t.Hate(malformedMessagePenalty)
				return fmt.Errorf("duplicate header '%s' with %v parts found!", header, len(parts))
			}
		}
	}

	// handle subject, it can be empty
	subject := t.Parsed.Header.Get("Subject")
	if subject != "" {
		decoded, decodeErr := decodeBase64EncodedSubject(subject)
		if decodeErr != nil {
			t.LogWarn("%s : while decoding base64 encoded header", decodeErr)
		} else {
			subject = decoded
			t.LogInfo("Subject: %s", subject)
			t.Span.SetAttributes(attribute.String("msmtpd.body.subject", subject))
			span.SetAttributes(attribute.String("msmtpd.body.subject", subject))
			t.SetFact(SubjectFact, subject)
			t.Subject = subject
		}
	}

	// handle sender header
	if t.Parsed.Header.Get("Sender") != "" {
		senders, err := t.Parsed.Header.AddressList("Sender")
		if err != nil {
			t.LogWarn("%s : while parsing message sender header %s",
				err, t.Parsed.Header.Get("From"),
			)
			t.Hate(malformedMessagePenalty)
			return fmt.Errorf("error parsing sender header: %w", err)
		}
		if len(senders) != 1 {
			t.LogWarn("Sender should contain 1 address")
			t.Hate(malformedMessagePenalty)
			return fmt.Errorf("error parsing sender header: multiple addresses are not allowed")
		}
		t.Sender = senders[0]
	}

	if t.Parsed.Header.Get("To") != "" {
		t.To, err = t.Parsed.Header.AddressList("To")
		if err != nil {
			t.LogWarn("%s : while parsing message to header %s",
				err, t.Parsed.Header.Get("To"),
			)
			t.Hate(malformedMessagePenalty)
			return fmt.Errorf("error parsing to header: %w", err)
		}
	} else if len(t.Aliases) > 0 {
		t.LogWarn("To header is missing, loading from aliases")
		t.To = t.Aliases
	} else if len(t.RcptTo) > 0 {
		t.LogWarn("To header is missing, loading from RCPT TO")
		t.To = t.RcptTo
	} else {
		t.LogWarn("To header is missing")
		t.Hate(malformedMessagePenalty)
		return fmt.Errorf("to header is missing")
	}

	if t.Parsed.Header.Get("Cc") != "" {
		t.Cc, err = t.Parsed.Header.AddressList("Cc")
		if err != nil {
			t.LogWarn("%s : while parsing message for cc header %s",
				err, t.Parsed.Header.Get("Cc"),
			)
			t.Hate(malformedMessagePenalty)
			return fmt.Errorf("error parsing cc header: %w", err)
		}
	}

	if t.Parsed.Header.Get("Bcc") != "" {
		t.Bcc, err = t.Parsed.Header.AddressList("Bcc")
		if err != nil {
			t.LogWarn("%s : while parsing message for bcc header %s",
				err, t.Parsed.Header.Get("Bcc"),
			)
			t.Hate(malformedMessagePenalty)
			return fmt.Errorf("error parsing bcc header: %w", err)
		}
	}

	t.MessageID = t.Parsed.Header.Get("Message-Id")
	t.ReplyTo = t.Parsed.Header.Get("Reply-To")
	t.InReplyTo = t.Parsed.Header.Get("In-Reply-To")
	t.References = t.Parsed.Header.Get("References")

	return nil
}
