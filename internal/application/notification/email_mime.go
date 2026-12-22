package notification

import (
	"bytes"
	"fmt"
	"mime"
	"strings"
	"time"
)

// buildEmailMIME assembles a multipart/alternative message: plain text first,
// HTML second, as RFC 2046 orders the alternatives least- to most-faithful.
// The SMTP data writer adds dot-stuffing and CRLF line endings.
func buildEmailMIME(from string, msg EmailMessage, now time.Time) []byte {
	boundary := fmt.Sprintf("kanbanos-%d", now.UnixNano())
	var b bytes.Buffer
	writeHeader := func(key, value string) {
		b.WriteString(key)
		b.WriteString(": ")
		b.WriteString(value)
		b.WriteString("\r\n")
	}
	writeHeader("From", from)
	writeHeader("To", msg.To)
	writeHeader("Subject", mime.QEncoding.Encode("utf-8", msg.Subject))
	writeHeader("Date", now.Format(time.RFC1123Z))
	writeHeader("MIME-Version", "1.0")
	writeHeader("Content-Type", "multipart/alternative; boundary=\""+boundary+"\"")
	b.WriteString("\r\n")

	part := func(contentType, body string) {
		b.WriteString("--" + boundary + "\r\n")
		b.WriteString("Content-Type: " + contentType + "; charset=utf-8\r\n")
		b.WriteString("Content-Transfer-Encoding: 8bit\r\n\r\n")
		b.WriteString(body)
		if !strings.HasSuffix(body, "\n") {
			b.WriteString("\r\n")
		}
	}
	part("text/plain", msg.Text)
	part("text/html", msg.HTML)
	b.WriteString("--" + boundary + "--\r\n")
	return b.Bytes()
}
