// Package sessionwire adds an optional session notice to the existing one-result
// ConnectorOps protocol. A notice can identify a session, never complete a run.
package sessionwire

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"regexp"
)

var identifier = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$")
var invalid = errors.New("invalid agent session notice")

// Read accepts one optional RS-prefixed JSON line followed by the original
// response. ReadSlice bounds the notice even when the peer never sends LF.
func Read(src io.Reader, limit int64, onSession func(string) error) ([]byte, error) {
	r := bufio.NewReaderSize(src, 512)
	prefix, err := r.Peek(1)
	if err == nil && prefix[0] == 0x1e {
		line, err := r.ReadSlice('\n')
		var n struct {
			ID string `json:"sessionId"`
		}
		if onSession == nil || err != nil || json.Unmarshal(line[1:], &n) != nil || !identifier.MatchString(n.ID) {
			return nil, invalid
		}
		if err = onSession(n.ID); err != nil {
			return nil, err
		}
	}
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, errors.New("invalid runtime CLI response size")
	}
	return b, nil
}

// Forward never relays other fields from the worker, including diagnostic text.
func Forward(out io.Writer) func(string) error {
	return func(id string) error {
		if !identifier.MatchString(id) {
			return invalid
		}
		_, err := io.WriteString(out, "\x1e{\"sessionId\":\""+id+"\"}\n")
		return err
	}
}
