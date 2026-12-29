package kubernetes

import (
	"bufio"
	"io"
	"strings"
)

// readLines calls add for every line that arrives, until the stream ends. It
// returns nil at a normal end.
func readLines(stream io.Reader, add func(line string)) error {
	reader := bufio.NewReader(stream)
	for {
		line, err := reader.ReadString('\n')
		if line != "" {
			add(strings.TrimRight(line, "\r\n"))
		}
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}
