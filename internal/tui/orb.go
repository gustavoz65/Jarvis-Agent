package tui

import (
	"image/color"
	"math"
	"strings"

	"charm.land/lipgloss/v2"
)

// The size of the orb, in characters. Each one has 2 by 4 dots of Braille, which makes them square.
const (
	OrbWidth  = 22
	OrbHeight = 11
)

// ring is a band of the orb between two radii, cut in arcs. It turns at its own speed.
type ring struct {
	from, to float64
	arcs     int     // how many pieces
	full     float64 // how much of each piece is there
	speed    float64 // turns of the orb for each turn of the ring, with the direction
}

var rings = []ring{
	{0, 0.15, 1, 1, 0},
	{0.25, 0.32, 3, 0.80, -1.5},
	{0.42, 0.47, 1, 1, 0},
	{0.53, 0.66, 36, 0.5, 0.35},
	{0.74, 0.80, 2, 0.72, -0.6},
	{0.88, 1, 4, 0.86, 1},
}

// Orb draws the orb of Jarvis after some turns, a line for each row. tones go from the centre to the edge.
func Orb(turns float64, tones []color.Color) []string {
	const w, h = OrbWidth * 2, OrbHeight * 4
	lit := func(x, y int) bool {
		dx, dy := (float64(x)+0.5)/w*2-1, (float64(y)+0.5)/h*2-1
		radius, angle := math.Hypot(dx, dy), math.Atan2(dy, dx)/(2*math.Pi)
		for _, r := range rings {
			if radius >= r.from && radius < r.to {
				_, part := math.Modf(angle*float64(r.arcs) + turns*r.speed*float64(r.arcs) + 1000)
				return part < r.full
			}
		}
		return false
	}
	dots := [4][2]rune{{0x01, 0x08}, {0x02, 0x10}, {0x04, 0x20}, {0x40, 0x80}}
	out := make([]string, OrbHeight)
	for row := range OrbHeight {
		var line strings.Builder
		for column := range OrbWidth {
			char := rune(0x2800)
			for y := range 4 {
				for x := range 2 {
					if lit(column*2+x, row*4+y) {
						char |= dots[y][x]
					}
				}
			}
			if char == 0x2800 {
				line.WriteByte(' ')
				continue
			}
			radius := math.Hypot((float64(column)+0.5)/OrbWidth*2-1, (float64(row)+0.5)/OrbHeight*2-1)
			tone := tones[min(len(tones)-1, int(radius*float64(len(tones))))]
			line.WriteString(lipgloss.NewStyle().Foreground(tone).Render(string(char)))
		}
		out[row] = line.String()
	}
	return out
}
