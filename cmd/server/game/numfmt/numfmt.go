// Package numfmt formats numbers the way players read them.
package numfmt

import "strconv"

// Commas groups an amount's digits the way the client shows XP: 23400 →
// "23,400". Every gold amount in a player-facing message goes through it.
func Commas(n int) string {
	s := strconv.Itoa(n)
	sign := ""
	if n < 0 {
		sign, s = "-", s[1:]
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return sign + s
}
