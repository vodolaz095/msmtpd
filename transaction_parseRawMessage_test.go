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
	"go.opentelemetry.io/otel/trace"
)

type parseRawMessageTestCase struct {
	Name          string
	ExpectedErr   error
	Input         *bytes.Buffer
	From          string
	To            []string
	Cc            []string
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
			Name:        "sender is missing",
			ExpectedErr: fmt.Errorf("error parsing from header: mail: header not in message"),
			Input: MakeTestMessageByOptions(&MakeTestMessageOptions{
				Date:      time.Now(),
				To:        []*mail.Address{{Address: "receiver@example.org"}},
				Subject:   fmt.Sprintf("Test email send on %s", time.Now().Format(time.RFC1123Z)),
				MessageID: fmt.Sprintf("<%s@localhost>", time.Now().Format("20060102150405")),
				Body:      "This is test message send",
			}),
			From:          "<sender@example.org>",
			To:            []string{},
			SubjectPrefix: "Test email send on ",
		},
		{
			Name:        "recipient is missing",
			ExpectedErr: fmt.Errorf("to header is missing"),
			Input: MakeTestMessageByOptions(&MakeTestMessageOptions{
				Date:      time.Now(),
				From:      []*mail.Address{{Address: "sender@example.org"}},
				Subject:   fmt.Sprintf("Test email send on %s", time.Now().Format(time.RFC1123Z)),
				MessageID: fmt.Sprintf("<%s@localhost>", time.Now().Format("20060102150405")),
				Body:      "This is test message send",
			}),
			From:          "<sender@example.org>",
			To:            []string{},
			SubjectPrefix: "Test email send on ",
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
			From:          "<sender1@example.org>",
			To:            []string{"<receiver@example.org>"},
			SubjectPrefix: "Test email send on ",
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
			From:          "<sender1@example.org>",
			To:            []string{"<receiver@example.org>"},
			SubjectPrefix: "Test email send on ",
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
				server:   &Server{Context: tt.Context(), MaxMessageSize: 10240},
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
			assert.Equal(tt, testCases[i].From, tr.From.String(), "wrong sender")
			assert.Equal(tt, len(testCases[i].To), len(tr.To), "number of recipients does not match")
			for j := range testCases[i].To {
				assert.Equal(tt, testCases[i].To[j], tr.To[j].String())
			}
			assert.Truef(tt, strings.HasPrefix(tr.Subject, testCases[i].SubjectPrefix),
				"Subject %q does not start with %q", tr.Subject, testCases[i].SubjectPrefix,
			)
			buf := bytes.NewBufferString("")
			tr.Write(tt.Context(), buf)
			tt.Logf("Body: %s", buf.String())
		})
	}
}
