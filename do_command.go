package msmtpd

import "net/textproto"

// DoCommand is helper that executes command via textproto, it can be used for writing unit tests
func DoCommand(c *textproto.Conn, expectedCode int, format string, args ...any) error {
	id, err := c.Cmd(format, args...)
	if err != nil {
		return err
	}
	c.StartResponse(id)
	_, _, err = c.ReadResponse(expectedCode)
	c.EndResponse(id)
	return err
}
