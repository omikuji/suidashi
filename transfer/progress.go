package transfer

import (
	"fmt"
	"io"
	"time"
)

// progressWriter counts bytes written through it and redraws one status line.
type progressWriter struct {
	w     io.Writer
	out   io.Writer
	label string
	total int64
	n     int64
	start time.Time
	last  time.Time
}

func newProgressWriter(w io.Writer, label string, total int64, out io.Writer) *progressWriter {
	now := time.Now()
	return &progressWriter{w: w, out: out, label: label, total: total, start: now, last: now}
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.n += int64(n)
	if p.out != nil && time.Since(p.last) >= 250*time.Millisecond {
		p.last = time.Now()
		p.draw("")
	}
	return n, err
}

func (p *progressWriter) draw(suffix string) {
	el := time.Since(p.start).Seconds()
	rate := ""
	if el > 0 {
		rate = HumanBytes(int64(float64(p.n)/el)) + "/s"
	}
	pct := ""
	if p.total > 0 {
		pct = fmt.Sprintf(" %3d%%", p.n*100/p.total)
	}
	fmt.Fprintf(p.out, "\r\033[K%s %s / %s%s  %s%s", p.label, HumanBytes(p.n), HumanBytes(p.total), pct, rate, suffix)
}

func (p *progressWriter) finish(ok bool) {
	if p.out == nil {
		return
	}
	if ok {
		p.draw("  done\n")
	} else {
		fmt.Fprint(p.out, "\n")
	}
}

// HumanBytes formats n with binary units; negative means unknown.
func HumanBytes(n int64) string {
	if n < 0 {
		return "?"
	}
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
