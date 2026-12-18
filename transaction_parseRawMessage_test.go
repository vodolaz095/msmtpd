package msmtpd

import (
	"bufio"
	"bytes"
	"fmt"
	"net/mail"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
)

type parseRawMessageTestCase struct {
	Name          string
	ExpectedErr   error
	Input         *bytes.Buffer
	From          string
	Sender        string
	To            []string
	Cc            []string
	Bcc           []string
	SubjectPrefix string
}

func TestTransactionParseRawMessage(t *testing.T) {
	testCases := []parseRawMessageTestCase{
		{
			Name:        "Dramatically malformed",
			ExpectedErr: fmt.Errorf("error parsing body: malformed header line: \"lol\""),
			Input:       bytes.NewBufferString("lol"),
		},
		{
			Name:          "Basic",
			ExpectedErr:   nil,
			Input:         bytes.NewBufferString(MakeTestMessage("sender@example.org", "receiver@example.org")),
			From:          "<sender@example.org>",
			To:            []string{"<receiver@example.org>"},
			SubjectPrefix: "Test email send on ",
		},
		{
			Name:          "two recipients",
			ExpectedErr:   nil,
			Input:         bytes.NewBufferString(MakeTestMessage("sender@example.org", "receiver1@example.org", "receiver2@example.org")),
			From:          "<sender@example.org>",
			To:            []string{"<receiver1@example.org>", "<receiver2@example.org>"},
			SubjectPrefix: "Test email send on ",
		},
		{
			Name:        "empty subject header",
			ExpectedErr: nil,
			Input: func() *bytes.Buffer {
				now := time.Now()
				buh := bytes.NewBufferString(fmt.Sprintf("Date: %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString("From: sender@example.org\r\n")
				buh.WriteString("To: receiver@example.org\r\n")
				buh.WriteString("Subject:\r\n")
				buh.WriteString(fmt.Sprintf("Message-Id: <%s@localhost>\r\n", now.Format("20060102150405")))
				buh.WriteString("\r\n")
				buh.WriteString("This is test message with empty subject\r\n")
				return buh
			}(),
			From:          "<sender@example.org>",
			To:            []string{"<receiver@example.org>"},
			Cc:            nil,
			Bcc:           nil,
			SubjectPrefix: "",
		},
		{
			Name:        "minimal valid email with body",
			ExpectedErr: nil,
			Input: func() *bytes.Buffer {
				now := time.Now()
				buh := bytes.NewBufferString(fmt.Sprintf("Date: %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString("From: minimal.sender@example.org\r\n")
				buh.WriteString("To: minimal.recipient@example.org\r\n")
				buh.WriteString("\r\n")
				buh.WriteString("Minimal body\r\n")
				return buh
			}(),
			From:          "<minimal.sender@example.org>",
			To:            []string{"<minimal.recipient@example.org>"},
			Cc:            nil,
			Bcc:           nil,
			SubjectPrefix: "",
		},
		{
			Name:        "minimal valid email without body",
			ExpectedErr: nil,
			Input: func() *bytes.Buffer {
				now := time.Now()
				buh := bytes.NewBufferString(fmt.Sprintf("Date: %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString("From: minimal.sender@example.org\r\n")
				buh.WriteString("To: minimal.recipient@example.org\r\n")
				buh.WriteString("\r\n")
				return buh
			}(),
			From:          "<minimal.sender@example.org>",
			To:            []string{"<minimal.recipient@example.org>"},
			Cc:            nil,
			Bcc:           nil,
			SubjectPrefix: "",
		},
		{
			Name:        "from header is missing",
			ExpectedErr: fmt.Errorf("error parsing from header: mail: header not in message"),
			Input: MakeTestMessageByOptions(&MakeTestMessageOptions{
				Date:      time.Now(),
				To:        []*mail.Address{{Address: "receiver@example.org"}},
				Subject:   fmt.Sprintf("Test email send on %s", time.Now().Format(time.RFC1123Z)),
				MessageID: fmt.Sprintf("<%s@localhost>", time.Now().Format("20060102150405")),
				Body:      "This is test message send",
			}),
		},
		{
			Name:        "to header is missing",
			ExpectedErr: fmt.Errorf("to header is missing"),
			Input: MakeTestMessageByOptions(&MakeTestMessageOptions{
				Date:      time.Now(),
				From:      []*mail.Address{{Address: "sender@example.org"}},
				Subject:   fmt.Sprintf("Test email send on %s", time.Now().Format(time.RFC1123Z)),
				MessageID: fmt.Sprintf("<%s@localhost>", time.Now().Format("20060102150405")),
				Body:      "This is test message send",
			}),
		},
		{
			Name:        "from header with multiple addresses",
			ExpectedErr: fmt.Errorf("error parsing from header: multiple addresses are not allowed"),
			Input: MakeTestMessageByOptions(&MakeTestMessageOptions{
				Date:      time.Now(),
				From:      []*mail.Address{{Address: "sender1@example.org"}, {Address: "sender2@example.org"}},
				To:        []*mail.Address{{Address: "receiver@example.org"}},
				Subject:   fmt.Sprintf("Test email send on %s", time.Now().Format(time.RFC1123Z)),
				MessageID: fmt.Sprintf("<%s@localhost>", time.Now().Format("20060102150405")),
				Body:      "This is test message send",
			}),
		},
		{
			Name:        "sender header with multiple addresses",
			ExpectedErr: fmt.Errorf("error parsing sender header: multiple addresses are not allowed"),
			Input: MakeTestMessageByOptions(&MakeTestMessageOptions{
				Date:      time.Now(),
				From:      []*mail.Address{{Address: "sender1@example.org"}},
				Sender:    []*mail.Address{{Address: "sender1@example.org"}, {Address: "sender2@example.org"}},
				To:        []*mail.Address{{Address: "receiver@example.org"}},
				Subject:   fmt.Sprintf("Test email send on %s", time.Now().Format(time.RFC1123Z)),
				MessageID: fmt.Sprintf("<%s@localhost>", time.Now().Format("20060102150405")),
				Body:      "This is test message send",
			}),
		},
		{
			Name:        "single CC address",
			ExpectedErr: nil,
			Input: func() *bytes.Buffer {
				now := time.Now()
				buh := bytes.NewBufferString(fmt.Sprintf("Date: %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString("From: sender@example.org\r\n")
				buh.WriteString("To: receiver@example.org\r\n")
				buh.WriteString("CC: cc-single@example.org\r\n")
				buh.WriteString(fmt.Sprintf("Subject: Test email send on %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString(fmt.Sprintf("Message-Id: <%s@localhost>\r\n", now.Format("20060102150405")))
				buh.WriteString("\r\n")
				buh.WriteString("This is test message send\r\n")
				return buh
			}(),
			From:          "<sender@example.org>",
			To:            []string{"<receiver@example.org>"},
			Cc:            []string{"cc-single@example.org"},
			SubjectPrefix: "Test email send on ",
		},
		{
			Name:        "two CC addresses",
			ExpectedErr: nil,
			Input: func() *bytes.Buffer {
				now := time.Now()
				buh := bytes.NewBufferString(fmt.Sprintf("Date: %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString("From: sender@example.org\r\n")
				buh.WriteString("To: receiver@example.org\r\n")
				buh.WriteString("CC: cc-first@example.org, cc-second@example.org\r\n")
				buh.WriteString(fmt.Sprintf("Subject: Test email send on %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString(fmt.Sprintf("Message-Id: <%s@localhost>\r\n", now.Format("20060102150405")))
				buh.WriteString("\r\n")
				buh.WriteString("This is test message send\r\n")
				return buh
			}(),
			From:          "<sender@example.org>",
			To:            []string{"<receiver@example.org>"},
			Cc:            []string{"cc-first@example.org", "cc-second@example.org"},
			SubjectPrefix: "Test email send on ",
		},
		{
			Name:        "malformed CC address",
			ExpectedErr: fmt.Errorf("error parsing cc header: mail: missing '@' or angle-addr"),
			Input: func() *bytes.Buffer {
				now := time.Now()
				buh := bytes.NewBufferString(fmt.Sprintf("Date: %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString("From: sender@example.org\r\n")
				buh.WriteString("To: receiver@example.org\r\n")
				buh.WriteString("CC: malformed\r\n")
				buh.WriteString(fmt.Sprintf("Subject: Test email send on %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString(fmt.Sprintf("Message-Id: <%s@localhost>\r\n", now.Format("20060102150405")))
				buh.WriteString("\r\n")
				buh.WriteString("This is test message send\r\n")
				return buh
			}(),
		},
		{
			Name:        "malformed from address",
			ExpectedErr: fmt.Errorf("error parsing from header: mail: missing '@' or angle-addr"),
			Input: func() *bytes.Buffer {
				now := time.Now()
				buh := bytes.NewBufferString(fmt.Sprintf("Date: %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString("From: malformed\r\n")
				buh.WriteString("To: receiver@example.org\r\n")
				buh.WriteString(fmt.Sprintf("Subject: Test email send on %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString(fmt.Sprintf("Message-Id: <%s@localhost>\r\n", now.Format("20060102150405")))
				buh.WriteString("\r\n")
				buh.WriteString("This is test message send\r\n")
				return buh
			}(),
		},
		{
			Name:        "malformed to address",
			ExpectedErr: fmt.Errorf("error parsing to header: mail: missing '@' or angle-addr"),
			Input: func() *bytes.Buffer {
				now := time.Now()
				buh := bytes.NewBufferString(fmt.Sprintf("Date: %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString("From: sender@example.org\r\n")
				buh.WriteString("To: malformed\r\n")
				buh.WriteString(fmt.Sprintf("Subject: Test email send on %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString(fmt.Sprintf("Message-Id: <%s@localhost>\r\n", now.Format("20060102150405")))
				buh.WriteString("\r\n")
				buh.WriteString("This is test message send\r\n")
				return buh
			}(),
		},
		{
			Name:        "malformed sender address",
			ExpectedErr: fmt.Errorf("error parsing sender header: mail: missing '@' or angle-addr"),
			Input: func() *bytes.Buffer {
				now := time.Now()
				buh := bytes.NewBufferString(fmt.Sprintf("Date: %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString("From: sender@example.org\r\n")
				buh.WriteString("To: receiver@example.org\r\n")
				buh.WriteString("Sender: malformed\r\n")
				buh.WriteString(fmt.Sprintf("Subject: Test email send on %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString(fmt.Sprintf("Message-Id: <%s@localhost>\r\n", now.Format("20060102150405")))
				buh.WriteString("\r\n")
				buh.WriteString("This is test message send\r\n")
				return buh
			}(),
		},
		{
			Name:        "sender address is ok",
			ExpectedErr: nil,
			Input: func() *bytes.Buffer {
				now := time.Now()
				buh := bytes.NewBufferString(fmt.Sprintf("Date: %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString("From: sender@example.org\r\n")
				buh.WriteString("To: receiver@example.org\r\n")
				buh.WriteString("Sender: Real Sender <real_sender@example.org>\r\n")
				buh.WriteString(fmt.Sprintf("Subject: Test email send on %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString(fmt.Sprintf("Message-Id: <%s@localhost>\r\n", now.Format("20060102150405")))
				buh.WriteString("\r\n")
				buh.WriteString("This is test message send\r\n")
				return buh
			}(),
			From:          "<sender@example.org>",
			To:            []string{"<receiver@example.org>"},
			Sender:        "\"Real Sender\" <real_sender@example.org>",
			SubjectPrefix: "Test email send on ",
		},
		{
			Name:        "single BCC address",
			ExpectedErr: nil,
			Input: func() *bytes.Buffer {
				now := time.Now()
				buh := bytes.NewBufferString(fmt.Sprintf("Date: %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString("From: sender@example.org\r\n")
				buh.WriteString("To: receiver@example.org\r\n")
				buh.WriteString("BCC: bcc-single@example.org\r\n")
				buh.WriteString(fmt.Sprintf("Subject: Test email send on %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString(fmt.Sprintf("Message-Id: <%s@localhost>\r\n", now.Format("20060102150405")))
				buh.WriteString("\r\n")
				buh.WriteString("This is test message send\r\n")
				return buh
			}(),
			From:          "<sender@example.org>",
			To:            []string{"<receiver@example.org>"},
			Bcc:           []string{"bcc-single@example.org"},
			SubjectPrefix: "Test email send on ",
		},
		{
			Name:        "two BCC addresses",
			ExpectedErr: nil,
			Input: func() *bytes.Buffer {
				now := time.Now()
				buh := bytes.NewBufferString(fmt.Sprintf("Date: %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString("From: sender@example.org\r\n")
				buh.WriteString("To: receiver@example.org\r\n")
				buh.WriteString("BCC: bcc-first@example.org,bcc-second@example.org \r\n")
				buh.WriteString(fmt.Sprintf("Subject: Test email send on %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString(fmt.Sprintf("Message-Id: <%s@localhost>\r\n", now.Format("20060102150405")))
				buh.WriteString("\r\n")
				buh.WriteString("This is test message send\r\n")
				return buh
			}(),
			From:          "<sender@example.org>",
			To:            []string{"<receiver@example.org>"},
			Bcc:           []string{"bcc-first@example.org", "bcc-second@example.org"},
			SubjectPrefix: "Test email send on ",
		},
		{
			Name:        "duplicate Date header",
			ExpectedErr: fmt.Errorf("duplicate header 'Date' with 2 parts found!"),
			Input: func() *bytes.Buffer {
				now := time.Now()
				buh := bytes.NewBufferString(fmt.Sprintf("Date: %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString("From: sender@example.org\r\n")
				buh.WriteString("To: receiver@example.org\r\n")
				buh.WriteString(fmt.Sprintf("Subject: Test email send on %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString(fmt.Sprintf("Message-Id: <%s@localhost>\r\n", now.Format("20060102150405")))
				buh.WriteString(fmt.Sprintf("Date: %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString("\r\n")
				buh.WriteString("This is test message send\r\n")
				return buh
			}(),
		},
		{
			Name:        "duplicate Subject header",
			ExpectedErr: fmt.Errorf("duplicate header 'Subject' with 2 parts found!"),
			Input: func() *bytes.Buffer {
				now := time.Now()
				buh := bytes.NewBufferString(fmt.Sprintf("Date: %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString("From: sender@example.org\r\n")
				buh.WriteString("To: receiver@example.org\r\n")
				buh.WriteString("Subject: First Subject\r\n")
				buh.WriteString(fmt.Sprintf("Message-Id: <%s@localhost>\r\n", now.Format("20060102150405")))
				buh.WriteString("Subject: Second Subject\r\n")
				buh.WriteString("\r\n")
				buh.WriteString("This is test message send\r\n")
				return buh
			}(),
		},
		{
			Name:        "duplicate To header",
			ExpectedErr: fmt.Errorf("duplicate header 'To' with 2 parts found!"),
			Input: func() *bytes.Buffer {
				now := time.Now()
				buh := bytes.NewBufferString(fmt.Sprintf("Date: %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString("From: sender@example.org\r\n")
				buh.WriteString("To: receiver@example.org\r\n")
				buh.WriteString(fmt.Sprintf("Subject: Test email send on %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString(fmt.Sprintf("Message-Id: <%s@localhost>\r\n", now.Format("20060102150405")))
				buh.WriteString("To: receiver2@example.org\r\n")
				buh.WriteString("\r\n")
				buh.WriteString("This is test message send\r\n")
				return buh
			}(),
		},
		{
			Name:        "duplicate Message-Id header",
			ExpectedErr: fmt.Errorf("duplicate header 'Message-Id' with 2 parts found!"),
			Input: func() *bytes.Buffer {
				now := time.Now()
				buh := bytes.NewBufferString(fmt.Sprintf("Date: %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString("From: sender@example.org\r\n")
				buh.WriteString("To: receiver@example.org\r\n")
				buh.WriteString(fmt.Sprintf("Subject: Test email send on %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString(fmt.Sprintf("Message-Id: <%s@localhost>\r\n", now.Format("20060102150405")))
				buh.WriteString(fmt.Sprintf("Message-Id: <%s@localhost>\r\n", now.Format("20060102150405")))
				buh.WriteString("\r\n")
				buh.WriteString("This is test message send\r\n")
				return buh
			}(),
		},
		{
			Name:        "duplicate From header",
			ExpectedErr: fmt.Errorf("duplicate header 'From' with 2 parts found!"),
			Input: func() *bytes.Buffer {
				now := time.Now()
				buh := bytes.NewBufferString(fmt.Sprintf("Date: %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString("From: sender@example.org\r\n")
				buh.WriteString("To: receiver@example.org\r\n")
				buh.WriteString(fmt.Sprintf("Subject: Test email send on %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString(fmt.Sprintf("Message-Id: <%s@localhost>\r\n", now.Format("20060102150405")))
				buh.WriteString("From: sender2@example.org\r\n")
				buh.WriteString("\r\n")
				buh.WriteString("This is test message send\r\n")
				return buh
			}(),
		},
		{
			Name:        "duplicate Reply-To header",
			ExpectedErr: fmt.Errorf("duplicate header 'Reply-To' with 2 parts found!"),
			Input: func() *bytes.Buffer {
				now := time.Now()
				buh := bytes.NewBufferString(fmt.Sprintf("Date: %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString("From: sender@example.org\r\n")
				buh.WriteString("To: receiver@example.org\r\n")
				buh.WriteString(fmt.Sprintf("Subject: Test email send on %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString(fmt.Sprintf("Message-Id: <%s@localhost>\r\n", now.Format("20060102150405")))
				buh.WriteString("Reply-To: reply@example.org\r\n")
				buh.WriteString("Reply-To: reply2@example.org\r\n")
				buh.WriteString("\r\n")
				buh.WriteString("This is test message send\r\n")
				return buh
			}(),
		},
		{
			Name:        "duplicate Cc header",
			ExpectedErr: fmt.Errorf("duplicate header 'Cc' with 2 parts found!"),
			Input: func() *bytes.Buffer {
				now := time.Now()
				buh := bytes.NewBufferString(fmt.Sprintf("Date: %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString("From: sender@example.org\r\n")
				buh.WriteString("To: receiver@example.org\r\n")
				buh.WriteString(fmt.Sprintf("Subject: Test email send on %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString(fmt.Sprintf("Message-Id: <%s@localhost>\r\n", now.Format("20060102150405")))
				buh.WriteString("Cc: cc@example.org\r\n")
				buh.WriteString("Cc: cc2@example.org\r\n")
				buh.WriteString("\r\n")
				buh.WriteString("This is test message send\r\n")
				return buh
			}(),
		},
		{
			Name:        "duplicate Bcc header",
			ExpectedErr: fmt.Errorf("duplicate header 'Bcc' with 2 parts found!"),
			Input: func() *bytes.Buffer {
				now := time.Now()
				buh := bytes.NewBufferString(fmt.Sprintf("Date: %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString("From: sender@example.org\r\n")
				buh.WriteString("To: receiver@example.org\r\n")
				buh.WriteString(fmt.Sprintf("Subject: Test email send on %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString(fmt.Sprintf("Message-Id: <%s@localhost>\r\n", now.Format("20060102150405")))
				buh.WriteString("Bcc: bcc@example.org\r\n")
				buh.WriteString("Bcc: bcc2@example.org\r\n")
				buh.WriteString("\r\n")
				buh.WriteString("This is test message send\r\n")
				return buh
			}(),
		},
		{
			Name:        "duplicate In-Reply-To header",
			ExpectedErr: fmt.Errorf("duplicate header 'In-Reply-To' with 2 parts found!"),
			Input: func() *bytes.Buffer {
				now := time.Now()
				buh := bytes.NewBufferString(fmt.Sprintf("Date: %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString("From: sender@example.org\r\n")
				buh.WriteString("To: receiver@example.org\r\n")
				buh.WriteString(fmt.Sprintf("Subject: Test email send on %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString(fmt.Sprintf("Message-Id: <%s@localhost>\r\n", now.Format("20060102150405")))
				buh.WriteString("In-Reply-To: <msg1@example.org>\r\n")
				buh.WriteString("In-Reply-To: <msg2@example.org>\r\n")
				buh.WriteString("\r\n")
				buh.WriteString("This is test message send\r\n")
				return buh
			}(),
		},
		{
			Name:        "duplicate References header",
			ExpectedErr: fmt.Errorf("duplicate header 'References' with 2 parts found!"),
			Input: func() *bytes.Buffer {
				now := time.Now()
				buh := bytes.NewBufferString(fmt.Sprintf("Date: %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString("From: sender@example.org\r\n")
				buh.WriteString("To: receiver@example.org\r\n")
				buh.WriteString(fmt.Sprintf("Subject: Test email send on %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString(fmt.Sprintf("Message-Id: <%s@localhost>\r\n", now.Format("20060102150405")))
				buh.WriteString("References: <ref1@example.org>\r\n")
				buh.WriteString("References: <ref2@example.org>\r\n")
				buh.WriteString("\r\n")
				buh.WriteString("This is test message send\r\n")
				return buh
			}(),
		},
		{
			Name:        "malformed BCC address",
			ExpectedErr: fmt.Errorf("error parsing bcc header: mail: missing '@' or angle-addr"),
			Input: func() *bytes.Buffer {
				now := time.Now()
				buh := bytes.NewBufferString(fmt.Sprintf("Date: %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString("From: sender@example.org\r\n")
				buh.WriteString("To: receiver@example.org\r\n")
				buh.WriteString("BCC: malformed\r\n")
				buh.WriteString(fmt.Sprintf("Subject: Test email send on %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString(fmt.Sprintf("Message-Id: <%s@localhost>\r\n", now.Format("20060102150405")))
				buh.WriteString("\r\n")
				buh.WriteString("This is test message send\r\n")
				return buh
			}(),
		},
		{
			Name:        "malformed date header",
			ExpectedErr: fmt.Errorf("error parsing date: mail: header could not be parsed"),
			Input: func() *bytes.Buffer {
				now := time.Now()
				buh := bytes.NewBufferString("Date: lol\r\n")
				buh.WriteString("From: sender@example.org\r\n")
				buh.WriteString("To: receiver@example.org\r\n")
				buh.WriteString(fmt.Sprintf("Subject: Test email send on %s\r\n", now.Format(time.RFC1123Z)))
				buh.WriteString(fmt.Sprintf("Message-Id: <%s@localhost>\r\n", now.Format("20060102150405")))
				buh.WriteString("\r\n")
				buh.WriteString("This is test message send\r\n")
				return buh
			}(),
		},
	}

	for i := range testCases {
		t.Run(fmt.Sprintf("Case %v %s", i, testCases[i].Name), func(tt *testing.T) {
			tr := Transaction{
				mu:       &sync.Mutex{},
				Span:     trace.SpanFromContext(tt.Context()),
				Logger:   &TestLogger{Suite: tt},
				facts:    make(map[string]string, 0),
				counters: make(map[string]float64, 0),
				flags:    make(map[string]bool, 0),
				server:   &Server{Context: tt.Context(), MaxMessageSize: 10240, Tracer: otel.Tracer("unit-test")},
			}
			err := tr.parseRawMessage(tt.Context(), bufio.NewReader(testCases[i].Input))
			if err != nil {
				if testCases[i].ExpectedErr != nil {
					assert.Equal(tt, testCases[i].ExpectedErr.Error(), err.Error())
				} else {
					tt.Errorf("error executing case %v %s: %s", i, testCases[i].Name, err)
				}
				return
			}
			if testCases[i].ExpectedErr != nil {
				if !assert.Error(tt, err, "expected error is not thrown") {
					return
				}
			}

			assert.Equal(tt, testCases[i].From, tr.From.String(), "wrong sender")
			assert.Equal(tt, len(testCases[i].To), len(tr.To), "number of recipients does not match")
			for j := range testCases[i].To {
				assert.Equal(tt, testCases[i].To[j], tr.To[j].String())
			}
			assert.Truef(tt, strings.HasPrefix(tr.Subject, testCases[i].SubjectPrefix),
				"Subject %q does not start with %q", tr.Subject, testCases[i].SubjectPrefix,
			)
			if len(testCases[i].Cc) > 0 {
				assert.Len(tt, tr.Cc, len(testCases[i].Cc))
				for j := range testCases[i].Cc {
					assert.Equal(tt, testCases[i].Cc[j], tr.Cc[j].Address)
				}
			}
			if len(testCases[i].Bcc) > 0 {
				assert.Len(tt, tr.Bcc, len(testCases[i].Bcc))
				for j := range testCases[i].Bcc {
					assert.Equal(tt, testCases[i].Bcc[j], tr.Bcc[j].Address)
				}
			}
			if testCases[i].Sender != "" {
				assert.Equal(tt, testCases[i].Sender, tr.Sender.String())
			}
			buf := bytes.NewBufferString("")
			tr.Write(tt.Context(), buf)
			tt.Logf("Body: %s", buf.String())
		})
	}
}
