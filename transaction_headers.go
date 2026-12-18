package msmtpd

import (
	"crypto/tls"
	"fmt"
	"net"
	"time"
)

/*
 * Header manipulation
 */

// AddHeader adds header to the message in transaction
func (t *Transaction) AddHeader(name, value string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.LogDebug("Adding header `%s: %s`", name, value)
	if t.Parsed != nil {
		// add header to parsed body
		_, found := t.Parsed.Header[name]
		if found {
			t.Parsed.Header[name] = append(t.Parsed.Header[name], value)
		} else {
			t.Parsed.Header[name] = []string{value}
		}
	}
}

// SetHeader sets header to message in transaction, removing previous header values if present
func (t *Transaction) SetHeader(name, value string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.LogDebug("Setting header `%s: %s`", name, value)
	if t.Parsed != nil {
		t.Parsed.Header[name] = []string{value}
	}
}

// RemoveHeader removes header from message in transaction
func (t *Transaction) RemoveHeader(name string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.LogDebug("Removing header `%s: %s`", name)
	if t.Parsed != nil {
		delete(t.Parsed.Header, name)
	}
}

// AddReceivedLine prepends a Received header to the Transaction.Body
// Deprecated
func (t *Transaction) AddReceivedLine() {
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
	t.Body = append(t.Body, line...)
	// Move the new Received line up front
	copy(t.Body[len(line):], t.Body[0:len(t.Body)-len(line)])
	copy(t.Body, line)
}
