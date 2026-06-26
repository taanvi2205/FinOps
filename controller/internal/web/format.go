package web

import (
	"fmt"
	"strconv"
)

func parseFloat(s string) float64 {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return v
}

// formatMoney keeps enough precision to show savings ticking up early in a demo,
// when the total is still fractions of a cent.
func formatMoney(v float64) string {
	return fmt.Sprintf("%.4f", v)
}
