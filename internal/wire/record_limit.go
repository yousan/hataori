package wire

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// Each opt-in frame is one bounded JSON line. Validate that line on its own:
// a streaming decoder must not combine unlimited short lines into one value.
type recordDecoder struct {
	r     *bufio.Reader
	limit int
}

func newRecordDecoder(r io.Reader, limit int) *recordDecoder {
	return &recordDecoder{r: bufio.NewReaderSize(r, limit+1), limit: limit}
}

func (d *recordDecoder) Decode(value any) error {
	for {
		line, err := d.r.ReadSlice('\n')
		if len(line) > d.limit || errors.Is(err, bufio.ErrBufferFull) {
			return errors.New("wire: inbound message too large")
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if len(bytes.TrimSpace(line)) == 0 {
			if err != nil {
				return err
			}
			continue
		}
		return json.Unmarshal(line, value)
	}
}
