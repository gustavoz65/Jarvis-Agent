package tools

import (
	"bytes"
	"fmt"
)

const keepOutput = 256 << 10 // from each end

// Capture is a writer that keeps the start and the end of the output, whatever its size.
type Capture struct {
	head, tail bytes.Buffer
	dropped    int
}

// Write implements io.Writer.
func (c *Capture) Write(p []byte) (int, error) {
	n := len(p)
	if room := keepOutput - c.head.Len(); room > 0 {
		k := min(room, len(p))
		c.head.Write(p[:k])
		p = p[k:]
	}
	c.tail.Write(p)
	if over := c.tail.Len() - keepOutput; over > keepOutput { // drop in large steps
		c.tail.Next(over)
		c.dropped += over
	}
	return n, nil
}

// String returns what was kept, and says how much is missing.
func (c *Capture) String() string {
	tail := c.tail.Bytes()
	dropped := c.dropped
	if over := len(tail) - keepOutput; over > 0 {
		tail, dropped = tail[over:], dropped+over
	}
	if dropped == 0 {
		return c.head.String() + string(tail)
	}
	return c.head.String() + fmt.Sprintf("\n[… %d bytes dropped …]\n", dropped) + string(tail)
}
