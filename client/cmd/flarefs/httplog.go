package main

import (
	"bytes"
	"io"
)

// strayAnswer is what net/http logs of what arrives on a connection after an
// answer has ended. What arrived follows it.
const strayAnswer = "Unsolicited response received on idle HTTP channel"

// httpLog is where the standard logger writes, which net/http and other
// libraries use. It leaves out what arrived from a strayAnswer, and passes
// other lines on as they are.
type httpLog struct{ out io.Writer }

func (l httpLog) Write(line []byte) (int, error) {
	if before, _, found := bytes.Cut(line, []byte(strayAnswer)); found {
		short := append(bytes.Clone(before), strayAnswer+"\n"...)
		if _, err := l.out.Write(short); err != nil {
			return 0, err //nolint:wrapcheck // the logger drops it.
		}
		return len(line), nil
	}
	return l.out.Write(line) //nolint:wrapcheck // as above.
}
