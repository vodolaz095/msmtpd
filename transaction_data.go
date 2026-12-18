package msmtpd

import (
	"bufio"
	"io"
	"time"

	"go.opentelemetry.io/otel/trace"
)

// handleData process message body when `DATA` is called.
// TODO - refactor
func (t *Transaction) handleDATA(cmd command) {
	ctx, span := t.server.Tracer.Start(t.Context(), "msmtpd.transaction.handle_data",
		trace.WithSpanKind(trace.SpanKindInternal), // важно
	)
	cmd.attachToSpan(span)
	defer span.End()

	var checkErr error
	var deliverErr error

	if t.HeloName == "" {
		t.LogDebug("DATA called without HELO/EHLO!")
		span.AddEvent("DATA called without HELO/EHLO!")
		t.Hate(missingParameterPenalty)
		t.reply(502, "Please introduce yourself first.")
		return
	}
	if !t.Encrypted && t.server.ForceTLS {
		t.LogDebug("DATA called without STARTTLS!")
		span.AddEvent("DATA called without STARTTLS!")
		t.Hate(missingParameterPenalty)
		t.reply(502, "Please turn on TLS by issuing a STARTTLS command.")
		return
	}
	if t.server.Authenticator != nil && t.Username == "" {
		t.LogDebug("DATA called without authentication!")
		span.AddEvent("DATA called without authentication!")
		t.Hate(missingParameterPenalty)
		t.reply(530, "Authentication Required.")
		return
	}
	if t.MailFrom == nil && !t.IsFlagSet(NullSenderFlag) {
		t.Hate(missingParameterPenalty)
		t.LogDebug("DATA called without MAIL FROM!")
		span.AddEvent("DATA called without MAIL FROM!")
		t.reply(502, "It seems you haven't called MAIL FROM in order to explain who sends your message.")
		return
	}
	if len(t.RcptTo) == 0 {
		t.Hate(missingParameterPenalty)
		t.LogDebug("DATA called without RCPT TO!")
		t.reply(502, "It seems you haven't called RCPT TO in order to explain for whom do you want to deliver your message.")
		return
	}
	t.LogDebug("DATA is called...")
	t.reply(354, "Ok, you managed to talk me into accepting your message. Go on, end your data with <CR><LF>.<CR><LF>")
	err := t.conn.SetDeadline(time.Now().Add(t.server.DataTimeout))
	if err != nil {
		t.LogError(err, "while setting deadline for connection")
		return
	}
	reader := io.LimitReader(t.reader, int64(t.server.MaxMessageSize)+1)
	buf := bufio.NewReader(reader)
	err = t.parseRawMessage(ctx, buf)
	if err != nil {
		if err == io.EOF {
			t.LogWarn("body is too big")
		} else {
			t.LogWarn("%s : while parsing message date", err)
			t.Hate(tooBigMessagePenalty)
			t.reset()
		}
		t.error(ErrorSMTP{
			Code:    521,
			Message: "Stop sending me this nonsense, please!",
		})
		return
	}

	t.LogDebug("Message body of %v bytes is parsed, calling %v DataCheckers on it",
		0, len(t.server.DataCheckers))
	for j := range t.server.DataCheckers {
		checkErr = t.server.DataCheckers[j](ctx, t)
		if checkErr != nil {
			t.error(checkErr)
			return
		}
	}
	t.LogInfo("Body (%v bytes) checked by %v DataCheckers successfully!",
		0, len(t.server.DataCheckers))
	t.Love(commandExecutedProperly)

	t.LogDebug("Starting delivery by %v DataHandlers...", len(t.server.DataHandlers))
	for k := range t.server.DataHandlers {
		deliverErr = t.server.DataHandlers[k](ctx, t)
		if deliverErr != nil {
			t.error(deliverErr)
			return
		}
	}
	if len(t.server.DataHandlers) > 0 {
		t.LogInfo("Message delivered by %v DataHandlers...", len(t.server.DataHandlers))
	} else {
		t.LogWarn("Message silently discarded - no DataHandlers set...")
	}
	span.AddEvent("body accepted")
	t.reply(250, "Thank you.")
	t.Love(commandExecutedProperly)
	t.reset()
	t.dataHandlersCalledProperly = true
	return

}
