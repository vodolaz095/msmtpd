package msmtpd

import (
	"bufio"
	"context"
	"crypto/tls"
	"net"
	"net/mail"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// Protocol represents the protocol used in the SMTP session
type Protocol string

const (
	// SMTP means Simple Mail Transfer Protocol
	SMTP Protocol = "SMTP"

	// ESMTP means Extended Simple Mail Transfer Protocol, because it has some extra features
	// Simple Mail Transfer Protocol doesn't have
	ESMTP Protocol = "ESMTP"
)

type Header struct {
	Key   string
	Value []string
}

// Transaction used to handle all SMTP protocol interactions with client
type Transaction struct {
	// ID is unique transaction identificator
	ID string `json:"id"`
	// StartedAt depicts moment when transaction was initiated
	StartedAt time.Time

	// ServerName depicts how out smtp server names itself
	ServerName string
	// Addr depicts network address of remote client
	Addr net.Addr
	// PTRs are  DNS PTR record is exactly the opposite of the 'A' record, which provides the IP address associated with a
	// domain name.
	PTRs []string

	// TLS Connection details, if encryption is enabled
	// Ptrs are DNS pointer record which provides the domain name associated with an IP address.
	TLS *tls.ConnectionState
	// Encrypted means connection is encrypted by TLS
	Encrypted bool
	// Secured means TLS handshake succeeded
	Secured bool

	// Logger is logging system inherited from server
	Logger Logger

	// HeloName is how client introduced himself via HELO/EHLO command
	HeloName string
	// Protocol used, SMTP or ESMTP
	Protocol Protocol
	// Username as provided by via authorization process command
	Username string
	// Password from authentication, if authenticated
	Password string
	// MailFrom stores address from which this message is originated as client says via `MAIL FROM:`
	MailFrom *mail.Address
	// RcptTo stores addresses for which this message should be delivered as client says via `RCPT TO:`
	RcptTo []*mail.Address

	// Mandatory headers
	Date time.Time
	From *mail.Address

	// Standard Headers from parsed message
	Sender     *mail.Address
	ReplyTo    string
	To         []*mail.Address
	Cc         []*mail.Address
	Bcc        []*mail.Address
	MessageID  string
	InReplyTo  string
	References string
	Subject    string

	// Headers stores array of extra headers of parsed message
	Headers []Header
	// Body stores unparsed message body
	// DEPRECATED
	Body []byte
	// Parsed stores parsed message body
	Parsed *mail.Message

	// mu is mutex used to protect writing facts, counters and flags
	mu *sync.Mutex
	// facts are map of string data related to transaction
	facts map[string]string
	// counters are map of float data related to transaction
	counters map[string]float64
	// flags are map of bool data related to transaction
	flags map[string]bool

	// Aliases are actual users addresses used by delivery plugins
	Aliases []*mail.Address

	// ctx is main transaction context
	ctx context.Context
	// cancel cancels ctx context
	cancel context.CancelFunc
	// Span is OpenTelemetry span being used in transaction
	Span trace.Span

	server *Server

	conn    net.Conn
	reader  *bufio.Reader
	writer  *bufio.Writer
	scanner *bufio.Scanner

	// closeHandlersCalled used to ensure close handlers are called only once
	closeHandlersCalled bool
	// dataHandlersCalledProperly shows if data handlers for transaction are called properly,
	// so we consider it is delivered
	dataHandlersCalledProperly bool
}

// Context returns transaction context, which is canceled when transaction is closed
func (t *Transaction) Context() context.Context {
	if t.ctx == nil {
		return context.TODO()
	}
	return t.ctx
}

/*
 * Metadata manipulation
 */

// SetFact sets string parameter Transaction.facts
func (t *Transaction) SetFact(name, value string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.Span.SetAttributes(attribute.String("msmtpd.fact."+name, value))
	t.facts[name] = value
}

// GetFact returns string fact from Transaction.facts
func (t *Transaction) GetFact(name string) (value string, found bool) {
	value, found = t.facts[name]
	return
}

// Incr increments transaction counter
func (t *Transaction) Incr(key string, delta float64) (newVal float64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	old, found := t.counters[key]
	if found {
		newVal = old + delta
		t.counters[key] = newVal
		t.LogTrace("Incrementing %s by %v from %v to %v", key, delta, old, newVal)
		t.Span.SetAttributes(attribute.Float64("msmtpd.counter."+key, newVal))
		return newVal
	}
	t.counters[key] = delta
	t.LogTrace("Setting counter %s to %v", key, delta)
	t.Span.SetAttributes(attribute.Float64("msmtpd.counter."+key, delta))
	return t.counters[key]
}

// GetCounter returns counter value
func (t *Transaction) GetCounter(key string) (val float64, found bool) {
	val, found = t.counters[key]
	return
}

// SetFlag set flag enabled for transaction
func (t *Transaction) SetFlag(name string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.Span.SetAttributes(attribute.Bool("msmtpd.flag."+name, true))
	t.flags[name] = true
}

// UnsetFlag unsets boolean flag from transaction
func (t *Transaction) UnsetFlag(name string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	_, found := t.flags[name]
	if found {
		delete(t.flags, name)
	}
}

// IsFlagSet returns true, if flag is set
func (t *Transaction) IsFlagSet(name string) bool {
	val, found := t.flags[name]
	if found {
		return val
	}
	return false
}

/*
 * Karma manipulation
 */

const karmaCounterName = "karma"

// Karma returns current transaction karma
func (t *Transaction) Karma() int {
	karma, found := t.counters[karmaCounterName]
	if found {
		return int(karma)
	}
	return 0
}

// Love grants good points to karma, promising message to enter Paradise for SMTP transactions, aka dovecot server socket for accepting messages via SMTP
func (t *Transaction) Love(delta int) (newVal int) {
	t.LogDebug("Granting %v love for transaction", delta)
	return int(t.Incr(karmaCounterName, float64(delta)))
}

// Hate grants bad points to karma, restricting message to enter Paradise for SMTP transactions, aka dovecot server socket for accepting messages via SMTP
func (t *Transaction) Hate(delta int) (newVal int) {
	t.LogDebug("Granting %v hate for transaction", delta)
	return int(t.Incr(karmaCounterName, -float64(delta)))
}
