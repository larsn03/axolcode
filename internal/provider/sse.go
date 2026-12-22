package provider

import (
	"bufio"
	"io"
	"strings"
)

// scanSSE reads a Server-Sent-Events stream and emits the data payload of
// every "data:" line. It ignores comments and other SSE fields. The channel
// closes when the stream ends or read fails; the error (if any) is discarded
// here and surfaced by the caller through the HTTP body consumer.
func scanSSE(r io.Reader, out chan<- string) {
	defer close(out)
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	var data strings.Builder
	flush := func() {
		if data.Len() > 0 {
			out <- data.String()
			data.Reset()
		}
	}
	for sc.Scan() {
		line := sc.Bytes()
		switch {
		case len(line) == 0: // blank line: dispatch event
			flush()
		case line[0] == ':': // comment
		case strings.HasPrefix(string(line), "data:"):
			payload := strings.TrimPrefix(strings.TrimPrefix(string(line), "data:"), " ")
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(payload)
		default: // id:, event:, retry: — ignored
		}
	}
	flush()
}
